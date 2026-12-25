package main

import (
	"github.com/spf13/cobra"

	"github.com/johnfoland/ffflow"
)

func newCoverCmd() *cobra.Command {
	var opts ffflow.CoverOptions
	var dryRun bool
	cmd := &cobra.Command{
		Use:   "cover --image <image> <file or folder>...",
		Short: "Turn MP3 files into videos showing an image",
		Long: `Turn each MP3 file into a 1920×1080 H.264 MP4 that shows an image.

The whole image is shown, with black bars where it isn't 16:9. The audio is
re-encoded as AAC, so that the video has sound in macOS's own players too.
Artwork inside the MP3 is not used.
` + batchHelp,
		Example: `  ffflow cover --image art.png song.mp3
  ffflow cover --image art.png --output-dir videos album/ single.mp3`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := checkBatchFlags(cmd); err != nil {
				return err
			}
			opts.Inputs = args
			plan, err := ffflow.PlanCover(opts)
			if err != nil {
				return &runError{error: err}
			}
			return runPlan(cmd, plan, dryRun)
		},
	}
	cmd.Flags().StringVar(&opts.Image, "image", "", "image to show (required)")
	if err := cmd.MarkFlagRequired("image"); err != nil {
		panic(err)
	}
	addBatchFlags(cmd, &opts.Batch, &dryRun)
	return cmd
}
