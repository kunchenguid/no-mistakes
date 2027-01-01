package steps

import (
	"cmp"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/charmbracelet/x/ansi"
	"github.com/kunchenguid/no-mistakes/internal/intent"
	"github.com/kunchenguid/no-mistakes/internal/pipeline"
	"github.com/kunchenguid/no-mistakes/internal/safeurl"
	"github.com/kunchenguid/no-mistakes/internal/scm"
)

// ciFailureDetailMaxRunes bounds each quoted part of a failure detail, because
// findings travel in every IPC event for the run.
const ciFailureDetailMaxRunes = 200

var (
	// ciLogPrefix is what gh and the runner put before a line's own text: the
	// "job<TAB>step<TAB>" columns and the timestamp, which GitLab follows with a
	// stream marker.
	ciLogPrefix = regexp.MustCompile(`^(?:[^\t]*\t[^\t]*\t)?\x{FEFF}?(\d{4}-\d{2}-\d{2}T[\d:.]+Z)(?: [0-9a-f]{2}[OE][ +]| )?`)
	// Both patterns match only at the start of a line, so prose that merely
	// mentions a failure is not picked. An error line may follow a file position.
	// Go's own timeout panic is a verdict: no test is named as failed, so the
	// package's FAIL line after it would otherwise hide the cause.
	ciLogVerdictLine = regexp.MustCompile(`^(?:--- FAIL:|panic: test timed out after |FAIL(?:ED)?\s+\S|not ok \d|[✖✗✕×] )`)
	ciLogErrorLine   = regexp.MustCompile(`^(?:\S+:\d+(?::\d+)?:? )?(?i:error|fatal|panic)(?:\[\w+\]|\s\w+)?:`)
	ciLogExitLine    = regexp.MustCompile(`^Process completed with exit code \d+\.?$`)
)

// ciFailureDetails reads, under ci.failure_details, which step failed each
// check and the first error line of its log, keyed by checkTrackingKey. A read
// that fails leaves that part out; the only error is a provider plugin's
// contract violation, as in fetchCILogOutput.
func ciFailureDetails(sctx *pipeline.StepContext, host scm.Host, pr *scm.PR, failing []scm.Check) (map[string]string, error) {
	if sctx.Config == nil || !sctx.Config.CI.FailureDetails {
		return nil, nil
	}
	bots := scm.ReviewBotsFor(requiredReviews(sctx))
	var checks []scm.Check
	var targets []scm.CheckTarget
	for _, check := range failing {
		if _, bot := scm.ReviewBotForCheck(bots, check); bot || check.ExternalReview != "" {
			continue
		}
		checks = append(checks, check)
		targets = append(targets, scm.CheckTarget{Name: check.Name, ProviderID: check.ProviderID})
	}
	if len(checks) == 0 {
		return nil, nil
	}

	steps := make([]scm.FailedStep, len(checks))
	if stepHost, ok := host.(scm.FailedStepHost); ok {
		steps = stepHost.FailedSteps(sctx.Ctx, checks)
	}
	errorLines := make([]string, len(checks))
	// Without per-check logs, combined output can be attributed only when a
	// single check failed.
	if targeted, ok := host.(scm.TargetedFailedCheckLogsHost); ok && host.Capabilities().FailedCheckLogs {
		logs, err := targeted.FetchFailedCheckTargetLogs(sctx.Ctx, pr, sctx.Run.Branch, sctx.Run.HeadSHA, targets)
		if err != nil {
			slog.Warn("failed to fetch CI logs for failure details", "err", err)
		}
		for i := range logs {
			if i < len(errorLines) {
				errorLines[i] = firstCIErrorLine(logs[i].Output, steps[i])
			}
		}
	} else if host.Capabilities().FailedCheckLogs && len(checks) == 1 {
		output, err := host.FetchFailedCheckLogs(sctx.Ctx, pr, sctx.Run.Branch, sctx.Run.HeadSHA, []string{checks[0].Name})
		if err != nil && pluginPollFailsStep(err) {
			return nil, err
		}
		if err != nil {
			slog.Warn("failed to fetch CI logs for failure details", "err", err)
		}
		errorLines[0] = firstCIErrorLine(output, steps[0])
	}

	details := make(map[string]string, len(checks))
	for i, check := range checks {
		var parts []string
		if step := boundedCILogText(steps[i].Name); step != "" {
			parts = append(parts, fmt.Sprintf("step %q", step))
		}
		if errorLines[i] != "" {
			parts = append(parts, errorLines[i])
		}
		if len(parts) > 0 {
			details[checkTrackingKey(check)] = strings.Join(parts, " - ")
		}
	}
	return details, nil
}

// firstCIErrorLine returns the line of a job log that best states why it
// failed, taking the first line of the strongest kind present: a runner
// ##[error] annotation, a test runner's failure verdict, a line that opens with
// an error marker, and last the runner's own exit-code line. A plain error line
// ranks below a verdict because a passing test can print one. When the failed
// step's times are known, only lines stamped within it are read, and a line
// without a timestamp belongs with the one before it. The previous step can
// share the step's first second, so a later line is preferred. The step's own
// exit-code line in its final second ends the reading, because what follows
// belongs to the next step. Without that line, or when the step starts and ends
// in one second, a neighbour's lines cannot be told apart: best effort.
func firstCIErrorLine(log string, step scm.FailedStep) string {
	// Each holds the annotation, verdict, error line, and exit line.
	var inner, whole [4]string
	keepFirst := func(dst *string, text string) {
		if *dst == "" {
			*dst = text
		}
	}
	windowed := !step.StartedAt.IsZero() && !step.CompletedAt.IsZero()
	// Step times are truncated to whole seconds.
	end := step.CompletedAt.Add(time.Second)
	inStep, clear, finalSecond := true, !windowed, false
	for line := range strings.Lines(log) {
		if prefix := ciLogPrefix.FindStringSubmatch(line); prefix != nil {
			line = line[len(prefix[0]):]
			if at, err := time.Parse(time.RFC3339Nano, prefix[1]); err == nil && windowed {
				inStep = !at.Before(step.StartedAt) && at.Before(end)
				clear = !at.Before(step.StartedAt.Add(time.Second))
				finalSecond = step.CompletedAt.After(step.StartedAt) && !at.Before(step.CompletedAt)
			}
		}
		if !inStep {
			continue
		}
		text := strings.TrimSpace(ansi.Strip(line))
		message, annotated := strings.CutPrefix(text, "##[error]")
		var kind int
		switch {
		case annotated && ciLogExitLine.MatchString(message):
			kind, text = 3, message
		case annotated:
			kind, text = 0, message
		case ciLogVerdictLine.MatchString(text):
			kind = 1
		case ciLogErrorLine.MatchString(text):
			kind = 2
		default:
			continue
		}
		keepFirst(&whole[kind], text)
		if clear {
			keepFirst(&inner[kind], text)
		}
		if kind == 3 && finalSecond {
			break
		}
	}
	return boundedCILogText(cmp.Or(inner[0], inner[1], inner[2], whole[0], whole[1], whole[2], inner[3], whole[3]))
}

// boundedCILogText makes untrusted provider text safe to place in a one-line
// finding: no escape sequences or control characters, URL credentials and common
// token formats redacted, single spaces, bounded length. Redaction precedes the
// cut, which could otherwise leave part of a token behind.
func boundedCILogText(text string) string {
	text = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, ansi.Strip(strings.ToValidUTF8(text, "")))
	text = intent.RedactSecrets(safeurl.RedactText(text))
	runes := []rune(sanitizePromptText(text))
	if len(runes) > ciFailureDetailMaxRunes {
		return string(runes[:ciFailureDetailMaxRunes-3]) + "..."
	}
	return string(runes)
}
