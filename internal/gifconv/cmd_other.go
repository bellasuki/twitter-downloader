//go:build !windows

package gifconv

import "os/exec"

func configureCmd(_ *exec.Cmd) {}
