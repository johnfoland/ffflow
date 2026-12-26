//go:build unix

package ffflow_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/johnfoland/ffflow"
)

// mediaFolder makes a new temporary folder the current one, for a test that
// runs FFmpeg.
func mediaFolder(t *testing.T) {
	t.Helper()
	for _, tool := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(tool); err != nil {
			if os.Getenv("CI") != "" {
				t.Fatal(err)
			}
			t.Skip(err)
		}
	}
	t.Chdir(t.TempDir())
}

func tool(t *testing.T, name string, args ...string) []byte {
	t.Helper()
	cmd := exec.Command(name, append([]string{"-v", "error"}, args...)...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("%s %q: %v\n%s", name, args, err, &stderr)
	}
	return out
}

func makeMP3(t *testing.T, path string, seconds float64) {
	t.Helper()
	tool(t, "ffmpeg", "-f", "lavfi", "-i", fmt.Sprintf("sine=duration=%g", seconds),
		"-c:a", "libmp3lame", "file:"+path)
}

func makeImage(t *testing.T, path, color, size string) {
	t.Helper()
	tool(t, "ffmpeg", "-f", "lavfi", "-i", "color=c="+color+":s="+size,
		"-frames:v", "1", "-update", "1", "-c:v", "png", "-f", "image2pipe", "file:"+path)
}

func planCover(t *testing.T, image string, batch ffflow.Batch) *ffflow.Plan {
	t.Helper()
	plan, err := ffflow.PlanCover(ffflow.CoverOptions{Image: image, Batch: batch})
	if err != nil {
		t.Fatal(err)
	}
	return plan
}

func statuses(results []ffflow.Result) string {
	var words []string
	for _, r := range results {
		words = append(words, r.Status.String())
	}
	return strings.Join(words, ", ")
}

func checkContent(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Errorf("%q changed: it holds %d bytes, want %q", path, len(got), want)
	}
}

func checkNoTemporaryFiles(t *testing.T) {
	t.Helper()
	for _, path := range tree(t) {
		if strings.Contains(path, ".ffflow-") {
			t.Errorf("%q was left behind", path)
		}
	}
}

// decodeMono returns the samples of a file's first audio track, mixed to one
// channel.
func decodeMono(t *testing.T, path string, rate int) []float64 {
	t.Helper()
	raw := tool(t, "ffmpeg", "-i", "file:"+path, "-map", "0:a:0",
		"-ac", "1", "-ar", strconv.Itoa(rate), "-f", "s16le", "-")
	samples := make([]float64, len(raw)/2)
	for i := range samples {
		samples[i] = float64(int16(binary.LittleEndian.Uint16(raw[2*i:])))
	}
	return samples
}

// checkCover checks a video made from a square blue image.
func checkCover(t *testing.T, input, output string) {
	t.Helper()
	var info struct {
		Streams []struct {
			Codec    string `json:"codec_name"`
			Width    int
			Height   int
			Duration string
		}
	}
	probed := tool(t, "ffprobe", "-show_entries", "stream=codec_name,width,height,duration",
		"-of", "json", "file:"+output)
	if err := json.Unmarshal(probed, &info); err != nil {
		t.Fatal(err)
	}
	if len(info.Streams) != 2 {
		t.Fatalf("%q has %d streams, want 2", output, len(info.Streams))
	}
	video, audio := info.Streams[0], info.Streams[1]
	if video.Codec != "h264" || video.Width != 1920 || video.Height != 1080 {
		t.Errorf("%q has %s video of %d×%d", output, video.Codec, video.Width, video.Height)
	}
	videoLength, _ := strconv.ParseFloat(video.Duration, 64)
	audioLength, _ := strconv.ParseFloat(audio.Duration, 64)
	// The picture may stay a few frames longer, but not end first.
	if extra := videoLength - audioLength; audioLength == 0 || extra < -0.001 || extra > 0.25 {
		t.Errorf("%q has %gs of video for %gs of audio", output, videoLength, audioLength)
	}

	if audio.Codec != "aac" {
		t.Errorf("%q has %s audio, want aac", output, audio.Codec)
	}
	const rate = 48000
	source, result := decodeMono(t, input, rate), decodeMono(t, output, rate)
	if length := float64(len(source)) / rate; math.Abs(audioLength-length) > 0.001 || len(result) < len(source) {
		t.Errorf("%q gives its audio as %gs long and holds %d samples; the MP3 has %gs and %d samples",
			output, audioLength, len(result), length, len(source))
	}
	// Compared sample by sample, sound that is shifted differs a lot.
	var signal, difference float64
	for i := range min(len(source), len(result)) {
		signal += source[i] * source[i]
		difference += (source[i] - result[i]) * (source[i] - result[i])
	}
	if signal == 0 || difference > signal/10 {
		t.Errorf("the audio of %q is not that of the MP3, or is shifted", output)
	}

	content, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	if index, media := bytes.Index(content, []byte("moov")), bytes.Index(content, []byte("mdat")); index > media {
		t.Errorf("%q has its index after the media", output)
	}

	// The square is 1080 wide, so it spans x from 420 to 1500.
	frame := tool(t, "ffmpeg", "-i", "file:"+output, "-frames:v", "1", "-pix_fmt", "rgb24", "-f", "rawvideo", "-")
	for _, point := range []struct {
		x, y int
		blue bool
	}{
		{410, 540, false},
		{1510, 540, false},
		{430, 10, true},
		{1490, 1070, true},
		{960, 540, true},
	} {
		pixel := frame[3*(1920*point.y+point.x):][:3]
		isBlue := pixel[0] < 30 && pixel[1] < 30 && pixel[2] > 225
		isBlack := pixel[0] < 30 && pixel[1] < 30 && pixel[2] < 30
		if point.blue && !isBlue || !point.blue && !isBlack {
			t.Errorf("%q has color %v at %d,%d; want blue: %t", output, pixel, point.x, point.y, point.blue)
		}
	}
}

func TestRunCover(t *testing.T) {
	mediaFolder(t)
	names := []string{
		"-dash.mp3", "it's \"a\"\nb.mp3", "c%d.mp3", "x:y.mp3",
	}
	for _, name := range names {
		makeMP3(t, name, 0.5)
	}
	write(t, "corrupt.mp3", "not audio")
	makeImage(t, "c0.png", "red", "64x64")
	makeImage(t, "c%d.png", "blue", "64x64")
	if err := os.Mkdir("100%d", 0o755); err != nil {
		t.Fatal(err)
	}
	artwork := "100%d/artwork.mp3"
	tool(t, "ffmpeg", "-i", "file:x:y.mp3", "-i", "c0.png", "-map", "0", "-map", "1", "-c:a", "copy",
		"-disposition:v", "attached_pic", "file:"+artwork)

	inputs := slices.Concat(names[:1], []string{"corrupt.mp3"}, names[1:], []string{"100%d"})
	plan := planCover(t, "c%d.png", ffflow.Batch{Inputs: inputs})
	var reported []ffflow.Result
	results, err := plan.Run(t.Context(), func(p ffflow.Progress) {
		if p.Index != len(reported) || p.Total != len(inputs) {
			t.Errorf("got a report on file %d of %d after %d results", p.Index, p.Total, len(reported))
		}
		if p.Result != nil {
			reported = append(reported, *p.Result)
		}
	})

	if got, want := statuses(results), "written, failed, written, written, written, written"; got != want {
		t.Errorf("got %s; want %s\n%v", got, want, err)
	}
	if !slices.Equal(reported, results) {
		t.Errorf("reported %v, returned %v", reported, results)
	}
	var failure *ffflow.FileError
	if !errors.As(err, &failure) {
		t.Fatalf("got error %v, want a FileError", err)
	}
	if failure.Input != "corrupt.mp3" || failure.Diagnostics == "" {
		t.Errorf("got failure %#v, want corrupt.mp3 with diagnostics", failure)
	}
	for _, input := range append(names, artwork) {
		checkCover(t, input, strings.TrimSuffix(input, ".mp3")+".mp4")
	}
	checkNoTemporaryFiles(t)

	results, err = planCover(t, "c%d.png", ffflow.Batch{Inputs: names}).Run(t.Context(), nil)
	if got := statuses(results); got != "skipped, skipped, skipped, skipped" || err != nil {
		t.Errorf("running again: got %s and error %v", got, err)
	}
}

// Files change between planning and running, and during the run.
func TestRunCoverKeepsFiles(t *testing.T) {
	const old = "something else"
	tests := []struct {
		name      string
		overwrite bool
		change    func(t *testing.T)
		// What happens when the change is made before the run, and during it.
		before, during string
	}{
		{
			name:   "a new file",
			change: func(t *testing.T) { write(t, "a.mp4", old) },
			before: "skipped", during: "failed",
		},
		{
			name:      "a symlink to the input",
			overwrite: true,
			change:    func(t *testing.T) { link(t, os.Symlink, "a.mp3", "a.mp4") },
			before:    "refused", during: "failed",
		},
		{
			name:      "a hard link to the image",
			overwrite: true,
			change:    func(t *testing.T) { link(t, os.Link, "art.png", "a.mp4") },
			before:    "refused", during: "failed",
		},
	}
	for _, tt := range tests {
		for _, when := range []string{"before", "during"} {
			t.Run(tt.name+" "+when, func(t *testing.T) {
				mediaFolder(t)
				makeMP3(t, "a.mp3", 0.2)
				makeImage(t, "art.png", "blue", "64x64")
				plan := planCover(t, "art.png", ffflow.Batch{Inputs: []string{"a.mp3"}, Overwrite: tt.overwrite})

				want, changed := tt.during, false
				if when == "before" {
					want, changed = tt.before, true
					tt.change(t)
				}
				var contents []string
				for _, path := range []string{"a.mp3", "art.png"} {
					content, err := os.ReadFile(path)
					if err != nil {
						t.Fatal(err)
					}
					contents = append(contents, string(content))
				}
				results, err := plan.Run(t.Context(), func(p ffflow.Progress) {
					if p.Fraction > 0 && !changed {
						changed = true
						tt.change(t)
					}
				})

				got := statuses(results)
				if refused := (*ffflow.RefusedError)(nil); errors.As(err, &refused) {
					got = "refused"
				}
				if got != want || !changed {
					t.Errorf("got %s, want %s (error: %v)", got, want, err)
				}
				if !tt.overwrite {
					checkContent(t, "a.mp4", old)
					if want == "failed" && !errors.Is(err, fs.ErrExist) {
						t.Errorf("got error %v, want fs.ErrExist", err)
					}
				}
				checkContent(t, "a.mp3", contents[0])
				checkContent(t, "art.png", contents[1])
				checkNoTemporaryFiles(t)
			})
		}
	}
}

func TestRunCoverOverwrites(t *testing.T) {
	mediaFolder(t)
	makeMP3(t, "a.mp3", 0.5)
	write(t, "b.mp3", "not audio")
	write(t, "a.mp4", "old")
	write(t, "b.mp4", "old")
	makeImage(t, "art.png", "blue", "64x64")
	plan := planCover(t, "art.png", ffflow.Batch{Inputs: []string{"."}, Overwrite: true})
	results, _ := plan.Run(t.Context(), nil)
	if got := statuses(results); got != "written, failed" {
		t.Errorf("got %s", got)
	}
	checkCover(t, "a.mp3", "a.mp4")
	checkContent(t, "b.mp4", "old")
	checkNoTemporaryFiles(t)
}

// Without a header that states it, FFprobe guesses the length of an MP3 from
// the bit rate at its start: too short when that is high, too long when low.
func TestRunCoverUnknownLength(t *testing.T) {
	mediaFolder(t)
	// The seed is fixed because how much AAC changes noise depends on it, and
	// comes close to what checkCover allows with some.
	const noise, tone = "anoisesrc=duration=3:amplitude=0.5:seed=1", "sine=duration=3"
	for name, parts := range map[string][2]string{"short.mp3": {noise, tone}, "long.mp3": {tone, noise}} {
		tool(t, "ffmpeg", "-f", "lavfi", "-i", parts[0], "-f", "lavfi", "-i", parts[1],
			"-filter_complex", "concat=v=0:a=1", "-c:a", "libmp3lame", "-q:a", "4", "-write_xing", "0", name)
		guess := strings.TrimSpace(string(tool(t, "ffprobe", "-show_entries", "format=duration", "-of", "csv=p=0", name)))
		if seconds, err := strconv.ParseFloat(guess, 64); err != nil || math.Abs(seconds-6) < 1 {
			t.Fatalf("FFprobe gives %q as the length of %s; the test needs a wrong one", guess, name)
		}
	}
	makeImage(t, "art.png", "blue", "64x64")
	if _, err := planCover(t, "art.png", ffflow.Batch{Inputs: []string{"."}}).Run(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	checkCover(t, "short.mp3", "short.mp4")
	checkCover(t, "long.mp3", "long.mp4")
}

// Only the first frame of an animated image is shown.
func TestRunCoverAnimatedImage(t *testing.T) {
	mediaFolder(t)
	for _, format := range []string{"gif", "apng"} {
		makeMP3(t, format+".mp3", 0.5)
		// Blue first, then two seconds of red.
		image := format + ".image"
		tool(t, "ffmpeg", "-f", "lavfi", "-i", "color=c=red:s=64x64:r=25:d=2,format=rgb24,"+
			"drawbox=color=blue:t=fill:enable='eq(n,0)'", "-f", format, image)
		if _, err := planCover(t, image, ffflow.Batch{Inputs: []string{format + ".mp3"}}).Run(t.Context(), nil); err != nil {
			t.Fatal(err)
		}
		checkCover(t, format+".mp3", format+".mp4")

		// One pixel of each frame.
		pixels := tool(t, "ffmpeg", "-i", format+".mp4", "-vf", "crop=2:2,scale=1:1,format=rgb24", "-f", "rawvideo", "-")
		for i, pixel := range slices.Collect(slices.Chunk(pixels, 3)) {
			if pixel[0] > 30 || pixel[1] > 30 || pixel[2] < 225 {
				t.Errorf("%s: frame %d has color %v, want the blue of the image's first frame", format, i, pixel)
				break
			}
		}
	}
}

// The MP4 standard has no MP3 audio below 16 kHz, but it has AAC (DEC-14).
func TestRunCoverLowSampleRate(t *testing.T) {
	mediaFolder(t)
	names := []string{"8000.mp3", "11025.mp3", "12000.mp3"}
	for _, name := range names {
		tool(t, "ffmpeg", "-f", "lavfi", "-i", "sine=duration=0.5", "-ac", "2",
			"-ar", strings.TrimSuffix(name, ".mp3"), "-c:a", "libmp3lame", name)
	}
	makeImage(t, "art.png", "blue", "64x64")
	if _, err := planCover(t, "art.png", ffflow.Batch{Inputs: names}).Run(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		checkCover(t, name, strings.TrimSuffix(name, ".mp3")+".mp4")
	}
	checkNoTemporaryFiles(t)
}

func TestRunCoverCancelled(t *testing.T) {
	mediaFolder(t)
	makeMP3(t, "1.mp3", 0.2)
	// Long enough to still be running when it is cancelled.
	tool(t, "ffmpeg", "-stream_loop", "5000", "-i", "1.mp3", "-c", "copy", "2.mp3")
	makeMP3(t, "3.mp3", 0.2)
	write(t, "2.mp4", "old")
	makeImage(t, "art.png", "blue", "64x64")

	// A stand-in for ffmpeg notes its process ID, then becomes ffmpeg.
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	script := fmt.Sprintf("#!/bin/sh\necho $$ > '%s/pid'\nexec '%s' \"$@\"\n", bin, ffmpeg)
	if err := os.WriteFile(filepath.Join(bin, "ffmpeg"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	plan := planCover(t, "art.png", ffflow.Batch{Inputs: []string{"."}, Overwrite: true})
	results, err := plan.Run(ctx, func(p ffflow.Progress) {
		if p.Index == 1 && p.Fraction > 0 {
			cancel()
		}
	})

	if got, want := statuses(results), "written, not attempted, not attempted"; got != want {
		t.Errorf("got %s; want %s", got, want)
	}
	if failure := (*ffflow.FileError)(nil); !errors.Is(err, context.Canceled) || errors.As(err, &failure) {
		t.Errorf("got error %v, want only context.Canceled", err)
	}
	checkContent(t, "2.mp4", "old")
	checkNoTemporaryFiles(t)
	content, err := os.ReadFile(filepath.Join(bin, "pid"))
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(content)))
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
		t.Errorf("ffmpeg (process %d) is still there: %v", pid, err)
	}
}

// The audio is measured before FFmpeg starts.
func TestRunCoverCancelledWhileMeasuring(t *testing.T) {
	mediaFolder(t)
	makeMP3(t, "a.mp3", 0.2)
	write(t, "a.mp4", "old")
	makeImage(t, "art.png", "blue", "64x64")

	// A stand-in for ffprobe passes its process ID through a named pipe when
	// it is to measure, then goes on until it is killed.
	ffprobe, err := exec.LookPath("ffprobe")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	started := filepath.Join(bin, "started")
	if err := syscall.Mkfifo(started, 0o600); err != nil {
		t.Fatal(err)
	}
	script := fmt.Sprintf("#!/bin/sh\ncase \"$*\" in *packet=*) echo $$ > '%s'; exec sleep 60;; esac\nexec '%s' \"$@\"\n",
		started, ffprobe)
	if err := os.WriteFile(filepath.Join(bin, "ffprobe"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	id := make(chan string, 1)
	go func() {
		content, _ := os.ReadFile(started)
		id <- strings.TrimSpace(string(content))
		cancel()
	}()
	plan := planCover(t, "art.png", ffflow.Batch{Inputs: []string{"a.mp3"}, Overwrite: true})
	results, err := plan.Run(ctx, nil)

	if got := statuses(results); got != "not attempted" {
		t.Fatalf("got %s and error %v; want not attempted", got, err)
	}
	if failure := (*ffflow.FileError)(nil); !errors.Is(err, context.Canceled) || errors.As(err, &failure) {
		t.Errorf("got error %v, want only context.Canceled", err)
	}
	checkContent(t, "a.mp4", "old")
	checkNoTemporaryFiles(t)
	pid, err := strconv.Atoi(<-id)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
		t.Errorf("ffprobe (process %d) is still there: %v", pid, err)
	}
}
