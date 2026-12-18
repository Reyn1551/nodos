//go:build windows

package client

import "errors"

// Process signalling is Linux-only; these stubs keep the package buildable on Windows dev machines.
func signalProcess(int, bool) error {
	return errors.New("process signals are not supported on windows")
}

func processAlive(int) bool { return false }
