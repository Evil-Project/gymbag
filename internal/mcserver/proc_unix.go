//go:build unix

package mcserver

import (
	"os/exec"
	"syscall"
)

// configureChildProcess detaches the managed server process into its own
// session so JLine cannot grab /dev/tty and terminal signals hit Gymbag first.
func configureChildProcess(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setsid = true
}
