//go:build !darwin && !linux

package ffflow

import "errors"

func renameNew(_, _ string) error { return errors.ErrUnsupported }
