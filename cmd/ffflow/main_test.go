//go:build unix

package main

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
)

// With this variable set, the test binary is the ffflow command, so that
// tests can check exit codes and send signals.
const beFFflow = "FFFLOW_TEST_BE_COMMAND"

func TestMain(m *testing.M) {
	if os.Getenv(beFFflow) != "" {
		main()
	}
	os.Exit(m.Run())
}

func command(t *testing.T, args ...string) *exec.Cmd {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, args...)
	cmd.Env = append(os.Environ(), beFFflow+"=1")
	return cmd
}

// runCommand runs the command and returns its exit code and all it printed.
func runCommand(t *testing.T, args ...string) (int, string) {
	t.Helper()
	cmd := command(t, args...)
	out, err := cmd.CombinedOutput()
	if exit := (*exec.ExitError)(nil); err != nil && !errors.As(err, &exit) {
		t.Fatal(err)
	}
	return cmd.ProcessState.ExitCode(), string(out)
}

func check(t *testing.T, wantCode int, wantFiles []string, args ...string) string {
	t.Helper()
	code, out := runCommand(t, args...)
	if code != wantCode {
		t.Errorf("ffflow %q exited with %d, want %d:\n%s", args, code, wantCode, out)
	}
	if got := files(t); !slices.Equal(got, wantFiles) {
		t.Errorf("after ffflow %q the files are %q, want %q", args, got, wantFiles)
	}
	return out
}

// files lists every file below the current folder.
func files(t *testing.T) []string {
	t.Helper()
	var paths []string
	err := filepath.WalkDir(".", func(path string, entry fs.DirEntry, err error) error {
		if err == nil && !entry.IsDir() {
			paths = append(paths, path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return paths
}

func needFFmpeg(t *testing.T) {
	t.Helper()
	for _, tool := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(tool); err != nil {
			if os.Getenv("CI") != "" {
				t.Fatal(err)
			}
			t.Skip(err)
		}
	}
}

// mediaFolder makes a folder with two short MP3 files, one of them in album/,
// and an image the current one.
func mediaFolder(t *testing.T) []string {
	t.Helper()
	needFFmpeg(t)
	t.Chdir(t.TempDir())
	if err := os.Mkdir("album", 0o755); err != nil {
		t.Fatal(err)
	}
	ffmpeg(t, "-f", "lavfi", "-i", "sine=duration=0.2", "-c:a", "libmp3lame", "a.mp3")
	ffmpeg(t, "-i", "a.mp3", "-c", "copy", "album/b.mp3")
	ffmpeg(t, "-f", "lavfi", "-i", "color=c=blue:s=64x64", "-frames:v", "1", "-update", "1", "art.png")
	return []string{"a.mp3", "album/b.mp3", "art.png"}
}

// clipFolder makes a folder with two short videos, one of them in loops/, the
// current one. The one in loops/ has a chapter.
func clipFolder(t *testing.T) []string {
	t.Helper()
	mediaFolder(t)
	for _, name := range []string{"a.mp3", "album/b.mp3", "art.png"} {
		if err := os.Remove(name); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir("loops", 0o755); err != nil {
		t.Fatal(err)
	}
	chapter := filepath.Join(t.TempDir(), "chapter.txt")
	if err := os.WriteFile(chapter, []byte(";FFMETADATA1\n[CHAPTER]\nSTART=0\nEND=100000000\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ffmpeg(t, "-f", "lavfi", "-i", "testsrc=d=0.4:s=64x64:r=25", "-c:v", "libx264", "clip.mp4")
	ffmpeg(t, "-i", "clip.mp4", "-i", chapter, "-map_chapters", "1", "-c", "copy", "loops/b.mov")
	return []string{"clip.mp4", "loops/b.mov"}
}

func ffmpeg(t *testing.T, args ...string) {
	t.Helper()
	if out, err := exec.Command("ffmpeg", append([]string{"-v", "error"}, args...)...).CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg %q: %v\n%s", args, err, out)
	}
}

func TestVersionFlag(t *testing.T) {
	code, out := runCommand(t, "--version")
	if code != 0 || !strings.HasPrefix(out, "ffflow version ") {
		t.Errorf("got exit code %d and %q", code, out)
	}
}

func TestWrongUsage(t *testing.T) {
	before := mediaFolder(t)
	for _, args := range [][]string{
		{"nonsense"},
		{"cover", "a.mp3"},
		{"cover", "--image", "art.png"},
		{"cover", "--image", "", "a.mp3"},
		{"cover", "--image", "art.png", "--output-dir", "", "a.mp3"},
		{"cover", "--image", "art.png", "--output-dir", "x", "--output", "x.mp4", "a.mp3"},
		{"cover", "--image", "art.png", "--nonsense", "a.mp3"},
	} {
		if out := check(t, 2, before, args...); !strings.Contains(out, "Error: ") {
			t.Errorf("ffflow %q doesn't say what is wrong: %q", args, out)
		}
	}
}

func TestCover(t *testing.T) {
	before := mediaFolder(t)
	after := []string{"a.mp3", "a.mp4", "album/b.mp3", "album/b.mp4", "art.png"}
	cover := []string{"cover", "--image", "art.png", "a.mp3", "album"}

	out := check(t, 0, before, append(cover, "--dry-run")...)
	if !strings.Contains(out, "a.mp4") || !strings.Contains(out, "album/b.mp4") {
		t.Errorf("--dry-run doesn't name the outputs: %q", out)
	}
	check(t, 1, before, append(cover, "missing.mp3")...)
	check(t, 0, after, cover...)

	// Running it again changes nothing, and overwriting does.
	if err := os.WriteFile("a.mp4", []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	check(t, 0, after, cover...)
	if content, err := os.ReadFile("a.mp4"); err != nil || string(content) != "mine" {
		t.Errorf("a.mp4 was not kept (%v)", err)
	}
	check(t, 0, after, append(cover, "--overwrite")...)
	if content, err := os.ReadFile("a.mp4"); err != nil || string(content) == "mine" {
		t.Errorf("a.mp4 was not replaced (%v)", err)
	}
}

func TestCoverOutputFlags(t *testing.T) {
	mediaFolder(t)
	check(t, 0, []string{"a.mp3", "album/b.mp3", "art.png", "new/film.mp4"},
		"cover", "--image", "art.png", "--output", "new/film.mp4", "a.mp3")
	check(t, 0, []string{"a.mp3", "album/b.mp3", "art.png", "new/a.mp4", "new/b.mp4", "new/film.mp4"},
		"cover", "--image", "art.png", "--output-dir", "new", "a.mp3", "album")
}

func TestCoverFailedFile(t *testing.T) {
	mediaFolder(t)
	if err := os.WriteFile("album/a.mp3", []byte("not audio"), 0o644); err != nil {
		t.Fatal(err)
	}
	out := check(t, 1, []string{"a.mp3", "album/a.mp3", "album/b.mp3", "album/b.mp4", "art.png"},
		"cover", "--image", "art.png", "album")
	if !strings.Contains(out, "album/a.mp3") {
		t.Errorf("the output doesn't name the failed file: %q", out)
	}
}

func TestCoverCancelled(t *testing.T) {
	mediaFolder(t)
	// Long enough to still be running when the signal comes.
	ffmpeg(t, "-stream_loop", "5000", "-i", "a.mp3", "-c", "copy", "long.mp3")
	for _, signal := range []os.Signal{os.Interrupt, syscall.SIGTERM} {
		t.Run(signal.String(), func(t *testing.T) {
			before := files(t)
			// a.mp3 is done first, which the command says on its error output.
			cmd := command(t, "cover", "--image", "art.png", "--overwrite", "--output-dir", "out", "a.mp3", "long.mp3")
			var out bytes.Buffer
			cmd.Stdout = &out
			stderr, err := cmd.StderrPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			if _, err := stderr.Read(make([]byte, 1)); err != nil {
				t.Fatal(err)
			}
			if err := cmd.Process.Signal(signal); err != nil {
				t.Fatal(err)
			}
			if err := cmd.Wait(); cmd.ProcessState.ExitCode() != 130 {
				t.Errorf("got %v, want exit code 130\n%s", err, &out)
			}
			want := append(slices.Clone(before), "out/a.mp4")
			slices.Sort(want)
			if got := files(t); !slices.Equal(got, slices.Compact(want)) {
				t.Errorf("the files are %q, want %q", got, want)
			}
		})
	}
}

func TestExtendWrongUsage(t *testing.T) {
	before := clipFolder(t)
	for _, args := range [][]string{
		{"extend", "clip.mp4"},
		{"extend", "--times", "2"},
		{"extend", "--times", "8", "--doublings", "3", "clip.mp4"},
		{"extend", "--times", "", "clip.mp4"},
		{"extend", "--duration", "", "clip.mp4"},
		{"extend", "--duration", "90", "clip.mp4"},
		{"extend", "--duration", "1:75:00", "clip.mp4"},
		{"extend", "--duration", "soon", "clip.mp4"},
	} {
		if out := check(t, 2, before, args...); !strings.Contains(out, "Error: ") {
			t.Errorf("ffflow %q doesn't say what is wrong: %q", args, out)
		}
	}
	check(t, 1, before, "extend", "--times", "1", "clip.mp4")
}

func TestExtendLengths(t *testing.T) {
	before := clipFolder(t)
	for length, want := range map[string]string{
		"600s": "clip_10m.mp4", "10m": "clip_10m.mp4", "10:00": "clip_10m.mp4",
		"1h30m": "clip_1h30m.mp4", "1:30:00": "clip_1h30m.mp4", "90:00": "clip_1h30m.mp4",
		"1:30": "clip_1m30s.mp4", "0:01.5": "clip_1.5s.mp4",
	} {
		if out := check(t, 0, before, "extend", "--dry-run", "--duration", length, "clip.mp4"); !strings.Contains(out, want) {
			t.Errorf("--duration %s doesn't give %s: %q", length, want, out)
		}
	}
}

func TestExtend(t *testing.T) {
	clipFolder(t)
	after := []string{"clip.mp4", "clip_2x.mp4", "loops/b.mov", "loops/b_2x.mov"}
	out := check(t, 0, after, "extend", "--times", "2", "clip.mp4", "loops")
	if !strings.Contains(out, "loops/b_2x.mov (left out chapters)") {
		t.Errorf("the output doesn't say what was left out: %q", out)
	}
	// Results of earlier runs are never extended themselves.
	check(t, 0, after, "extend", "--doublings", "1", ".", "loops")
	after = []string{
		"clip.mp4", "clip_1s.mp4", "clip_2x.mp4", "loops/b.mov", "loops/b_1s.mov", "loops/b_2x.mov",
	}
	check(t, 0, after, "extend", "--duration", "1s", ".", "loops")
	// One is already long enough; the other still gets longer.
	ffmpeg(t, "-f", "lavfi", "-i", "testsrc=d=3:s=64x64:r=25", "-c:v", "libx264", "long.mp4")
	after = append(after, "loops/b_2s.mov", "long.mp4")
	slices.Sort(after)
	check(t, 1, after, "extend", "--duration", "2s", "long.mp4", "loops")
}

func TestYoyo(t *testing.T) {
	before := clipFolder(t)
	check(t, 2, before, "yoyo")
	if out := check(t, 0, before, "yoyo", "--help"); !strings.Contains(out, "memory") {
		t.Errorf("--help doesn't mention the memory needed: %q", out)
	}
	if out := check(t, 0, before, "yoyo", "--dry-run", "clip.mp4", "loops"); !strings.Contains(out, "loops/b_yoyo.mp4") {
		t.Errorf("--dry-run doesn't name the outputs: %q", out)
	}

	// One fails; the others are still written.
	if err := os.WriteFile("loops/a.mkv", []byte("not a video"), 0o644); err != nil {
		t.Fatal(err)
	}
	after := []string{"clip.mp4", "clip_yoyo.mp4", "loops/a.mkv", "loops/b.mov", "loops/b_yoyo.mp4"}
	if out := check(t, 1, after, "yoyo", "clip.mp4", "loops"); !strings.Contains(out, "loops/a.mkv") {
		t.Errorf("the output doesn't name the failed file: %q", out)
	}
	if err := os.Remove("loops/a.mkv"); err != nil {
		t.Fatal(err)
	}
	// Running it on the folders again makes nothing new.
	check(t, 0, slices.Delete(after, 2, 3), "yoyo", ".", "loops")
}

func TestMute(t *testing.T) {
	before := clipFolder(t)
	check(t, 2, before, "mute")
	if out := check(t, 0, before, "mute", "--dry-run", "clip.mp4", "loops"); !strings.Contains(out, "loops/b_mute.mov") {
		t.Errorf("--dry-run doesn't name the outputs: %q", out)
	}
	after := []string{"clip.mp4", "clip_mute.mp4", "loops/b.mov", "loops/b_mute.mov"}
	// The clips have no audio, which is not an error (DEC-13).
	if out := check(t, 0, after, "mute", "clip.mp4", "loops"); !strings.Contains(out, "clip_mute.mp4 (there was no audio)") {
		t.Errorf("the output doesn't say that there was no audio: %q", out)
	}
	// Running it on the folders again makes nothing new.
	check(t, 0, after, "mute", ".", "loops")
}
