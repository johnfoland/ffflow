package ffflow

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"
)

// Limits on what [ExtendOptions] can ask for. They only exist to catch typing
// mistakes.
const (
	MaxTimes     = 10_000
	MaxDoublings = 13
	MaxDuration  = 100 * time.Hour
)

// videoExts are the files that count as videos (DEC-10).
var videoExts = []string{".mp4", ".m4v", ".mov", ".mkv", ".webm"}

// ExtendOptions says what [PlanExtend] is to make. Exactly one of Times,
// Doublings and Duration must be set (DEC-5).
type ExtendOptions struct {
	Batch

	// Times is how many times the video plays, from 2 to [MaxTimes].
	Times int
	// Doublings is how many times the length doubles, from 1 to
	// [MaxDoublings]: 3 doublings are 8 plays.
	Doublings int
	// Duration is the length to reach, up to [MaxDuration]. The last play is
	// cut there, to within a fraction of a second. A video that is already
	// this long fails.
	Duration time.Duration
}

// PlanExtend plans repeating videos without re-encoding them. Each result has
// the format of its input: clip.mp4 becomes clip_8x.mp4 for 8 plays or 3
// doublings, and clip_10m.mp4 for a length of 10 minutes.
//
// Data tracks, such as camera telemetry, and chapters are left out, which the
// file's [Result] notes. A folder's files don't include results of earlier
// runs: clip_8x.mp4 is left out when clip.mp4 is there too.
//
// It returns a [*RefusedError] when the request can't be carried out, and
// [ErrFFmpegNotFound] when FFmpeg is missing.
func PlanExtend(opts ExtendOptions) (*Plan, error) {
	want, err := opts.length()
	if err != nil {
		return nil, err
	}
	plan, err := newPlan(opts.Batch, format{
		accepts: videoExts,
		outputName: func(input string) string {
			stem, ext := splitExt(input)
			return stem + "_" + want.String() + ext
		},
		sources: extendSources,
	})
	if err != nil {
		return nil, err
	}
	plan.make = func(context.Context, tools, string, string, func(float64)) error {
		return errors.ErrUnsupported
	}
	return plan, nil
}

// length is how long an extended video is to be: a number of plays or, when
// that is 0, a target.
type length struct {
	plays  int
	target time.Duration
}

func (o ExtendOptions) length() (length, error) {
	given := 0
	for _, set := range []bool{o.Times != 0, o.Doublings != 0, o.Duration != 0} {
		if set {
			given++
		}
	}
	switch {
	case given != 1:
		return length{}, refuse("give exactly one of a number of plays, a number of doublings and a length, and not 0")
	case o.Times != 0 && (o.Times < 2 || o.Times > MaxTimes):
		return length{}, refuse("the number of plays must be from 2 to %d, not %d", MaxTimes, o.Times)
	case o.Doublings != 0 && (o.Doublings < 1 || o.Doublings > MaxDoublings):
		return length{}, refuse("the number of doublings must be from 1 to %d, not %d", MaxDoublings, o.Doublings)
	case o.Duration < 0 || o.Duration > MaxDuration:
		return length{}, refuse("the length must be more than 0 and at most %s, not %s",
			length{target: MaxDuration}, length{target: o.Duration})
	case o.Doublings != 0:
		return length{plays: 1 << o.Doublings}, nil
	}
	return length{plays: o.Times, target: o.Duration}, nil
}

// String gives the one form of the length that is used in file names.
func (l length) String() string {
	if l.plays != 0 {
		return strconv.Itoa(l.plays) + "x"
	}
	// Go writes 10 minutes as "10m0s" and an hour as "1h0m0s".
	text := l.target.String()
	if strings.HasSuffix(text, "m0s") {
		text = strings.TrimSuffix(text, "0s")
	}
	if strings.HasSuffix(text, "h0m") {
		text = strings.TrimSuffix(text, "0m")
	}
	return text
}

// extendSources undoes the naming of results: clip_8x.mp4 and clip_10m.mp4
// come from clip.mp4.
func extendSources(name string) []string {
	stem, ext := splitExt(name)
	i := strings.LastIndexByte(stem, '_')
	if i < 0 {
		return nil
	}
	suffix := stem[i+1:]
	var opts ExtendOptions
	if times, ok := strings.CutSuffix(suffix, "x"); ok {
		opts.Times, _ = strconv.Atoi(times)
	} else {
		opts.Duration, _ = time.ParseDuration(suffix)
	}
	// Only a name PlanExtend would give counts: not clip_08x or clip_600s.
	if l, err := opts.length(); err != nil || l.String() != suffix {
		return nil
	}
	return []string{stem[:i] + ext}
}
