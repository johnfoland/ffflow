# FFflow

Instructions for coding agents. Codex reads this file; Claude Code reads it
through `CLAUDE.md`'s `@AGENTS.md` import.

FFflow runs specific FFmpeg workflows, as a Go library with a CLI and a TUI on
top. The name is written "FFflow" in prose and `ffflow` for the repo, module
and command. See README.md for usage.

## Commands

- `make check`: everything CI checks. Run it before every push; on macOS this
  is the only macOS check there is.
- `make fmt`: fix formatting.
- `go test ./cmd/ffflow -run TestVersionFlag`: one test, while working.

## Workflow

- One branch and pull request per change. Don't commit to `master` directly.
- Commit messages and pull request titles are Conventional Commits; see
  *Releases*.
- CI must pass before a merge; don't bypass a failing check (no
  `gh pr merge --admin`).
- CI runs `make check` on Linux with Go 1.26 and 1.27; change the matrix in
  `[repokit.ci]` in `.agents/repokit.toml`, and keep it small: a job needs a
  reason there.
- Keep README.md and the help text in step with any behavior change, in the
  same pull request.

## Conventions

- Workflows go in the library, the package at the module root. The CLI
  (`cmd/ffflow`) and the TUI only parse input, call it and show results, so
  both behave the same and other Go programs can do everything they can.
- The TUI is to be built with Bubble Tea v2 (`charm.land/bubbletea/v2`), which
  is why the oldest supported Go is 1.26.
- Development tools are pinned in `tools/go.mod`, not in the root `go.mod`,
  which every program importing the library inherits.

## Releases

Releases are automated with release-please, from Conventional Commits. To
cut one, use repokit's release skill (`repokit:release`): it reviews the
release pull request against its commits, merges it on the maintainer's
go-ahead, and verifies what that publishes.

- **Conventional Commits** for commit messages and pull request titles (CI
  checks titles): `feat:`, `fix:`, `perf:`, `docs:`, `refactor:`, `test:`,
  `ci:`, `build:`, `chore:`, with a scope where useful (`fix(cli): …`). The
  type decides the version bump and the changelog entry, so choose it for the
  user-visible effect: `feat` → minor, `fix` and `perf` → patch, `feat!` or a
  `BREAKING CHANGE:` footer → major (minor while below 1.0). The other types
  release nothing on their own. Pull requests are squash-merged, so the title
  is the commit release-please reads.
- Don't edit versions or `CHANGELOG.md`; release-please owns them. It keeps a
  release pull request open, and merging it tags `vX.Y.Z` and creates the
  GitHub release; the tag is what `go install` and `go get` use. That merge is the
  maintainer's call.
- To force a version, add a `Release-As: X.Y.Z` footer to a commit. To fix the
  type or wording of an already-merged pull request, add a
  `BEGIN_COMMIT_OVERRIDE` … `END_COMMIT_OVERRIDE` block with the corrected
  message to its body before the release pull request merges.
- Never move or delete a pushed release tag. A bad release is fixed forward.

## Roadmap: GitHub Issues

The roadmap is the issue list on `johnfoland/ffflow`. Keep it current:

- **File ideas as issues, don't just mention them.** When you or the user
  come up with a feature, a follow-up, a bug, or a loose end you won't handle
  now, create an issue without asking first. Unplanned thoughts get the
  `idea` label; add an area label (`core` for the library,
  `cli`, `tui`, `docs`, `release`) and a type label
  (`bug`, `enhancement`, `question`) where one fits.
- Before starting work, look for an existing issue and reference it. Close
  issues from the pull request that resolves them (`Fixes #12` in its body).
- Comment on an issue when you learn something that matters to whoever picks
  it up next.
