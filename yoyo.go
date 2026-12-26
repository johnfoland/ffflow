package ffflow

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// YoyoOptions says what [PlanYoyo] is to make.
type YoyoOptions struct {
	Batch
}

// Extensions returns the extensions of the files [PlanYoyo] accepts, in lower
// case and with their dot. Their case doesn't matter in a file's name.
func (YoyoOptions) Extensions() []string { return slices.Clone(videoExts) }

// PlanYoyo plans playing videos forwards and then backwards, sound included,
// as H.264 and AAC in an MP4. clip.mov becomes clip_yoyo.mp4.
//
// Every frame is shown in both directions, and the way back mirrors the timing
// of the way there. Each direction lasts as long as the picture: longer sound
// is cut, and missing sound becomes silence (DEC-12). Only the first video
// track and the first audio track are used; an input without a video track
// fails, also when it has a cover image. A folder's files don't include
// results of earlier runs: clip_yoyo.mp4 is left out when clip is there too, in
// any accepted type.
//
// The decoded clip is held in memory, so this is for short clips.
//
// It returns a [*RefusedError] when the request can't be carried out, and
// [ErrFFmpegNotFound] when FFmpeg is missing.
func PlanYoyo(opts YoyoOptions) (*Plan, error) {
	plan, err := newPlan(opts.Batch, format{
		accepts: videoExts,
		outputName: func(input string) string {
			stem, _ := splitExt(input)
			return stem + yoyoSuffix + ".mp4"
		},
		sources: yoyoSources,
	})
	if err != nil {
		return nil, err
	}
	plan.make = func(ctx context.Context, t tools, input, staged string, progress func(float64)) (string, error) {
		return "", makeYoyo(ctx, t, input, staged, progress)
	}
	return plan, nil
}

const yoyoSuffix = "_yoyo"

// yoyoSources undoes the naming of results: clip_yoyo.mp4 comes from a clip of
// any accepted type.
func yoyoSources(name string) []string {
	stem, ext := splitExt(name)
	stem, ok := strings.CutSuffix(stem, yoyoSuffix)
	if !ok || ext != ".mp4" {
		return nil
	}
	var names []string
	for _, ext := range videoExts {
		names = append(names, stem+ext)
	}
	return names
}

func makeYoyo(ctx context.Context, t tools, input, staged string, progress func(float64)) error {
	source, err := probeMedia(ctx, t, input)
	if err != nil {
		return err
	}
	video, audio := -1, -1
	for _, s := range source.Streams {
		switch {
		case s.Type == "video" && !s.image() && video < 0:
			video = s.Index
		case s.Type == "audio" && audio < 0:
			audio = s.Index
		}
	}
	if video < 0 {
		return errors.New("it has no video track")
	}
	frames, err := probeFrames(ctx, t, input, video)
	if err != nil {
		return err
	}

	graph := frames.videoGraph(video)
	maps := []string{"-map", "[video]"}
	if audio >= 0 {
		graph += ";" + frames.audioGraph(audio)
		maps = append(maps, "-map", "[audio]")
	}
	work := filepath.Dir(staged)
	filter := []string{"-filter_complex", graph}
	// Linux limits an argument to 128 KiB, which the timing of a long clip
	// can exceed. The option for a file is deprecated, but its replacement
	// needs FFmpeg 7.
	if len(graph) > 100<<10 {
		if err := os.WriteFile(filepath.Join(work, "graph"), []byte(graph), 0o600); err != nil {
			return err
		}
		filter = []string{"-filter_complex_script", "graph"}
	}

	// -copyts gives the filters the timestamps ffprobe showed.
	args := append([]string{"-copyts", "-i", fileURL(input)}, filter...)
	args = append(args, maps...)
	args = append(args,
		"-map_chapters", "-1",
		"-c:v", "libx264", "-crf", "18", "-c:a", "aac", "-b:a", "192k",
		// Every frame, at exactly the time the filters gave it.
		"-fps_mode", "passthrough", "-enc_time_base:v", frames.base.String(),
		"-video_track_timescale", frames.base.Denom().String(),
		"-movflags", "+faststart", fileURL(filepath.Base(staged)),
	)
	if err := runFFmpeg(ctx, t, work, args, fractionOf(2*frames.seconds(), progress)); err != nil {
		return err
	}

	// FFmpeg doesn't call it an error when it reads a damaged file
	// differently the second time, but the timing would then be wrong.
	made, err := countPackets(ctx, t, staged)
	if err == nil && made != 2*len(frames.times) {
		err = fmt.Errorf("its %d frames gave %d instead of twice as many", len(frames.times), made)
	}
	return err
}

// frameTimes says when each frame of a video track is shown.
type frameTimes struct {
	base  *big.Rat // The length of a tick, in seconds.
	start int64    // When the first frame is shown, in ticks.
	// times are the starts of the frames, in ticks since the first one, and
	// end is when the last one ends.
	times []int64
	end   int64
}

func (f frameTimes) seconds() float64 {
	base, _ := f.base.Float64()
	return float64(f.end) * base
}

// probeFrames decodes a video track to find when its frames are shown.
func probeFrames(ctx context.Context, t tools, input string, index int) (frameTimes, error) {
	var info struct {
		Streams []struct {
			TimeBase  string `json:"time_base"`
			FrameRate string `json:"avg_frame_rate"`
		}
	}
	track := strconv.Itoa(index)
	err := probe(ctx, t, input, &info, "-select_streams", track, "-show_entries", "stream=time_base,avg_frame_rate")
	if err != nil {
		return frameTimes{}, err
	}
	if len(info.Streams) != 1 {
		return frameTimes{}, errors.New("its video track can't be read")
	}
	base, ok := new(big.Rat).SetString(info.Streams[0].TimeBase)
	if !ok || base.Sign() <= 0 {
		return frameTimes{}, errors.New("its video track has no time base")
	}

	f := frameTimes{base: base}
	var last int64 // How long the last frame says it is shown.
	var bad bool
	err = runTool(ctx, "", t.ffprobe, []string{
		// Before FFmpeg 6 the length was called pkt_duration.
		"-v", "error", "-select_streams", track, "-show_entries", "frame=best_effort_timestamp,pkt_duration,duration",
		"-of", "default=nw=1", fileURL(input),
	}, func(line string) {
		key, value, _ := strings.Cut(line, "=")
		ticks, err := strconv.ParseInt(value, 10, 64)
		switch key {
		case "best_effort_timestamp":
			if len(f.times) == 0 {
				f.start = ticks
			}
			ticks -= f.start
			bad = bad || err != nil || len(f.times) > 0 && ticks <= f.times[len(f.times)-1]
			f.times = append(f.times, ticks)
			last = 0
		case "pkt_duration", "duration":
			last = max(last, ticks)
		}
	})
	switch {
	case err != nil:
		return frameTimes{}, err
	case len(f.times) == 0:
		return frameTimes{}, errors.New("its video track has no frames")
	case bad:
		return frameTimes{}, errors.New("its frames have no usable timing")
	}

	n := len(f.times)
	if last == 0 && n > 1 {
		last = f.times[n-1] - f.times[n-2]
	}
	if last == 0 {
		rate, ok := new(big.Rat).SetString(info.Streams[0].FrameRate)
		if !ok || rate.Sign() <= 0 {
			rate = big.NewRat(25, 1)
		}
		ticks, _ := new(big.Rat).Inv(new(big.Rat).Mul(rate, base)).Float64()
		last = max(int64(ticks+0.5), 1)
	}
	f.end = f.times[n-1] + last
	return f, nil
}

// videoGraph plays the track forwards and then backwards. FFmpeg's reverse
// filter gives the reversed frames the times of the forward ones, so the way
// back gets its times here.
func (f frameTimes) videoGraph(index int) string {
	return fmt.Sprintf("[0:%d]pad=ceil(iw/2)*2:ceil(ih/2)*2,format=yuv420p,setpts=PTS-(%d),split[there][turn];"+
		"[turn]reverse[back];[there][back]concat,settb=%s,setpts='if(lt(N,%d),PTS,%s)'[video]",
		index, f.start, f.base, len(f.times), steps(f.mirrored(), len(f.times)))
}

// audioGraph does the same for sound, first fitted to the picture (DEC-12):
// aresample and apad add silence before and after it, and atrim cuts it.
func (f frameTimes) audioGraph(index int) string {
	start, _ := new(big.Rat).Mul(big.NewRat(f.start, 1), f.base).Float64()
	return fmt.Sprintf("[0:%d]asetpts=PTS-(%.9f)/TB,aresample=async=1:first_pts=0,apad,atrim=end=%.9f,asplit[athere][aturn];"+
		"[aturn]areverse[aback];[athere][aback]concat=v=0:a=1,asetpts=N/SR/TB[audio]",
		index, start, f.seconds())
}

// mirrored gives the times of the frames on the way back. A frame is shown
// for as long as on the way there, so it starts where it ended, mirrored.
func (f frameTimes) mirrored() []int64 {
	back := make([]int64, 0, len(f.times))
	end := f.end
	for i := len(f.times) - 1; i >= 0; i-- {
		back = append(back, 2*f.end-end)
		end = f.times[i]
	}
	return back
}

// steps writes an FFmpeg expression that gives values[i] when N is first+i.
// Evenly spaced values, as at a constant frame rate, share one term.
func steps(values []int64, first int) string {
	type run struct {
		first       int
		value, step int64
	}
	var runs []run
	for i := 0; i < len(values); {
		r := run{first: first + i, value: values[i]}
		i++
		if i < len(values) {
			r.step = values[i] - r.value
		}
		for ; i < len(values) && values[i]-values[i-1] == r.step; i++ {
		}
		runs = append(runs, r)
	}
	var b strings.Builder
	// A balanced tree, since FFmpeg limits how deep an expression can be.
	var write func(runs []run)
	write = func(runs []run) {
		if len(runs) == 1 {
			fmt.Fprintf(&b, "%d+(N-%d)*%d", runs[0].value, runs[0].first, runs[0].step)
			return
		}
		half := len(runs) / 2
		fmt.Fprintf(&b, "if(lt(N,%d),", runs[half].first)
		write(runs[:half])
		b.WriteByte(',')
		write(runs[half:])
		b.WriteByte(')')
	}
	write(runs)
	return b.String()
}

func countPackets(ctx context.Context, t tools, path string) (int, error) {
	count := 0
	err := runTool(ctx, "", t.ffprobe, []string{
		"-v", "error", "-select_streams", "v:0", "-show_entries", "packet=size", "-of", "csv=p=0", fileURL(path),
	}, func(line string) {
		if line != "" {
			count++
		}
	})
	return count, err
}
