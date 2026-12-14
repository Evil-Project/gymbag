//go:build !unix

package server

// staticOpenNonblock is 0 where opening a file can't block on a FIFO.
const staticOpenNonblock = 0
