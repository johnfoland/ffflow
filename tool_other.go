//go:build !unix

package ffflow

import "os/exec"

func isolate(*exec.Cmd) {}
