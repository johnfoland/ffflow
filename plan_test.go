package ffflow_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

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

func TestPlanExtend(t *testing.T) {
	folder := ffflow.Batch{Inputs: []string{"."}}
	clip := ffflow.Batch{Inputs: []string{"clip.mp4"}}
	tests := []struct {
		name  string
		files []string
		opts  ffflow.ExtendOptions
		want  []string
	}{
		{
			name:  "every accepted type, keeping its extension",
			files: []string{"a.mp4", "b.M4V", "c.mov", "d.mkv", "e.webm", "f.avi", "._a.mp4"},
			opts:  ffflow.ExtendOptions{Batch: folder, Times: 8},
			want: []string{
				"./a.mp4 > ./a_8x.mp4", "./b.M4V > ./b_8x.M4V", "./c.mov > ./c_8x.mov",
				"./d.mkv > ./d_8x.mkv", "./e.webm > ./e_8x.webm",
			},
		},
		{
			name:  "doublings, named by the plays they give",
			files: []string{"clip.mp4", "clip_8x.mp4"},
			opts:  ffflow.ExtendOptions{Batch: clip, Doublings: 3},
			want:  []string{"clip.mp4 > clip_8x.mp4 (skip)"},
		},
		{
			name:  "seconds that make whole minutes",
			files: []string{"clip.mp4"},
			opts:  ffflow.ExtendOptions{Batch: clip, Duration: 600 * time.Second},
			want:  []string{"clip.mp4 > clip_10m.mp4"},
		},
		{
			name:  "a whole hour",
			files: []string{"clip.mp4"},
			opts:  ffflow.ExtendOptions{Batch: clip, Duration: time.Hour},
			want:  []string{"clip.mp4 > clip_1h.mp4"},
		},
		{
			name:  "a length with every unit",
			files: []string{"clip.mp4"},
			opts:  ffflow.ExtendOptions{Batch: clip, Duration: time.Hour + 30*time.Second + 500*time.Millisecond},
			want:  []string{"clip.mp4 > clip_1h0m30.5s.mp4"},
		},
		{
			name:  "earlier results in a folder",
			files: []string{"clip.mp4", "clip_8x.mp4", "clip_10m.mp4", "clip_1h0m30.5s.mp4", "clip_8x_2x.mp4"},
			opts:  ffflow.ExtendOptions{Batch: folder, Times: 3},
			want:  []string{"./clip.mp4 > ./clip_3x.mp4"},
		},
		{
			name:  "names in a folder that only look like results",
			files: []string{"clip.mp4", "clip_1x.mp4", "clip_8x.mov", "clip_final.mp4", "clip_x.mp4", "other_8x.mp4"},
			opts:  ffflow.ExtendOptions{Batch: folder, Times: 3},
			want: []string{
				"./clip.mp4 > ./clip_3x.mp4", "./clip_1x.mp4 > ./clip_1x_3x.mp4",
				"./clip_8x.mov > ./clip_8x_3x.mov", "./clip_final.mp4 > ./clip_final_3x.mp4",
				"./clip_x.mp4 > ./clip_x_3x.mp4", "./other_8x.mp4 > ./other_8x_3x.mp4",
			},
		},
		{
			name:  "an earlier result named directly",
			files: []string{"clip.mp4", "clip_8x.mp4"},
			opts:  ffflow.ExtendOptions{Batch: ffflow.Batch{Inputs: []string{"clip_8x.mp4"}}, Times: 2},
			want:  []string{"clip_8x.mp4 > clip_8x_2x.mp4"},
		},
		{
			name:  "a named output",
			files: []string{"clip.mp4"},
			opts:  ffflow.ExtendOptions{Batch: ffflow.Batch{Inputs: []string{"clip.mp4"}, Output: "loop.MP4"}, Times: 2},
			want:  []string{"clip.mp4 > loop.MP4"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			planFolder(t, tt.files...)
			plan, err := ffflow.PlanExtend(tt.opts)
			if err != nil {
				t.Fatal(err)
			}
			if got := describe(plan.Items()); !slices.Equal(got, tt.want) {
				t.Errorf("got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(tt.want, "\n"))
			}
		})
	}
}

func TestPlanExtendRefuses(t *testing.T) {
	clip := ffflow.Batch{Inputs: []string{"clip.mp4"}}
	tests := []struct {
		name string
		opts ffflow.ExtendOptions
	}{
		{"no length", ffflow.ExtendOptions{Batch: clip}},
		{"two lengths", ffflow.ExtendOptions{Batch: clip, Times: 8, Doublings: 3}},
		{"a single play", ffflow.ExtendOptions{Batch: clip, Times: 1}},
		{"too many plays", ffflow.ExtendOptions{Batch: clip, Times: ffflow.MaxTimes + 1}},
		{"negative doublings", ffflow.ExtendOptions{Batch: clip, Doublings: -1}},
		{"too many doublings", ffflow.ExtendOptions{Batch: clip, Doublings: ffflow.MaxDoublings + 1}},
		{"a negative length", ffflow.ExtendOptions{Batch: clip, Duration: -time.Second}},
		{"too great a length", ffflow.ExtendOptions{Batch: clip, Duration: ffflow.MaxDuration + 1}},
		{"a named file of the wrong type", ffflow.ExtendOptions{
			Batch: ffflow.Batch{Inputs: []string{"clip.mp4", "old.avi"}}, Times: 2,
		}},
		{"an output in another format", ffflow.ExtendOptions{
			Batch: ffflow.Batch{Inputs: []string{"clip.mp4"}, Output: "loop.mov"}, Times: 2,
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			planFolder(t, "clip.mp4", "old.avi")
			before := tree(t)
			_, err := ffflow.PlanExtend(tt.opts)
			if refused := (*ffflow.RefusedError)(nil); !errors.As(err, &refused) {
				t.Errorf("got error %v, want a RefusedError", err)
			}
			if after := tree(t); !slices.Equal(before, after) {
				t.Errorf("a refusal changed the files from %q to %q", before, after)
			}
		})
	}
}

func TestPlanYoyo(t *testing.T) {
	folder := ffflow.Batch{Inputs: []string{"."}}
	tests := []struct {
		name  string
		files []string
		batch ffflow.Batch
		want  []string
	}{
		{
			name:  "every accepted type, always giving an MP4",
			files: []string{"a.mp4", "b.M4V", "c.mov", "d.mkv", "e.webm", "f.avi", "._a.mp4"},
			batch: folder,
			want: []string{
				"./a.mp4 > ./a_yoyo.mp4", "./b.M4V > ./b_yoyo.mp4", "./c.mov > ./c_yoyo.mp4",
				"./d.mkv > ./d_yoyo.mp4", "./e.webm > ./e_yoyo.mp4",
			},
		},
		{
			name:  "earlier results in a folder",
			files: []string{"a.mov", "a_yoyo.mp4", "b.MOV", "b_yoyo.mp4", "c.webm", "c_yoyo.mp4"},
			batch: folder,
			want: []string{
				"./a.mov > ./a_yoyo.mp4 (skip)", "./b.MOV > ./b_yoyo.mp4 (skip)", "./c.webm > ./c_yoyo.mp4 (skip)",
			},
		},
		{
			name:  "names in a folder that only look like results",
			files: []string{"a.mov", "a_yoyo.mov", "b_yoyo.mp4"},
			batch: folder,
			want: []string{
				"./a.mov > ./a_yoyo.mp4", "./a_yoyo.mov > ./a_yoyo_yoyo.mp4", "./b_yoyo.mp4 > ./b_yoyo_yoyo.mp4",
			},
		},
		{
			name:  "an earlier result named directly",
			files: []string{"a.mov", "a_yoyo.mp4"},
			batch: ffflow.Batch{Inputs: []string{"a_yoyo.mp4"}},
			want:  []string{"a_yoyo.mp4 > a_yoyo_yoyo.mp4"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			planFolder(t, tt.files...)
			plan, err := ffflow.PlanYoyo(ffflow.YoyoOptions{Batch: tt.batch})
			if err != nil {
				t.Fatal(err)
			}
			if got := describe(plan.Items()); !slices.Equal(got, tt.want) {
				t.Errorf("got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(tt.want, "\n"))
			}
		})
	}
}

func TestPlanYoyoRefuses(t *testing.T) {
	for name, batch := range map[string]ffflow.Batch{
		"a named file of the wrong type":  {Inputs: []string{"a.mov", "old.avi"}},
		"an output in another format":     {Inputs: []string{"a.mov"}, Output: "loop.mov"},
		"two inputs with the same output": {Inputs: []string{"a.mov", "a.mkv"}},
	} {
		t.Run(name, func(t *testing.T) {
			planFolder(t, "a.mov", "a.mkv", "old.avi")
			_, err := ffflow.PlanYoyo(ffflow.YoyoOptions{Batch: batch})
			if refused := (*ffflow.RefusedError)(nil); !errors.As(err, &refused) {
				t.Errorf("got error %v, want a RefusedError", err)
			}
		})
	}
}

func TestPlanMute(t *testing.T) {
	planFolder(t, "a.mp4", "a_mute.mp4", "b.M4V", "c.mov", "c_mute.mp4", "d.mkv", "e.webm", "f.avi")
	plan, err := ffflow.PlanMute(ffflow.MuteOptions{Batch: ffflow.Batch{Inputs: []string{"."}}})
	if err != nil {
		t.Fatal(err)
	}
	// In the folder, a_mute.mp4 is an earlier result, and c_mute.mp4 only
	// looks like one: c.mov gives a .mov file.
	want := []string{
		"./a.mp4 > ./a_mute.mp4 (skip)", "./b.M4V > ./b_mute.M4V", "./c.mov > ./c_mute.mov",
		"./c_mute.mp4 > ./c_mute_mute.mp4", "./d.mkv > ./d_mute.mkv", "./e.webm > ./e_mute.webm",
	}
	if got := describe(plan.Items()); !slices.Equal(got, want) {
		t.Errorf("got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestPlanMuteRefuses(t *testing.T) {
	for name, batch := range map[string]ffflow.Batch{
		"a named file of the wrong type": {Inputs: []string{"a.mov", "old.avi"}},
		"an output in another format":    {Inputs: []string{"a.mov"}, Output: "silent.mp4"},
	} {
		t.Run(name, func(t *testing.T) {
			planFolder(t, "a.mov", "old.avi")
			_, err := ffflow.PlanMute(ffflow.MuteOptions{Batch: batch})
			if refused := (*ffflow.RefusedError)(nil); !errors.As(err, &refused) {
				t.Errorf("got error %v, want a RefusedError", err)
			}
		})
	}
}

func TestExtensions(t *testing.T) {
	videos := []string{".mp4", ".m4v", ".mov", ".mkv", ".webm"} // (DEC-10)
	for _, tt := range []struct {
		options interface{ Extensions() []string }
		want    []string
	}{
		{ffflow.CoverOptions{}, []string{".mp3"}},
		{ffflow.ExtendOptions{}, videos},
		{ffflow.YoyoOptions{}, videos},
		{ffflow.MuteOptions{}, videos},
	} {
		got := tt.options.Extensions()
		if !slices.Equal(got, tt.want) {
			t.Errorf("%T accepts %q, want %q", tt.options, got, tt.want)
		}
		// What a caller does with the list changes nothing.
		clear(got)
		if again := tt.options.Extensions(); !slices.Equal(again, tt.want) {
			t.Errorf("%T accepts %q after its list was changed, want %q", tt.options, again, tt.want)
		}
	}
}
