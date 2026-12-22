package main

import (
	"github.com/spf13/cobra"

	"github.com/johnfoland/ffflow"
)

func newMuteCmd() *cobra.Command {
	var opts ffflow.MuteOptions
	var dryRun bool
	cmd := &cobra.Command{
		Use:   "mute <file or folder>...",
		Short: "Remove the audio from videos without re-encoding",
		Long: `Remove every audio track from each video without re-encoding it, in its own
format.

Accepts .mp4, .m4v, .mov, .mkv and .webm files. clip.mp4 becomes clip_mute.mp4.

Video, subtitles, chapters and attached images are kept. Data tracks, such as
camera telemetry, are left out, which the list at the end says. A video that has
no audio is copied all the same, which the list says too. A file without a video
track fails.

A folder leaves out the results of earlier runs: clip_mute.mp4 when clip.mp4 is
there too. Name such a file to use it.
` + batchHelp,
		Example: `  ffflow mute clip.mp4 loops/
  ffflow mute --output-dir silent clip.mov`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := checkBatchFlags(cmd); err != nil {
				return err
			}
			opts.Inputs = args
			plan, err := ffflow.PlanMute(opts)
			if err != nil {
				return &runError{error: err}
			}
			return runPlan(cmd, plan, dryRun)
		},
	}
	addBatchFlags(cmd, &opts.Batch, &dryRun)
	return cmd
}
