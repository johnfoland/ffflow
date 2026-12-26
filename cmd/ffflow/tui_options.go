package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/spf13/pflag"

	"github.com/johnfoland/ffflow"
)

// options is the step in which a batch gets its options. Its zero value has
// every option at its default, as the command line without flags.
type options struct {
	cursor int
	notice string

	image string // The path, or empty.

	lengthAs  int // The way in which the length is given.
	plays     textField
	doublings textField
	length    textField

	place    int // Where the results go.
	folder   textField
	file     textField
	existing int // What becomes of outputs that already exist.
}

const (
	placeBeside = iota // (DEC-2)
	placeFolder
	placeFile
)

const ( // (DEC-5)
	lengthPlays = iota
	lengthDoublings
	lengthTarget
)

const (
	existingSkip = iota // (DEC-3)
	existingOverwrite
)

// option is a line of the options step: a choice, a text or an image.
type option struct {
	name, about string

	chosen  *int
	choices []string

	text *textField

	image *string
}

// optionError says what is wrong with an option.
type optionError struct {
	option string // Its name.
	text   string
}

func (e *optionError) Error() string { return e.text }

// planner makes the checks that come before a run.
type planner func() (*ffflow.Plan, error)

// batchOptions are the options every workflow has. start is the folder that
// typed paths count from.
func (o *options) batchOptions(start string) []option {
	list := []option{{
		name: "Results go", about: "Where to write the results.",
		chosen: &o.place, choices: []string{"beside the inputs", "to a folder", "to one file"},
	}}
	from := " A path counts from " + label(start) + ", and ~ is your home folder."
	switch o.place {
	case placeFolder:
		list = append(list, option{name: "Output folder", about: "Created when needed." + from, text: &o.folder})
	case placeFile:
		list = append(list, option{name: "Output file", about: "For one input file only." + from, text: &o.file})
	}
	return append(list, option{
		name: "Existing outputs", about: "What to do when a result's file already exists.",
		chosen: &o.existing, choices: []string{"skip", "overwrite"},
	})
}

// batch reads the options every workflow has. The library would take an empty
// path for one that isn't given.
func (o *options) batch(inputs []string) (ffflow.Batch, error) {
	b := ffflow.Batch{Inputs: inputs, Overwrite: o.existing == existingOverwrite}
	var err error
	switch o.place {
	case placeFolder:
		if o.folder.text == "" {
			return b, &optionError{"Output folder", "Type the folder to write the results to."}
		}
		if b.OutputDir, err = typedPath(o.folder.text); err != nil {
			return b, &optionError{"Output folder", err.Error()}
		}
	case placeFile:
		if o.file.text == "" {
			return b, &optionError{"Output file", "Type the name of the file to write."}
		}
		if b.Output, err = typedPath(o.file.text); err != nil {
			return b, &optionError{"Output file", err.Error()}
		}
	}
	return b, nil
}

// typedPath gives ~ its meaning, as a shell does (design.md §7).
func typedPath(text string) (string, error) {
	if text != "~" && !strings.HasPrefix(text, "~/") {
		return text, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("can't tell what ~ stands for: %w", err)
	}
	return home + text[1:], nil
}

func (o *options) coverOptions(start string) []option {
	return append([]option{{
		name: "Image", about: "Every video shows it whole, with black bars where it isn't 16:9.", image: &o.image,
	}}, o.batchOptions(start)...)
}

func (o *options) cover(b ffflow.Batch) (planner, error) {
	opts := ffflow.CoverOptions{Batch: b, Image: o.image}
	if opts.Image == "" { // (DEC-4)
		return nil, &optionError{"Image", "An image is needed. Pick it with the space bar."}
	}
	return func() (*ffflow.Plan, error) { return ffflow.PlanCover(opts) }, nil
}

func (o *options) extendOptions(start string) []option {
	list := []option{{
		name: "Length given as", about: "How to say how long the results are to be.",
		chosen: &o.lengthAs, choices: []string{"plays", "doublings", "a length"},
	}}
	switch o.lengthAs {
	case lengthPlays:
		list = append(list, option{
			name: "Plays", text: &o.plays,
			about: fmt.Sprintf("How many times each video plays, from 2 to %d.", ffflow.MaxTimes),
		})
	case lengthDoublings:
		list = append(list, option{
			name: "Doublings", text: &o.doublings,
			about: fmt.Sprintf("How many times the length doubles, from 1 to %d: 3 doublings are 8 plays.", ffflow.MaxDoublings),
		})
	case lengthTarget:
		list = append(list, option{
			name: "Length", text: &o.length,
			about: "The length to reach, such as 90s, 10m, 1h30m or 1:30:00. The last play is cut there.",
		})
	}
	return append(list, o.batchOptions(start)...)
}

// extend reads the length as the command does. What the command takes for an
// option that wasn't given, or can't read at all, is explained here; the library
// checks the rest.
func (o *options) extend(b ffflow.Batch) (planner, error) {
	opts := ffflow.ExtendOptions{Batch: b}
	flags := pflag.NewFlagSet("", pflag.ContinueOnError)
	read := func(name string, field textField, given func() bool, want string) error {
		switch {
		case field.text == "":
			return &optionError{name, "Type " + want + "."}
		case flags.Set(name, field.text) != nil || !given():
			return &optionError{name, fmt.Sprintf("%s can't be used here. Type %s.", strconv.Quote(field.text), want)}
		}
		return nil
	}
	var err error
	switch o.lengthAs {
	case lengthPlays:
		flags.IntVar(&opts.Times, "Plays", 0, "")
		err = read("Plays", o.plays, func() bool { return opts.Times != 0 },
			fmt.Sprintf("how many times to play, a whole number from 2 to %d", ffflow.MaxTimes))
	case lengthDoublings:
		flags.IntVar(&opts.Doublings, "Doublings", 0, "")
		err = read("Doublings", o.doublings, func() bool { return opts.Doublings != 0 },
			fmt.Sprintf("how many times to double the length, a whole number from 1 to %d", ffflow.MaxDoublings))
	case lengthTarget:
		flags.Var((*lengthFlag)(&opts.Duration), "Length", "")
		err = read("Length", o.length, func() bool { return opts.Duration != 0 },
			fmt.Sprintf("a length such as 90s, 10m, 1h30m or 1:30:00, more than 0 and at most %gh", ffflow.MaxDuration.Hours()))
	}
	return func() (*ffflow.Plan, error) { return ffflow.PlanExtend(opts) }, err
}

func (m *tui) optionList() []option {
	return m.workflows[m.workflow].options(&m.options, m.files.start)
}

// pressOptions takes the whole key: letters are text here, not commands.
func (m *tui) pressOptions(msg tea.KeyPressMsg) tea.Cmd {
	o, list := &m.options, m.optionList()
	current := list[o.cursor]
	o.notice = ""
	switch key := msg.String(); key {
	case "ctrl+c":
		return tea.Quit
	case "esc":
		m.step = stepFiles
		return m.files.reload()
	case "up", "shift+tab":
		o.cursor = max(o.cursor-1, 0)
	case "down", "tab":
		o.cursor = min(o.cursor+1, len(list)-1)
	case "enter":
		return m.checkOptions()
	default:
		switch {
		case current.text != nil:
			current.text.press(msg)
			return nil
		case current.image != nil:
			if key == "space" || key == "right" {
				return m.pickImage()
			}
			return nil
		}
		n := len(current.choices)
		switch key {
		case "left":
			*current.chosen = (*current.chosen + n - 1) % n
		case "right", "space":
			*current.chosen = (*current.chosen + 1) % n
		}
	}
	return nil
}

func (m *tui) paste(text string) {
	if m.step != stepOptions {
		return
	}
	if current := m.optionList()[m.options.cursor]; current.text != nil {
		m.options.notice = ""
		current.text.insert(text)
	}
}

// checkOptions goes on to the preview, or to the option that is missing or can't
// be understood.
func (m *tui) checkOptions() tea.Cmd {
	o := &m.options
	batch, wrongBatch := o.batch(m.files.inputs())
	plan, err := m.workflows[m.workflow].prepare(o, batch)
	if err == nil {
		err = wrongBatch
	}
	if wrong, ok := err.(*optionError); ok { //nolint:errorlint // It is never wrapped.
		o.notice = wrong.text
		for i, option := range m.optionList() {
			if option.name == wrong.option {
				o.cursor = i
			}
		}
		return nil
	}
	m.step = stepPreview
	return m.preview.check(plan, batch.Overwrite)
}

func (m *tui) drawOptions() string {
	o, list := &m.options, m.optionList()
	current := list[o.cursor]
	names := 0
	for _, option := range list {
		names = max(names, len(option.name))
	}
	names = min(names+2, m.width/2)
	room := max(m.width-2-names, 1)
	var rows []string
	for i, option := range list {
		var value string
		switch {
		case option.text != nil:
			value = option.text.view(room, i == o.cursor)
		case option.chosen != nil:
			value = drawChoices(option.choices, *option.chosen, room)
		case *option.image == "":
			value = faint.Styled("none yet")
		default:
			value = shorten(label(*option.image), room)
		}
		name := fit(option.name, names)
		name += strings.Repeat(" ", names-ansi.StringWidth(name))
		if i == o.cursor {
			rows = append(rows, fit("> "+bold.Styled(name)+value, m.width))
		} else {
			rows = append(rows, fit("  "+name+value, m.width))
		}
	}

	keys := []string{"↑↓", "move"}
	switch {
	case current.chosen != nil:
		keys = append(keys, "←→", "change")
	case current.image != nil:
		keys = append(keys, "space", "pick the image")
	}
	keys = append(keys, "enter", "preview", "esc", "back to the files", "ctrl+c", "quit")
	return m.layout(m.workflows[m.workflow].name+": options", func(room int) []string {
		text, style := current.about, faint
		if o.notice != "" {
			text, style = o.notice, bold
		}
		var below []string
		for _, line := range textLines(text, m.width) {
			below = append(below, style.Styled(line))
		}
		if below = append([]string{""}, below...); len(below) >= room {
			below = nil
			if o.notice != "" {
				return textLines(o.notice, m.width)
			}
		}
		return append((&scroller{}).viewAt(rows, o.cursor, room-len(below)), below...)
	}, keys...)
}

// drawChoices draws all the choices, or only the chosen one where they don't fit.
func drawChoices(choices []string, chosen, width int) string {
	var all []string
	for i, choice := range choices {
		mark := "( ) "
		if i == chosen {
			mark = "(x) "
		}
		all = append(all, mark+choice)
	}
	if line := strings.Join(all, "  "); ansi.StringWidth(line) <= width {
		return line
	}
	return fit(all[chosen], width)
}

// textField is a line of text that can be edited.
type textField struct {
	text string
	at   int // The byte the cursor is on.
}

func (f *textField) press(msg tea.KeyPressMsg) {
	switch msg.String() {
	case "left", "ctrl+b":
		f.at = f.before()
	case "right", "ctrl+f":
		f.at += len(f.character())
	case "home", "ctrl+a":
		f.at = 0
	case "end", "ctrl+e":
		f.at = len(f.text)
	case "backspace":
		before := f.before()
		f.text, f.at = f.text[:before]+f.text[f.at:], before
	case "delete":
		f.text = f.text[:f.at] + f.text[f.at+len(f.character()):]
	case "ctrl+u":
		f.text, f.at = f.text[f.at:], 0
	default:
		f.insert(msg.Text)
	}
}

// insert adds typed or pasted text. Line breaks and escape sequences, which can
// come with a paste, are left out.
func (f *textField) insert(text string) {
	text = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, ansi.Strip(text))
	f.text = f.text[:f.at] + text + f.text[f.at:]
	f.at += len(text)
}

// character is the one the cursor is on, which can be several code points. It is
// empty at the end.
func (f *textField) character() string {
	character, _ := ansi.FirstGraphemeCluster(f.text[f.at:], ansi.GraphemeWidth)
	return character
}

// before is where the character before the cursor starts.
func (f *textField) before() int {
	g := textField{text: f.text}
	for last := 0; ; last = g.at {
		if g.at += len(g.character()); g.at >= f.at {
			return last
		}
	}
}

// view shows as much of the text as fits, always with the cursor when the field
// is active.
func (f *textField) view(width int, active bool) string {
	if !active {
		return shortenPath(safe(f.text), width)
	}
	character := f.character()
	after := safe(f.text[f.at+len(character):])
	if character = safe(character); character == "" {
		character = " "
	}
	before := shortenPath(safe(f.text[:f.at]), max(width-ansi.StringWidth(character), 1))
	return fit(before+reversed.Styled(character)+after, width)
}
