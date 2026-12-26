package ffflow

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// MuteOptions says what [PlanMute] is to make.
type MuteOptions struct {
	Batch
}

// Extensions returns the extensions of the files [PlanMute] accepts, in lower
// case and with their dot. Their case doesn't matter in a file's name.
func (MuteOptions) Extensions() []string { return slices.Clone(videoExts) }

// PlanMute plans removing every audio track from videos, without re-encoding
// them. Each result has the format of its input: clip.mp4 becomes
// clip_mute.mp4.
//
// Video, subtitles, chapters and attached images are kept, and a video fails
// when one of its streams can't be copied. Data tracks, such as camera
// telemetry, are left out, which the file's [Result] notes. A video without
// audio is written all the same, which is noted too (DEC-13). An input without
// a video track fails, also when it has a cover image.
//
// A folder's files don't include results of earlier runs: clip_mute.mp4 is
// left out when clip.mp4 is there too.
//
// It returns a [*RefusedError] when the request can't be carried out, and
// [ErrFFmpegNotFound] when FFmpeg is missing.
func PlanMute(opts MuteOptions) (*Plan, error) {
	plan, err := newPlan(opts.Batch, format{
		accepts: videoExts,
		outputName: func(input string) string {
			stem, ext := splitExt(input)
			return stem + muteSuffix + ext
		},
		sources: muteSources,
	})
	if err != nil {
		return nil, err
	}
	plan.make = makeMute
	return plan, nil
}

const muteSuffix = "_mute"

// muteSources undoes the naming of results: clip_mute.mp4 comes from clip.mp4.
func muteSources(name string) []string {
	stem, ext := splitExt(name)
	stem, ok := strings.CutSuffix(stem, muteSuffix)
	if !ok {
		return nil
	}
	return []string{stem + ext}
}

func makeMute(ctx context.Context, t tools, input, staged string, progress func(float64)) (string, error) {
	source, err := probeMedia(ctx, t, input)
	if err != nil {
		return "", err
	}
	if !source.hasVideo() {
		return "", errors.New("it has no video track")
	}

	work := filepath.Dir(staged)
	args := []string{"-i", fileURL(input), "-map", "0", "-map", "-0:a", "-map", "-0:d", "-c", "copy"}
	muxer := muxers[strings.ToLower(filepath.Ext(input))]
	switch muxer {
	case "matroska", "webm":
		images, err := reattachImages(ctx, t, input, work, source.Streams)
		if err != nil {
			return "", err
		}
		args = append(args, images...)
	case "mp4", "mov":
		// FFmpeg can tie a track to a timecode or to chapters, not to both.
		// Without audio only the picture is there to tie to, and the timecode
		// would win: Apple's players would then show no chapters.
		if len(source.Chapters) > 0 {
			args = append(args, "-write_tmcd", "0")
		}
	}
	args = append(args, "-f", muxer, fileURL(filepath.Base(staged)))
	seconds, _ := strconv.ParseFloat(source.Format.Duration, 64)
	if err := runFFmpeg(ctx, t, work, args, fractionOf(seconds, progress)); err != nil {
		return "", err
	}

	result, err := probeMedia(ctx, t, staged)
	if err != nil {
		return "", err
	}
	if err := checkCopied(source, result, "video", "subtitle", "attachment"); err != nil {
		return "", err
	}
	var notes []string
	if source.count("audio") == 0 {
		notes = append(notes, "there was no audio")
	}
	if left := leftOut(source, result); left != "" {
		notes = append(notes, left)
	}
	return strings.Join(notes, "; "), nil
}
