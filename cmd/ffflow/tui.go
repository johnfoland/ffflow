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
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/term"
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
	_, err := tea.NewProgram(newTUI(), opts...).Run()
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

// tui is the state of the terminal interface.
type tui struct {
	width, height int

	workflows []workflow
	workflow  int // The one chosen, or about to be.
}

// workflow is what the interface knows about a workflow.
type workflow struct {
	name, about string
}

func newTUI() *tui {
	return &tui{
		workflows: []workflow{
			{name: "mute", about: newMuteCmd().Short},
			{name: "yoyo", about: newYoyoCmd().Short},
		},
	}
}

func (m *tui) Init() tea.Cmd { return nil }

func (m *tui) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	case tea.KeyPressMsg:
		return m, m.press(msg.String())
	}
	return m, nil
}

func (m *tui) press(key string) tea.Cmd {
	switch key {
	case "ctrl+c", "q":
		return tea.Quit
	default:
		moveCursor(&m.workflow, len(m.workflows), 1, key)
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
	var body []string
	for i, w := range m.workflows {
		body = append(body, row(i == m.workflow, w.name+"   "+w.about, m.width))
	}
	return m.layout("What do you want to do?", body, "↑↓", "move", "q", "quit")
}

// layout puts a title at the top of the screen, the keys that can be used at
// the bottom, given as pairs of key and effect, and the body between them.
func (m *tui) layout(title string, body []string, keys ...string) string {
	lines := append([]string{bold.Styled(ansi.Truncate("FFflow: "+title, m.width, "…")), ""}, body...)
	footer := append([]string{""}, m.keyLines(keys)...)
	room := max(m.height-len(footer), 0)
	lines = lines[:min(len(lines), room)]
	for len(lines) < room {
		lines = append(lines, "")
	}
	lines = append(lines, footer...)
	return strings.Join(lines[:m.height], "\n")
}

func (m *tui) keyLines(keys []string) []string {
	var lines []string
	line, used := "", 0
	for i := 0; i+1 < len(keys); i += 2 {
		width := ansi.StringWidth(keys[i] + " " + keys[i+1])
		if used > 0 && used+3+width > m.width {
			lines = append(lines, line)
			line, used = "", 0
		}
		if used > 0 {
			line += "   "
			used += 3
		}
		line += bold.Styled(keys[i]) + " " + faint.Styled(keys[i+1])
		used += width
	}
	return append(lines, line)
}

var (
	bold     = ansi.Style{}.Bold()
	faint    = ansi.Style{}.Faint()
	reversed = ansi.Style{}.Reverse(true)
)

// row draws one line of a list, marked when the cursor is on it.
func row(current bool, text string, width int) string {
	if current {
		return reversed.Styled(ansi.Truncate("> "+text, width, "…"))
	}
	return ansi.Truncate("  "+text, width, "…")
}

// moveCursor moves the cursor in a list of n when key is one that does. page is
// how many entries are visible.
func moveCursor(cursor *int, n, page int, key string) {
	switch key {
	case "up", "k":
		*cursor--
	case "down", "j":
		*cursor++
	case "pgup":
		*cursor -= page
	case "pgdown":
		*cursor += page
	case "home", "g":
		*cursor = 0
	case "end", "G":
		*cursor = n - 1
	}
	*cursor = max(min(*cursor, n-1), 0)
}
