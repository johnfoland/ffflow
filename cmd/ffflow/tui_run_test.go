//go:build unix

package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

// From the first key to the results, twice, with FFmpeg.
func TestInterfaceRunsBatches(t *testing.T) {
	clipFolder(t)
	touch(t, "loops/b_mute.mov")
	if err := os.WriteFile("loops/a.mkv", []byte("not a video"), 0o644); err != nil {
		t.Fatal(err)
	}
	d := drive(t)
	d.choose("mute")
	d.pick("clip.mp4")
	d.pick("loops/")
	d.preview()
	d.waitFor("2 to write and 1 to skip")
	d.press("enter")
	d.waitFor("results")
	for _, want := range []string{
		"Written (1):\n  clip_mute.mp4 (there was no audio)\n",
		"Skipped, already there (1):\n  loops/b_mute.mov\n",
		"Failed (1):\n  \"loops/a.mkv\" failed: ", "Invalid data found",
	} {
		if !shows(d.screen(), want) {
			t.Errorf("the results don't say %q:\n%s", want, d.screen())
		}
	}

	d.press("a")
	d.choose("yoyo")
	d.waitFor("Nothing picked yet")
	d.pick("clip.mp4")
	d.preview()
	d.waitFor("1 to write and 0 to skip")
	d.press("enter")
	d.waitFor("Written (1):\n  clip_yoyo.mp4\n")
	want := []string{"clip.mp4", "clip_mute.mp4", "clip_yoyo.mp4", "loops/a.mkv", "loops/b.mov", "loops/b_mute.mov"}
	if got := files(t); !slices.Equal(got, want) {
		t.Errorf("the files are %q, want %q", got, want)
	}

	// The files change between the preview and the run, which is then refused.
	d.press("esc")
	d.settle()
	if err := os.Remove("clip_yoyo.mp4"); err != nil {
		t.Fatal(err)
	}
	d.preview()
	d.waitFor("1 to write and 0 to skip")
	if err := os.Symlink("clip.mp4", "clip_yoyo.mp4"); err != nil {
		t.Fatal(err)
	}
	d.press("enter")
	d.waitFor("this didn't run")
	if screen := d.screen(); !shows(screen, "is also a file this") {
		t.Errorf("it doesn't say why:\n%s", screen)
	}
	d.press("q")
	d.waitQuit()
}

// held is an FFmpeg that stops when it is to work on a file with "hold" in its
// name, until it is released.
type held struct {
	t   *testing.T
	bin string
	pid int
}

// holdFolder makes a folder with three clips the current one, the second of
// which is held.
func holdFolder(t *testing.T) *held {
	t.Helper()
	needFFmpeg(t)
	t.Chdir(t.TempDir())
	ffmpeg(t, "-f", "lavfi", "-i", "testsrc=d=0.4:s=64x64:r=25", "-c:v", "libx264", "clip.mp4")
	for _, name := range []string{"hold.mp4", "last.mp4"} {
		if err := os.Link("clip.mp4", name); err != nil {
			t.Fatal(err)
		}
	}
	real, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Fatal(err)
	}
	h := &held{t: t, bin: t.TempDir()}
	for _, name := range []string{"started", "release"} {
		if err := syscall.Mkfifo(filepath.Join(h.bin, name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	script := fmt.Sprintf("#!/bin/sh\ncase \"$*\" in *hold*) echo $$ > '%s/started'; read go < '%[1]s/release';; esac\nexec '%s' \"$@\"\n",
		h.bin, real)
	if err := os.WriteFile(filepath.Join(h.bin, "ffmpeg"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", h.bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return h
}

// waitStarted waits until FFmpeg is held.
func (h *held) waitStarted() {
	h.t.Helper()
	started := make(chan string, 1)
	go func() {
		content, _ := os.ReadFile(filepath.Join(h.bin, "started"))
		started <- strings.TrimSpace(string(content))
	}()
	select {
	case text := <-started:
		var err error
		if h.pid, err = strconv.Atoi(text); err != nil {
			h.t.Fatal(err)
		}
	case <-time.After(waitLimit):
		h.t.Fatal("FFmpeg never starts")
	}
}

func (h *held) release() {
	h.t.Helper()
	if err := os.WriteFile(filepath.Join(h.bin, "release"), []byte("go\n"), 0o600); err != nil {
		h.t.Fatal(err)
	}
}

// checkCancelled checks that only the finished output is there, and that FFmpeg
// is gone.
func (h *held) checkCancelled() {
	h.t.Helper()
	want := []string{"clip.mp4", "clip_mute.mp4", "hold.mp4", "last.mp4"}
	if got := files(h.t); !slices.Equal(got, want) {
		h.t.Errorf("the files are %q, want %q", got, want)
	}
	if left, _ := filepath.Glob(".ffflow-*"); len(left) > 0 {
		h.t.Errorf("%q was left behind", left)
	}
	if err := syscall.Kill(h.pid, 0); !errors.Is(err, syscall.ESRCH) {
		h.t.Errorf("FFmpeg (process %d) is still there: %v", h.pid, err)
	}
}

func (d *driver) waitQuit() {
	d.t.Helper()
	for limit := time.After(waitLimit); !d.quit; {
		select {
		case msg := <-d.msgs:
			d.update(msg)
		case <-limit:
			d.t.Fatalf("it doesn't quit:\n%s", d.screen())
		}
	}
}

// What the answers to the question do (DEC-18), also when the run ends before
// they come.
func TestInterfaceAsksBeforeCancelling(t *testing.T) {
	const finished = "Written (3):"
	for _, tt := range []struct {
		name, ask string
		endsFirst bool // The run ends while the question is open.
		answer    string
		quits     bool
		shows     string
	}{
		{name: "decline", ask: "esc", answer: "n", shows: finished},
		{name: "decline to quit", ask: "ctrl+c", answer: "esc", shows: finished},
		{name: "confirm", ask: "esc", answer: "y", shows: "Cancelled, not written (2):"},
		{name: "ended, cancel", ask: "esc", endsFirst: true, answer: "y", shows: finished},
		{name: "ended, don't cancel", ask: "esc", endsFirst: true, answer: "n", shows: finished},
		{name: "ended, quit", ask: "q", endsFirst: true, answer: "y", quits: true},
		{name: "ended, don't quit", ask: "q", endsFirst: true, answer: "n", shows: finished},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h := holdFolder(t)
			d := drive(t)
			d.choose("mute")
			d.pick("(all of this folder)")
			d.preview()
			d.waitFor("3 to write")
			d.press("enter")
			d.waitFor("File 2 of 3")
			h.waitStarted()

			d.press(tt.ask)
			// Keys that aren't an answer do nothing.
			d.press("enter", "a", "q", "space")
			d.waitFor("Cancel the run")
			if tt.endsFirst {
				h.release()
				d.waitFor("The run has finished meanwhile")
			}
			d.press(tt.answer)
			if tt.quits {
				d.waitQuit()
				return
			}
			if !tt.endsFirst && tt.shows == finished {
				h.release()
			}
			d.waitFor(tt.shows)
			if d.quit {
				t.Error("it quit")
			}
			if tt.shows != finished {
				h.checkCancelled()
			}
		})
	}
}

// startHeldRun has the command in a terminal run three clips, the second of which
// is held.
func startHeldRun(t *testing.T) (*session, *held) {
	t.Helper()
	h := holdFolder(t)
	s := startSession(t, nil)
	s.waitFor("yoyo")
	s.press("G\r")
	s.waitFor("> [ ] clip.mp4")
	s.press("gj o")
	s.waitFor("Results go")
	s.press("\r")
	s.waitFor("3 to write")
	s.press("\r")
	s.waitFor("File 2 of 3")
	h.waitStarted()
	return s, h
}

func TestInterfaceEndsDuringRun(t *testing.T) {
	signal := func(sig syscall.Signal) func(s *session) {
		return func(s *session) {
			if err := s.cmd.Process.Signal(sig); err != nil {
				s.t.Error(err)
			}
		}
	}
	for _, tt := range []struct {
		name string
		end  func(s *session)
		code int
	}{
		{"confirmed", func(s *session) {
			s.press("q")
			s.waitFor("Cancel the run and quit?")
			s.press("y")
		}, 0},
		{"Ctrl-C twice", func(s *session) {
			s.press("\x03")
			s.waitFor("Cancel the run and quit?")
			s.press("\x03")
		}, 0},
		{"SIGTERM", signal(syscall.SIGTERM), 130},
		{"SIGHUP", signal(syscall.SIGHUP), 130},
		{"SIGTERM while it asks", func(s *session) {
			s.press("\x03")
			s.waitFor("Cancel the run and quit?")
			signal(syscall.SIGTERM)(s)
		}, 130},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s, h := startHeldRun(t)
			tt.end(s)
			s.waitExit(tt.code)
			h.checkCancelled()
			s.checkRestored()
		})
	}
	t.Run("closed terminal", func(t *testing.T) {
		s, h := startHeldRun(t)
		s.closeTerminal("q")
		s.waitExit(130)
		h.checkCancelled()
	})
}

func TestInterfaceQuitsAfterFailure(t *testing.T) {
	clipFolder(t)
	if err := os.WriteFile("a.mp4", []byte("not a video"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := startSession(t, nil)
	s.waitFor("yoyo")
	s.press("G\r")
	s.waitFor("clip.mp4")
	s.press("gj o")
	s.waitFor("Results go")
	s.press("\r")
	s.waitFor("2 to write")
	s.press("\r")
	s.waitFor("Failed (1):")
	s.press("q")
	s.waitExit(0)
	s.checkRestored()
}

// An error in the interface itself doesn't leave FFmpeg running either.
func TestInterfacePanics(t *testing.T) {
	h := holdFolder(t)
	in, keys := io.Pipe()
	press := func(text string) { go func() { _, _ = io.WriteString(keys, text) }() }
	press("G\r")
	err := runTUI(t.Context(), tea.WithInput(in), tea.WithOutput(io.Discard), tea.WithWindowSize(80, 24),
		tea.WithFilter(func(_ tea.Model, msg tea.Msg) tea.Msg {
			switch msg := msg.(type) {
			case folderMsg:
				press("gj o\r")
			case planMsg:
				press("\r")
			case progressMsg:
				if msg.Index == 1 {
					h.waitStarted()
					panic("a mistake in the interface")
				}
			}
			return msg
		}))
	if failed := (*runError)(nil); !errors.As(err, &failed) || failed.shown || !errors.Is(err, tea.ErrProgramPanic) {
		t.Errorf("got error %v, want the panic", err)
	}
	h.checkCancelled()
}
