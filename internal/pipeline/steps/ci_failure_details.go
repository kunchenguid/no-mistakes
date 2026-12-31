package steps

import (
	"cmp"
	"fmt"
	"log/slog"
	"regexp"
	"strings"

	"github.com/kunchenguid/no-mistakes/internal/pipeline"
	"github.com/kunchenguid/no-mistakes/internal/scm"
)

// ciFailureDetailMaxRunes bounds each quoted part of a failure detail, because
// findings travel in every IPC event for the run.
const ciFailureDetailMaxRunes = 200

var (
	ciLogANSI = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]`)
	// ciLogPrefix is what gh and the runner put before a line's own text: the
	// "job<TAB>step<TAB>" columns and the timestamp.
	ciLogPrefix = regexp.MustCompile(`^(?:[^\t]*\t[^\t]*\t)?\x{FEFF}?\d{4}-\d{2}-\d{2}T[\d:.]+Z ?`)
	// Both patterns match only at the start of a line, so prose that merely
	// mentions a failure is not picked. An error line may follow a file position.
	ciLogVerdictLine = regexp.MustCompile(`^(?:--- FAIL:|FAIL(?:ED)?\s+\S|not ok \d|[✖✗✕×] )`)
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

	steps := make([]string, len(checks))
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
				errorLines[i] = firstCIErrorLine(logs[i].Output)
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
		errorLines[0] = firstCIErrorLine(output)
	}

	details := make(map[string]string, len(checks))
	for i, check := range checks {
		var parts []string
		if step := boundedCILogText(steps[i]); step != "" {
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
// ranks below a verdict because a passing test can print one.
func firstCIErrorLine(log string) string {
	var annotation, verdict, errorLine, exitLine string
	keepFirst := func(dst *string, text string) {
		if *dst == "" {
			*dst = text
		}
	}
	for line := range strings.Lines(log) {
		text := ciLogPrefix.ReplaceAllString(line, "")
		text = strings.TrimSpace(ciLogANSI.ReplaceAllString(text, ""))
		message, annotated := strings.CutPrefix(text, "##[error]")
		switch {
		case annotated && ciLogExitLine.MatchString(message):
			keepFirst(&exitLine, message)
		case annotated:
			keepFirst(&annotation, message)
		case ciLogVerdictLine.MatchString(text):
			keepFirst(&verdict, text)
		case ciLogErrorLine.MatchString(text):
			keepFirst(&errorLine, text)
		}
	}
	return boundedCILogText(cmp.Or(annotation, verdict, errorLine, exitLine))
}

// boundedCILogText makes untrusted provider text safe to place in a one-line
// finding: no control characters, single spaces, bounded length.
func boundedCILogText(text string) string {
	text = strings.Map(func(r rune) rune {
		if r < ' ' || r == 0x7f {
			return ' '
		}
		return r
	}, strings.ToValidUTF8(text, ""))
	runes := []rune(sanitizePromptText(text))
	if len(runes) > ciFailureDetailMaxRunes {
		return string(runes[:ciFailureDetailMaxRunes-3]) + "..."
	}
	return string(runes)
}
