//go:build unix

package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// driver uses the interface with keys, without a terminal.
type driver struct {
	t    *testing.T
	m    *tui
	msgs chan tea.Msg
	quit bool
}

// drive starts the interface in the current folder, on a screen of 80×24.
func drive(t *testing.T) *driver {
	t.Helper()
	folder, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	d := &driver{t: t, msgs: make(chan tea.Msg)}
	runner := newRunner(t.Context(), d.send)
	t.Cleanup(runner.close)
	d.m = newTUI(folder, runner)
	d.resize(80, 24)
	return d
}

func (d *driver) update(msg tea.Msg) {
	if _, ok := msg.(tea.QuitMsg); ok {
		d.quit = true
		return
	}
	_, cmd := d.m.Update(msg)
	if cmd != nil {
		go func() { d.send(cmd()) }()
	}
}

func (d *driver) send(msg tea.Msg) {
	select {
	case d.msgs <- msg:
	case <-d.t.Context().Done():
	}
}

func (d *driver) resize(width, height int) {
	d.t.Helper()
	d.update(tea.WindowSizeMsg{Width: width, Height: height})
	d.screen()
}

var keyCodes = map[string]tea.KeyPressMsg{
	"enter": {Code: tea.KeyEnter}, "esc": {Code: tea.KeyEscape}, "tab": {Code: tea.KeyTab},
	"space": {Code: tea.KeySpace, Text: " "}, "ctrl+c": {Code: 'c', Mod: tea.ModCtrl},
	"up": {Code: tea.KeyUp}, "down": {Code: tea.KeyDown}, "left": {Code: tea.KeyLeft},
	"home": {Code: tea.KeyHome}, "end": {Code: tea.KeyEnd}, "pgdown": {Code: tea.KeyPgDown},
}

func (d *driver) press(keys ...string) {
	d.t.Helper()
	for _, key := range keys {
		msg, ok := keyCodes[key]
		if !ok {
			msg = tea.KeyPressMsg{Code: rune(key[0]), Text: key}
		}
		d.update(msg)
		d.screen()
	}
}

// screen returns what is shown, and checks that it fits and is harmless.
func (d *driver) screen() string {
	d.t.Helper()
	text := ansi.Strip(d.m.View().Content)
	lines := strings.Split(text, "\n")
	if len(lines) > d.m.height {
		d.t.Errorf("%d lines on a screen of %d:\n%s", len(lines), d.m.height, text)
	}
	for _, line := range lines {
		if ansi.StringWidth(line) > d.m.width || strings.ContainsFunc(line, func(r rune) bool { return !unicode.IsPrint(r) }) {
			d.t.Errorf("this line is too wide or holds a control character: %q", line)
		}
	}
	return text
}

// waitFor lets the interface work until it shows text.
func (d *driver) waitFor(text string) {
	d.t.Helper()
	limit := time.After(waitLimit)
	for !strings.Contains(d.screen(), text) {
		select {
		case msg := <-d.msgs:
			d.update(msg)
		case <-limit:
			d.t.Fatalf("the screen never shows %q:\n%s", text, d.screen())
		}
	}
}

// settle waits until the folder is read.
func (d *driver) settle() {
	d.t.Helper()
	for d.m.files.busy {
		d.update(<-d.msgs)
	}
	d.screen()
}

// goTo puts the cursor on an entry of the list.
func (d *driver) goTo(name string) {
	d.t.Helper()
	d.settle()
	d.press("home")
	for last := ""; ; d.press("down") {
		screen := d.screen()
		i := strings.Index(screen, "\n> ")
		line, _, _ := strings.Cut(screen[i+1:], "\n")
		if strings.Contains(line, name) {
			return
		}
		if screen == last {
			d.t.Fatalf("%q isn't in the list:\n%s", name, screen)
		}
		last = screen
	}
}

func (d *driver) open(folder string) {
	d.t.Helper()
	d.goTo(folder)
	d.press("enter")
	d.settle()
}

func (d *driver) pick(name string) {
	d.t.Helper()
	d.goTo(name)
	d.press("space")
}

func touch(t *testing.T, paths ...string) {
	t.Helper()
	for _, path := range paths {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// fakeTools puts stand-ins for ffmpeg and ffprobe on PATH, for tests that only
// plan.
func fakeTools(t *testing.T) string {
	t.Helper()
	bin := t.TempDir()
	for _, name := range []string{"ffmpeg", "ffprobe"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return bin
}

func TestInterfacePreview(t *testing.T) {
	fakeTools(t)
	root := t.TempDir()
	touch(t, filepath.Join(root, "elsewhere/loops/b.MOV"), filepath.Join(root, "elsewhere/loops/c.mkv"),
		filepath.Join(root, "elsewhere/loops/c_mute.mkv"), filepath.Join(root, "work/clip.mp4"),
		filepath.Join(root, "work/notes.txt"), filepath.Join(root, "work/song.mp3"), filepath.Join(root, "work/._clip.mp4"))
	if err := os.Symlink("nowhere", filepath.Join(root, "work/broken.mp4")); err != nil {
		t.Fatal(err)
	}
	t.Chdir(filepath.Join(root, "work"))
	before := files(t)

	d := drive(t)
	d.resize(300, 24) // For long temporary folders to stay on one line.
	d.press("enter")
	d.settle()
	for _, name := range []string{"notes", "song", "._clip", "broken"} {
		if strings.Contains(d.screen(), name) {
			t.Errorf("%s is offered:\n%s", name, d.screen())
		}
	}
	d.press("p")
	d.waitFor("Pick a file or a folder first")
	d.pick("clip.mp4")
	d.press("left")
	d.open("elsewhere/")
	d.pick("loops/")
	d.press("p")
	d.waitFor("2 to write and 1 to skip")

	folder, err := filepath.EvalSymlinks(filepath.Join(root, "elsewhere", "loops"))
	if err != nil {
		t.Fatal(err)
	}
	if got := d.m.files.inputs(); len(got) != 2 || got[0] != "clip.mp4" {
		t.Errorf("the inputs are %q, want clip.mp4 and %s", got, folder)
	}
	want := check(t, 0, before, append([]string{"mute", "--dry-run"}, d.m.files.inputs()...)...)
	for line := range strings.Lines(want) {
		if !strings.Contains(d.screen(), strings.TrimSpace(line)) {
			t.Errorf("--dry-run says %q, the preview doesn't:\n%s", line, d.screen())
		}
	}
	if got := files(t); !slices.Equal(got, before) {
		t.Errorf("the files are %q, were %q", got, before)
	}

	// Another workflow still has what was picked.
	d.press("esc")
	d.settle()
	d.press("esc", "down", "enter")
	d.settle()
	d.press("p")
	d.waitFor("clip_yoyo.mp4")
}

func TestInterfaceRefusedBatch(t *testing.T) {
	fakeTools(t)
	t.Chdir(t.TempDir())
	touch(t, "clip.mkv", "clip.mov", "other.mp4")
	d := drive(t)
	d.press("down", "enter") // yoyo
	d.pick("clip.mkv")
	d.pick("clip.mov")
	d.pick("other.mp4")
	d.press("p")
	d.waitFor("clip_yoyo.mp4")
	if screen := d.screen(); !strings.Contains(screen, "can't run") || !strings.Contains(screen, "would both be written") {
		t.Errorf("it doesn't say why the batch is refused:\n%s", screen)
	}

	d.press("esc")
	d.settle()
	d.press("tab")
	d.waitFor("what you picked")
	d.goTo("clip.mkv")
	d.press("space", "p")
	d.waitFor("2 to write and 0 to skip")
	if screen := d.screen(); !strings.Contains(screen, "clip.mov") || !strings.Contains(screen, "other_yoyo.mp4") {
		t.Errorf("the rest of what was picked is lost:\n%s", screen)
	}

	// A file that has gone, and FFmpeg that isn't there.
	if err := os.Remove("clip.mov"); err != nil {
		t.Fatal(err)
	}
	d.press("esc", "p")
	d.waitFor("no such file")
	touch(t, "clip.mov")
	t.Setenv("PATH", t.TempDir())
	d.press("esc", "p")
	d.waitFor("Install FFmpeg")
}

func TestInterfaceUnreadableFolder(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can read every folder")
	}
	t.Chdir(t.TempDir())
	touch(t, "closed/clip.mp4", "open.mp4")
	if err := os.Chmod("closed", 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod("closed", 0o755) })
	d := drive(t)
	d.press("enter")
	d.open("closed/")
	d.waitFor("permission denied")
	d.press("left")
	d.settle()
	d.waitFor("> [ ] closed/")
	d.pick("open.mp4")
	d.waitFor("Picked 1 item: open.mp4")
}

// Names that are awkward to show, and many of them.
func TestInterfaceNames(t *testing.T) {
	fakeTools(t)
	t.Chdir(t.TempDir())
	long := strings.Repeat("a long name ", 15)
	touch(t, "line\nbreak.mp4", "escape\x1b[2J\x1b]0;title\a.mp4", long+"1.mp4", long+"2.mp4", "映画の長い名前.mp4")
	for i := range 100 {
		touch(t, filepath.Join("many", strings.Repeat("x", i)+".mp4"))
	}
	d := drive(t)
	d.press("enter")
	d.settle()
	d.waitFor("> [ ] many/")
	d.waitFor(`line\nbreak.mp4`)
	d.goTo("name 2.mp4")
	d.press("space", "home")
	d.press("p")
	d.waitFor("2_mute.mp4")
	d.press("esc")
	d.settle()
	d.press("tab")
	d.waitFor("2.mp4")
	d.press("space", "tab")

	for _, name := range []string{`line\nbreak`, `escape\x1b`, "映画", "many/"} {
		d.pick(name)
	}
	d.press("p")
	d.waitFor("103 to write")
	for _, size := range [][2]int{{80, 24}, {40, 12}, {20, 8}, {5, 3}, {1, 1}, {200, 60}, {80, 24}} {
		d.resize(size[0], size[1])
		d.press("end", "pgdown", "down", "home")
		d.press("esc")
		d.settle()
		d.press("end", "home", "tab", "end", "tab", "p")
		for d.m.preview.busy {
			d.update(<-d.msgs)
		}
		d.screen()
	}
	d.press("end")
	d.waitFor(strings.Repeat("x", 20))
}
