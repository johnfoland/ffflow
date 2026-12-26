package main

import (
	"cmp"
	"os"
	"path/filepath"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
)

// browser is where files and folders are picked, or an image.
type browser struct {
	start  string   // The folder ffflow was started in.
	accept []string // The extensions of the files to offer.
	image  bool     // One image is picked. Every file is offered (design.md §7).

	dir     string
	entries []entry
	err     error
	reading int // Counts the times a folder was read, to know the last one.
	busy    bool
	cursor  int
	list    scroller

	picked     []pick
	inPicked   bool // The list of what is picked is shown.
	pickCursor int
	pickList   scroller
	notice     string
}

// entry is a line of the browser.
type entry struct {
	name string // With a slash at the end for a folder.
	pick
	up bool // The folder above, which can only be opened.
}

// pick is a file or folder that is or can be picked.
type pick struct {
	path string // absolute
	dir  bool
}

// folderMsg is what a folder holds.
type folderMsg struct {
	reading int
	image   bool // It is for the browser that picks an image.
	entries []entry
	err     error
	current string // The entry to put the cursor on.
}

// open shows a folder, with the cursor on the entry of that name if it has one.
// It is read in the background: a drive that doesn't answer must not keep
// anyone from leaving.
func (b *browser) open(dir, current string) tea.Cmd {
	if dir != b.dir {
		b.dir, b.entries, b.cursor = dir, b.fixedEntries(dir), 0
	}
	b.err, b.busy = nil, true
	b.reading++
	msg, accept := folderMsg{reading: b.reading, image: b.image, current: current}, b.accept
	return func() tea.Msg {
		if msg.image {
			msg.entries, msg.err = readFolder(dir, func(string) bool { return true })
			return msg
		}
		msg.entries, msg.err = readFolder(dir, func(name string) bool {
			// The library takes no "._" file from a folder either (design.md §2).
			return hasExt(name, accept) && !strings.HasPrefix(name, "._")
		})
		return msg
	}
}

// reload reads the folder again, or for the first time.
func (b *browser) reload() tea.Cmd {
	if b.reading == 0 {
		return b.open(b.dir, "")
	}
	return b.open(b.dir, b.current().name)
}

func (b *browser) current() entry {
	if b.cursor < len(b.entries) {
		return b.entries[b.cursor]
	}
	return entry{}
}

func (b *browser) show(msg folderMsg) {
	if msg.reading != b.reading {
		return // The answer comes too late.
	}
	fixed := b.fixedEntries(b.dir)
	b.busy, b.err, b.entries = false, msg.err, append(fixed, msg.entries...)
	b.cursor = slices.IndexFunc(b.entries, func(e entry) bool { return e.name == msg.current })
	if b.cursor < 0 && b.image {
		b.cursor = slices.IndexFunc(b.entries, func(e entry) bool { return !e.dir && looksLikeImage(e.name) })
	}
	if b.cursor < 0 {
		b.cursor = max(min(len(fixed), len(b.entries)-1), 0)
	}
	if b.err != nil {
		b.cursor = 0
	}
}

// fixedEntries are the folder above and, where it can be picked, the folder
// itself.
func (b *browser) fixedEntries(dir string) []entry {
	var entries []entry
	if !b.image {
		entries = []entry{{name: "./", pick: pick{path: dir, dir: true}}}
	}
	if up := filepath.Dir(dir); up != dir {
		entries = append([]entry{{name: "../", pick: pick{path: up, dir: true}, up: true}}, entries...)
	}
	return entries
}

func hasExt(name string, exts []string) bool {
	return slices.ContainsFunc(exts, func(ext string) bool { return strings.EqualFold(filepath.Ext(name), ext) })
}

// looksLikeImage only decides what is easy to find: FFmpeg tells what an image
// is.
func looksLikeImage(name string) bool {
	return !strings.HasPrefix(name, ".") && hasExt(name, []string{
		".png", ".jpg", ".jpeg", ".webp", ".gif", ".apng", ".bmp", ".tif", ".tiff", ".avif", ".heic", ".jxl",
	})
}

// readFolder lists the folders and the accepted files in dir: first the
// folders, then images, then other files. Those with a name that starts with a
// dot come last.
func readFolder(dir string, accept func(name string) bool) ([]entry, error) {
	found, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var entries []entry
	for _, f := range found {
		path := filepath.Join(dir, f.Name())
		mode := f.Type()
		if !mode.IsDir() && !mode.IsRegular() { // A link, most likely.
			info, err := os.Stat(path)
			if err != nil {
				continue
			}
			mode = info.Mode()
		}
		switch {
		case mode.IsDir():
			entries = append(entries, entry{name: f.Name() + "/", pick: pick{path: path, dir: true}})
		case mode.IsRegular() && accept(f.Name()):
			entries = append(entries, entry{name: f.Name(), pick: pick{path: path}})
		}
	}
	rank := func(e entry) int {
		rank := 0
		if strings.HasPrefix(e.name, ".") {
			rank += 3
		}
		switch {
		case e.dir:
		case looksLikeImage(e.name):
			rank++
		default:
			rank += 2
		}
		return rank
	}
	slices.SortStableFunc(entries, func(a, b entry) int {
		return cmp.Or(cmp.Compare(rank(a), rank(b)),
			strings.Compare(strings.ToLower(a.name), strings.ToLower(b.name)))
	})
	return entries, nil
}

// input is how the library gets to know something picked, and how it is shown:
// as someone would type it in the folder they started in.
func (b *browser) input(p pick) string {
	if rel, err := filepath.Rel(b.start, p.path); err == nil && filepath.IsLocal(rel) {
		return rel
	}
	return p.path
}

func (b *browser) inputs() []string {
	var inputs []string
	for _, p := range b.picked {
		inputs = append(inputs, b.input(p))
	}
	return inputs
}

func (b *browser) label(p pick) string {
	name := b.input(p)
	if p.dir && !strings.HasSuffix(name, "/") {
		name += "/"
	}
	return label(name)
}

func (b *browser) toggle(p pick) {
	if i := slices.Index(b.picked, p); i >= 0 {
		b.picked = slices.Delete(b.picked, i, i+1)
	} else {
		b.picked = append(b.picked, p)
	}
}

func (b *browser) press(key string) tea.Cmd {
	b.notice = ""
	if b.inPicked {
		switch key {
		case "tab", "esc":
			b.inPicked = false
		case "space", "x", "backspace", "delete":
			if len(b.picked) > 0 {
				b.toggle(b.picked[b.pickCursor])
			}
		}
		moveCursor(&b.pickCursor, len(b.picked), b.pickList.page, key)
		return nil
	}

	current := b.current()
	switch key {
	case "tab":
		b.inPicked = !b.image
		moveCursor(&b.pickCursor, len(b.picked), 1, "")
	case "left", "h", "backspace":
		if up := filepath.Dir(b.dir); up != b.dir {
			return b.open(up, filepath.Base(b.dir)+"/")
		}
	case "right", "l":
		if current.dir && current.path != b.dir {
			return b.press("enter")
		}
	case "enter":
		switch {
		case current.up:
			return b.press("left")
		case current.dir && current.path != b.dir:
			return b.open(current.path, "")
		case current.path != "":
			b.toggle(current.pick)
		}
	case "space":
		if current.path != "" && !current.up && !b.image {
			b.toggle(current.pick)
		}
	default:
		moveCursor(&b.cursor, len(b.entries), b.list.page, key)
	}
	return nil
}

func (m *tui) drawFiles() string {
	b, name := &m.files, m.workflows[m.workflow].name
	if b.inPicked {
		var rows []string
		for _, p := range b.picked {
			rows = append(rows, b.label(p))
		}
		return m.layout(name+": what you picked", func(room int) []string {
			if len(rows) == 0 {
				return []string{"Nothing yet."}
			}
			return drawList(&b.pickList, rows, b.pickCursor, m.width, room)
		}, "↑↓", "move", "space", "remove", "tab", "back to the folder", "o", "options", "q", "quit")
	}

	var rows []string
	for _, e := range b.entries {
		mark, about := "[ ] ", ""
		switch {
		case e.up:
			mark = "    "
		case slices.Contains(b.picked, e.pick):
			mark = "[x] "
		}
		if e.path == b.dir {
			about = "   (all of this folder)"
		}
		rows = append(rows, mark+label(e.name)+about)
	}
	var picked []string
	for _, p := range b.picked {
		picked = append(picked, b.label(p))
	}
	summary := faint.Styled("Nothing picked yet.")
	if len(picked) > 0 {
		summary = "Picked " + count(len(picked), "item", "items") + ": " + strings.Join(picked, ", ")
	}
	if b.notice != "" {
		summary = bold.Styled(b.notice)
	}
	empty := "There are no folders here, and no files that " + name + " accepts: " + strings.Join(b.accept, ", ")
	return m.layout(name+": pick files and folders", m.folderBody(b, rows, empty, summary), "↑↓", "move", "space", "pick", "enter", "open", "←", "folder above", "tab", "see what is picked",
		"o", "options", "esc", "back", "q", "quit")
}

// folderBody draws a folder's entries, with a summary of what is picked below
// them. empty is what to say when there is nothing to offer.
func (m *tui) folderBody(b *browser, rows []string, empty, summary string) func(room int) []string {
	return func(room int) []string {
		lines := []string{shortenPath(label(b.dir), m.width)}
		var below []string
		switch {
		case b.err != nil:
			below = append([]string{""}, textLines("Can't read this folder: "+b.err.Error(), m.width)...)
		case b.busy:
			below = []string{"", "Reading the folder…"}
		case len(b.entries) == len(b.fixedEntries(b.dir)):
			below = append([]string{""}, textLines(empty, m.width)...)
		}
		below = append(below, "", fit(summary, m.width))
		lines = append(lines, drawList(&b.list, rows, b.cursor, m.width, room-len(lines)-len(below))...)
		return append(lines, below...)
	}
}

// pickImage opens the browser for the image where it was left or, the first
// time, in the folder shown last.
func (m *tui) pickImage() tea.Cmd {
	m.step = stepImage
	if m.images.dir == "" {
		return m.images.open(m.files.dir, "")
	}
	return m.images.reload()
}

func (m *tui) pressImage(key string) tea.Cmd {
	b := &m.images
	switch current := b.current(); {
	case key == "esc":
		m.step = stepOptions
	case (key == "enter" || key == "space") && current.path != "" && !current.dir:
		m.options.image = b.input(current.pick)
		m.step = stepOptions
	default:
		return b.press(key)
	}
	return nil
}

func (m *tui) drawImages() string {
	b := &m.images
	var rows []string
	for _, e := range b.entries {
		rows = append(rows, label(e.name))
	}
	summary := faint.Styled("No image picked yet.")
	if m.options.image != "" {
		summary = "Image: " + label(m.options.image)
	}
	return m.layout(m.workflows[m.workflow].name+": pick the image",
		m.folderBody(b, rows, "There is nothing here.", summary),
		"↑↓", "move", "enter", "pick or open", "←", "folder above", "esc", "back to the options", "q", "quit")
}
