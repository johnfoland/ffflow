// Command ffflow is the command-line interface to the ffflow library.
package main

import (
	"context"
	"errors"
	"os"
	"os/signal"
	"runtime/debug"
	"syscall"

	"github.com/spf13/cobra"
)

// Exit codes (design.md §4 and, for the terminal interface, §7).
const (
	exitFailed    = 1 // a file failed, or the batch was refused
	exitUsage     = 2
	exitCancelled = 130
)

func main() {
	os.Exit(run())
}

func run() int {
	signals := []os.Signal{os.Interrupt, syscall.SIGTERM}
	// Closing the terminal cancels too, unless nohup asked to survive that.
	if !signal.Ignored(syscall.SIGHUP) {
		signals = append(signals, syscall.SIGHUP)
	}
	ctx, stop := signal.NotifyContext(context.Background(), signals...)
	defer stop()
	// Losing the reader of our output ("ffflow … | head") must not end the
	// process before it has cleaned up.
	signal.Ignore(syscall.SIGPIPE)

	cmd := newRootCmd(buildVersion())
	err := cmd.ExecuteContext(ctx)
	if err == nil {
		return 0
	}
	var failed *runError
	if !errors.As(err, &failed) {
		cmd.PrintErrf("Error: %v\nRun 'ffflow --help' for usage.\n", err)
		return exitUsage
	}
	if !failed.shown {
		cmd.PrintErrf("Error: %v\n", err)
	}
	if errors.Is(err, context.Canceled) {
		return exitCancelled
	}
	return exitFailed
}

// runError is an error from the work itself. Every other error a command
// returns is a mistake on the command line.
type runError struct {
	error
	shown bool // The user has already been told.
}

func (e *runError) Unwrap() error { return e.error }

func newRootCmd(version string) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "ffflow",
		Short: "Run FFmpeg workflows",
		Long: `Run FFmpeg workflows on many files at once.

Without a command, ffflow opens a terminal interface for all of them, to pick
files, set the options, check what will be written and follow the work. When its
input or output isn't a terminal, it prints this help.

FFflow needs ffmpeg and ffprobe, version 5.1 or later, on PATH.`,
		Version:       version,
		Args:          cobra.NoArgs,
		SilenceUsage:  true,
		SilenceErrors: true, // run prints them.
		RunE: func(cmd *cobra.Command, _ []string) error {
			if inTerminal() { // (DEC-16)
				return runTUI(cmd.Context())
			}
			return cmd.Help()
		},
	}
	cmd.AddCommand(newCoverCmd(), newExtendCmd(), newYoyoCmd(), newMuteCmd())
	return cmd
}

// buildVersion returns the module version Go recorded in the binary: the
// release tag for `go install …@vX.Y.Z`, or one derived from git for a
// checkout.
func buildVersion() string {
	info, ok := debug.ReadBuildInfo()
	if !ok || info.Main.Version == "" {
		return "(devel)"
	}
	return info.Main.Version
}
