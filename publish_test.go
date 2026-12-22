package ffflow

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestPublish(t *testing.T) {
	errMake := errors.New("make failed")
	errReady := errors.New("not ready")
	tests := []struct {
		name      string
		old       string // what is at the destination before
		appearing string // what appears there while the file is made
		overwrite bool
		makeErr   error
		readyErr  error
		want      string
		wantErr   error
	}{
		{name: "published", want: "new"},
		{name: "replaced", old: "old", overwrite: true, want: "new"},
		{name: "a file appeared", appearing: "other", want: "other", wantErr: fs.ErrExist},
		{name: "making fails", old: "old", overwrite: true, makeErr: errMake, want: "old", wantErr: errMake},
		{name: "refused at the end", old: "old", overwrite: true, readyErr: errReady, want: "old", wantErr: errReady},
	}
	publishers := map[string]publisher{
		"this drive": {moveNew: moveNew},
		"a drive without a no-replace move": {
			moveNew: func(_, _ string) error { return errors.ErrUnsupported },
		},
	}
	for drive, p := range publishers {
		for _, tt := range tests {
			t.Run(drive+"/"+tt.name, func(t *testing.T) {
				dir := filepath.Join(t.TempDir(), "new folder")
				output := filepath.Join(dir, "a.mp4")
				put := func(path, content string) {
					t.Helper()
					if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
						t.Fatal(err)
					}
				}
				if tt.old != "" {
					if err := os.Mkdir(dir, 0o755); err != nil {
						t.Fatal(err)
					}
					put(output, tt.old)
				}

				err := p.publish(output, tt.overwrite, func(path string) error {
					put(path, "new")
					if tt.appearing != "" {
						put(output, tt.appearing)
					}
					return tt.makeErr
				}, func() error { return tt.readyErr })

				if !errors.Is(err, tt.wantErr) {
					t.Errorf("got error %v, want %v", err, tt.wantErr)
				}
				got, err := os.ReadFile(output)
				if err != nil {
					t.Fatal(err)
				}
				if string(got) != tt.want {
					t.Errorf("the output holds %q, want %q", got, tt.want)
				}
				entries, err := os.ReadDir(dir)
				if err != nil {
					t.Fatal(err)
				}
				if len(entries) != 1 {
					t.Errorf("the folder holds %v, want only the output", entries)
				}
			})
		}
	}
}
