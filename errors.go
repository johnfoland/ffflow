package ffflow

import (
	"errors"
	"fmt"
)

// ErrFFmpegNotFound reports that ffmpeg or ffprobe isn't installed, or isn't
// on PATH.
var ErrFFmpegNotFound = errors.New("FFmpeg is not installed or not on PATH")

// A RefusedError reports a mistake in what was asked for. The whole batch is
// refused, and nothing has been written.
type RefusedError struct {
	// Err says what is wrong. For a missing file it wraps [fs.ErrNotExist].
	Err error
}

func (e *RefusedError) Error() string { return e.Err.Error() }

func (e *RefusedError) Unwrap() error { return e.Err }

// A FileError reports that one file of a batch failed.
type FileError struct {
	Input string
	// Err is the cause. It wraps [fs.ErrExist] when a file appeared at the
	// output during the run.
	Err error
	// Diagnostics is what FFmpeg or FFprobe itself printed about the failure,
	// or empty when the cause was something else.
	Diagnostics string
}

func (e *FileError) Error() string {
	text := fmt.Sprintf("%q failed: %v", e.Input, e.Err)
	if e.Diagnostics != "" {
		text += "\n" + e.Diagnostics
	}
	return text
}

func (e *FileError) Unwrap() error { return e.Err }
