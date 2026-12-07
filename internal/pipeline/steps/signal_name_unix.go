//go:build unix

package steps

import (
	"fmt"
	"syscall"

	"golang.org/x/sys/unix"
)

// signalName names a POSIX signal, such as SIGTERM.
func signalName(sig syscall.Signal) string {
	if name := unix.SignalName(sig); name != "" {
		return name
	}
	return fmt.Sprintf("signal %d", int(sig))
}
