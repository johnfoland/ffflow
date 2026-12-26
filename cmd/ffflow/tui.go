package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"syscall"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/term"

	"github.com/johnfoland/ffflow"
)

// inTerminal reports whether both input and output are a terminal. /dev/null,
// which is a character device too, is none.
func inTerminal() bool {
	return term.IsTerminal(os.Stdin.Fd()) && term.IsTerminal(os.Stdout.Fd())
}

// runTUI shows the terminal interface until the user quits it, which returns
// nil, or ctx ends (design.md §7).
func runTUI(ctx context.Context, opts ...tea.ProgramOption) error {
	ctx, end := context.WithCancel(ctx)
	defer end()
	opts = append([]tea.ProgramOption{
		tea.WithContext(ctx),
		// Bubble Tea's own handler quits normally on SIGTERM and doesn't know
		// SIGHUP. Both end ctx instead, as for the other commands.
		tea.WithoutSignalHandler(),
		tea.WithInput(terminalInput{File: os.Stdin, gone: end}),
	}, opts...)
	folder, err := os.Getwd()
	if err != nil {
		return &runError{error: err}
	}
	var program *tea.Program
	runner := newRunner(ctx, func(msg tea.Msg) { program.Send(msg) })
	defer runner.close()
	program = tea.NewProgram(newTUI(folder, runner), opts...)
	_, err = program.Run()
	switch {
	case err == nil:
		return nil
	case ctx.Err() != nil:
		return &runError{error: ctx.Err(), shown: true}
	}
	return &runError{error: fmt.Errorf("the terminal interface stopped working: %w", err)}
}

// terminalInput calls gone when the terminal no longer exists. Without that,
// the interface would wait forever for keys when no SIGHUP comes, as when a
// parent process made us ignore it.
type terminalInput struct {
	*os.File
	gone func()
}

func (in terminalInput) Read(p []byte) (int, error) {
	n, err := in.File.Read(p)
	if errors.Is(err, io.EOF) || errors.Is(err, syscall.EIO) {
		in.gone()
	}
	return n, err
}

// step is where the user is on the way to a finished batch (DEC-17).
type step int

const (
	stepWorkflow step = iota
	stepFiles
	stepOptions
	stepImage
	stepPreview
	stepRun
	stepResults
)

// tui is the state of the terminal interface.
type tui struct {
	width, height int
	step          step

	workflows []workflow
	workflow  int // The one chosen, or about to be.
	files     browser
	options   options
	images    browser // For the image among the options.
	preview   preview
	batch     batch
	runner    *runner
}

// workflow is what the interface needs to know about a workflow.
type workflow struct {
	name, about string
	accept      []string
	// options lists the options as they are now: one can depend on another.
	options func(o *options, start string) []option
	// prepare reads the workflow's own options. Its error is an [*optionError].
	prepare func(o *options, batch ffflow.Batch) (planner, error)
}

// newTUI makes an interface that starts in a folder.
func newTUI(folder string, runner *runner) *tui {
	m := &tui{
		workflows: []workflow{
			{
				name: "cover", about: newCoverCmd().Short, accept: ffflow.CoverOptions{}.Extensions(),
				options: (*options).coverOptions, prepare: (*options).cover,
			},
			{
				name: "extend", about: newExtendCmd().Short, accept: ffflow.ExtendOptions{}.Extensions(),
				options: (*options).extendOptions, prepare: (*options).extend,
			},
			{
				name: "yoyo", about: newYoyoCmd().Short, accept: ffflow.YoyoOptions{}.Extensions(),
				options: (*options).batchOptions,
				prepare: func(_ *options, b ffflow.Batch) (planner, error) {
					return func() (*ffflow.Plan, error) { return ffflow.PlanYoyo(ffflow.YoyoOptions{Batch: b}) }, nil
				},
			},
			{
				name: "mute", about: newMuteCmd().Short, accept: ffflow.MuteOptions{}.Extensions(),
				options: (*options).batchOptions,
				prepare: func(_ *options, b ffflow.Batch) (planner, error) {
					return func() (*ffflow.Plan, error) { return ffflow.PlanMute(ffflow.MuteOptions{Batch: b}) }, nil
				},
			},
		},
		runner: runner,
		files:  browser{start: folder, dir: folder},
		images: browser{start: folder, image: true},
	}
	m.files.entries = m.files.fixedEntries(folder)
	return m
}

func (m *tui) Init() tea.Cmd { return nil }

func (m *tui) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	case tea.KeyPressMsg:
		if m.step == stepOptions {
			return m, m.pressOptions(msg)
		}
		return m, m.press(msg.String())
	case tea.PasteMsg:
		m.paste(msg.Content)
	case folderMsg:
		if msg.image {
			m.images.show(msg)
		} else {
			m.files.show(msg)
		}
	case planMsg:
		m.preview.show(msg)
	case progressMsg:
		m.batch.progress(ffflow.Progress(msg))
	case doneMsg:
		m.endBatch(msg)
	}
	return m, nil
}

func (m *tui) press(key string) tea.Cmd {
	if m.step == stepRun {
		return m.pressRun(key)
	}
	if key == "ctrl+c" || key == "q" {
		return tea.Quit
	}
	switch m.step {
	case stepWorkflow:
		if key == "enter" {
			m.step, m.options.cursor = stepFiles, 0
			m.files.accept = m.workflows[m.workflow].accept
			return m.files.reload()
		}
		moveCursor(&m.workflow, len(m.workflows), 1, key)
	case stepFiles:
		switch {
		case key == "o" && len(m.files.picked) == 0:
			m.files.notice = "Pick a file or a folder first, with the space bar."
		case key == "o":
			m.step, m.options.notice = stepOptions, ""
		case key == "esc" && !m.files.inPicked:
			m.step = stepWorkflow
		default:
			return m.files.press(key)
		}
	case stepImage:
		return m.pressImage(key)
	case stepPreview:
		switch {
		case key == "esc":
			m.step = stepOptions
		case key == "enter" && m.preview.plan != nil:
			return m.startBatch()
		}
		m.preview.list.press(key)
	case stepResults:
		return m.pressResults(key)
	}
	return nil
}

func (m *tui) View() tea.View {
	view := tea.NewView("")
	view.AltScreen = true
	if m.width > 0 && m.height > 0 {
		view.SetContent(m.draw())
	}
	return view
}

func (m *tui) draw() string {
	switch m.step {
	case stepFiles:
		return m.drawFiles()
	case stepOptions:
		return m.drawOptions()
	case stepImage:
		return m.drawImages()
	case stepPreview:
		return m.drawPreview()
	case stepRun:
		return m.drawRun()
	case stepResults:
		return m.drawResults()
	}
	var rows []string
	for _, w := range m.workflows {
		rows = append(rows, w.name+"   "+w.about)
	}
	return m.layout("what do you want to do?", func(room int) []string {
		return drawList(&scroller{}, rows, m.workflow, m.width, room)
	}, "↑↓", "move", "enter", "choose", "q", "quit")
}

// preview is the step that shows what a batch would do.
type preview struct {
	checking int // Counts the checks, to know the last one.
	busy     bool
	plan     *ffflow.Plan
	replaces []bool // For each file of the plan, whether its output is replaced.
	err      error
	list     scroller
}

// planMsg is the outcome of checking a batch.
type planMsg struct {
	checking int
	plan     *ffflow.Plan
	replaces []bool
	err      error
}

// check plans a batch, in the background for the reason [browser.open] gives.
func (p *preview) check(plan planner, overwrite bool) tea.Cmd {
	*p = preview{checking: p.checking + 1, busy: true}
	checking := p.checking
	return func() tea.Msg {
		msg := planMsg{checking: checking}
		if msg.plan, msg.err = plan(); msg.err != nil {
			return msg
		}
		for _, item := range msg.plan.Items() {
			_, err := os.Lstat(item.Output)
			msg.replaces = append(msg.replaces, overwrite && err == nil)
		}
		return msg
	}
}

func (p *preview) show(msg planMsg) {
	if msg.checking == p.checking {
		p.busy, p.plan, p.replaces, p.err = false, msg.plan, msg.replaces, msg.err
	}
}

func (m *tui) drawPreview() string {
	p := &m.preview
	title, keys := m.workflows[m.workflow].name+": preview", []string{"esc", "back to the options", "q", "quit"}
	var text strings.Builder
	switch {
	case p.busy:
		text.WriteString("Checking the files…")
	case p.err != nil:
		title = m.workflows[m.workflow].name + ": this can't run"
		text.WriteString(p.err.Error() + "\n\n")
		if errors.Is(p.err, ffflow.ErrFFmpegNotFound) {
			text.WriteString("Install FFmpeg 5.1 or later, then come back to this preview.\n")
		}
		text.WriteString("Nothing was written.")
	default:
		skipped, replaced := 0, 0
		var lines strings.Builder
		for i, item := range p.plan.Items() {
			line := planLine(item)
			switch {
			case item.Skip:
				skipped++
			case p.replaces[i]:
				replaced++
				line += ", replacing the one there"
			}
			lines.WriteString(line + "\n")
		}
		title += fmt.Sprintf(", %d to write and %d to skip", len(p.plan.Items())-skipped, skipped)
		for _, option := range m.optionList() {
			if option.image != nil {
				text.WriteString("The image is " + printable(*option.image) + ".\n\n")
			}
		}
		if replaced > 0 {
			fmt.Fprintf(&text, "Overwriting is on: %s will be replaced.\n\n",
				count(replaced, "file that already exists", "files that already exist"))
		}
		text.WriteString(lines.String())
		keys = append([]string{"enter", "run"}, keys...)
	}
	return m.layout(title, func(room int) []string {
		return p.list.view(textLines(text.String(), m.width), room)
	}, append([]string{"↑↓", "scroll"}, keys...)...)
}
