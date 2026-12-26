//go:build unix

package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"charm.land/cvt"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/term"
	"github.com/creack/pty"
)

// waitLimit ends a test that waits for something that never happens.
const waitLimit = 20 * time.Second

// session is the ffflow command running in a pseudo-terminal, with an
// emulator that shows what someone would see.
type session struct {
	t       *testing.T
	cmd     *exec.Cmd
	pty     *os.File
	screen  *cvt.SafeEmulator
	changed chan struct{}
	before  *term.State
	exited  chan struct{}
	closing atomic.Bool
}

const shellPrompt = "$ ffflow"

// startSession runs ffflow without arguments in a terminal of 80×24. prepare
// can change the command and gets the terminal's name.
func startSession(t *testing.T, prepare func(cmd *exec.Cmd, tty string)) *session {
	t.Helper()
	ptmx, tty, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tty.Close() }()
	t.Cleanup(func() { _ = ptmx.Close() })
	if err := pty.Setsize(ptmx, &pty.Winsize{Rows: 24, Cols: 80}); err != nil {
		t.Fatal(err)
	}

	s := &session{
		t: t, cmd: command(t), pty: ptmx, screen: cvt.NewSafeEmulator(80, 24),
		changed: make(chan struct{}, 1), exited: make(chan struct{}),
	}
	if s.before, err = term.GetState(ptmx.Fd()); err != nil {
		t.Fatal(err)
	}
	_, _ = s.screen.Write([]byte(shellPrompt))
	s.cmd.Env = append(s.cmd.Env, "TERM=xterm-256color")
	s.cmd.Stdin, s.cmd.Stdout, s.cmd.Stderr = tty, tty, tty
	s.cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 1}
	if prepare != nil {
		prepare(s.cmd, tty.Name())
	}
	if err := s.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() {
		_ = s.cmd.Wait()
		close(s.exited)
	}()
	t.Cleanup(func() {
		_ = s.cmd.Process.Kill()
		<-s.exited
	})
	go s.show()
	go func() { // What the terminal answers when asked about itself.
		buf := make([]byte, 1024)
		for {
			n, err := s.screen.Read(buf)
			if err != nil {
				return
			}
			_, _ = ptmx.Write(buf[:n])
		}
	}()
	return s
}

func (s *session) show() {
	buf := make([]byte, 64<<10)
	for {
		n, err := s.pty.Read(buf)
		if err != nil {
			return
		}
		_, _ = s.screen.Write(buf[:n])
		if s.closing.Load() {
			_ = s.pty.Close()
			return
		}
		select {
		case s.changed <- struct{}{}:
		default:
		}
	}
}

// closeTerminal closes the terminal's window. A file can't really be closed
// while it is being read, so a key first makes the command print something.
func (s *session) closeTerminal(key string) {
	s.t.Helper()
	s.closing.Store(true)
	s.press(key)
}

func (s *session) text() string {
	lines := strings.Split(ansi.Strip(s.screen.Render()), "\n")
	for i, line := range lines {
		lines[i] = strings.TrimRight(line, " \r")
	}
	return strings.Join(lines, "\n")
}

// shows reports whether a screen shows text, wherever its lines are broken: that
// depends on how long the path of the temporary folder is.
func shows(screen, text string) bool {
	return strings.Contains(strings.Join(strings.Fields(screen), " "), strings.Join(strings.Fields(text), " "))
}

// waitFor waits until the screen shows text.
func (s *session) waitFor(text string) {
	s.t.Helper()
	limit := time.After(waitLimit)
	for !shows(s.text(), text) {
		select {
		case <-s.changed:
		case <-limit:
			s.t.Fatalf("the screen never shows %q:\n%s", text, s.text())
		}
	}
}

func (s *session) press(keys string) {
	s.t.Helper()
	if _, err := s.pty.Write([]byte(keys)); err != nil {
		s.t.Fatal(err)
	}
}

// waitExit waits for the command to end with a code.
func (s *session) waitExit(want int) {
	s.t.Helper()
	select {
	case <-s.exited:
	case <-time.After(waitLimit):
		s.t.Fatalf("it doesn't end; the screen shows:\n%s", s.text())
	}
	if got := s.cmd.ProcessState.ExitCode(); got != want {
		s.t.Errorf("it ended with %v, want exit code %d", s.cmd.ProcessState, want)
	}
}

// checkRestored checks that the terminal is as it was before the command.
func (s *session) checkRestored() {
	s.t.Helper()
	after, err := term.GetState(s.pty.Fd())
	if err != nil {
		s.t.Fatal(err)
	}
	if *after != *s.before {
		s.t.Errorf("the terminal's modes are %+v, were %+v", *after, *s.before)
	}
	s.waitFor(shellPrompt)
	if s.screen.CursorHidden() {
		s.t.Error("the cursor is still hidden")
	}
}

func TestInterfaceOpensAndQuits(t *testing.T) {
	t.Chdir(t.TempDir())
	for name, key := range map[string]string{"q": "q", "Ctrl-C": "\x03"} {
		t.Run(name, func(t *testing.T) {
			s := startSession(t, nil)
			s.waitFor("yoyo")
			if screen := s.text(); !shows(screen, "mute") || shows(screen, "cover") {
				t.Errorf("it doesn't list just mute and yoyo:\n%s", screen)
			}
			s.press(key)
			s.waitExit(0)
			s.checkRestored()
			if screen := strings.TrimSpace(s.text()); screen != shellPrompt {
				t.Errorf("it left this on the screen:\n%s", screen)
			}
		})
	}
}

func TestInterfaceEndedFromOutside(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, signal := range []os.Signal{syscall.SIGTERM, syscall.SIGHUP, os.Interrupt} {
		t.Run(signal.String(), func(t *testing.T) {
			s := startSession(t, nil)
			s.waitFor("yoyo")
			if err := s.cmd.Process.Signal(signal); err != nil {
				t.Fatal(err)
			}
			s.waitExit(130)
			s.checkRestored()
		})
	}
	t.Run("closed terminal", func(t *testing.T) {
		s := startSession(t, nil)
		s.waitFor("yoyo")
		s.closeTerminal("j")
		s.waitExit(130)
	})
	t.Run("closed terminal without a signal", func(t *testing.T) {
		s := startSession(t, func(cmd *exec.Cmd, _ string) {
			cmd.Path, cmd.Args = "/bin/sh", []string{"sh", "-c", `trap "" HUP; exec "$0"`, cmd.Path}
		})
		s.waitFor("yoyo")
		s.closeTerminal("j")
		s.waitExit(130)
	})
}

func TestInterfaceCannotRun(t *testing.T) {
	t.Chdir(t.TempDir())
	s := startSession(t, func(cmd *exec.Cmd, tty string) {
		// A terminal that can't be read from.
		file, err := os.OpenFile(tty, os.O_WRONLY|syscall.O_NOCTTY, 0)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = file.Close() })
		cmd.Stdin = file
	})
	s.waitExit(1)
	s.checkRestored()
	s.waitFor("Error: ")
}

func TestHelpWithoutTerminal(t *testing.T) {
	t.Chdir(t.TempDir())
	want, err := command(t, "--help").Output()
	if err != nil || !bytes.Contains(want, []byte("Usage:")) {
		t.Fatalf("--help printed %q (%v)", want, err)
	}
	ptmx, tty, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = ptmx.Close(), tty.Close() }()
	null, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = null.Close() }()

	for name, stdin := range map[string]*os.File{"piped output": tty, "neither": null} {
		cmd := command(t)
		cmd.Stdin = stdin
		if got, err := cmd.Output(); err != nil || !bytes.Equal(got, want) {
			t.Errorf("%s: got %q (%v), want the help", name, got, err)
		}
	}
	for name, stdin := range map[string]*os.File{"piped input": nil, "/dev/null as input": null} {
		cmd := command(t)
		if cmd.Stdin = strings.NewReader(""); stdin != nil {
			cmd.Stdin = stdin
		}
		cmd.Stdout = tty
		// The terminal holds only so much that nobody reads.
		shown := make(chan string)
		go func() {
			var all []byte
			buf := make([]byte, 4096)
			for !bytes.Contains(all, []byte("for more information about a command")) {
				n, err := ptmx.Read(buf)
				if err != nil {
					break
				}
				all = append(all, buf[:n]...)
			}
			shown <- string(all)
		}()
		if err := cmd.Run(); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		select {
		case <-shown:
		case <-time.After(waitLimit):
			t.Fatalf("%s: it doesn't print the help", name)
		}
	}
	cmd := command(t)
	cmd.Stdin, cmd.Stdout = tty, null
	if err := cmd.Run(); err != nil {
		t.Errorf("/dev/null as output: %v", err)
	}
	if left, _ := filepath.Glob("*"); len(left) > 0 {
		t.Errorf("it wrote %q", left)
	}
}
