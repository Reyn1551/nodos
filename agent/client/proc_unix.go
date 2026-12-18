//go:build !windows

package client

import "syscall"

func signalProcess(pid int, kill bool) error {
	sig := syscall.SIGTERM
	if kill {
		sig = syscall.SIGKILL
	}
	return syscall.Kill(pid, sig)
}

func processAlive(pid int) bool {
	return syscall.Kill(pid, 0) == nil
}
