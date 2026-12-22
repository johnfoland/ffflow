package ffflow

import "errors"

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
