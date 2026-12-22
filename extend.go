package ffflow

import (
	"context"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"slices"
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
// A video fails when a stream other than those can't be copied, or when it was
// trimmed without re-encoding: the frames that hides would show at each repeat.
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
	plan.make = func(ctx context.Context, t tools, input, staged string, progress func(float64)) (string, error) {
		return makeExtend(ctx, t, want, input, staged, progress)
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

// media is what a workflow needs to know about a file.
type media struct {
	Streams  []stream
	Chapters []struct{}
	Format   struct{ Duration string }
}

type stream struct {
	Index       int
	Type        string `json:"codec_type"`
	Tag         string `json:"codec_tag_string"`
	Disposition struct {
		AttachedPic int `json:"attached_pic"`
	}
	Tags struct{ Filename, Mimetype, Title string }
}

func probeMedia(ctx context.Context, t tools, path string) (media, error) {
	var m media
	err := probe(ctx, t, path, &m, "-show_entries",
		"stream=index,codec_type,codec_tag_string:stream_disposition=attached_pic:"+
			"stream_tags=filename,mimetype,title:chapter=id:format=duration")
	return m, err
}

// muxers has FFmpeg's name for the format of each file type. FFmpeg would
// choose one for .m4v that refuses HEVC.
var muxers = map[string]string{
	".mp4": "mp4", ".m4v": "mp4", ".mov": "mov", ".mkv": "matroska", ".webm": "webm",
}

func makeExtend(ctx context.Context, t tools, want length, input, staged string, progress func(float64)) (string, error) {
	source, err := probeMedia(ctx, t, input)
	if err != nil {
		return "", err
	}
	muxer := muxers[strings.ToLower(filepath.Ext(input))]
	if muxer == "mp4" || muxer == "mov" {
		if err := checkNoHiddenFrames(ctx, t, input); err != nil {
			return "", err
		}
	}

	work := filepath.Dir(staged)
	seconds, _ := strconv.ParseFloat(source.Format.Duration, 64)
	plays, total := want.plays, seconds*float64(want.plays)
	if want.target != 0 {
		total = want.target.Seconds()
		if seconds <= 0 {
			if seconds, err = measure(ctx, t, input); err != nil {
				return "", err
			}
		}
		if seconds <= 0 {
			return "", errors.New("its length can't be determined")
		}
		if total <= seconds {
			return "", fmt.Errorf("it already lasts %.2f seconds, and %s isn't longer", seconds, want)
		}
		// Not endless: a stream with a single packet, such as cover art,
		// never reaches the target, and FFmpeg would wait for it. One play
		// more than needed makes up for an inexact length.
		plays = int(math.Ceil(total/seconds)) + 1
	}

	args := []string{
		"-stream_loop", strconv.Itoa(plays - 1), "-i", fileURL(input),
		"-map", "0", "-map", "-0:d", "-map_chapters", "-1", "-c", "copy",
	}
	if muxer == "matroska" || muxer == "webm" {
		images, err := reattachImages(ctx, t, input, work, source.Streams)
		if err != nil {
			return "", err
		}
		args = append(args, images...)
	}
	if want.target != 0 {
		end := strconv.FormatFloat(total, 'f', -1, 64)
		args = append(args, "-t", end)
		if source.count("subtitle") > 0 {
			// A subtitle that starts before the end can last far beyond it.
			args = append(args, "-bsf:s",
				`setts=duration=if(gt((PTS+DURATION)*TB\,`+end+`)\,max(`+end+`/TB-PTS\,0)\,DURATION)`)
		}
	}
	args = append(args, "-f", muxer, fileURL(filepath.Base(staged)))
	if err := runFFmpeg(ctx, t, work, args, fractionOf(total, progress)); err != nil {
		return "", err
	}

	result, err := probeMedia(ctx, t, staged)
	if err != nil {
		return "", err
	}
	if err := checkCopied(source, result, "video", "audio", "subtitle", "attachment"); err != nil {
		return "", err
	}
	return leftOut(source, result), nil
}

// checkCopied fails when a result has fewer streams of one of the kinds than
// its source. FFmpeg drops some without calling it an error, such as an
// attached image in a WebM file.
func checkCopied(source, result media, kinds ...string) error {
	for _, kind := range kinds {
		if had, has := source.count(kind), result.count(kind); has < had {
			return fmt.Errorf("not every stream can be copied: only %d of %d %s streams were", has, had, kind)
		}
	}
	return nil
}

// hasVideo reports whether there is a video track. An attached image, such as
// a cover, isn't one.
func (m media) hasVideo() bool {
	return slices.ContainsFunc(m.Streams, func(s stream) bool {
		return s.Type == "video" && s.Disposition.AttachedPic == 0
	})
}

func (m media) count(kind string) int {
	n := 0
	for _, s := range m.Streams {
		if s.Type == kind {
			n++
		}
	}
	return n
}

// leftOut says what a result lacks (DEC-9). It compares the two files, since
// FFmpeg makes a new timecode track for some of them.
func leftOut(source, result media) string {
	kept := map[string]int{}
	for _, s := range result.Streams {
		if s.Type == "data" {
			kept[s.Tag]++
		}
	}
	tracks := 0
	for _, s := range source.Streams {
		switch {
		case s.Type != "data":
		case s.Tag == "text" && len(source.Chapters) > 0: // How MP4 stores chapters.
		case kept[s.Tag] > 0:
			kept[s.Tag]--
		default:
			tracks++
		}
	}
	var parts []string
	switch {
	case tracks == 1:
		parts = append(parts, "1 data track")
	case tracks > 1:
		parts = append(parts, fmt.Sprintf("%d data tracks", tracks))
	}
	if len(source.Chapters) > len(result.Chapters) {
		parts = append(parts, "chapters")
	}
	if len(parts) == 0 {
		return ""
	}
	return "left out " + strings.Join(parts, " and ")
}

// checkNoHiddenFrames fails for a video trimmed without re-encoding. The
// frames cut off are still in the file, marked to be decoded but not shown,
// and a copy only keeps that mark in the first play (DEC-11).
func checkNoHiddenFrames(ctx context.Context, t tools, input string) error {
	hidden := false
	err := runTool(ctx, "", t.ffprobe, []string{
		"-v", "error", "-select_streams", "V", "-show_entries", "packet=flags", "-of", "csv=p=0", fileURL(input),
	}, func(flags string) { hidden = hidden || strings.Contains(flags, "D") })
	if err == nil && hidden {
		err = errors.New("it was trimmed without re-encoding, and the hidden frames would show at each repeat; re-encode it first")
	}
	return err
}

// measure finds the length in seconds of a file that doesn't state it, as
// browsers' recordings don't, by reading all of it.
func measure(ctx context.Context, t tools, input string) (float64, error) {
	length := 0.0
	args := []string{"-i", fileURL(input), "-map", "0", "-map", "-0:d", "-c", "copy", "-f", "null", "-"}
	err := runFFmpeg(ctx, t, "", args, func(seconds float64) { length = seconds })
	return length, err
}

// reattachImages returns the arguments that keep a Matroska file's attached
// images as they are. Copied like other streams, they would become video
// tracks that play.
func reattachImages(ctx context.Context, t tools, input, work string, streams []stream) ([]string, error) {
	extract := []string{"-i", fileURL(input)}
	var args []string
	// Attachments that FFmpeg copies itself come first in the output.
	position := media{Streams: streams}.count("attachment")
	for _, s := range streams {
		if s.Type != "video" || s.Disposition.AttachedPic == 0 {
			continue
		}
		selector := "0:" + strconv.Itoa(s.Index)
		file := fileURL("image" + strconv.Itoa(s.Index))
		extract = append(extract, "-map", selector, "-c", "copy", "-frames:v", "1", "-f", "image2pipe", file)

		args = append(args, "-map", "-"+selector, "-attach", file)
		option := "-metadata:s:t:" + strconv.Itoa(position)
		for _, tag := range [][2]string{
			{"filename", s.Tags.Filename}, {"mimetype", s.Tags.Mimetype}, {"title", s.Tags.Title},
		} {
			if tag[1] != "" {
				args = append(args, option, tag[0]+"="+tag[1])
			}
		}
		position++
	}
	if len(args) == 0 {
		return nil, nil
	}
	return args, runFFmpeg(ctx, t, work, extract, func(float64) {})
}
