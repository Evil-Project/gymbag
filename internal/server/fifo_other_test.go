//go:build !unix

package server

import "errors"

func mkfifo(string) error { return errors.New("FIFOs need a Unix system") }
