package main

import (
	"github.com/spf13/cobra"

	"github.com/johnfoland/ffflow"
)

func newYoyoCmd() *cobra.Command {
	var opts ffflow.YoyoOptions
	var dryRun bool
	cmd := &cobra.Command{
		Use:   "yoyo <file or folder>...",
		Short: "Play videos forwards, then backwards",
		Long: `Play each video forwards and then backwards, sound included, in one MP4.

Accepts .mp4, .m4v, .mov, .mkv and .webm files. clip.mov becomes clip_yoyo.mp4,
re-encoded as H.264 and AAC. Every frame is kept in both directions, so the
result ends on the first frame and loops.

This is for short clips: reversing holds the whole decoded clip in memory. A
second of 1080p video at 30 frames per second takes about 100 MB.

Each direction lasts as long as the picture. Sound that goes on after it is cut,
and silence fills in where the sound starts later or ends earlier. Only the
first video track and the first audio track are used: other tracks, subtitles
and chapters are left out. A file without a video track fails.

A folder leaves out the results of earlier runs: clip_yoyo.mp4 when clip.mov, or
another video named clip, is there too. Name such a file to use it.
` + batchHelp,
		Example: `  ffflow yoyo clip.mov loops/
  ffflow yoyo --output-dir yoyos clip.mov`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := checkBatchFlags(cmd); err != nil {
				return err
			}
			opts.Inputs = args
			plan, err := ffflow.PlanYoyo(opts)
			if err != nil {
				return &runError{error: err}
			}
			return runPlan(cmd, plan, dryRun)
		},
	}
	addBatchFlags(cmd, &opts.Batch, &dryRun)
	return cmd
}
