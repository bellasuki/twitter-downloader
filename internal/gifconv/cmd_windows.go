//go:build windows

package gifconv

import (
	"os/exec"
	"syscall"
)

// configureCmd suppresses the black console window flash when launching ffmpeg.exe
// from a Windows GUI binary (-H=windowsgui).
func configureCmd(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow: true,
	}
}
