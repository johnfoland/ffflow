package main

import (
	"errors"
	"regexp"
	"time"

	"github.com/spf13/cobra"

	"github.com/johnfoland/ffflow"
)

func newExtendCmd() *cobra.Command {
	var opts ffflow.ExtendOptions
	var dryRun bool
	cmd := &cobra.Command{
		Use:   "extend (--times <n> | --doublings <n> | --duration <length>) <file or folder>...",
		Short: "Repeat videos without re-encoding",
		Long: `Repeat each video without re-encoding it, in its own format.

Accepts .mp4, .m4v, .mov, .mkv and .webm files. The length is given in exactly
one of three ways:

  --times 8        8 plays, written to clip_8x.mp4
  --doublings 3    doubled 3 times, which is 8 plays: also clip_8x.mp4
  --duration 10m   10 minutes, written to clip_10m.mp4

A duration is a length such as 90s, 10m or 1h30m, or a clock time: 1:30:00 is an
hour and a half, 1:30 a minute and a half. The last play is cut there, to within
a fraction of a second. A video whose picture is already that long fails.

Each play lasts as long as the picture, so it never freezes at a repeat. Sound
and subtitles that go on after it are cut there, and what lies past its end is
lost. The list at the end says how much, unless it is too little to notice.

Every video, audio and subtitle track is kept. Data tracks, such as camera
telemetry, and chapters are left out, which the list at the end says. An MP4 or
MOV video that was trimmed without re-encoding fails, because the frames cut off
are still in it and would show at each repeat.

A folder leaves out the results of earlier runs, whatever their length:
clip_8x.mp4 when clip.mp4 is there too. Name such a file to extend it.
` + batchHelp,
		Example: `  ffflow extend --times 8 clip.mp4 loops/
  ffflow extend --duration 1h30m --output-dir long clip.mov`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := checkBatchFlags(cmd); err != nil {
				return err
			}
			opts.Inputs = args
			plan, err := ffflow.PlanExtend(opts)
			if err != nil {
				return &runError{error: err}
			}
			return runPlan(cmd, plan, dryRun)
		},
	}
	flags := cmd.Flags()
	flags.IntVar(&opts.Times, "times", 0, "how many times to play, at least 2")
	flags.IntVar(&opts.Doublings, "doublings", 0, "how many times to double the length, at least 1")
	flags.Var((*lengthFlag)(&opts.Duration), "duration", "length to reach, such as 90s, 10m, 1h30m or 1:30:00")
	flags.Lookup("duration").DefValue = "" // Not worth showing in the help.
	cmd.MarkFlagsOneRequired("times", "doublings", "duration")
	cmd.MarkFlagsMutuallyExclusive("times", "doublings", "duration")
	addBatchFlags(cmd, &opts.Batch, &dryRun)
	return cmd
}

// lengthFlag is a duration that can also be written as a clock time.
type lengthFlag time.Duration

var clockTime = regexp.MustCompile(`^(?:(\d+):([0-5]\d)|(\d+)):([0-5]\d(?:\.\d+)?)$`)

func (l *lengthFlag) Set(text string) error {
	if m := clockTime.FindStringSubmatch(text); m != nil {
		text = m[2] + m[3] + "m" + m[4] + "s"
		if m[1] != "" {
			text = m[1] + "h" + text
		}
	}
	d, err := time.ParseDuration(text)
	if err != nil {
		return errors.New("write a length such as 90s, 10m, 1h30m or 1:30:00")
	}
	*l = lengthFlag(d)
	return nil
}

func (l *lengthFlag) String() string { return time.Duration(*l).String() }

func (l *lengthFlag) Type() string { return "length" }
