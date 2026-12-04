//go:build !unix

package mcserver

import "os/exec"

func configureChildProcess(*exec.Cmd) {}
