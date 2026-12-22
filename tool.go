package ffflow

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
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

// runFFmpeg runs ffmpeg in dir and reports how many seconds of output it has
// made so far.
func runFFmpeg(ctx context.Context, t tools, dir string, args []string, report func(seconds float64)) error {
	args = append([]string{
		"-hide_banner", "-nostdin", "-v", "error", "-nostats", "-progress", "pipe:1",
	}, args...)
	return runTool(ctx, dir, t.ffmpeg, args, func(line string) {
		value, ok := strings.CutPrefix(line, "out_time_us=")
		if !ok {
			return
		}
		if done, err := strconv.ParseFloat(value, 64); err == nil && done > 0 {
			report(done / 1e6)
		}
	})
}

// fractionOf turns seconds of output into a fraction of the total, which is 0
// when not known.
func fractionOf(total float64, progress func(float64)) func(seconds float64) {
	return func(seconds float64) {
		if total > 0 {
			progress(min(seconds/total, 1))
		}
	}
}

// probe has ffprobe describe a file, and decodes its JSON into info.
func probe(ctx context.Context, t tools, path string, info any, args ...string) error {
	args = append([]string{"-v", "error", "-of", "json"}, args...)
	var out strings.Builder
	err := runTool(ctx, "", t.ffprobe, append(args, fileURL(path)), func(line string) { out.WriteString(line) })
	if err != nil {
		return err
	}
	if err := json.Unmarshal([]byte(out.String()), info); err != nil {
		return fmt.Errorf("can't read what ffprobe says: %w", err)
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
