//go:build !unix

package steps

import "os/exec"

const shellSignalTrackingSupported = false

func terminatingSignal(*exec.ExitError) string { return "" }
