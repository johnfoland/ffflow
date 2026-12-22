// Command ffflow is the command-line interface to the ffflow library.
package main

import (
	"context"
	"os"
	"os/signal"
	"runtime/debug"
	"syscall"

	"github.com/spf13/cobra"
)

func main() {
	os.Exit(run())
}

func run() int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Cobra prints the error itself.
	if err := newRootCmd(buildVersion()).ExecuteContext(ctx); err != nil {
		return 1
	}
	return 0
}

func newRootCmd(version string) *cobra.Command {
	return &cobra.Command{
		Use:          "ffflow",
		Short:        "Run FFmpeg workflows",
		Version:      version,
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return cmd.Help()
		},
	}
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
