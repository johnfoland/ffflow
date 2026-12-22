//go:build unix

package ffflow_test

import (
	"bytes"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/johnfoland/ffflow"
)

func runMute(t *testing.T, inputs ...string) ([]ffflow.Result, error) {
	t.Helper()
	plan, err := ffflow.PlanMute(ffflow.MuteOptions{Batch: ffflow.Batch{Inputs: inputs}})
	if err != nil {
		t.Fatal(err)
	}
	results, err := plan.Run(t.Context(), nil)
	checkNoTemporaryFiles(t)
	return results, err
}

// samePicture reports whether two files hold the same packets in their first
// video track, shown at the same times. Older versions of
// FFmpeg move a file that starts a few milliseconds before 0, as one with Opus
// sound does, to start at 0.
func samePicture(t *testing.T, a, b string) bool {
	t.Helper()
	packets := func(path string) [][]string {
		var list [][]string
		for line := range strings.Lines(string(tool(t, "ffprobe", "-select_streams", "v:0",
			"-show_entries", "packet=pts_time,data_hash", "-show_data_hash", "md5", "-of", "csv=p=0", "file:"+path))) {
			list = append(list, strings.Split(strings.TrimSpace(line), ","))
		}
		return list
	}
	return slices.EqualFunc(packets(a), packets(b), func(a, b []string) bool {
		timeA, errA := strconv.ParseFloat(a[0], 64)
		timeB, errB := strconv.ParseFloat(b[0], 64)
		return errA == nil && errB == nil && math.Abs(timeA-timeB) <= 0.01 && slices.Equal(a[1:], b[1:])
	})
}

func TestRunMute(t *testing.T) {
	mediaFolder(t)
	makeClips(t)
	// The picture starts after the sound, and must still do so without it.
	ffmpeg(t, "-itsoffset", "0.4", "-i", "src/base.mp4", "-i", "src/base.mp4", "-map", "0:v", "-map", "1:a",
		"-c", "copy", "late.mp4")
	// Its cut isn't at a keyframe, so the frames before it are kept, hidden.
	ffmpeg(t, "-ss", "0.2", "-i", "src/base.mp4", "-c", "copy", "trimmed.mp4")
	for output, codecs := range map[string][]string{
		"clip_mute.mp4":    {"h264", "mov_text"},
		"clip_mute.mkv":    {"h264", "subrip"},
		"clip_mute.mov":    {"h264"},
		"clip_mute.webm":   {"vp8"},
		"late_mute.mp4":    {"h264"},
		"trimmed_mute.mp4": {"h264"},
	} {
		input := strings.Replace(output, "_mute", "", 1)
		results, err := runMute(t, input)
		if err != nil {
			t.Fatal(err)
		}
		if results[0].Output != output || results[0].Note != "" {
			t.Errorf("got %+v, want %s without a note", results[0], output)
		}
		before, after := probe(t, input), probe(t, output)
		if got := after.codecs(); !slices.Equal(got, codecs) {
			t.Errorf("%s holds %q, want %q", output, got, codecs)
		}
		if len(after.Chapters) != len(before.Chapters) {
			t.Errorf("%s has %d chapters, want %d", output, len(after.Chapters), len(before.Chapters))
		}
		if !samePicture(t, input, output) {
			t.Errorf("the picture of %s was not copied unchanged", output)
		}
	}
}

func TestRunMuteNotes(t *testing.T) {
	mediaFolder(t)
	makeClips(t)
	ffmpeg(t, "-i", "src/base.mp4", "-an", "-c", "copy", "silent.mp4")
	// FFmpeg can't write both the timecode and working chapters.
	ffmpeg(t, "-i", "src/base.mp4", "-i", "src/chapter.txt", "-map_chapters", "1", "-timecode", "01:00:00:00",
		"-c", "copy", "both.mov")

	results, err := runMute(t, "silent.mp4", "both.mov")
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{"there was no audio", "left out 1 data track"} {
		if results[i].Note != want {
			t.Errorf("%s has the note %q, want %q", results[i].Output, results[i].Note, want)
		}
	}
	// ffprobe also finds chapters that Apple's players wouldn't, which need
	// this reference to the chapter track.
	content, err := os.ReadFile("both_mute.mov")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(content, []byte("chap")) {
		t.Error("both_mute.mov has no reference to its chapters")
	}
}

// Attached images stay what they are, and don't count as video.
func TestRunMuteAttachedImages(t *testing.T) {
	mediaFolder(t)
	makeClips(t)
	makeImage(t, "art.png", "blue", "32x32")
	ffmpeg(t, "-i", "src/base.mp4", "-attach", "art.png", "-metadata:s:t:0", "mimetype=image/png",
		"-c", "copy", "a.mkv")
	ffmpeg(t, "-i", "src/base.mp4", "-i", "art.png", "-map", "0", "-map", "1", "-c", "copy",
		"-disposition:v:1", "attached_pic", "a.mp4")
	ffmpeg(t, "-i", "src/base.mp4", "-i", "art.png", "-map", "0:a", "-map", "1", "-c", "copy",
		"-disposition:v", "attached_pic", "song.mp4")
	// A WebM file can't hold attachments. FFmpeg would drop this one.
	ffmpeg(t, "-i", "clip.webm", "-attach", "art.png", "-metadata:s:t", "mimetype=image/png",
		"-c", "copy", "-f", "matroska", "image.webm")

	results, _ := runMute(t, "song.mp4", "image.webm", "a.mkv", "a.mp4")
	if got := statuses(results); got != "failed, failed, written, written" {
		t.Fatalf("got %s: %v", got, results)
	}
	for _, output := range []string{"a_mute.mkv", "a_mute.mp4"} {
		var attached []int
		for _, s := range probe(t, output).Streams {
			attached = append(attached, s.Disposition.AttachedPic)
		}
		if !slices.Equal(attached, []int{0, 1}) {
			t.Errorf("%s should have a video and an attached image, and has %v", output, attached)
		}
	}
}
