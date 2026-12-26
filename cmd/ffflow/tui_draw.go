package main

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
)

var (
	bold     = ansi.Style{}.Bold()
	faint    = ansi.Style{}.Faint()
	reversed = ansi.Style{}.Reverse(true)
)

// layout puts a title at the top of the screen, the keys that can be used at
// the bottom, given as pairs of key and effect, and the body between them. body
// gets the number of lines there is room for.
func (m *tui) layout(title string, body func(room int) []string, keys ...string) string {
	return m.frame(title, body, m.keyLines(keys))
}

func (m *tui) frame(title string, body func(room int) []string, footer []string) string {
	footer = append([]string{""}, footer...)
	lines := []string{bold.Styled(fit("FFflow: "+title, m.width)), ""}
	room := max(m.height-len(footer), 0)
	lines = append(lines, body(max(room-len(lines), 1))...)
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
		line += fit(bold.Styled(keys[i])+" "+faint.Styled(keys[i+1]), m.width)
		used += width
	}
	return append(lines, line)
}

// moveCursor moves the cursor in a list of n when key is one that does, and
// keeps it in the list. page is how many entries are visible.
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

// scroller shows as many lines as fit.
type scroller struct {
	top, page, count int
	// follows keeps the end visible as lines are added, unless the user
	// scrolled away from it.
	follows, atEnd bool
}

func (s *scroller) press(key string) {
	moveCursor(&s.top, s.count, s.page, key)
	s.atEnd = s.top >= s.count-s.page
}

// view returns the lines that are visible in the given height. When they don't
// all fit, the last one says which they are.
func (s *scroller) view(lines []string, height int) []string {
	height = max(height, 1)
	s.count, s.page = len(lines), height
	if len(lines) <= height {
		s.top = 0
		return lines
	}
	s.page = max(height-1, 1)
	if s.follows && s.atEnd {
		s.top = len(lines)
	}
	s.top = max(min(s.top, len(lines)-s.page), 0)
	visible := append([]string{}, lines[s.top:s.top+s.page]...)
	if height > 1 {
		visible = append(visible, faint.Styled(fmt.Sprintf("  %d–%d of %d", s.top+1, s.top+s.page, len(lines))))
	}
	return visible
}

// drawList draws a list with a cursor in at most height lines. The text at the
// cursor is given in full below it when it had to be shortened.
func drawList(s *scroller, texts []string, cursor, width, height int) []string {
	var full []string
	if cursor < len(texts) && ansi.StringWidth(texts[cursor]) > width-2 {
		full = append([]string{""}, textLines(texts[cursor], width)...)
		if len(full) > height/2 {
			full = nil
		}
	}
	height = max(height-len(full), 1)
	var rows []string
	for i, text := range texts {
		if text = shorten(text, width-2); i == cursor {
			rows = append(rows, reversed.Styled(fit("> "+text, width)))
		} else {
			rows = append(rows, fit("  "+text, width))
		}
	}
	return append(s.viewAt(rows, cursor, height), full...)
}

// viewAt is view for lines with a cursor, which stays visible.
func (s *scroller) viewAt(lines []string, cursor, height int) []string {
	page := height
	if len(lines) > height {
		page = max(height-1, 1)
	}
	s.top = min(max(s.top, cursor-page+1), cursor)
	return s.view(lines, height)
}

// fit cuts a line where the screen ends.
func fit(line string, width int) string { return ansi.Truncate(line, width, "…") }

// shorten leaves out the middle of a text that is too wide, because names
// often differ at the end.
func shorten(text string, width int) string {
	all := ansi.StringWidth(text)
	if all <= width || width < 5 {
		return fit(text, width)
	}
	end := width / 3
	return fit(ansi.Truncate(text, width-1-end, "")+"…"+ansi.TruncateLeft(text, all-end, ""), width)
}

// shortenPath leaves out the start.
func shortenPath(path string, width int) string {
	all, short := ansi.StringWidth(path), path
	// One more goes when the cut falls inside a wide character.
	for cut := all - width + 1; ansi.StringWidth(short) > width && cut <= all; cut++ {
		short = ansi.TruncateLeft(path, cut, "…")
	}
	return fit(short, width)
}

// textLines wraps a text, and keeps its lines indented.
func textLines(text string, width int) []string {
	var lines []string
	for line := range strings.Lines(text) {
		line = safe(strings.TrimRight(line, "\r\n"))
		content := strings.TrimLeft(line, " ")
		indent := line[:len(line)-len(content)]
		if len(indent)+20 > width {
			indent = ""
		}
		for i, part := range strings.Split(ansi.Wrap(content, width-len(indent)-2, "/"), "\n") {
			if i > 0 {
				part = "  " + part
			}
			lines = append(lines, fit(indent+part, width))
		}
	}
	return lines
}

// label is how a file name is shown.
func label(name string) string { return safe(printable(name)) }

// safe makes a line harmless to show, whatever a file name or FFmpeg put in it:
// the terminal would obey control characters.
func safe(line string) string {
	var b strings.Builder
	for len(line) > 0 {
		r, size := utf8.DecodeRuneInString(line)
		switch {
		case r == '\t':
			b.WriteString("    ")
		case r == utf8.RuneError && size == 1:
			fmt.Fprintf(&b, `\x%02x`, line[0])
		case !unicode.IsPrint(r):
			quoted := strconv.QuoteRune(r)
			b.WriteString(quoted[1 : len(quoted)-1])
		default:
			b.WriteRune(r)
		}
		line = line[size:]
	}
	return b.String()
}

func count(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}
