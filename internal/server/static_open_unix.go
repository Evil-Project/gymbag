//go:build unix

package server

import "syscall"

// staticOpenNonblock keeps openVisible's final open from blocking on a FIFO. It has no effect on the regular files
// and directories that openVisible goes on to serve.
const staticOpenNonblock = syscall.O_NONBLOCK
