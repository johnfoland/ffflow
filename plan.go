package ffflow

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// A Batch says which files a workflow processes and where the results go. It
// is the part of the options every workflow shares.
type Batch struct {
	// Inputs lists files and folders, in the order to process them. A folder
	// stands for the files directly inside it that the workflow accepts, in
	// name order. A file given twice is processed once.
	Inputs []string

	// OutputDir is the folder to write results to, created when needed. When
	// empty, each result goes beside its input.
	OutputDir string

	// Output names the result. It needs exactly one input file, and can't be
	// combined with OutputDir.
	Output string

	// Overwrite replaces outputs that already exist. Otherwise they are
	// skipped.
	Overwrite bool
}

// An Item is one input file of a [Plan] and what will become of it.
type Item struct {
	Input  string
	Output string
	// Skip is true when the output already exists and is to be kept.
	Skip bool
}

// A Plan is a checked batch, ready to run. Planning writes nothing.
type Plan struct {
	make      workflow
	jobs      []job
	overwrite bool
	// protected holds the absolute paths no output may be: every input, and
	// any other file the workflow reads.
	protected []string
}

// job is an Item with the absolute paths to work on, so that a later change
// of the current folder doesn't matter.
type job struct {
	Item
	in, out string
}

// Items lists the plan's files in the order they will be processed.
func (p *Plan) Items() []Item {
	items := make([]Item, len(p.jobs))
	for i, j := range p.jobs {
		items[i] = j.Item
	}
	return items
}

// format is what planning needs to know about a workflow.
type format struct {
	// accepts lists the input extensions, with their dot, in lower case.
	accepts []string
	// outputName gives the default name of an input's result. The result's
	// type is fixed by its extension.
	outputName func(input string) string
	// sources gives the names of the files that a file of this name could be
	// the workflow's result for, or none. The case of their extensions doesn't
	// matter. It is nil when a result is never accepted as an input.
	sources func(name string) []string
}

func (f format) accepted(path string) bool {
	return slices.ContainsFunc(f.accepts, func(ext string) bool { return hasExt(path, ext) })
}

// types names the accepted extensions in a message.
func (f format) types() string {
	last := len(f.accepts) - 1
	if last == 0 {
		return f.accepts[0]
	}
	return strings.Join(f.accepts[:last], ", ") + " or " + f.accepts[last]
}

// newPlan makes every check that comes before running (design.md §2). extra
// lists files the workflow reads besides the inputs.
func newPlan(b Batch, f format, extra ...string) (*Plan, error) {
	inputs, err := findInputs(b.Inputs, f)
	if err != nil {
		return nil, err
	}
	jobs, err := assignOutputs(b, f, inputs)
	if err != nil {
		return nil, err
	}
	p := &Plan{jobs: jobs, overwrite: b.Overwrite}
	for _, path := range extra {
		abs, err := absPath(path)
		if err != nil {
			return nil, err
		}
		p.protected = append(p.protected, abs)
	}
	for _, j := range jobs {
		p.protected = append(p.protected, j.in)
	}
	if err := p.checkOutputs(); err != nil {
		return nil, err
	}
	if _, err := findTools(); err != nil {
		return nil, err
	}
	return p, nil
}

func refuse(format string, args ...any) error {
	return &RefusedError{Err: fmt.Errorf(format, args...)}
}

// checkFile refuses a path that isn't an existing regular file.
func checkFile(what, path string) error {
	if path == "" {
		return refuse("the %s has an empty name", what)
	}
	info, err := os.Stat(path)
	if err != nil {
		return refuse("can't use the %s: %w", what, err)
	}
	if !info.Mode().IsRegular() {
		return refuse("the %s %q is not a file", what, path)
	}
	return nil
}

// findInputs replaces each folder with its files.
func findInputs(paths []string, f format) ([]string, error) {
	if len(paths) == 0 {
		return nil, refuse("no input files or folders given")
	}
	var files []string
	for _, path := range paths {
		if info, err := os.Stat(path); err == nil && info.IsDir() {
			found, err := findInFolder(path, f)
			if err != nil {
				return nil, err
			}
			files = append(files, found...)
			continue
		}
		if err := checkFile("input", path); err != nil {
			return nil, err
		}
		// (DEC-8)
		if !f.accepted(path) {
			return nil, refuse("the input %q is not a file of an accepted type (%s)", path, f.types())
		}
		files = append(files, path)
	}
	return files, nil
}

func findInFolder(dir string, f format) ([]string, error) {
	entries, err := os.ReadDir(dir) // sorted by name
	if err != nil {
		return nil, refuse("can't read the folder: %w", err)
	}
	var names []string
	present := map[string]bool{}
	for _, entry := range entries {
		// macOS keeps a file's metadata in a "._" companion with the same
		// extension on drives such as exFAT ones. It is never media.
		if !f.accepted(entry.Name()) || strings.HasPrefix(entry.Name(), "._") {
			continue
		}
		if info, err := os.Stat(inDir(dir, entry.Name())); err == nil && info.IsDir() {
			continue
		}
		names = append(names, entry.Name())
		present[lowerExt(entry.Name())] = true
	}
	var files []string
	for _, name := range names {
		// Results of earlier runs are not inputs (design.md §2).
		if f.sources != nil && slices.ContainsFunc(f.sources(name), func(source string) bool { return present[lowerExt(source)] }) {
			continue
		}
		path := inDir(dir, name)
		if err := checkFile("input", path); err != nil {
			return nil, err
		}
		files = append(files, path)
	}
	if len(files) == 0 {
		return nil, refuse("the folder %q has no %s files", dir, f.types())
	}
	return files, nil
}

// assignOutputs gives each input its output, drops inputs given twice, and
// refuses different inputs that would share an output.
func assignOutputs(b Batch, f format, inputs []string) ([]job, error) {
	if b.Output != "" && b.OutputDir != "" {
		return nil, refuse("an output file and an output folder can't both be given")
	}

	var jobs []job
	// Jobs by output folder and lower-cased name: only these can collide.
	similar := map[string][]int{}
nextInput:
	for _, input := range inputs {
		dir, name := filepath.Split(input)
		output := dir + f.outputName(name)
		if b.OutputDir != "" {
			output = inDir(b.OutputDir, filepath.Base(output))
		}
		if b.Output != "" {
			if ext := filepath.Ext(output); !hasExt(b.Output, ext) {
				return nil, refuse("the output %q must be a file of type %s", b.Output, ext)
			}
			output = b.Output
		}
		in, err := absPath(input)
		if err != nil {
			return nil, err
		}
		out, err := absPath(output)
		if err != nil {
			return nil, err
		}
		folder, err := resolveFolder(out)
		if err != nil {
			return nil, err
		}

		key := inDir(folder, strings.ToLower(filepath.Base(out)))
		for _, i := range similar[key] {
			other := jobs[i]
			if filepath.Base(other.out) != filepath.Base(out) && !ignoresCase(folder) {
				continue
			}
			if sameFile(other.in, in) {
				continue nextInput
			}
			if b.Output != "" {
				return nil, refuse("an output file can be named for one input file only")
			}
			return nil, refuse("%q and %q would both be written to %q", other.Input, input, output)
		}
		similar[key] = append(similar[key], len(jobs))
		jobs = append(jobs, job{Item: Item{Input: input, Output: output}, in: in, out: out})
	}
	return jobs, nil
}

// checkOutputs refuses an output that is one of the run's own files, whatever
// name or link it is reached through, and marks the outputs to skip (DEC-3).
func (p *Plan) checkOutputs() error {
	protected := statAll(p.protected)
	for i := range p.jobs {
		j := &p.jobs[i]
		if err := checkNotProtected(j.out, protected); err != nil {
			return &RefusedError{Err: err}
		}
		info, err := os.Lstat(j.out)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			j.Skip = false
		case err != nil:
			return refuse("can't check the output: %w", err)
		case info.IsDir():
			return refuse("the output %q is a folder", j.Output)
		default:
			j.Skip = !p.overwrite
		}
	}
	return nil
}

// checkNotProtected fails when output is one of the protected files.
func checkNotProtected(output string, protected []os.FileInfo) error {
	info, err := os.Stat(output)
	if err != nil {
		return nil // Nothing there, or a link to nothing.
	}
	for _, other := range protected {
		if os.SameFile(info, other) {
			return fmt.Errorf("the output %q is also a file this run reads", output)
		}
	}
	return nil
}

// statAll describes the files that exist among paths.
func statAll(paths []string) []os.FileInfo {
	var infos []os.FileInfo
	for _, path := range paths {
		if info, err := os.Stat(path); err == nil {
			infos = append(infos, info)
		}
	}
	return infos
}

// splitExt splits a file name before its extension.
func splitExt(name string) (stem, ext string) {
	ext = filepath.Ext(name)
	return strings.TrimSuffix(name, ext), ext
}

func lowerExt(name string) string {
	stem, ext := splitExt(name)
	return stem + strings.ToLower(ext)
}

func hasExt(path, ext string) bool {
	return strings.EqualFold(filepath.Ext(path), ext)
}

// absPath makes a path absolute without cleaning it. filepath.Abs would turn
// "link/../song.mp3" into "song.mp3", which is another file when link is a
// symlink to a folder.
func absPath(path string) (string, error) {
	if filepath.IsAbs(path) {
		return path, nil
	}
	wd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	return inDir(wd, path), nil
}

// inDir joins without cleaning, for the reason absPath gives.
func inDir(dir, name string) string {
	if dir == "" || os.IsPathSeparator(dir[len(dir)-1]) {
		return dir + name
	}
	return dir + string(filepath.Separator) + name
}

// resolveFolder returns the folder of an absolute output path with symlinks
// resolved. The end of it may not exist yet.
func resolveFolder(output string) (string, error) {
	dir, _ := filepath.Split(output)
	missing := ""
	for {
		info, err := os.Stat(dir)
		if err == nil {
			if !info.IsDir() {
				return "", refuse("the output folder %q is not a folder", dir)
			}
			real, err := filepath.EvalSymlinks(dir)
			if err != nil {
				return "", refuse("can't use the output folder: %w", err)
			}
			return filepath.Join(real, missing), nil
		}
		// A link to nothing can't be created as a folder either.
		trimmed := strings.TrimRight(dir, string(filepath.Separator))
		if _, lerr := os.Lstat(trimmed); lerr == nil || !errors.Is(err, fs.ErrNotExist) {
			return "", refuse("can't use the output folder: %w", err)
		}
		parent, name := filepath.Split(trimmed)
		if parent == "" || parent == dir {
			return "", refuse("can't use the output folder: %w", err)
		}
		dir, missing = parent, filepath.Join(name, missing)
	}
}

// ignoresCase reports whether names differing only in case are one file in
// dir, by looking up something that exists there, or above it, in the other
// case.
func ignoresCase(dir string) bool {
	for {
		entries, _ := os.ReadDir(dir)
		for _, entry := range entries {
			name := entry.Name()
			swapped := strings.ToUpper(name)
			if swapped == name {
				swapped = strings.ToLower(name)
			}
			if swapped == name {
				continue
			}
			info, err := os.Lstat(filepath.Join(dir, name))
			if err != nil {
				continue
			}
			other, err := os.Lstat(filepath.Join(dir, swapped))
			return err == nil && os.SameFile(info, other)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return false
		}
		dir = parent
	}
}

func sameFile(a, b string) bool {
	infoA, errA := os.Stat(a)
	infoB, errB := os.Stat(b)
	return errA == nil && errB == nil && os.SameFile(infoA, infoB)
}
