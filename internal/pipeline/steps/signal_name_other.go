//go:build !unix

package steps

import (
	"fmt"
	"syscall"
)

// signalName names a signal by number: only POSIX reports signal provenance.
func signalName(sig syscall.Signal) string {
	return fmt.Sprintf("signal %d", int(sig))
}
