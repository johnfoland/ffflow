# Design

What FFflow promises to the people who run it, the programs that import it and
the files it touches. Choices with real alternatives are recorded in
[decisions.md](decisions.md) and cited here as `(DEC-n)`. Exact wording, layout
and internal structure are left to the code and its tests.

## 1. Workflows

A workflow turns each input file into one output file. There are four (DEC-6):

| Command | Input | Output | Default name |
|---|---|---|---|
| `cover` | MP3 files and one image | A 1920×1080 H.264 MP4 showing the image, with the audio re-encoded as AAC | `song.mp4` |
| `extend` | Videos | The video repeated, without re-encoding, in its own format | `clip_8x.mp4`, `clip_10m.mp4` |
| `yoyo` | Videos | The video forwards, then backwards, as an MP4 | `clip_yoyo.mp4` |
| `mute` | Videos | The video without its audio, without re-encoding, in its own format | `clip_mute.mp4` |

Every MP4 that `cover` and `yoyo` write has its index at the front (faststart),
so it can start playing before it is fully downloaded.

### cover

- The image is always named by the caller; there is no default (DEC-4).
- The whole image is shown undistorted, with black bars where it isn't 16:9
  (DEC-4). Of an animated image, only the first frame is shown.
- The video lasts as long as the audio. Artwork embedded in the MP3 is not used.
- The audio is re-encoded as AAC, so that the video has sound in macOS's own
  player framework too (DEC-14). It keeps the MP3's sample rate and channels,
  isn't shifted against the MP3, and loses nothing at either end. An MP3 whose
  rate or channels change partway keeps those it starts with.

### extend

- The length is given in exactly one of three ways (DEC-5): the number of times
  to play, at least 2; the number of doublings, at least 1; or a target length.
  All three have an upper limit that catches typing mistakes.
- Each play lasts as long as the picture (DEC-15): the first real video track or,
  in a file without one, the first audio track. All three ways of giving the
  length count in plays of that length. Sound, subtitles and other video tracks
  are cut where the picture ends, and where it starts when they start earlier.
  Missing sound isn't filled in. A file with only subtitles repeats everything
  from the start of the first one to the end of the last one.
- The picture never waits for another track, and nothing drifts, however often it
  repeats. Sound can only be cut between its packets, so it can be off by up to
  about half a packet, a few hundredths of a second, at any repeat.
- The file's result says how much sound and subtitles each play lacks because of
  that (DEC-9), unless it is too little to notice, such as the fraction of an
  audio packet by which the sound of most files outlasts the picture.
- A target length is cut at the target, even partway through a play. Streams
  are copied, so the cut may be off by a fraction of a second (DEC-5).
- A target no longer than the input's picture fails that file: `extend` never
  shortens.
- Every stream is kept, not only the ones FFmpeg picks by default, except data
  tracks such as camera telemetry. Those are left out, and the file's result
  says so (DEC-9). Any other stream that can't be copied fails the file.
- Chapters are not carried over (DEC-9), which the file's result also says.
  Keeping a starting timecode is not promised.
- An MP4 or MOV video that was trimmed without re-encoding still holds the
  frames cut off, hidden. Repeating it would show them, so it fails (DEC-11).
- The output has the input's file extension.
- The default name follows the request: times and doublings give the number of
  plays (`_8x`), and a target gives the length in one canonical form, so `600s`
  and `10m` name the same file.

### yoyo

- Each direction keeps every frame, including both endpoints, so the result
  ends on the first frame and loops. The way back mirrors the timing of the way
  there, also when the frame rate varies. Audio is reversed with the picture;
  silent input stays silent.
- Each direction lasts as long as the picture. Sound that goes on after it is
  cut there, and silence fills in where the sound starts later or ends earlier
  (DEC-12).
- The first real video track and the first audio track are used. Attached
  cover images are not video tracks; an input with nothing else fails. Other
  tracks, subtitles and chapters are not carried over.
- The output is re-encoded as H.264 and AAC. Odd dimensions are padded by one
  pixel.
- Reversing holds the decoded clip in memory, so `yoyo` is for short clips. The
  help text says so.

### mute

- Every audio track is removed, not only the first. The rest is copied without
  re-encoding: video, subtitles, chapters and attached images. A stream that
  can't be copied fails the file.
- Data tracks are left out as in `extend`, and the file's result says so
  (DEC-9). Keeping a starting timecode is not promised.
- A video that has no audio is written all the same, and its result says that
  there was none (DEC-13).
- A file without a real video track fails: attached cover images don't count.
- The output has the input's file extension.

## 2. Batches

### Inputs

- A run takes one or more files and folders, mixed. At least one is required;
  nothing defaults to the current folder.
- `cover` accepts `.mp3` files. The others accept `.mp4`, `.m4v`, `.mov`,
  `.mkv` and `.webm` files (DEC-10).
- A folder stands for the files directly inside it that the workflow accepts,
  in name order, matching extensions without regard to case. It is not
  searched recursively. A folder with no such file is an error. The `._` files
  in which macOS keeps metadata on some drives are not media and are left out.
- A folder leaves out a file that is named as this workflow's result for
  another file in the same folder: `clip_yoyo.mp4` next to `clip.mp4` for
  `yoyo`, `clip_mute.mp4` next to `clip.mp4` for `mute`, or `clip_8x.mp4` next
  to `clip.mp4` for `extend`, whatever length is asked for now. Running the same
  command on a folder again therefore doesn't process its own results. Naming
  such a file directly does process it.
- The same file given twice is processed once.

### Outputs

- Results go beside their inputs under the default name (DEC-2). An output
  folder can be given instead and is created when needed. With exactly one
  input file, the output file can be named.
- An output that already exists is skipped and reported, and the rest of the
  batch runs (DEC-3). Overwriting has to be asked for.

### Checked before anything runs

These refuse the whole batch before any file is written, because they are
mistakes in the request: a missing input or image, a file named directly whose
extension the workflow doesn't accept (DEC-8), an option out of range, an output
extension the workflow can't write, two inputs with the same output, and an
output that is any of the run's inputs or its image, including through a
link. Overwriting never permits that last one. FFmpeg or FFprobe not being
installed is also reported before any work.

### Failures and cancellation

- Files are processed one at a time, in order. One that fails is reported, and
  the batch goes on to the next (DEC-1). The end of the run lists what was
  written, skipped and failed.
- Cancelling stops FFmpeg and the batch. Outputs already finished are kept.

## 3. Writing files

- Inputs are never modified.
- An output appears under its final name only once it is complete. Work happens
  in a temporary folder beside the destination, which is removed on success,
  failure and cancellation. Only when `extend` reads an input whose name has a
  line break does it also use the system's temporary folder, for a link to that
  input, removed in the same way.
- When overwriting, the old file stays intact until the new one replaces it in
  one step. When not overwriting, a file that appears at the destination during
  the run is never replaced; that input fails instead. Some drives, such as
  exFAT ones, have no way to move a file that also refuses to replace another.
  There, FFflow checks again just before the move, which leaves a very short
  moment in which a new file could be replaced (DEC-7).

## 4. Command line

- `ffflow` alone opens the terminal interface (section 7) when its input and
  output are a terminal, and prints the help otherwise (DEC-16). `--help` always
  prints the help.
- Each workflow is a subcommand taking inputs as arguments. All share
  `--output-dir`, `--output` (one input file only), `--overwrite` and
  `--dry-run`. `cover` adds `--image`, which is required. `extend` adds
  `--times`, `--doublings` and `--duration`, exactly one of which is required.
- `--duration` takes lengths such as `90s`, `10m` and `1h30m`, and clock times
  such as `1:30:00`.
- `--dry-run` makes the checks above and shows what would be written and
  skipped, without writing anything.
- Exit codes: 0 when nothing failed, including when files were skipped; 1 when
  any file failed or the batch was refused; 2 for wrong command-line usage; 130
  when cancelled.
- A run shows progress through the current file and through the batch.
  Scripts should rely on the exit code and the output files: the text is for
  people and may change.

## 5. Library

- The package at the module root does all of the above, and the command only
  parses arguments, calls it and shows results. The library never prints,
  exits or reads the command line.
- Work has two steps. **Planning** takes a workflow's options, makes the checks
  in *Batches* and returns a plan listing each input, its output and whether it
  will be skipped. It writes nothing. **Running** takes a context and a plan
  and returns a result for each file: written, with a note of anything left out
  or missing; skipped; failed, with its error; or not attempted.
- Running repeats the output checks, since files may have changed since
  planning.
- A caller can ask which file extensions a workflow accepts, so that it can offer
  only those files.
- A caller can receive progress while a plan runs: which file is being
  processed, how far through it is, and each file's result as it is known.
- Cancelling the context cancels the run, which still returns the results so
  far. Callers can tell cancellation, a refused plan, a missing FFmpeg and a
  failed file apart with `errors.Is` and `errors.As`, without matching text. A
  failed file's error carries FFmpeg's own diagnostics.
- Below 1.0 the API may change in a minor release.

## 6. FFmpeg

FFflow runs the `ffmpeg` and `ffprobe` found on `PATH`, version 5.1 or later,
and doesn't bundle or download them. Which codecs a container can hold is up to
FFmpeg. File names are passed so that no character in one (a leading dash,
quotes, spaces, newlines) changes the meaning of a command.

## 7. Terminal interface

- It offers the four workflows with the same options, defaults, checks and
  results as the command line, through the same library calls.
- It goes step by step: the workflow, its inputs, its options, a preview, the
  run and its results (DEC-17). Going back a step keeps what was entered. After
  the results, another batch can be started without leaving. Overwriting has to
  be asked for in each batch (DEC-3): once one has run, it is off again, whichever
  way the user goes on. A run that was refused before it began doesn't count.
- Inputs are picked in a file browser that starts in the current folder. Any
  mix of files and folders can be picked for one batch, also from different
  folders. The browser offers only folders and the files the workflow accepts.
  For `cover`'s image it offers every file, because any file that FFmpeg reads as
  an image will do.
- A path that is typed, such as an output folder, counts from the folder `ffflow`
  was started in. `~` at its start stands for the home folder, as in a shell.
- The preview lists what will be written and skipped. Nothing is written before
  it is confirmed. A refused batch is explained there, and can be corrected.
- A run shows progress through the current file and through the batch, and each
  file's result as it is known. The results say what the command line's list
  does, notes and FFmpeg's diagnostics included.
- Cancelling or quitting during a run asks first, while the work goes on; Ctrl-C
  while it asks stops at once (DEC-18). Being told to end from outside, as when
  the terminal is closed, cancels without asking. However it ends, the promises
  in *Failures and cancellation* and *Writing files* hold, and the terminal is
  left usable.
- Everything can be done with the keyboard alone.
- It remembers nothing between sessions and writes no files but the results.
- Its exit code says whether the interface itself worked, not how the batches
  went: 0 after quitting, 1 when it couldn't run, 130 when ended from outside.
