//go:build unix

package ffflow_test

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/johnfoland/ffflow"
)

// counting is a source of 15 frames at 25 per second, each brighter than the
// one before, so that a decoded frame tells which one it is.
const counting = "nullsrc=s=64x64:r=25:d=0.6,geq=lum=20+14*N:cb=128:cr=128,format=yuv420p"

// uneven has its last frames 5 times as far apart as the others.
const uneven = counting + ",settb=1/1000,setpts='if(lt(N,10),N*40,400+(N-10)*200)'"

// sweep is a rising tone, which sounds different backwards.
func sweep(seconds float64) string {
	return fmt.Sprintf("aevalsrc='0.5*sin(2*PI*(300+600*t)*t)':s=48000:d=%g", seconds)
}

// makeClip encodes a video source and, unless it is empty, a sound source.
// args come before the output.
func makeClip(t *testing.T, path, video, sound string, args ...string) {
	t.Helper()
	all := []string{"-copyts", "-f", "lavfi", "-i", video}
	if sound != "" {
		all = append(all, "-f", "lavfi", "-i", sound)
	}
	all = append(all, "-c:v", "libx264", "-preset", "ultrafast", "-crf", "10", "-c:a", "aac",
		"-fps_mode", "passthrough", "-enc_time_base:v", "1:1000")
	ffmpeg(t, append(append(all, args...), path)...)
}

// shown is what a player shows of a video track: when each frame starts, in
// seconds since the first, and which frame of counting it is.
type shown struct {
	times  []float64
	frames []int
}

func show(t *testing.T, path string) shown {
	t.Helper()
	var s shown
	out := tool(t, "ffprobe", "-select_streams", "V:0", "-show_entries", "frame=best_effort_timestamp_time",
		"-of", "default=nk=1:nw=1", path)
	for _, field := range strings.Fields(string(out)) {
		seconds, err := strconv.ParseFloat(field, 64)
		if err != nil {
			t.Fatal(err)
		}
		s.times = append(s.times, seconds)
	}
	for i := len(s.times) - 1; i >= 0; i-- {
		s.times[i] -= s.times[0]
	}
	pixels := tool(t, "ffmpeg", "-i", path, "-map", "0:V:0", "-fps_mode", "passthrough",
		"-vf", "crop=16:16:0:0,scale=1:1:flags=area,format=yuv420p,extractplanes=y", "-f", "rawvideo", "-")
	for _, luma := range pixels {
		s.frames = append(s.frames, int(math.Round((float64(luma)-20)/14)))
	}
	return s
}

// checkYoyo checks the picture: the input's frames in order, then in reverse,
// with the gaps between them mirrored.
func checkYoyo(t *testing.T, input, output string) {
	t.Helper()
	before, after := show(t, input), show(t, output)
	backwards := slices.Clone(before.frames)
	slices.Reverse(backwards)
	if want := slices.Concat(before.frames, backwards); !slices.Equal(after.frames, want) {
		t.Fatalf("%s shows frames %v, want %v", output, after.frames, want)
	}
	checkMirrored(t, output, before.times, after.times)
}

func checkMirrored(t *testing.T, output string, before, after []float64) {
	t.Helper()
	n := len(before)
	if len(after) != 2*n {
		t.Fatalf("%s has %d frames, want %d", output, len(after), 2*n)
	}
	turn := after[n]
	ends := append(slices.Clone(before[1:]), turn)
	for i := range n {
		// On the way back a frame starts where it ended, mirrored.
		if want, got := before[i], after[i]; math.Abs(got-want) > 0.0015 {
			t.Fatalf("%s: frame %d is shown at %.4fs, want %.4fs", output, i, got, want)
		}
		if want, got := 2*turn-ends[i], after[2*n-1-i]; math.Abs(got-want) > 0.0015 {
			t.Fatalf("%s: frame %d is shown again at %.4fs, want %.4fs", output, i, got, want)
		}
	}
}

// samples decodes the sound of an input, given as arguments for FFmpeg, as
// mono at 48 kHz.
func samples(t *testing.T, input ...string) []float64 {
	t.Helper()
	raw := tool(t, "ffmpeg", append(input, "-map", "0:a:0", "-ac", "1", "-ar", "48000", "-f", "s16le", "-")...)
	values := make([]float64, len(raw)/2)
	for i := range values {
		values[i] = float64(int16(binary.LittleEndian.Uint16(raw[2*i:])))
	}
	return values
}

// similarity is 1 for the same waveform, and around 0 for unrelated ones.
func similarity(a, b []float64) float64 {
	var ab, aa, bb float64
	for i := range min(len(a), len(b)) {
		ab, aa, bb = ab+a[i]*b[i], aa+a[i]*a[i], bb+b[i]*b[i]
	}
	return ab / math.Sqrt(aa*bb)
}

func loudness(values []float64) float64 {
	sum := 0.0
	for _, v := range values {
		sum += v * v
	}
	return math.Sqrt(sum / float64(len(values)))
}

func runYoyo(t *testing.T, inputs ...string) ([]ffflow.Result, error) {
	t.Helper()
	plan, err := ffflow.PlanYoyo(ffflow.YoyoOptions{Batch: ffflow.Batch{Inputs: inputs}})
	if err != nil {
		t.Fatal(err)
	}
	results, err := plan.Run(t.Context(), nil)
	checkNoTemporaryFiles(t)
	return results, err
}

// trackSeconds gives the length of the only track of a kind.
func trackSeconds(t *testing.T, path, kind string) float64 {
	t.Helper()
	out := tool(t, "ffprobe", "-select_streams", kind, "-show_entries", "stream=duration", "-of", "default=nk=1:nw=1", path)
	seconds, err := strconv.ParseFloat(strings.TrimSpace(string(out)), 64)
	if err != nil {
		t.Fatal(err)
	}
	return seconds
}

func TestRunYoyo(t *testing.T) {
	mediaFolder(t)
	const rate = 48000
	for _, tt := range []struct {
		name  string
		video string
		sound string
		args  []string
		// The length of each direction, and where the sound is in the first.
		length, from, to float64
	}{
		{name: "even.mp4", video: counting, sound: sweep(0.6), length: 0.6, to: 0.6},
		{name: "uneven.mov", video: uneven, sound: sweep(1.24), length: 1.24, to: 1.24},
		{name: "uneven.mkv", video: uneven, sound: sweep(1.24), length: 1.24, to: 1.24},
		{name: "longer.mp4", video: counting, sound: sweep(1.5), length: 0.6, to: 0.6},
		{name: "shorter.mp4", video: counting, sound: sweep(0.3), length: 0.6, to: 0.3},
		{name: "later.mkv", video: counting, sound: sweep(0.4) + ",asetpts=PTS+0.2/TB", length: 0.6, from: 0.2, to: 0.6},
		{name: "earlier.mkv", video: counting + ",setpts=PTS+0.2/TB", sound: sweep(0.8), length: 0.6, to: 0.6},
		{name: "silent.mp4", video: counting, length: 0.6},
		{name: "odd.mkv", video: counting + ",format=yuv444p,crop=63:35", args: []string{"-pix_fmt", "yuv444p"}, length: 0.6},
	} {
		t.Run(tt.name, func(t *testing.T) {
			makeClip(t, tt.name, tt.video, tt.sound, tt.args...)
			results, err := runYoyo(t, tt.name)
			if err != nil {
				t.Fatal(err)
			}
			output := results[0].Output
			checkYoyo(t, tt.name, output)

			info := probe(t, output)
			want := []string{"h264"}
			if tt.sound != "" {
				want = append(want, "aac")
			}
			if !slices.Equal(info.codecs(), want) {
				t.Fatalf("it holds %q, want %q", info.codecs(), want)
			}
			// Within an audio frame.
			const audioFrame = 1024.0 / rate
			if got := trackSeconds(t, output, "v"); math.Abs(got-2*tt.length) > audioFrame {
				t.Errorf("the picture lasts %gs, want %gs", got, 2*tt.length)
			}
			if tt.sound == "" {
				return
			}
			if got := trackSeconds(t, output, "a"); math.Abs(got-2*tt.length) > audioFrame {
				t.Errorf("the sound lasts %gs, want %gs", got, 2*tt.length)
			}

			sound := samples(t, "-i", output)
			half := int(tt.length * rate)
			there, back := sound[:half], slices.Clone(sound[half:min(len(sound), 2*half)])
			back = append(back, make([]float64, half-len(back))...)
			slices.Reverse(back)
			if got := similarity(there, back); got < 0.98 {
				t.Errorf("the way back isn't the way there reversed: similarity %.3f", got)
			}
			from, to := int(tt.from*rate), int(tt.to*rate)
			// Not the clip's own sound: some versions of FFmpeg decode it from
			// Matroska with the encoder's padding in front.
			original := samples(t, "-f", "lavfi", "-i", tt.sound)
			if tt.name == "earlier.mkv" {
				original = original[rate/5:]
			}
			// Matroska rounds times to a millisecond.
			best := 0.0
			for shift := range rate / 1000 {
				best = max(best, similarity(there[from+shift:to], original), similarity(there[from:to], original[shift:]))
			}
			if best < 0.98 {
				t.Errorf("the sound isn't the input's: similarity %.3f", best)
			}
			const margin = 2 * 1024 // AAC smears a little sound around an edge.
			for _, quiet := range [][]float64{there[:max(from-margin, 0)], there[min(to+margin, half):]} {
				if len(quiet) > 0 && loudness(quiet) > 100 {
					t.Errorf("there is sound of loudness %.0f where there should be silence", loudness(quiet))
				}
			}
		})
	}
}

// Only the first video and audio tracks count, and an input without a video
// track fails alone.
func TestRunYoyoTracks(t *testing.T) {
	mediaFolder(t)
	makeClips(t)
	makeImage(t, "art.png", "blue", "64x64")
	ffmpeg(t, "-f", "lavfi", "-i", "sine=d=0.3", "-c:a", "aac", "audio.m4v")
	ffmpeg(t, "-i", "audio.m4v", "-i", "art.png", "-map", "0", "-map", "1", "-c", "copy",
		"-disposition:v", "attached_pic", "-f", "mp4", "cover.mp4")
	// The image comes before the video.
	makeClip(t, "src/plain.mp4", counting, "")
	ffmpeg(t, "-i", "art.png", "-i", "src/plain.mp4", "-map", "0", "-map", "1", "-c", "copy",
		"-disposition:v:0", "attached_pic", "both.mp4")

	if err := os.Rename("clip.webm", "vp8.webm"); err != nil {
		t.Fatal(err)
	}

	results, _ := runYoyo(t, "audio.m4v", "cover.mp4", "clip.mp4", "vp8.webm", "both.mp4")
	if got, want := statuses(results), "failed, failed, written, written, written"; got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
	// makeClips gives clip.mp4 a second audio track, a subtitle and a chapter.
	for output, want := range map[string][]string{
		"clip_yoyo.mp4": {"h264", "aac"}, "vp8_yoyo.mp4": {"h264", "aac"}, "both_yoyo.mp4": {"h264"},
	} {
		info := probe(t, output)
		if !slices.Equal(info.codecs(), want) || len(info.Chapters) != 0 {
			t.Errorf("%s holds %q and %d chapters, want %q and none", output, info.codecs(), len(info.Chapters), want)
		}
		if got := frames(t, output); got != 30 {
			t.Errorf("%s has %d frames, want 30", output, got)
		}
	}
	checkYoyo(t, "both.mp4", "both_yoyo.mp4")

	content, err := os.ReadFile("clip_yoyo.mp4")
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Index(content, []byte("moov")) > bytes.Index(content, []byte("mdat")) {
		t.Error("clip_yoyo.mp4 has its index after the media")
	}
}

// The timing of this many unevenly spaced frames doesn't fit in one argument
// on Linux.
func TestRunYoyoManyUnevenFrames(t *testing.T) {
	mediaFolder(t)
	makeClip(t, "a.mkv", "color=s=16x16:r=25:d=280,settb=1/1000,setpts=N*40+mod(N*N\\,17)", "")
	if _, err := runYoyo(t, "a.mkv"); err != nil {
		t.Fatal(err)
	}
	checkMirrored(t, "a_yoyo.mp4", show(t, "a.mkv").times, show(t, "a_yoyo.mp4").times)
}
