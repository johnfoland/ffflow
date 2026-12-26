package main

import (
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"unicode"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/johnfoland/ffflow"
)

// batchHelp says what every workflow does with files.
const batchHelp = `
A folder stands for the matching files directly inside it. Each result goes
beside its input, unless --output-dir or --output is given. An output that
already exists is skipped, unless --overwrite is given. A file that fails
doesn't stop the others.

Exit codes: 0 when nothing failed, 1 when a file failed or the batch was
refused, 2 for wrong usage, 130 when cancelled.`

// addBatchFlags adds the flags every workflow shares.
func addBatchFlags(cmd *cobra.Command, batch *ffflow.Batch, dryRun *bool) {
	flags := cmd.Flags()
	flags.StringVar(&batch.OutputDir, "output-dir", "", "folder to write results to, created when needed")
	flags.StringVar(&batch.Output, "output", "", "file to write; for one input file only")
	flags.BoolVar(&batch.Overwrite, "overwrite", false, "replace outputs that already exist")
	flags.BoolVar(dryRun, "dry-run", false, "show what would be written and skipped, and write nothing")
	cmd.MarkFlagsMutuallyExclusive("output-dir", "output")
}

// checkBatchFlags catches an empty value, as an unset variable in a script
// gives. It would otherwise silently mean the flag's default.
func checkBatchFlags(cmd *cobra.Command) error {
	var err error
	cmd.Flags().Visit(func(flag *pflag.Flag) {
		if err == nil && flag.Value.String() == "" {
			err = fmt.Errorf("--%s needs a value", flag.Name)
		}
	})
	return err
}

// runPlan runs a plan, or only shows it, and tells the user how it went.
func runPlan(cmd *cobra.Command, plan *ffflow.Plan, dryRun bool) error {
	if dryRun {
		showPlan(cmd.OutOrStdout(), plan)
		return nil
	}
	display := newProgressDisplay(cmd.ErrOrStderr())
	results, err := plan.Run(cmd.Context(), display.show)
	if results == nil && err != nil {
		return &runError{error: err}
	}
	showResults(cmd.OutOrStdout(), results)
	if err != nil {
		return &runError{error: err, shown: true}
	}
	return nil
}

func showPlan(w io.Writer, plan *ffflow.Plan) {
	for _, item := range plan.Items() {
		printf(w, "%s\n", planLine(item))
	}
}

func planLine(item ffflow.Item) string {
	if item.Skip {
		return fmt.Sprintf("Would skip %s: it already exists", printable(item.Output))
	}
	return fmt.Sprintf("Would write %s from %s", printable(item.Output), printable(item.Input))
}

// showResults lists the files by what became of them.
func showResults(w io.Writer, results []ffflow.Result) {
	for _, group := range []struct {
		status ffflow.Status
		title  string
	}{
		{ffflow.StatusWritten, "Written"},
		{ffflow.StatusSkipped, "Skipped, already there"},
		{ffflow.StatusNotAttempted, "Cancelled, not written"},
		{ffflow.StatusFailed, "Failed"},
	} {
		var lines []string
		for _, r := range results {
			if r.Status != group.status {
				continue
			}
			line := printable(r.Output)
			if r.Note != "" {
				line += " (" + r.Note + ")"
			}
			if r.Status == ffflow.StatusFailed {
				line = strings.ReplaceAll(r.Err.Error(), "\n", "\n    ")
			}
			lines = append(lines, "  "+line+"\n")
		}
		if len(lines) > 0 {
			printf(w, "%s (%d):\n%s", group.title, len(lines), strings.Join(lines, ""))
		}
	}
}

// progressDisplay shows progress on one changing line in a terminal, and as a
// line per file elsewhere.
type progressDisplay struct {
	w        io.Writer
	terminal bool
}

func newProgressDisplay(w io.Writer) progressDisplay {
	file, ok := w.(*os.File)
	if !ok {
		return progressDisplay{w: w}
	}
	info, err := file.Stat()
	return progressDisplay{w: w, terminal: err == nil && info.Mode()&os.ModeCharDevice != 0}
}

func (d progressDisplay) show(p ffflow.Progress) {
	name := []rune(printable(p.Input))
	if d.terminal {
		// The line has to fit in the terminal for \r to go back to its start.
		const limit = 50
		if len(name) > limit {
			name = append([]rune("…"), name[len(name)-limit+1:]...)
		}
		printf(d.w, "\r\x1b[K[%d/%d] %s %3.0f%%", p.Index+1, p.Total, string(name), 100*p.Fraction)
		if p.Result != nil {
			printf(d.w, "\r\x1b[K")
		}
		return
	}
	if p.Result != nil {
		printf(d.w, "[%d/%d] %s: %s\n", p.Index+1, p.Total, string(name), p.Result.Status)
	}
}

// printable quotes a name that would disturb the output, such as one with a
// newline.
func printable(name string) string {
	if strings.ContainsFunc(name, func(r rune) bool { return !unicode.IsPrint(r) }) {
		return strconv.Quote(name)
	}
	return name
}

// printf ignores errors: not being able to show something doesn't change what
// happens to the files.
func printf(w io.Writer, format string, args ...any) {
	_, _ = fmt.Fprintf(w, format, args...)
}
