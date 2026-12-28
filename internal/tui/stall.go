package tui

import (
	"fmt"
	"time"

	"github.com/kunchenguid/no-mistakes/internal/config"
	"github.com/kunchenguid/no-mistakes/internal/ipc"
	"github.com/kunchenguid/no-mistakes/internal/paths"
	"github.com/kunchenguid/no-mistakes/internal/types"
)

func defaultQuietWarning() time.Duration {
	return config.DefaultStepQuietWarning
}

// configuredQuietWarning reads the same global threshold AXI status uses. A
// malformed or unreadable config keeps the rendered default rather than
// failing an already-running attach.
func configuredQuietWarning() time.Duration {
	p, err := paths.New()
	if err != nil {
		return defaultQuietWarning()
	}
	cfg, err := config.LoadGlobal(p.ConfigFile())
	if err != nil || cfg.StepQuietWarning <= 0 {
		return defaultQuietWarning()
	}
	return cfg.StepQuietWarning
}

func quietWarningOrDefault(d time.Duration) time.Duration {
	if d > 0 {
		return d
	}
	return defaultQuietWarning()
}

// stepStalledAt is the single definition of the TUI's stalled presentation:
// an active step whose last recorded activity is at least the configured quiet
// warning old. It is derived presentation only and never mutates step state.
func stepStalledAt(step ipc.StepResultInfo, quiet time.Duration, now time.Time) bool {
	switch step.Status {
	case types.StepStatusRunning, types.StepStatusFixing:
	default:
		return false
	}
	if step.LastActivityAt == nil {
		return false
	}
	return now.Sub(time.Unix(*step.LastActivityAt, 0)) >= quietWarningOrDefault(quiet)
}

func (m Model) stepStalled(step ipc.StepResultInfo) bool {
	return stepStalledAt(step, m.quietWarning, time.Now())
}

func formatStalledFor(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm%ds", int(d.Minutes()), int(d.Seconds())%60)
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh%dm", int(d.Hours()), int(d.Minutes())%60)
	default:
		return fmt.Sprintf("%dd%dh", int(d.Hours())/24, int(d.Hours())%24)
	}
}
