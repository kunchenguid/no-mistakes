//go:build unix

package steps

import (
	"fmt"
	"os/exec"
	"syscall"

	"golang.org/x/sys/unix"
)

const shellSignalTrackingSupported = true

func terminatingSignal(ee *exec.ExitError) string {
	if ws, ok := ee.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		return signalName(ws.Signal())
	}
	// sh -c reports a child killed by signal N as exit 128+N. Infer only the
	// termination signals; other codes in that range stay ordinary exits.
	switch sig := syscall.Signal(ee.ExitCode() - 128); sig {
	case syscall.SIGHUP, syscall.SIGINT, syscall.SIGKILL, syscall.SIGTERM:
		return signalName(sig)
	}
	return ""
}

// signalName names a POSIX signal, such as SIGTERM.
func signalName(sig syscall.Signal) string {
	if name := unix.SignalName(sig); name != "" {
		return name
	}
	return fmt.Sprintf("signal %d", int(sig))
}
