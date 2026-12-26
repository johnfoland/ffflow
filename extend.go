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
	// cut there, to within a fraction of a second. A video whose picture is
	// already this long fails.
	Duration time.Duration
}

// Extensions returns the extensions of the files [PlanExtend] accepts, in lower
// case and with their dot. Their case doesn't matter in a file's name.
func (ExtendOptions) Extensions() []string { return slices.Clone(videoExts) }

// PlanExtend plans repeating videos without re-encoding them. Each result has
// the format of its input: clip.mp4 becomes clip_8x.mp4 for 8 plays or 3
// doublings, and clip_10m.mp4 for a length of 10 minutes.
//
// Each play lasts as long as the picture. Sound and subtitles that go on after
// it are cut there, which the file's [Result] notes when it is noticeable
// (DEC-15).
//
// Data tracks, such as camera telemetry, and chapters are left out, which the
// [Result] notes too. A folder's files don't include results of earlier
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
	Codec       string `json:"codec_name"`
	Tag         string `json:"codec_tag_string"`
	TimeBase    string `json:"time_base"`
	FrameRate   string `json:"avg_frame_rate"`
	SampleRate  string `json:"sample_rate"`
	Duration    string
	Disposition map[string]int
	Tags        struct{ Filename, Mimetype, Title string }
}

// image reports whether a stream is an attached image, such as a cover.
func (s stream) image() bool { return s.Disposition["attached_pic"] != 0 }

// dispositions writes what the stream is for as FFmpeg's option takes it.
func (s stream) dispositions() string {
	var names []string
	for name, set := range s.Disposition {
		if set != 0 {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return "0"
	}
	slices.Sort(names)
	return strings.Join(names, "+")
}

func probeMedia(ctx context.Context, t tools, path string) (media, error) {
	var m media
	err := probe(ctx, t, path, &m, "-show_entries",
		"stream=index,codec_type,codec_name,codec_tag_string,time_base,avg_frame_rate,sample_rate,duration:"+
			"stream_disposition:stream_tags=filename,mimetype,title:chapter=id:format=duration")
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
	matroska := muxer == "matroska" || muxer == "webm"
	tracks, hidden, err := probeTracks(ctx, t, input, source)
	if err != nil {
		return "", err
	}
	if hidden && !matroska {
		// The frames cut off are still in the file, marked to be decoded but
		// not shown, and a copy only keeps that mark in the first play
		// (DEC-11).
		return "", errors.New("it was trimmed without re-encoding, and the hidden frames would show at each repeat; re-encode it first")
	}
	picture, err := findPlay(tracks)
	if err != nil {
		return "", err
	}

	work := filepath.Dir(staged)
	plays, target := want.plays, want.target.Seconds()
	total := picture.at + picture.length*float64(plays)
	if target != 0 {
		if once := picture.at + picture.length; target <= once+1e-6 {
			return "", fmt.Errorf("it already lasts %.2f seconds, and %s isn't longer", once, want)
		}
		plays, total = int(math.Ceil((target-picture.at)/picture.length)), target
	}

	single, remove, err := singleLine(input)
	if err != nil {
		return "", err
	}
	defer remove()
	if err := writeList(filepath.Join(work, "list"), single, plays, tracks); err != nil {
		return "", err
	}
	scaled, err := filtersOutput(ctx, t, input, work, muxer, tracks)
	if err != nil {
		return "", err
	}
	// The first input is the plays. The second one has what doesn't repeat.
	args := []string{
		"-f", "concat", "-safe", "0", "-auto_convert", "0", "-i", fileURL("list"), "-i", fileURL(input),
		"-map_metadata", "1", "-map_chapters", "-1", "-c", "copy", "-copyinkf",
	}
	var repeats []repeat
	comparisons := map[int]*comparison{} // By output stream.
	position := 0
	for _, s := range source.Streams {
		number := strconv.Itoa(position)
		switch i := slices.IndexFunc(tracks, func(t track) bool { return t.Index == s.Index }); {
		case s.Type == "data" || matroska && s.image():
			continue
		case i >= 0 && len(tracks[i].packets) > 0:
			r := newRepeat(tracks[i], picture)
			if scaled {
				r.scale = r.base / r.outputBase(muxer)
			}
			filters, count := r.filters(plays, target)
			args = append(args, "-map", "0:"+strconv.Itoa(s.Index), "-bsf:"+number, filters,
				"-disposition:"+number, s.dispositions())
			if count >= 0 {
				comparisons[position] = newComparison(&r, count, muxer)
			}
			repeats = append(repeats, r)
		default:
			args = append(args, "-map", "1:"+strconv.Itoa(s.Index))
		}
		position++
	}
	if matroska {
		images, err := reattachImages(ctx, t, input, work, source.Streams)
		if err != nil {
			return "", err
		}
		args = append(args, images...)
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
	err = runTool(ctx, "", t.ffprobe, []string{
		"-v", "error", "-show_entries", "packet=stream_index,size", "-of", "compact=p=0:nk=1", fileURL(staged),
	}, func(line string) {
		// FFprobe can add empty fields and lines.
		fields := strings.Split(line, "|")
		if len(fields) < 2 {
			return
		}
		index, err := strconv.Atoi(fields[0])
		if c := comparisons[index]; err == nil && c != nil {
			size, _ := strconv.Atoi(fields[1])
			c.add(size)
		}
	})
	if err != nil {
		return "", err
	}
	for index, c := range comparisons {
		if !c.same() {
			return "", fmt.Errorf("its %s track wasn't read the same way in every play; the file may be damaged", result.Streams[index].Type)
		}
	}
	return joinNotes(leftOut(source, result), cutOff(repeats)), nil
}

func joinNotes(notes ...string) string {
	return strings.Join(slices.DeleteFunc(notes, func(note string) bool { return note == "" }), "; ")
}

// cutOff says what each play lacks because it isn't within the picture
// (DEC-9, DEC-15).
func cutOff(repeats []repeat) string {
	var parts []string
	for _, kind := range [][2]string{{"audio", "sound"}, {"subtitle", "subtitles"}, {"video", "other video"}} {
		lost := 0.0
		for _, r := range repeats {
			if r.Type == kind[0] {
				lost = max(lost, r.lost)
			}
		}
		if lost > 0 {
			parts = append(parts, fmt.Sprintf("%.2f s of %s", lost, kind[1]))
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return "cut " + strings.Join(parts, " and ") + " outside the picture"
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
		return s.Type == "video" && !s.image()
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

// reattachImages returns the arguments that keep a Matroska file's attached
// images as they are. Copied like other streams, they would become video
// tracks that play.
func reattachImages(ctx context.Context, t tools, input, work string, streams []stream) ([]string, error) {
	extract := []string{"-i", fileURL(input)}
	var args []string
	// Attachments that FFmpeg copies itself come first in the output.
	position := media{Streams: streams}.count("attachment")
	for _, s := range streams {
		if s.Type != "video" || !s.image() {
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
