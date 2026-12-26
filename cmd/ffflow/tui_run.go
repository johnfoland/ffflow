package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"

	tea "charm.land/bubbletea/v2"

	"github.com/johnfoland/ffflow"
)

// runner runs batches in the background. Bubble Tea doesn't wait for that when
// it ends, so close does: until a run has returned, FFmpeg and its unfinished
// file may still be there (design.md §3).
type runner struct {
	ctx    context.Context
	cancel context.CancelFunc
	send   func(tea.Msg)

	mu      sync.Mutex
	closed  bool
	running sync.WaitGroup
}

func newRunner(ctx context.Context, send func(tea.Msg)) *runner {
	ctx, cancel := context.WithCancel(ctx)
	return &runner{ctx: ctx, cancel: cancel, send: send}
}

// close cancels what is running and waits for its end. Nothing runs after it.
func (r *runner) close() {
	r.cancel()
	r.mu.Lock()
	r.closed = true
	r.mu.Unlock()
	r.running.Wait()
}

type (
	progressMsg ffflow.Progress
	// doneMsg is the end of a run.
	doneMsg struct {
		results []ffflow.Result
		err     error
	}
)

func (r *runner) run(ctx context.Context, plan *ffflow.Plan) tea.Cmd {
	return func() tea.Msg {
		r.mu.Lock()
		if r.closed {
			r.mu.Unlock()
			return nil
		}
		r.running.Add(1)
		r.mu.Unlock()
		defer r.running.Done()
		results, err := plan.Run(ctx, func(p ffflow.Progress) { r.send(progressMsg(p)) })
		return doneMsg{results: results, err: err}
	}
}

// question is what is asked during a run, while the work goes on (DEC-18).
type question int

const (
	askNothing question = iota
	askCancel
	askQuit
)

// batch is a run and its results.
type batch struct {
	cancel   context.CancelFunc
	total    int
	now      ffflow.Progress
	finished []ffflow.Result
	log      scroller

	asking   question
	stopping bool

	ended   bool
	results []ffflow.Result
	err     error // Without results, the run was refused.
	list    scroller
}

func (m *tui) startBatch() tea.Cmd {
	plan := m.preview.plan
	ctx, cancel := context.WithCancel(m.runner.ctx)
	m.step = stepRun
	m.batch = batch{cancel: cancel, total: len(plan.Items()), log: scroller{follows: true, atEnd: true}}
	return m.runner.run(ctx, plan)
}

func (b *batch) progress(p ffflow.Progress) {
	b.now = p
	if p.Result != nil {
		b.finished = append(b.finished, *p.Result)
	}
}

func (m *tui) endBatch(msg doneMsg) {
	b := &m.batch
	b.cancel() // Frees the context.
	b.ended, b.results, b.err = true, msg.results, msg.err
	// Overwriting is asked for in each batch (DEC-3, design.md §7). A refused run
	// has no results: that batch is still to be corrected.
	if b.results != nil {
		m.options.existing = existingSkip
	}
	// An open question stays until it is answered. Otherwise the key meant for
	// it would do something else in the results.
	if b.asking == askNothing {
		m.step = stepResults
	}
}

func (m *tui) pressRun(key string) tea.Cmd {
	b := &m.batch
	if b.asking != askNothing {
		return m.answer(key)
	}
	switch key {
	case "ctrl+c", "q":
		if b.stopping {
			return tea.Quit // Nothing is left to lose.
		}
		b.asking = askQuit
	case "esc":
		if !b.stopping {
			b.asking = askCancel
		}
	default:
		b.log.press(key)
	}
	return nil
}

func (m *tui) answer(key string) tea.Cmd {
	b := &m.batch
	switch key {
	case "ctrl+c":
		b.cancel()
		return tea.Quit
	case "y":
		b.cancel()
		if b.asking == askQuit {
			return tea.Quit
		}
		b.stopping = true
	case "n", "esc":
	default:
		return nil
	}
	b.asking = askNothing
	if b.ended {
		m.step = stepResults
	}
	return nil
}

func (m *tui) drawRun() string {
	b, name := &m.batch, m.workflows[m.workflow].name
	body := func(room int) []string {
		done := float64(len(b.finished))
		if b.now.Result == nil {
			done += b.now.Fraction
		}
		file := fmt.Sprintf("File %d of %d: ", b.now.Index+1, b.total)
		lines := []string{
			fit(file+shorten(label(b.now.Input), max(m.width-len(file), 5)), m.width),
			bar(b.now.Fraction, m.width),
			fit("All files:", m.width),
			bar(done/float64(b.total), m.width),
			"",
		}
		var log []string
		for _, r := range b.finished {
			log = append(log, textLines(resultLine(r), m.width)...)
		}
		return append(lines, b.log.view(log, room-len(lines))...)
	}

	title := name + ": running"
	if b.stopping {
		title = name + ": cancelling"
	}
	var text string
	var keys []string
	switch {
	case b.asking == askNothing && b.stopping:
		return m.layout(title, body, "q", "quit")
	case b.asking == askNothing:
		return m.layout(title, body, "esc", "cancel", "↑↓", "scroll", "q", "quit")
	case b.asking == askCancel && b.ended:
		title = name + ": finished"
		text = "The run has finished meanwhile, so there is nothing left to cancel."
		keys = []string{"y or n", "see the results", "ctrl+c", "quit"}
	case b.asking == askQuit && b.ended:
		title = name + ": finished"
		text = "The run has finished meanwhile. Quit?"
		keys = []string{"y", "quit", "n", "see the results"}
	default:
		text = "Cancel the run?"
		keys = []string{"y", "cancel it", "n", "go on", "ctrl+c", "stop at once and quit"}
		if b.asking == askQuit {
			text = "Cancel the run and quit?"
			keys = []string{"y", "cancel and quit", "n", "go on", "ctrl+c", "stop at once and quit"}
		}
		text += " The file being worked on is lost, finished ones are kept. The work goes on until you answer."
	}
	footer := textLines(text, m.width)
	for i, line := range footer {
		footer[i] = bold.Styled(line)
	}
	return m.frame(title, body, append(footer, m.keyLines(keys)...))
}

// bar draws a share from 0 to 1.
func bar(share float64, width int) string {
	share = max(min(share, 1), 0)
	cells := max(min(width-6, 60), 1)
	full := int(share * float64(cells))
	return fit(strings.Repeat("█", full)+strings.Repeat("░", cells-full)+fmt.Sprintf(" %3.0f%%", 100*share), width)
}

// resultLine is a result in short, while the others are still to come.
func resultLine(r ffflow.Result) string {
	line := r.Status.String() + ": "
	switch {
	case r.Status == ffflow.StatusFailed:
		first, _, _ := strings.Cut(r.Err.Error(), "\n")
		return line + first
	case r.Note != "":
		return line + label(r.Output) + " (" + r.Note + ")"
	}
	return line + label(r.Output)
}

func (m *tui) pressResults(key string) tea.Cmd {
	switch key {
	case "a":
		m.step = stepWorkflow
		m.files.picked, m.files.inPicked = nil, false
		m.options = options{}
		// The count stays, so that a late answer isn't taken for a new one.
		m.images = browser{start: m.images.start, image: true, reading: m.images.reading}
	case "esc":
		m.step = stepFiles
		return m.files.reload()
	default:
		m.batch.list.press(key)
	}
	return nil
}

func (m *tui) drawResults() string {
	b, title := &m.batch, m.workflows[m.workflow].name+": "
	var text strings.Builder
	if b.results == nil && b.err != nil {
		title += "this didn't run"
		text.WriteString(b.err.Error() + "\n\nNothing was written.")
	} else {
		title += "results"
		if errors.Is(b.err, context.Canceled) {
			title = m.workflows[m.workflow].name + ": cancelled"
		}
		showResults(&text, b.results)
	}
	return m.layout(title, func(room int) []string {
		return b.list.view(textLines(text.String(), m.width), room)
	}, "↑↓", "scroll", "a", "another batch", "esc", "back to the files", "q", "quit")
}
