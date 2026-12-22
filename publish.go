package ffflow

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

// publisher puts finished files in place (design.md §3).
type publisher struct {
	// moveNew moves a file without ever replacing another. It returns an
	// error matching fs.ErrExist when the target exists, and
	// errors.ErrUnsupported when the drive has no such move.
	moveNew func(from, to string) error
}

// publish has make write a file, then gives it the name output. make gets the
// path to write to, in a temporary folder beside output that is gone when
// publish returns. ready runs just before the finished file is moved, and can
// still refuse.
//
// Unless overwriting, a file already at output is kept and the error matches
// fs.ErrExist.
func (p publisher) publish(output string, overwrite bool, make func(path string) error, ready func() error) (err error) {
	dir, _ := filepath.Split(output)
	if err := os.MkdirAll(dir, 0o777); err != nil {
		return err
	}
	work, err := os.MkdirTemp(dir, ".ffflow-")
	if err != nil {
		return err
	}
	defer func() {
		// Once the file is in place, failing to clean up doesn't undo that.
		if rmErr := os.RemoveAll(work); err != nil {
			err = errors.Join(err, rmErr)
		}
	}()

	finished := filepath.Join(work, "output"+filepath.Ext(output))
	if err := make(finished); err != nil {
		return err
	}
	if err := ready(); err != nil {
		return err
	}
	if overwrite {
		return os.Rename(finished, output)
	}
	err = p.moveNew(finished, output)
	if errors.Is(err, errors.ErrUnsupported) {
		// Checking and moving are two steps here, so a file created between
		// them is replaced. Accepted for such drives only (DEC-7).
		if _, statErr := os.Lstat(output); statErr == nil {
			err = fs.ErrExist
		} else if !errors.Is(statErr, fs.ErrNotExist) {
			err = statErr
		} else {
			err = os.Rename(finished, output)
		}
	}
	if errors.Is(err, fs.ErrExist) {
		return errAppeared(output)
	}
	return err
}

func errAppeared(output string) error {
	return fmt.Errorf("%q was written by something else, or for another input, during the run and was kept: %w", output, fs.ErrExist)
}

// moveNew uses whichever of an exclusive rename and a hard link the drive
// has: some have only one of them.
func moveNew(from, to string) error {
	err := renameNew(from, to)
	if !unsupported(err) {
		return err
	}
	err = os.Link(from, to)
	if unsupported(err) {
		return errors.ErrUnsupported
	}
	return err // from goes away with its temporary folder.
}

// unsupported reports whether err means the drive lacks an operation. Linux
// says EINVAL for an exclusive rename and EPERM for a hard link.
func unsupported(err error) bool {
	return errors.Is(err, errors.ErrUnsupported) ||
		errors.Is(err, syscall.EINVAL) || errors.Is(err, syscall.EPERM)
}
