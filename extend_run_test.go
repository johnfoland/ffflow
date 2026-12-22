//go:build unix

package ffflow_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/johnfoland/ffflow"
)

func ffmpeg(t *testing.T, args ...string) {
	t.Helper()
	tool(t, "ffmpeg", args...)
}

// makeClips makes videos of 15 frames, with sound: clip.mp4 also has a second
// audio track, a subtitle lasting half a second and a chapter, and clip.mkv a
// subtitle.
func makeClips(t *testing.T) {
	t.Helper()
	write(t, "src/sub.srt", "1\n00:00:00,000 --> 00:00:00,500\nhi\n")
	write(t, "src/chapter.txt", ";FFMETADATA1\n[CHAPTER]\nTIMEBASE=1/1000\nSTART=0\nEND=300\ntitle=one\n")
	ffmpeg(t, "-f", "lavfi", "-i", "testsrc=d=0.6:s=64x64:r=25", "-f", "lavfi", "-i", "sine=d=0.6",
		"-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac", "src/base.mp4")
	ffmpeg(t, "-i", "src/base.mp4", "-i", "src/sub.srt", "-i", "src/chapter.txt", "-map", "0", "-map", "0:a", "-map", "1",
		"-map_chapters", "2", "-c", "copy", "-c:s", "mov_text", "clip.mp4")
	ffmpeg(t, "-i", "src/base.mp4", "-i", "src/sub.srt", "-map", "0", "-map", "1", "-c", "copy", "-c:s", "srt", "clip.mkv")
	ffmpeg(t, "-i", "src/base.mp4", "-c", "copy", "clip.mov")
	ffmpeg(t, "-i", "src/base.mp4", "-c:v", "libvpx", "-c:a", "libopus", "clip.webm")
}

type probed struct {
	Streams []struct {
		Codec       string `json:"codec_name"`
		Type        string `json:"codec_type"`
		Disposition struct {
			AttachedPic int `json:"attached_pic"`
		}
		Tags struct{ Filename string }
	}
	Chapters []struct{}
	Format   struct{ Duration string }
}

func probe(t *testing.T, path string) probed {
	t.Helper()
	var info probed
	out := tool(t, "ffprobe", "-show_streams", "-show_chapters", "-show_format", "-of", "json", "file:"+path)
	if err := json.Unmarshal(out, &info); err != nil {
		t.Fatal(err)
	}
	return info
}

func (p probed) codecs() []string {
	var names []string
	for _, s := range p.Streams {
		if s.Type != "data" {
			names = append(names, s.Codec)
		}
	}
	return names
}

func (p probed) seconds() float64 {
	seconds, _ := strconv.ParseFloat(p.Format.Duration, 64)
	return seconds
}

// frames counts the frames a file shows, by decoding it.
func frames(t *testing.T, path string) int {
	t.Helper()
	out := tool(t, "ffprobe", "-count_frames", "-select_streams", "v:0",
		"-show_entries", "stream=nb_read_frames", "-of", "default=nk=1:nw=1", "file:"+path)
	count, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil {
		t.Fatal(err)
	}
	return count
}

func runExtend(t *testing.T, opts ffflow.ExtendOptions, inputs ...string) ([]ffflow.Result, error) {
	t.Helper()
	opts.Inputs = inputs
	plan, err := ffflow.PlanExtend(opts)
	if err != nil {
		t.Fatal(err)
	}
	results, err := plan.Run(t.Context(), nil)
	checkNoTemporaryFiles(t)
	return results, err
}

func TestRunExtendPlays(t *testing.T) {
	mediaFolder(t)
	makeClips(t)
	for _, tt := range []struct {
		opts   ffflow.ExtendOptions
		suffix string
		plays  int
	}{
		{ffflow.ExtendOptions{Times: 3}, "_3x", 3},
		{ffflow.ExtendOptions{Times: 8}, "_8x", 8},
		{ffflow.ExtendOptions{Doublings: 3, Batch: ffflow.Batch{Overwrite: true}}, "_8x", 8},
	} {
		results, err := runExtend(t, tt.opts, ".")
		if got := statuses(results); err != nil || got != "written, written, written, written" {
			t.Fatalf("got %s and error %v", got, err)
		}
		for _, ext := range []string{".mp4", ".mkv", ".mov", ".webm"} {
			output := "clip" + tt.suffix + ext
			if got, want := frames(t, output), 15*tt.plays; got != want {
				t.Errorf("%s has %d frames, want %d", output, got, want)
			}
			before, after := probe(t, "clip"+ext), probe(t, output)
			if !slices.Equal(before.codecs(), after.codecs()) {
				t.Errorf("%s holds %q, want %q", output, after.codecs(), before.codecs())
			}
			if len(after.Chapters) != 0 {
				t.Errorf("%s has chapters", output)
			}
		}
	}
}

func TestRunExtendTarget(t *testing.T) {
	mediaFolder(t)
	makeClips(t)
	// This subtitle would run on for seconds after the cut.
	write(t, "src/long.srt", "1\n00:00:00,200 --> 00:00:09,000\nhi\n")
	ffmpeg(t, "-f", "lavfi", "-i", "testsrc=d=9:s=64x64:r=25", "-i", "src/long.srt", "-map", "0", "-map", "1",
		"-c:v", "libx264", "-c:s", "srt", "long.mkv")
	// A recording that doesn't state its length.
	live := tool(t, "ffmpeg", "-i", "clip.webm", "-c", "copy", "-f", "webm", "-live", "1", "-")
	write(t, "live.webm", string(live))
	for _, tt := range []struct {
		target time.Duration
		inputs []string
	}{
		{1500 * time.Millisecond, []string{"clip.mp4", "clip.mkv", "clip.mov", "clip.webm", "live.webm"}},
		{10 * time.Second, []string{"clip.mp4", "long.mkv"}},
	} {
		results, err := runExtend(t, ffflow.ExtendOptions{Duration: tt.target}, tt.inputs...)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range results {
			if got := probe(t, r.Output).seconds(); math.Abs(got-tt.target.Seconds()) > 0.4 {
				t.Errorf("%s lasts %gs, want %s", r.Output, got, tt.target)
			}
		}
	}
}

func TestRunExtendTargetTooShort(t *testing.T) {
	mediaFolder(t)
	ffmpeg(t, "-f", "lavfi", "-i", "testsrc=d=1:s=64x64:r=25", "-c:v", "libx264", "equal.mp4")
	ffmpeg(t, "-f", "lavfi", "-i", "testsrc=d=2:s=64x64:r=25", "-c:v", "libx264", "longer.mp4")
	ffmpeg(t, "-f", "lavfi", "-i", "testsrc=d=0.4:s=64x64:r=25", "-c:v", "libx264", "shorter.mp4")
	results, err := runExtend(t, ffflow.ExtendOptions{Duration: time.Second}, ".")
	if got := statuses(results); got != "failed, failed, written" {
		t.Errorf("got %s", got)
	}
	if failure := (*ffflow.FileError)(nil); !errors.As(err, &failure) {
		t.Errorf("got error %v, want a FileError", err)
	}
}

func TestRunExtendNotes(t *testing.T) {
	mediaFolder(t)
	makeClips(t)
	// FFmpeg makes a new timecode track, so nothing is lost.
	ffmpeg(t, "-i", "src/base.mp4", "-timecode", "01:00:00:00", "-c", "copy", "timecode.mov")
	// Relabeled, the timecode track passes for a camera's telemetry.
	content, err := os.ReadFile("timecode.mov")
	if err != nil {
		t.Fatal(err)
	}
	content = bytes.Replace(content, []byte("mhlrtmcd"), []byte("mhlrmeta"), 1)
	i := bytes.LastIndex(content, []byte("tmcd"))
	copy(content[i:], "gpmd")
	write(t, "camera.mov", string(content))

	results, err := runExtend(t, ffflow.ExtendOptions{Times: 2}, "camera.mov", "clip.mkv", "clip.mp4", "timecode.mov")
	if err != nil {
		t.Fatal(err)
	}
	var notes []string
	for _, r := range results {
		notes = append(notes, r.Note)
	}
	if want := []string{"left out 1 data track", "", "left out chapters", ""}; !slices.Equal(notes, want) {
		t.Errorf("got notes %q, want %q", notes, want)
	}
}

// Attached files and images stay what they are.
func TestRunExtendAttachments(t *testing.T) {
	mediaFolder(t)
	makeClips(t)
	makeImage(t, "art.png", "blue", "32x32")
	write(t, "font.ttf", "not really a font")
	ffmpeg(t, "-i", "src/base.mp4", "-attach", "art.png", "-attach", "font.ttf",
		"-metadata:s:t:0", "mimetype=image/png", "-metadata:s:t:1", "mimetype=application/x-truetype-font",
		"-c", "copy", "a.mkv")
	ffmpeg(t, "-i", "src/base.mp4", "-i", "art.png", "-map", "0", "-map", "1", "-c", "copy",
		"-disposition:v:1", "attached_pic", "a.mp4")
	for _, opts := range []ffflow.ExtendOptions{{Times: 3}, {Duration: 2 * time.Second}} {
		results, err := runExtend(t, opts, "a.mkv", "a.mp4")
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range results {
			var images, fonts, videos int
			for _, s := range probe(t, r.Output).Streams {
				switch {
				case s.Disposition.AttachedPic == 1:
					images++
				case s.Type == "video":
					videos++
				case s.Type == "attachment" && s.Tags.Filename == "font.ttf":
					fonts++
				}
			}
			wantFonts := 0
			if r.Input == "a.mkv" {
				wantFonts = 1
			}
			if images != 1 || videos != 1 || fonts != wantFonts {
				t.Errorf("%s has %d images, %d videos and %d fonts", r.Output, images, videos, fonts)
			}
		}
	}
}

func TestRunExtendFailures(t *testing.T) {
	mediaFolder(t)
	makeClips(t)
	write(t, "corrupt.mp4", "not a video")
	// The cut isn't at a keyframe, so the frames before it are kept, hidden.
	ffmpeg(t, "-ss", "0.2", "-i", "src/base.mp4", "-c", "copy", "trimmed.mp4")
	// A WebM file can't hold attachments. FFmpeg would drop this one.
	makeImage(t, "art.png", "blue", "32x32")
	ffmpeg(t, "-i", "clip.webm", "-attach", "art.png", "-metadata:s:t", "mimetype=image/png",
		"-c", "copy", "-f", "matroska", "image.webm")
	results, _ := runExtend(t, ffflow.ExtendOptions{Times: 2}, "corrupt.mp4", "trimmed.mp4", "image.webm", "clip.mp4")
	if got := statuses(results); got != "failed, failed, failed, written" {
		t.Errorf("got %s:\n%s", got, fmt.Sprint(results))
	}
}
