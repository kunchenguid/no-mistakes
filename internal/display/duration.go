package display

import (
	"fmt"
	"time"

	"github.com/kunchenguid/no-mistakes/internal/types"
)

func CompactDuration(d time.Duration) string {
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

func StepStalled(step types.StepName, age, quietWarning time.Duration) bool {
	return step != types.StepCI && quietWarning > 0 && age >= quietWarning
}
