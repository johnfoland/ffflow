package ffflow

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"slices"
)

// Status is what became of an input file.
type Status int

const (
	// StatusWritten means the output was written.
	StatusWritten Status = iota + 1
	// StatusSkipped means the output already existed and was kept.
	StatusSkipped
	// StatusFailed means the file failed; the others are not affected.
	StatusFailed
	// StatusNotAttempted means the run was cancelled before the file was
	// finished. Nothing is left of an unfinished output.
	StatusNotAttempted
)

func (s Status) String() string {
	switch s {
	case StatusWritten:
		return "written"
	case StatusSkipped:
		return "skipped"
	case StatusFailed:
		return "failed"
	case StatusNotAttempted:
		return "not attempted"
	}
	return "unknown"
}

// A Result says what became of one input file.
type Result struct {
	Input  string
	Output string
	Status Status
	// Note says what a written output leaves out of its input, or what the
	// input lacked, for people to read. It is empty when there is nothing to
	// say.
	Note string
	// Err is a [*FileError] for a failed file, the context's error for one
	// that was not attempted, and nil otherwise.
	Err error
}

// Progress is a report from a running plan: a file has started, has got
// further, or is done with.
type Progress struct {
	Index  int // The file's position in the plan, from 0.
	Total  int // The number of files in the plan.
	Input  string
	Output string
	// Fraction is how far through the file the run is, from 0 to 1. It stays
	// 0 when the length of the input isn't known.
	Fraction float64
	// Result is set on the last report for a file.
	Result *Result
}

// workflow makes one output file. It writes to staged, whose folder is empty
// and is its own to use, and reports how far it is, from 0 to 1.
// It returns the note for the Result.
type workflow func(ctx context.Context, t tools, input, staged string, progress func(float64)) (note string, err error)

// Run processes the plan's files one at a time, in order, and returns a
// result for each. A file that fails doesn't stop the others (DEC-1).
//
// The outputs are checked again first, since files may have changed since
// planning, so a file can be skipped although the plan didn't say so, and the
// other way round. The run can also be refused; it then returns no results.
//
// The error is nil when every file was written or skipped. Otherwise it wraps
// the [*FileError] of each failed file and, if the run was cancelled, the
// context's error; or it is a [*RefusedError] or [ErrFFmpegNotFound].
//
// If report isn't nil, Run calls it from its own goroutine, and waits for it
// to return.
func (p *Plan) Run(ctx context.Context, report func(Progress)) ([]Result, error) {
	t, err := findTools()
	if err != nil {
		return nil, err
	}
	current := *p
	current.jobs = slices.Clone(p.jobs)
	if err := current.checkOutputs(); err != nil {
		return nil, err
	}
	if report == nil {
		report = func(Progress) {}
	}

	r := run{Plan: &current, tools: t}
	results := make([]Result, len(r.jobs))
	var failures []error
	cancelled := false
	for i, j := range r.jobs {
		event := Progress{Index: i, Total: len(r.jobs), Input: j.Input, Output: j.Output}
		result := Result{Input: j.Input, Output: j.Output}
		switch {
		case j.Skip:
			result.Status = StatusSkipped
		case ctx.Err() != nil:
			result.Status, result.Err = StatusNotAttempted, ctx.Err()
		default:
			report(event)
			note, err := r.process(ctx, j, func(fraction float64) {
				event.Fraction = fraction
				report(event)
			})
			switch {
			case err == nil:
				result.Status, result.Note = StatusWritten, note
				event.Fraction = 1
			case ctx.Err() != nil:
				result.Status, result.Err = StatusNotAttempted, ctx.Err()
			default:
				failure := &FileError{Input: j.Input, Err: err}
				if tool, ok := errors.AsType[*toolError](err); ok {
					failure.Diagnostics = tool.diagnostics
				}
				result.Status, result.Err = StatusFailed, failure
				failures = append(failures, failure)
			}
		}
		cancelled = cancelled || result.Status == StatusNotAttempted
		results[i] = result
		event.Result = &result
		report(event)
	}
	if cancelled {
		failures = append([]error{ctx.Err()}, failures...)
	}
	return results, errors.Join(failures...)
}

// run is a plan being carried out.
type run struct {
	*Plan
	tools   tools
	written []string
}

func (r *run) process(ctx context.Context, j job, progress func(float64)) (note string, err error) {
	// Checked before the work, to not do it in vain, and again after it.
	check := func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		return r.checkOutput(j)
	}
	if err := check(); err != nil {
		return "", err
	}
	err = publisher{moveNew: moveNew}.publish(j.out, r.overwrite, func(staged string) (err error) {
		note, err = r.make(ctx, r.tools, j.in, staged, progress)
		return err
	}, check)
	if err == nil {
		r.written = append(r.written, j.out)
	}
	return note, err
}

// checkOutput fails when writing a job's output would replace a file that has
// to be kept.
func (r *run) checkOutput(j job) error {
	if _, err := os.Lstat(j.out); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if !r.overwrite {
		return errAppeared(j.out)
	}
	if err := checkNotProtected(j.out, statAll(r.protected)); err != nil {
		return err
	}
	// Planning can't foresee every way in which two names are one file: a
	// drive may, for example, treat two spellings of an accent as equal.
	for _, other := range r.written {
		if sameEntry(other, j.out) {
			return errAppeared(j.out)
		}
	}
	return nil
}

func sameEntry(a, b string) bool {
	infoA, errA := os.Lstat(a)
	infoB, errB := os.Lstat(b)
	return errA == nil && errB == nil && os.SameFile(infoA, infoB)
}
