<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/logo-dark.svg">
  <img alt="FFflow" src="docs/logo-light.svg" height="64">
</picture>

FFmpeg workflows as a CLI, a TUI and a Go library, for people who run the same
FFmpeg jobs often enough to want them as one command.

FFflow is at the start of its development. It has four workflows, `cover`,
`extend`, `yoyo` and `mute`, each in the CLI, the TUI and the library. What it
promises is written down in [docs/design.md](docs/design.md).

## Install

With Go 1.26 or later:

```sh
go install github.com/johnfoland/ffflow/cmd/ffflow@latest
```

Or, from a checkout, `go install ./cmd/ffflow`.

FFflow runs the `ffmpeg` and `ffprobe` on your `PATH`, version 5.1 or later. It
doesn't include them: install FFmpeg first, for example with
`brew install ffmpeg` or `apt install ffmpeg`.

## Usage

### Terminal interface

```sh
ffflow
```

Without arguments, `ffflow` opens an interface that goes step by step. It has the
four workflows below, with all their options:

1. Choose the workflow.
2. Pick files and folders in a browser that starts in the current folder. They
   can be in different folders. It shows only folders and the files the workflow
   accepts.
3. Set the options. For `cover`, pick the image, which is needed; for `extend`,
   choose how to give the length, and type it. For every workflow, the results go
   beside their inputs, to a folder or to one file, and those that already exist
   are skipped or overwritten.
4. Check the preview of what will be written, replaced and skipped. Nothing is
   written before you confirm it. If the batch can't run, the preview says why, and
   you can go back and correct it.
5. Follow the progress, then read the results.

The keys that work are always at the bottom of the screen. Cancelling or quitting
during a run asks first, while the work goes on; Ctrl-C while it asks stops at
once.

Unless you choose otherwise, results go beside their inputs, and those that
already exist are skipped. "Another batch" after the results starts from that
again. Going back to the files instead keeps what you picked and set, except
overwriting, which is off again after every run. A folder or file name that you
type counts from the folder `ffflow` was started in, and `~` is your home folder.
When its input or output isn't a terminal, `ffflow` prints the help instead.

### `cover`: MP3 files to videos

```sh
ffflow cover --image art.png song.mp3 album/
```

This makes `song.mp4` beside `song.mp3`, and a video beside every MP3 file in
`album/`. Each is a 1920×1080 H.264 MP4 that shows the image for as long as the
audio lasts. The whole image is shown, with black bars where it isn't 16:9.
Artwork inside the MP3 is not used.

The audio is re-encoded as AAC, at 256 kbit/s for stereo, because macOS's own
player framework plays no sound from an MP4 that holds MP3 audio.

The image is given with `--image`, which is required.

### `extend`: longer videos from short ones

```sh
ffflow extend --times 8 clip.mp4 loops/
```

This makes `clip_8x.mp4`, in which `clip.mp4` plays 8 times, and does the same
for every video in `loops/`: `.mp4`, `.m4v`, `.mov`, `.mkv` and `.webm` files. Nothing is
re-encoded, and each result has the format of its input. The length is given in
exactly one of three ways:

| Flag | Effect | Result |
|---|---|---|
| `--times 8` | Play it 8 times. | `clip_8x.mp4` |
| `--doublings 3` | Double its length 3 times, which is 8 plays. | `clip_8x.mp4` |
| `--duration 10m` | Repeat it up to 10 minutes. | `clip_10m.mp4` |

- `--duration` takes lengths such as `90s`, `10m` and `1h30m`, and clock times
  such as `1:30:00` (`1:30` is a minute and a half). The last play is cut there,
  to within a fraction of a second. A video whose picture is already that long
  fails.
- Each play lasts as long as the picture, so it never freezes at a repeat. Sound
  and subtitles that go on after it are cut there, and what lies past its end is
  lost. The list at the end says how much, unless it is too little to notice.
- Every video, audio and subtitle track is kept. Data tracks, such as camera
  telemetry, and chapters are left out, which the list at the end says.
- An MP4 or MOV video that was trimmed without re-encoding fails: the frames cut
  off are still in it, and would show at each repeat. Re-encode it first.
- A folder leaves out the results of earlier runs, whatever their length:
  `clip_8x.mp4` when `clip.mp4` is there too. Name such a file to extend it.

### `yoyo`: forwards, then backwards

```sh
ffflow yoyo clip.mov loops/
```

This makes `clip_yoyo.mp4`, which plays `clip.mov` forwards and then backwards,
sound included, and does the same for every video in `loops/`. It accepts the
same types as `extend`, and always writes an MP4, re-encoded as H.264 and AAC.

- It is for short clips: reversing holds the whole decoded clip in memory. A
  second of 1080p video at 30 frames per second takes about 100 MB.
- Every frame is kept in both directions, with its timing, so the result ends on
  the first frame and loops.
- Each direction lasts as long as the picture. Sound that goes on after it is
  cut, and silence fills in where the sound starts later or ends earlier. A
  silent video stays silent.
- Only the first video track and the first audio track are used. Other tracks,
  subtitles and chapters are left out, and a file without a video track fails.
- A picture with an odd width or height gets one more row or column of pixels,
  which H.264 needs.
- A folder leaves out the results of earlier runs: `clip_yoyo.mp4` when
  `clip.mov`, or another video named `clip`, is there too. Name such a file to
  use it.

### `mute`: videos without their audio

```sh
ffflow mute clip.mp4 loops/
```

This makes `clip_mute.mp4`, which is `clip.mp4` without any of its audio tracks,
and does the same for every video in `loops/`. It accepts the same types as
`extend`. Nothing is re-encoded, and each result has the format of its input.

- Video, subtitles, chapters and attached images are kept. Data tracks, such as
  camera telemetry, are left out, which the list at the end says.
- A video that has no audio is copied all the same, so that the results are
  complete. The list at the end says that there was none.
- A file without a video track fails, also when it has a cover image.
- A folder leaves out the results of earlier runs: `clip_mute.mp4` when
  `clip.mp4` is there too. Name such a file to use it.

### Flags for every workflow

| Flag | Effect |
|---|---|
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
refused, 2 for wrong usage, and 130 when cancelled. The terminal interface
returns 0 when you quit it, whatever became of the files, 1 when it couldn't
run, and 130 when it was ended from outside.

### Library

Everything the command does is in the Go package
`github.com/johnfoland/ffflow`: `PlanCover`, `PlanExtend`, `PlanYoyo` and
`PlanMute` check a batch, and `Plan.Run` runs it. See `go doc github.com/johnfoland/ffflow`.

## Development

`make check` runs everything CI checks: formatting (gofumpt), linting
(golangci-lint) and the tests. The first run compiles golangci-lint, so it
takes longer than later ones. `make fmt` fixes formatting. Tests that need
FFmpeg are skipped when it isn't installed, except in CI.

## License

MIT; see [LICENSE](LICENSE).
