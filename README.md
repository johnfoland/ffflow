<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/logo-dark.svg">
  <img alt="FFflow" src="docs/logo-light.svg" height="64">
</picture>

FFmpeg workflows as a CLI, a TUI and a Go library, for people who run the same
FFmpeg jobs often enough to want them as one command.

FFflow is at the start of its development: the command builds and runs, but no
workflows are implemented yet.

## Install

From a checkout, with Go 1.26 or later:

```sh
go install ./cmd/ffflow
```

## Usage

```sh
ffflow --help
ffflow --version
```

## Development

`make check` runs everything CI checks: formatting (gofumpt), linting
(golangci-lint) and the tests. The first run compiles golangci-lint, so it
takes longer than later ones. `make fmt` fixes formatting.

## License

MIT; see [LICENSE](LICENSE).
