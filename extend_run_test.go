//go:build unix

package ffflow_test

import (
	"bytes"
	"cmp"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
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
	// Only the picture counts.
	ffmpeg(t, "-f", "lavfi", "-i", "testsrc=d=0.4:s=64x64:r=25", "-f", "lavfi", "-i", "sine=d=2",
		"-c:v", "libx264", "-c:a", "aac", "shorter.mp4")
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

// span is when a packet plays, in seconds.
type span struct{ start, end float64 }

func spans(t *testing.T, path, track string) []span {
	t.Helper()
	var list []span
	out := tool(t, "ffprobe", "-select_streams", track, "-show_entries", "packet=pts_time,duration_time,size",
		"-of", "compact=p=0:nk=1", "file:"+path)
	for line := range strings.Lines(string(out)) {
		var start, length float64
		var size int
		fields := strings.Split(strings.TrimSpace(line), "|")
		if len(fields) < 3 {
			continue
		}
		start, err := strconv.ParseFloat(fields[0], 64)
		if err != nil {
			t.Fatal(err)
		}
		length, _ = strconv.ParseFloat(fields[1], 64)
		size, _ = strconv.Atoi(fields[2])
		if track == "s" && size <= 2 {
			continue // It only ends the one before it.
		}
		list = append(list, span{start, start + length})
	}
	slices.SortFunc(list, func(a, b span) int { return cmp.Compare(a.start, b.start) })
	return list
}

// Each play lasts as long as the picture, whatever the other tracks do, and
// nothing adds up over many repeats (DEC-15).
func TestRunExtendFollowsPicture(t *testing.T) {
	mediaFolder(t)
	const plays = 30
	picture := func(length string, more string) []string {
		return []string{"-f", "lavfi", "-i", "testsrc=s=64x64:r=30000/1001:d=" + length + more}
	}
	sound := func(length string) []string {
		return []string{"-f", "lavfi", "-i", "sine=r=48000:d=" + length}
	}
	write(t, "sub.srt", "1\n00:00:00,200 --> 00:00:00,400\none\n\n2\n00:00:00,600 --> 00:00:03,000\ntwo\n\n"+
		"3\n00:00:04,000 --> 00:00:05,000\nthree\n")
	codecs := map[string][]string{
		".mp4":  {"-c:v", "libx264", "-c:a", "aac", "-c:s", "mov_text"},
		".mov":  {"-c:v", "libx264", "-c:a", "aac", "-c:s", "mov_text"},
		".mkv":  {"-c:v", "libx264", "-c:a", "aac", "-c:s", "srt"},
		".webm": {"-c:v", "libvpx", "-c:a", "libopus", "-c:s", "webvtt"},
	}
	for _, tt := range []struct {
		name   string
		input  []string
		length float64 // Of the picture.
		full   bool    // Whether there is sound for all of it.
		notes  []string
	}{
		{"even", slices.Concat(picture("1.001", ""), sound("1.001")), 1.001, true, nil},
		{
			"long", slices.Concat(picture("1.001", ""), sound("1.8"), []string{"-i", "sub.srt", "-map", "0", "-map", "1", "-map", "2"}),
			1.001, true,
			[]string{"sound", "subtitles"},
		},
		{"short", slices.Concat(picture("1.001", ""), sound("0.5")), 1.001, false, nil},
		{"late", slices.Concat([]string{"-itsoffset", "0.5"}, picture("1.001", ""), sound("1.6")), 1.001, true, []string{"sound"}},
		{
			"varying", slices.Concat(
				picture("0.6673333", ",setpts='(if(lt(N,6),N*4,N+18)+if(gte(N,15),6))*1001/30000/TB'"), sound("2")),
			44 * 1.001 / 30, true,
			[]string{"sound"},
		},
	} {
		for ext, options := range codecs {
			t.Run(tt.name+ext, func(t *testing.T) {
				t.Parallel()
				input := tt.name + ext
				ffmpeg(t, slices.Concat(tt.input, options, []string{"-pix_fmt", "yuv420p", "-fps_mode", "passthrough", input})...)
				plan, err := ffflow.PlanExtend(ffflow.ExtendOptions{Times: plays, Batch: ffflow.Batch{Inputs: []string{input}}})
				if err != nil {
					t.Fatal(err)
				}
				results, err := plan.Run(t.Context(), nil)
				if err != nil {
					t.Fatal(err)
				}
				output := results[0].Output
				for _, kind := range []string{"sound", "subtitles"} {
					if got := strings.Contains(results[0].Note, kind); got != slices.Contains(tt.notes, kind) {
						t.Errorf("%s: the note %q mentions %s: %t", output, results[0].Note, kind, got)
					}
				}

				before, after := spans(t, input, "v"), spans(t, output, "v")
				if len(after) != plays*len(before) {
					t.Fatalf("%s has %d frames, want %d", output, len(after), plays*len(before))
				}
				start := after[0].start
				for i, frame := range after {
					n := len(before)
					want := float64(i/n)*tt.length + before[i%n].start - before[0].start
					// A Matroska file rounds times to a millisecond, each play's too.
					if math.Abs(frame.start-start-want) > 0.0011*float64(i/n+1) {
						t.Errorf("%s shows frame %d at %.3fs, want %.3fs", output, i, frame.start-start, want)
						break
					}
				}

				end := start + plays*tt.length
				packets := spans(t, output, "a")
				const packet = 1024. / 48000
				if last := packets[len(packets)-1]; tt.full && math.Abs(last.end-end) > packet+0.0011*plays {
					t.Errorf("%s has sound until %.3fs and a picture until %.3fs", output, last.end, end)
				}
				for i := 1; tt.full && i < len(packets); i++ {
					got := packets[i].start - packets[i-1].start
					want := packet
					if ext == ".webm" { // The last one of a play can be shorter.
						want = packets[i-1].end - packets[i-1].start
					}
					if math.Abs(got-want) > 0.0021 {
						t.Errorf("%s has %.4fs between packets %d and %d of sound, want %.4fs", output, got, i-1, i, want)
						break
					}
				}

				if tt.name == "long" && ext != ".mov" {
					subtitles := spans(t, output, "s")
					if len(subtitles) != 2*plays {
						t.Fatalf("%s has %d subtitles, want %d", output, len(subtitles), 2*plays)
					}
					for i := 1; i < len(subtitles); i += 2 {
						if want := start + float64(i/2+1)*tt.length; math.Abs(subtitles[i].end-want) > 0.0011*float64(i/2+2) {
							t.Errorf("%s has a subtitle until %.3fs, want %.3fs", output, subtitles[i].end, want)
							break
						}
					}
				}
			})
		}
	}
}

// What a file says about itself and its tracks is kept, whatever its name.
func TestRunExtendMetadata(t *testing.T) {
	mediaFolder(t)
	makeClips(t)
	const name = "it's \"a\"\nb%d"
	for _, ext := range []string{".mp4", ".mkv"} {
		ffmpeg(t, "-i", "src/base.mp4", "-map", "0:v", "-map", "0:a", "-map", "0:a", "-c", "copy", "-metadata", "title=Clip",
			"-metadata:s:a:0", "language=fra", "-metadata:s:a:1", "language=deu",
			"-disposition:a:0", "0", "-disposition:a:1", "default+comment", "file:"+name+ext)
		if _, err := runExtend(t, ffflow.ExtendOptions{Times: 2}, name+ext); err != nil {
			t.Fatal(err)
		}
		describe := func(path string) string {
			return string(tool(t, "ffprobe", "-show_entries",
				"stream=codec_tag_string:stream_disposition=default,comment:stream_tags=language:format_tags=title",
				"-of", "compact", "file:"+path))
		}
		before, after := describe(name+ext), describe(name+"_2x"+ext)
		if before != after || !strings.Contains(before, "deu") {
			t.Errorf("%s: got %s\nwant %s", ext, after, before)
		}
	}
}

// trackSize adds up the sizes of a track's packets.
func trackSize(t *testing.T, path, track string) int {
	t.Helper()
	total := 0
	out := tool(t, "ffprobe", "-select_streams", track, "-show_entries", "packet=size", "-of", "default=nk=1:nw=1", "file:"+path)
	for _, field := range strings.Fields(string(out)) {
		size, err := strconv.Atoi(field)
		if err != nil {
			t.Fatal(err)
		}
		total += size
	}
	return total
}

// A MOV file only holds blocks of PCM sound, which FFmpeg can split into other
// packets than the input's, and it leaves empty packets out.
func TestRunExtendRegroupedPackets(t *testing.T) {
	mediaFolder(t)
	ffmpeg(t, "-f", "lavfi", "-i", "testsrc=s=64x64:r=30000/1001:d=4", "-f", "lavfi", "-i", "sine=r=48000:d=4.2",
		"-af", "asetnsamples=n=1601:p=0", "-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "pcm_s16le", "pcm.mov")
	// One frame gets the next one's data as well, which leaves that one empty.
	ffmpeg(t, "-i", "pcm.mov", "-t", "1", "-an", "-c:v", "mjpeg", "whole.mov")
	content, err := os.ReadFile("whole.mov")
	if err != nil {
		t.Fatal(err)
	}
	sizes := content[bytes.Index(content, []byte("stsz"))+16:]
	first, second := binary.BigEndian.Uint32(sizes[4*7:]), binary.BigEndian.Uint32(sizes[4*8:])
	binary.BigEndian.PutUint32(sizes[4*7:], 0)
	binary.BigEndian.PutUint32(sizes[4*8:], first+second)
	write(t, "empty.mov", string(content))

	// MP4 files hold these packets of E-AC-3 in pairs, and an odd one at the end
	// is lost.
	ffmpeg(t, "-f", "lavfi", "-i", "testsrc=s=64x64:r=25:d=1", "-f", "lavfi", "-i", "sine=r=48000:d=1.2", "-ac", "2",
		"-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "eac3", "-b:a", "2000k", "pairs.mp4")

	const plays = 5
	results, _ := runExtend(t, ffflow.ExtendOptions{Times: plays}, "pcm.mov", "empty.mov", "pairs.mp4")
	for _, r := range results {
		if r.Err != nil {
			t.Error(r.Err)
			continue
		}
		if got, want := trackSize(t, r.Output, "v"), plays*trackSize(t, r.Input, "v"); got != want {
			t.Errorf("%s has %d bytes of video, want %d", r.Output, got, want)
		}
	}
	if t.Failed() {
		return
	}
	// 120 frames, and 2 bytes for each sample of sound.
	const packet = 1601. / 48000
	if got, want := float64(trackSize(t, results[0].Output, "a"))/2/48000, plays*120*1.001/30; math.Abs(got-want) > packet {
		t.Errorf("there is %.3fs of sound, want %.3fs", got, want)
	}
}

// Without a video track, the first audio track is what repeats, wherever it is
// in the file. A file with only subtitles repeats those as they are.
func TestRunExtendWithoutVideo(t *testing.T) {
	mediaFolder(t)
	write(t, "sub.srt", "1\n00:00:00,200 --> 00:00:00,900\none\n\n2\n00:00:00,400 --> 00:00:00,600\ntwo\n")
	for ext, codec := range map[string]string{".mkv": "srt", ".mp4": "mov_text"} {
		ffmpeg(t, "-i", "sub.srt", "-f", "lavfi", "-i", "sine=r=48000:d=2", "-map", "0", "-map", "1",
			"-c:s", codec, "-c:a", "aac", "sound"+ext)
	}
	ffmpeg(t, "-i", "sub.srt", "-c:s", "srt", "subtitles.mkv")
	results, err := runExtend(t, ffflow.ExtendOptions{Times: 3}, "sound.mkv", "sound.mp4", "subtitles.mkv")
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range results[:2] {
		packets := spans(t, r.Output, "a")
		if got := packets[len(packets)-1].end - packets[0].start; math.Abs(got-6) > 0.1 {
			t.Errorf("%s has %.3fs of sound, want 6s", r.Output, got)
		}
	}
	want := []span{{0.2, 0.9}, {0.4, 0.6}, {0.9, 1.6}, {1.1, 1.3}, {1.6, 2.3}, {1.8, 2.0}}
	got := spans(t, results[2].Output, "s")
	if !slices.EqualFunc(got, want, func(a, b span) bool {
		return math.Abs(a.start-b.start) < 0.002 && math.Abs(a.end-b.end) < 0.002
	}) {
		t.Errorf("got subtitles at %v, want %v", got, want)
	}
}

// Nothing adds up when a file rounds its length to a millisecond, or counts time
// in few ticks a second, which FFmpeg 5.1 has filters count in others.
func TestRunExtendExactLength(t *testing.T) {
	mediaFolder(t)
	// This has 42 frames, and says that it lasts 1.401 s.
	ffmpeg(t, "-f", "lavfi", "-i", "testsrc=s=64x64:r=30000/1001", "-frames:v", "42", "-bf", "2",
		"-c:v", "libx264", "-pix_fmt", "yuv420p", "rounded.mp4")
	ffmpeg(t, "-f", "lavfi", "-i", "testsrc=s=64x64:r=30", "-frames:v", "42",
		"-c:v", "libx264", "-pix_fmt", "yuv420p", "-video_track_timescale", "600", "ticks.mov")
	const plays = 30
	results, err := runExtend(t, ffflow.ExtendOptions{Times: plays}, "rounded.mp4", "ticks.mov")
	if err != nil {
		t.Fatal(err)
	}
	for i, length := range []float64{42 * 1.001 / 30, 1.4} {
		frames := spans(t, results[i].Output, "v")
		if len(frames) != 42*plays {
			t.Fatalf("%s has %d frames, want %d", results[i].Output, len(frames), 42*plays)
		}
		if got, want := frames[42*(plays-1)].start-frames[0].start, (plays-1)*length; math.Abs(got-want) > 0.001 {
			t.Errorf("the last play of %s starts at %.4fs, want %.4fs", results[i].Output, got, want)
		}
	}
}

// A file fails when FFmpeg doesn't read the same packets in every play. Here, it
// is given a file that lacks one instead of the input for the second play.
func TestRunExtendPlaysDiffer(t *testing.T) {
	mediaFolder(t)
	real, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Fatal(err)
	}
	// In long.mp4, sound left out after the picture makes up for the packet.
	ffmpeg(t, "-f", "lavfi", "-i", "testsrc=s=64x64:r=25:d=1", "-f", "lavfi", "-i", "sine=r=48000:d=1.5",
		"-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac", "long.mp4")
	ffmpeg(t, "-i", "long.mp4", "-t", "1", "-c:v", "copy", "-c:a", "aac", "video.mp4")
	ffmpeg(t, "-i", "long.mp4", "-t", "1", "-c:v", "copy", "-c:a", "pcm_s16le", "pcm.mov")
	inputs := []string{"long.mp4", "pcm.mov", "video.mp4"}
	for input, track := range map[string]string{"long.mp4": "a", "pcm.mov": "a", "video.mp4": "v"} {
		ffmpeg(t, "-i", input, "-c", "copy", "-bsf:"+track, "noise=drop='eq(n,9)'", "lacking-"+input)
	}
	folder, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	write(t, "bin/ffmpeg", fmt.Sprintf("#!/bin/sh\n"+
		"[ ! -f list ] || { sed '4s|/\\([^/]*\\)$|/lacking-\\1|' list >list2 && mv list2 list; }\nexec '%s' \"$@\"\n", real))
	if err := os.Chmod("bin/ffmpeg", 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", filepath.Join(folder, "bin")+string(os.PathListSeparator)+os.Getenv("PATH"))
	results, _ := runExtend(t, ffflow.ExtendOptions{Times: 3}, inputs...)
	for _, r := range results {
		if r.Err == nil || !strings.Contains(r.Err.Error(), "same way in every play") {
			t.Errorf("%s: got %s and error %v", r.Input, r.Status, r.Err)
		}
	}
}
