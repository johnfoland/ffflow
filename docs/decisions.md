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

## DEC-6: The workflows are cover, remux, extend and yoyo (2026-12)

Short names were chosen over those of the scripts these workflows come from
(`mp3tomp4`, `clean-mux`, `video-exponential`, `yoyo`), at the cost of changing
existing habits and scripts.

*Where:* design.md, *Workflows*.
