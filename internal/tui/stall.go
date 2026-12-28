package tui

import (
	"fmt"
	"time"

	"github.com/kunchenguid/no-mistakes/internal/config"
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

func activeStepStatus(status types.StepStatus) bool {
	return status == types.StepStatusRunning || status == types.StepStatusFixing
}

func (m Model) stalledSteps(now int64) map[types.StepName]time.Duration {
	var stalled map[types.StepName]time.Duration
	for _, step := range m.steps {
		if !activeStepStatus(step.Status) || step.LastActivityAt == nil ||
			(step.StepName == types.StepCI && m.run != nil && m.run.CIReady) {
			continue
		}
		age := time.Duration(now-*step.LastActivityAt) * time.Second
		if age >= m.quietWarning {
			if stalled == nil {
				stalled = make(map[types.StepName]time.Duration)
			}
			stalled[step.StepName] = age
		}
	}
	return stalled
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
