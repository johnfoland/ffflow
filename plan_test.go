package ffflow_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/johnfoland/ffflow"
)

// planFolder makes a temporary folder with the given empty files the current
// one, and puts stand-ins for FFmpeg on PATH: planning only looks for it.
func planFolder(t *testing.T, files ...string) {
	t.Helper()
	bin := t.TempDir()
	for _, tool := range []string{"ffmpeg", "ffprobe"} {
		if err := os.WriteFile(filepath.Join(bin, tool), nil, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)
	t.Chdir(t.TempDir())
	for _, file := range files {
		write(t, file, file)
	}
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func link(t *testing.T, make func(string, string) error, target, name string) {
	t.Helper()
	if err := make(target, name); err != nil {
		t.Fatal(err)
	}
}

// tree lists every file and folder below the current one.
func tree(t *testing.T) []string {
	t.Helper()
	var paths []string
	err := filepath.WalkDir(".", func(path string, _ fs.DirEntry, err error) error {
		paths = append(paths, path)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return paths
}

func describe(items []ffflow.Item) []string {
	var lines []string
	for _, item := range items {
		line := item.Input + " > " + item.Output
		if item.Skip {
			line += " (skip)"
		}
		lines = append(lines, line)
	}
	return lines
}

func TestPlanCover(t *testing.T) {
	tests := []struct {
		name  string
		files []string
		setup func(t *testing.T)
		batch ffflow.Batch
		want  []string
	}{
		{
			name: "files and folders, in order, beside their inputs",
			files: []string{
				"z.mp3", "album/b.MP3", "album/a.mp3", "album/a.mp4", "album/._a.mp3",
				"album/notes.txt", "album/deeper/c.mp3", "album/folder.mp3/d.mp3",
			},
			batch: ffflow.Batch{Inputs: []string{"z.mp3", "album"}},
			want: []string{
				"z.mp3 > z.mp4", "album/a.mp3 > album/a.mp4 (skip)", "album/b.MP3 > album/b.mp4",
			},
		},
		{
			name:  "a file given twice",
			files: []string{"album/a.mp3", "album/b.mp3"},
			setup: func(t *testing.T) { link(t, os.Symlink, "album", "alias") },
			batch: ffflow.Batch{Inputs: []string{"album/b.mp3", "album/", "./album/a.mp3", "alias"}},
			want:  []string{"album/b.mp3 > album/b.mp4", "album/a.mp3 > album/a.mp4"},
		},
		{
			name:  "overwriting",
			files: []string{"a.mp3", "a.mp4"},
			batch: ffflow.Batch{Inputs: []string{"a.mp3"}, Overwrite: true},
			want:  []string{"a.mp3 > a.mp4"},
		},
		{
			name:  "an output folder that doesn't exist yet",
			files: []string{"a.mp3", "x/b.mp3"},
			batch: ffflow.Batch{Inputs: []string{"a.mp3", "x"}, OutputDir: "new/videos"},
			want:  []string{"a.mp3 > new/videos/a.mp4", "x/b.mp3 > new/videos/b.mp4"},
		},
		{
			name:  "a named output",
			files: []string{"a.mp3"},
			batch: ffflow.Batch{Inputs: []string{"a.mp3", "a.mp3"}, Output: "out/Film.MP4"},
			want:  []string{"a.mp3 > out/Film.MP4"},
		},
		{
			name:  "a parent reached through a symlink",
			files: []string{"far/away/x", "far/a.mp3", "a.mp3", "a.mp4"},
			setup: func(t *testing.T) { link(t, os.Symlink, "far/away", "link") },
			batch: ffflow.Batch{Inputs: []string{"link/../a.mp3"}},
			want:  []string{"link/../a.mp3 > link/../a.mp4"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			planFolder(t, append(tt.files, "art.png")...)
			if tt.setup != nil {
				tt.setup(t)
			}
			before := tree(t)
			plan, err := ffflow.PlanCover(ffflow.CoverOptions{Image: "art.png", Batch: tt.batch})
			if err != nil {
				t.Fatal(err)
			}
			if got := describe(plan.Items()); !slices.Equal(got, tt.want) {
				t.Errorf("got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(tt.want, "\n"))
			}
			if after := tree(t); !slices.Equal(before, after) {
				t.Errorf("planning changed the files from %q to %q", before, after)
			}
		})
	}
}

func TestPlanCoverRefuses(t *testing.T) {
	batch := func(inputs ...string) ffflow.CoverOptions {
		return ffflow.CoverOptions{Image: "art.png", Batch: ffflow.Batch{Inputs: inputs}}
	}
	overwriting := func(inputs ...string) ffflow.CoverOptions {
		opts := batch(inputs...)
		opts.Overwrite = true
		return opts
	}
	tests := []struct {
		name    string
		opts    ffflow.CoverOptions
		setup   func(t *testing.T)
		missing bool // The error is also fs.ErrNotExist.
	}{
		{name: "no input", opts: batch()},
		{name: "an empty input name", opts: batch("a.mp3", "")},
		{name: "a missing input", opts: batch("a.mp3", "gone.mp3"), missing: true},
		{name: "a named file of the wrong type", opts: batch("a.mp3", "notes.txt")},
		{name: "a folder without MP3 files", opts: batch("a.mp3", "empty")},
		{name: "no image", opts: ffflow.CoverOptions{Batch: ffflow.Batch{Inputs: []string{"a.mp3"}}}},
		{
			name:    "a missing image",
			opts:    ffflow.CoverOptions{Image: "gone.png", Batch: ffflow.Batch{Inputs: []string{"a.mp3"}}},
			missing: true,
		},
		{
			name: "an image that is a folder",
			opts: ffflow.CoverOptions{Image: "empty", Batch: ffflow.Batch{Inputs: []string{"a.mp3"}}},
		},
		{
			name: "two inputs with the same output",
			opts: ffflow.CoverOptions{
				Image: "art.png",
				Batch: ffflow.Batch{Inputs: []string{"a.mp3", "other/a.mp3"}, OutputDir: "out"},
			},
		},
		{
			name: "a named output for two inputs",
			opts: ffflow.CoverOptions{
				Image: "art.png",
				Batch: ffflow.Batch{Inputs: []string{"a.mp3", "other"}, Output: "out.mp4"},
			},
		},
		{
			name: "an output of the wrong type",
			opts: ffflow.CoverOptions{
				Image: "art.png",
				Batch: ffflow.Batch{Inputs: []string{"a.mp3"}, Output: "out.mkv"},
			},
		},
		{
			name: "both an output file and an output folder",
			opts: ffflow.CoverOptions{
				Image: "art.png",
				Batch: ffflow.Batch{Inputs: []string{"a.mp3"}, Output: "out.mp4", OutputDir: "out"},
			},
		},
		{
			name: "an output folder that is a file",
			opts: ffflow.CoverOptions{
				Image: "art.png",
				Batch: ffflow.Batch{Inputs: []string{"a.mp3"}, OutputDir: "notes.txt"},
			},
		},
		{
			name:  "an output that is a folder",
			opts:  overwriting("a.mp3"),
			setup: func(t *testing.T) { write(t, "a.mp4/x", "") },
		},
		{
			name:  "an output that is a symlink to an input",
			opts:  overwriting("a.mp3", "other/a.mp3"),
			setup: func(t *testing.T) { link(t, os.Symlink, "../a.mp3", "other/a.mp4") },
		},
		{
			name:  "an output that is a hard link to an input",
			opts:  overwriting("a.mp3"),
			setup: func(t *testing.T) { link(t, os.Link, "a.mp3", "a.mp4") },
		},
		{
			name:  "an output that is a symlink to the image",
			opts:  overwriting("a.mp3"),
			setup: func(t *testing.T) { link(t, os.Symlink, "art.png", "a.mp4") },
		},
		{
			name: "an output that is the image",
			opts: ffflow.CoverOptions{Image: "art.mp4", Batch: ffflow.Batch{
				Inputs: []string{"a.mp3"}, Output: "other/../art.mp4", Overwrite: true,
			}},
			setup: func(t *testing.T) { write(t, "art.mp4", "") },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			planFolder(t, "a.mp3", "other/a.mp3", "notes.txt", "empty/x.txt", "art.png")
			if tt.setup != nil {
				tt.setup(t)
			}
			before := tree(t)
			_, err := ffflow.PlanCover(tt.opts)
			var refused *ffflow.RefusedError
			if !errors.As(err, &refused) {
				t.Fatalf("got error %v, want a RefusedError", err)
			}
			if got := errors.Is(err, fs.ErrNotExist); got != tt.missing {
				t.Errorf("errors.Is(%v, fs.ErrNotExist) = %t, want %t", err, got, tt.missing)
			}
			if after := tree(t); !slices.Equal(before, after) {
				t.Errorf("a refusal changed the files from %q to %q", before, after)
			}
		})
	}
}

// Whether names differing only in case collide depends on the drive.
func TestPlanCoverOutputsDifferingInCase(t *testing.T) {
	planFolder(t, "art.png", "x/song.mp3", "y/Song.mp3")
	_, statErr := os.Stat("ART.PNG")
	_, err := ffflow.PlanCover(ffflow.CoverOptions{
		Image: "art.png",
		Batch: ffflow.Batch{Inputs: []string{"x", "y"}, OutputDir: "out"},
	})
	if ignoresCase := statErr == nil; ignoresCase != (err != nil) {
		t.Errorf("the drive ignores case: %t, but planning returned: %v", ignoresCase, err)
	}
}

func TestPlanCoverWithoutFFmpeg(t *testing.T) {
	planFolder(t, "a.mp3", "art.png")
	t.Setenv("PATH", t.TempDir())
	_, err := ffflow.PlanCover(ffflow.CoverOptions{
		Image: "art.png", Batch: ffflow.Batch{Inputs: []string{"a.mp3"}},
	})
	if !errors.Is(err, ffflow.ErrFFmpegNotFound) {
		t.Errorf("got %v, want ErrFFmpegNotFound", err)
	}
}
