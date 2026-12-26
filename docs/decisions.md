# Decisions

Settled questions, so they aren't reopened by accident. Each entry says what
was decided and why, and is cited from the docs and the code as `(DEC-n)`.

- An entry is a choice that had real alternatives and that the maintainer
  ruled on. Implementation details (wording, layout, internal structure) are
  not entries: the code and its tests record them.
- Add new entries at the end, numbered one past the greatest existing ID,
  with the month they were settled.
- To change one, discuss it first, then edit the entry in place (don't delete
  it) and add one line: "Changed YYYY-MM: … because …". Update every doc and
  code site that cites it. Never give a changed decision a new ID, and never
  append "clarified" paragraphs: if the wording was unclear, fix the wording.

Each entry has this shape:

```markdown
## DEC-1: <short title> (YYYY-MM)

What was decided and why, in a paragraph or two: the alternatives it rules
out and the reason they lost.

*Where:* the docs that carry the rule, if any.
```

## DEC-1: A batch goes on after a failed file (2026-12)

When one file fails, the others are still processed; the failures are listed at
the end and the run exits with an error code. Stopping at the first error was
the alternative. It lost because one corrupt file would cost the rest of a long
unattended batch.

*Where:* design.md, *Batches*.

## DEC-2: Results go beside their inputs (2026-12)

Without an output folder, each result is written next to its input, with a
suffix where the name would otherwise clash. The current folder lost because
files with the same name in different folders would collide there, and a default
per workflow lost because it is one more thing to remember.

*Where:* design.md, *Workflows* and *Batches*.

## DEC-3: Existing outputs are skipped (2026-12)

Without overwriting, a file whose output exists is skipped and reported, and
the rest run. Refusing the whole batch was the alternative. Skipping means that
running a command again after a failure or a cancellation does only what is
missing. The cost is that an outdated output stays until overwriting is asked
for.

*Where:* design.md, *Batches*.

## DEC-4: The cover image is always named, and shown whole (2026-12)

`cover` has no default image, so there is never a doubt about which picture was
used; looking for a conventional file name beside the MP3 lost for that reason.
An image that isn't 16:9 gets black bars. Stretching distorts it and cropping
loses its edges.

*Where:* design.md, *cover*.

## DEC-5: Three ways to give an extended length, cut at the target (2026-12)

`extend` accepts a number of plays, a number of doublings or a target length.
A target that isn't a whole number of plays is cut at the target. Rounding up
or down to whole plays would keep a clean loop, but wouldn't give the length
asked for. The cut is made without re-encoding, so it is accurate only to a
fraction of a second.

*Where:* design.md, *extend*.

## DEC-6: The workflows are cover, extend, yoyo and mute (2026-12)

Short names were chosen over those of the scripts these workflows come from
(`mp3tomp4`, `video-exponential`, `yoyo`), at the cost of changing existing
habits and scripts.

Changed 2026-12: a fourth workflow, `remux` (`clean-mux` in the scripts), was
dropped before it was built, because the maintainer no longer wants it.

Changed 2026-12: `mute` was added, because the maintainer wants to remove the
audio from videos in the same way.

*Where:* design.md, *Workflows*.

## DEC-7: Drives without a no-replace move still work (2026-12)

Publishing a result without ever replacing a new file needs a move or link that
refuses an existing target, which exFAT drives don't offer. There, FFflow checks
again just before moving, so a file created in that very short moment could be
replaced. Refusing to write to such drives was the alternative; it lost because
they are common for media. Every other drive keeps the full guarantee.

*Where:* design.md, *Writing files*.

## DEC-8: A named file of the wrong type refuses the batch (2026-12)

A file named directly whose extension the workflow doesn't accept stops the
whole batch before anything is written, in every command. Treating it as one
failed file and going on, as DEC-1 does for a file that turns out to be corrupt,
was the alternative. A wrong extension is visible up front and is a mistake in
the request, like a missing file.

*Where:* design.md, *Batches*.

## DEC-9: `extend` leaves out data tracks and chapters (2026-12)

FFmpeg often can't copy data tracks, such as camera telemetry, into a repeated
video. `extend` leaves them out and says so in the file's result. Failing the
file lost because it would rule out many camera and phone clips. Chapters are
left out as `yoyo` does: keeping them for the first play only would be
misleading, and repeating them in every play wasn't worth the extra work.

*Where:* design.md, *extend*.

## DEC-10: Which files count as videos (2026-12)

`extend`, `yoyo` and `mute` accept the same five extensions: `.mp4`, `.m4v`,
`.mov`, `.mkv` and `.webm`. AVI was left out as a format of older clips that
can't hold many current codecs. MPEG-TS (`.ts`, `.mts`, `.m2ts`) was left out because
repeating it without re-encoding lost frames at each repeat when tried, which
`extend` can't allow. One list for all of them is easier to remember than one
each. More types can be added later without breaking anything.

*Where:* design.md, *Batches*.

## DEC-11: `extend` fails on videos with hidden frames (2026-12)

Trimming an MP4 or MOV video without re-encoding, as some players do, can leave
the frames cut off in the file, marked as hidden. A repeated copy shows them at
every repeat, and only re-encoding avoids that. Such a file fails, with a
message that says why. Writing it with a note, or without a word, were the
alternatives; they lost because nobody wants a video that shows what they cut.

Added 2026-12-22 in #11.

*Where:* design.md, *extend*.

## DEC-12: `yoyo` fits the sound to the picture (2026-12)

When a clip's sound and picture have different lengths, each direction lasts as
long as the picture: longer sound is cut, and missing sound becomes silence.
Keeping all the sound was the alternative. It lost because the picture would
freeze at the turning point until the sound ended, and the result is meant to
move without a break and to loop.

*Where:* design.md, *yoyo*.

## DEC-13: `mute` also writes videos that have no audio (2026-12)

A video without audio still gets its `_mute` result, a copy, and the file's
result says that there was no audio. Failing it lost because a folder with one
silent clip would always end in an error. Skipping it lost because the results
of a folder would then be incomplete. The cost is the disk space of a copy.

Added 2026-12-22.

*Where:* design.md, *mute*.

## DEC-14: `cover` re-encodes the audio as AAC (2026-12)

macOS's own player framework, AVFoundation, plays no sound from an MP4 that
holds MP3 audio, at any sample rate: the picture shows, but the audio track is
missing. `cover` therefore re-encodes the audio as AAC, which it does play.
Copying the MP3 audio was the alternative. It is faster and loses no quality,
but it lost because a video without sound on a Mac is of little use. The
MP4 standard also has no MP3 audio below 16 kHz, as some voice recordings have;
AAC has those rates too, so such files work like any other.

The bit rate is 128 kbit/s for each channel, 256 kbit/s for stereo. It is the
lowest one tried at which FFmpeg's encoder keeps the full range of tones of a
320 kbit/s MP3. Checked on macOS 27.3 with videos from FFmpeg 5.1 and 8.1.

Added 2026-12-23 in #25.

Changed 2026-12: `cover` used to copy the audio and to fail on MP3 files below
16 kHz. Now it re-encodes, because the copies had no sound in AVFoundation
(#24).

*Where:* design.md, *cover*.

## DEC-15: `extend` repeats the picture without a pause (2026-12)

Each play of an extended video lasts as long as the picture. Sound and subtitles
that go on after it are cut there, so what lies past the picture's end is lost,
and the file's result says so when it is noticeable (DEC-9). A play lasting as
long as the whole file was the alternative, and keeps everything. It lost because
the picture froze at every repeat until the longest track ended. `yoyo` already
fits the sound to the picture in the same way (DEC-12).

Added 2026-12-23 in #30.

*Where:* design.md, *extend*.

## DEC-16: `ffflow` alone opens the terminal interface (2026-12)

Without a subcommand, `ffflow` opens the interface when it runs in a terminal.
It used to print the help, which is still what a pipe or a script gets, and what
`--help` prints. A separate `ffflow tui` command was the alternative. It lost
because it is longer to type and easy to overlook.

Added 2026-12-26 for #2.

*Where:* design.md, *Command line*.

## DEC-17: The terminal interface goes step by step (2026-12)

A batch is put together one step at a time, starting with the workflow, and
always passes a preview before it runs. A tab for each workflow, with all its
fields in one form and an optional preview, was the alternative that
`media-scripts` used; it lost because it is crowded, most of all in a small
terminal. Picking the files before the workflow lost because the file browser
couldn't leave out files that the workflow doesn't accept.

Added 2026-12-26 for #2.

*Where:* design.md, *Terminal interface*.

## DEC-18: The terminal interface asks before it cancels (2026-12)

Cancelling loses the work on the current file, which can be a long encode. In
the interface, where a single key does it, a confirmation comes first and the
work goes on meanwhile. Ctrl-C while it asks stops at once. Always stopping at
once, as Ctrl-C does on the command line, lost because one wrong key would be
enough.

Added 2026-12-26 for #2.

*Where:* design.md, *Terminal interface*.
