<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/logo-dark.svg">
  <img alt="FFflow" src="docs/logo-light.svg" height="64">
</picture>

FFmpeg workflows as a CLI, a TUI and a Go library, for people who run the same
FFmpeg jobs often enough to want them as one command.

FFflow is at the start of its development. It has one workflow, `cover`; more
are designed in [docs/design.md](docs/design.md).

## Install

From a checkout, with Go 1.26 or later:

```sh
go install ./cmd/ffflow
```

FFflow runs the `ffmpeg` and `ffprobe` on your `PATH`, version 5.1 or later. It
doesn't include them: install FFmpeg first, for example with
`brew install ffmpeg` or `apt install ffmpeg`.

## Usage

### `cover`: MP3 files to videos

```sh
ffflow cover --image art.png song.mp3 album/
```

This makes `song.mp4` beside `song.mp3`, and a video beside every MP3 file in
`album/`. Each is a 1920×1080 H.264 MP4 that shows the image for as long as the
audio lasts. The whole image is shown, with black bars where it isn't 16:9, and
the audio is copied without re-encoding. Artwork inside the MP3 is not used.

| Flag | Effect |
|---|---|
| `--image <file>` | The image to show. Required. |
| `--output-dir <folder>` | Write the results there, creating the folder when needed. |
| `--output <file>` | Name the result. For one input file only. |
| `--overwrite` | Replace outputs that already exist. |
| `--dry-run` | Show what would be written and skipped, and write nothing. |

### How files are handled

- A folder stands for the matching files directly inside it, not in its
  subfolders.
- An output that already exists is skipped, so running a command again does only
  what is missing.
- Mistakes in the request, such as a missing file or two inputs with the same
  output, stop everything before anything is written.
- A file that fails doesn't stop the others. The run ends with a list of what
  was written, skipped and failed.
- Inputs are never modified. An output appears under its name only once it is
  complete, and Ctrl-C leaves no partial files.
- On drives that can't move a file without risking to replace another, such as
  exFAT ones, a file created at the output's name in the instant before a result
  is put there could be replaced.

Exit codes: 0 when nothing failed, 1 when a file failed or the batch was
refused, 2 for wrong usage, and 130 when cancelled.

### Library

Everything the command does is in the Go package
`github.com/johnfoland/ffflow`: `PlanCover` checks a batch and `Plan.Run` runs
it. See `go doc github.com/johnfoland/ffflow`.

## Development

`make check` runs everything CI checks: formatting (gofumpt), linting
(golangci-lint) and the tests. The first run compiles golangci-lint, so it
takes longer than later ones. `make fmt` fixes formatting. Tests that need
FFmpeg are skipped when it isn't installed, except in CI.

## License

MIT; see [LICENSE](LICENSE).
