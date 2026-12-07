//go:build !unix

package steps

import "os/exec"

func terminatingSignal(*exec.ExitError) string { return "" }
