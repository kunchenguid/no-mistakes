package config

import (
	"fmt"
	"strings"
)

const (
	// TestNoSurfacePark keeps a no-surface Test verdict parked for a human
	// decision. It is the default, also used when the key is absent or empty.
	TestNoSurfacePark = "park"
	// TestNoSurfaceProceed lets the Test step conclude a no-surface verdict
	// without a park, recorded as the operator's policy, when the repository's
	// commands.test ran and every baseline result passed.
	TestNoSurfaceProceed = "proceed"
)

// ProceedsOnNoSurface reports whether the operator opted into concluding a
// no-surface verdict by policy. Anything but proceed keeps today's park.
func (t Test) ProceedsOnNoSurface() bool {
	return t.NoSurface == TestNoSurfaceProceed
}

func validateTestNoSurface(value string) error {
	switch strings.TrimSpace(value) {
	case "", TestNoSurfacePark, TestNoSurfaceProceed:
		return nil
	default:
		return fmt.Errorf("test.no_surface: %q is not a valid policy (want %q or %q)", value, TestNoSurfacePark, TestNoSurfaceProceed)
	}
}
