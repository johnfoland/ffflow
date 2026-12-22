package ffflow

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// tools holds the paths of the programs a run needs.
type tools struct {
	ffmpeg, ffprobe string
}

func findTools() (tools, error) {
	var t tools
	for name, path := range map[string]*string{"ffmpeg": &t.ffmpeg, "ffprobe": &t.ffprobe} {
		found, err := exec.LookPath(name)
		if err != nil {
			return tools{}, fmt.Errorf("%w: %w", ErrFFmpegNotFound, err)
		}
		*path = found
	}
	return t, nil
}

// toolError is a failure of FFmpeg or FFprobe, with what it printed.
type toolError struct {
	err         error
	diagnostics string
}

func (e *toolError) Error() string { return e.err.Error() }

func (e *toolError) Unwrap() error { return e.err }

// runTool runs a program in dir and passes on each line it prints. When ctx
// ends, the program is killed. It has always exited when runTool returns.
func runTool(ctx context.Context, dir, program string, args []string, line func(string)) error {
	cmd := exec.CommandContext(ctx, program, args...)
	cmd.Dir = dir
	cmd.WaitDelay = 5 * time.Second
	isolate(cmd)
	var stderr tail
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	lines := bufio.NewScanner(stdout)
	for lines.Scan() {
		line(lines.Text())
	}
	err = errors.Join(lines.Err(), cmd.Wait())
	if err != nil {
		return &toolError{err: err, diagnostics: strings.TrimSpace(string(stderr))}
	}
	return nil
}

// tail keeps the end of what is written to it.
type tail []byte

func (t *tail) Write(p []byte) (int, error) {
	const limit = 8 << 10
	*t = append(*t, p...)
	if extra := len(*t) - limit; extra > 0 {
		*t = append((*t)[:0], (*t)[extra:]...)
	}
	return len(p), nil
}

// fileURL names a file so that FFmpeg reads nothing in it as an option or a
// protocol, as it would in "-a.mp3" or "x:y.mp3".
func fileURL(path string) string { return "file:" + path }
