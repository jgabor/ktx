//go:build !unix

package experiment

import (
	"os/exec"
	"syscall"
)

// Refuse before the command starts: without a process group, a timeout could
// not stop the command's descendants.
func configureProcessGroup(*exec.Cmd) error { return errProcessGroupUnsupported }

func killProcessGroup(int, syscall.Signal) error { return errProcessGroupUnsupported }
