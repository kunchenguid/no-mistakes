package tui

import (
	"time"

	"github.com/kunchenguid/no-mistakes/internal/config"
	"github.com/kunchenguid/no-mistakes/internal/display"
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
	if m.run == nil || !m.run.SupportsStepActivity {
		return nil
	}
	var stalled map[types.StepName]time.Duration
	for _, step := range m.steps {
		if !activeStepStatus(step.Status) || step.LastActivityAt == nil {
			continue
		}
		age := time.Duration(now-*step.LastActivityAt) * time.Second
		if display.StepStalled(step.StepName, age, m.quietWarning) {
			if stalled == nil {
				stalled = make(map[types.StepName]time.Duration)
			}
			stalled[step.StepName] = age
		}
	}
	return stalled
}
