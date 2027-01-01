package steps

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/kunchenguid/no-mistakes/internal/config"
	"github.com/kunchenguid/no-mistakes/internal/db"
	"github.com/kunchenguid/no-mistakes/internal/pipeline"
	"github.com/kunchenguid/no-mistakes/internal/scm"
)

// fakeFailureHost answers the two optional reads ci.failure_details makes and
// counts them. The embedded nil scm.Host panics on any other provider call.
type fakeFailureHost struct {
	scm.Host
	steps     map[string]scm.FailedStep
	logs      map[string]scm.FailedCheckLog
	logsErr   error
	asked     []string
	stepReads int
	logReads  int
}

func (h *fakeFailureHost) Capabilities() scm.Capabilities {
	return scm.Capabilities{FailedCheckLogs: true}
}

func (h *fakeFailureHost) FailedSteps(_ context.Context, checks []scm.Check) []scm.FailedStep {
	h.stepReads++
	out := make([]scm.FailedStep, len(checks))
	for i, check := range checks {
		out[i] = h.steps[check.ProviderID]
	}
	return out
}

func (h *fakeFailureHost) FetchFailedCheckTargetLogs(_ context.Context, _ *scm.PR, _, _ string, targets []scm.CheckTarget) ([]scm.FailedCheckLog, error) {
	h.logReads++
	if h.logsErr != nil {
		return nil, h.logsErr
	}
	out := make([]scm.FailedCheckLog, len(targets))
	for i, target := range targets {
		h.asked = append(h.asked, target.Name)
		out[i] = h.logs[target.ProviderID]
	}
	return out, nil
}

func failureDetailsContext(on bool) *pipeline.StepContext {
	return &pipeline.StepContext{
		Ctx:    context.Background(),
		Run:    &db.Run{Branch: "feature", HeadSHA: "abc123"},
		Config: &config.Config{CI: config.CI{FailureDetails: on}},
		Log:    func(string) {},
	}
}

func describeFailures(t *testing.T, host scm.Host, on bool, checks []scm.Check) []string {
	t.Helper()
	details, err := ciFailureDetails(failureDetailsContext(on), host, &scm.PR{Number: "42"}, checks)
	if err != nil {
		t.Fatalf("ciFailureDetails error = %v", err)
	}
	names := make([]string, 0, len(checks))
	for _, check := range checks {
		names = append(names, check.Name)
	}
	var descriptions []string
	for _, item := range ciObservationFindings(ciIssues{checks: checks, failing: names, failureDetails: details}).Items {
		descriptions = append(descriptions, item.Description)
	}
	return descriptions
}

func failedCheck(name, id string) scm.Check {
	return scm.Check{Name: name, ProviderID: id, Bucket: scm.CheckBucketFail, State: "FAILURE", Link: "https://ci.example/" + id}
}

func TestCIFailureDetails_OffAddsNoReadAndKeepsTheDescription(t *testing.T) {
	t.Parallel()
	host := &fakeFailureHost{steps: map[string]scm.FailedStep{"1": {Name: "Run tests"}}}
	got := describeFailures(t, host, false, []scm.Check{failedCheck("test", "1")})
	if want := []string{"CI check failing: test - provider reported failure - https://ci.example/1"}; !slices.Equal(got, want) {
		t.Errorf("descriptions = %q, want %q", got, want)
	}
	if host.stepReads != 0 || host.logReads != 0 {
		t.Errorf("reads = %d steps, %d logs, want none", host.stepReads, host.logReads)
	}
}

// Two same-named checks must each carry their own job's failure.
func TestCIFailureDetails_NamesEachChecksOwnStepAndError(t *testing.T) {
	t.Parallel()
	host := &fakeFailureHost{
		steps: map[string]scm.FailedStep{"1": {Name: "Run tests"}, "2": {Name: "Check schema"}},
		logs: map[string]scm.FailedCheckLog{
			"1": {Output: "test\tUNKNOWN STEP\t2026-12-31T18:09:46.1Z --- FAIL: TestParse (0.00s)\n"},
			"2": {Output: "##[error]schema.json is out of date\n"},
		},
	}
	got := describeFailures(t, host, true, []scm.Check{failedCheck("test", "1"), failedCheck("test", "2")})
	want := []string{
		`CI check failing: test - provider reported failure - https://ci.example/1 - step "Run tests" - --- FAIL: TestParse (0.00s)`,
		`CI check failing: test - provider reported failure - https://ci.example/2 - step "Check schema" - schema.json is out of date`,
	}
	if !slices.Equal(got, want) {
		t.Errorf("descriptions = %q\nwant %q", got, want)
	}
	if host.stepReads != 1 || host.logReads != 1 {
		t.Errorf("reads = %d steps, %d logs, want one of each", host.stepReads, host.logReads)
	}
}

func TestCIFailureDetails_QuotesOnlyTheFailedStepsLines(t *testing.T) {
	t.Parallel()
	line := func(at, text string) string {
		return "build\tUNKNOWN STEP\t2026-12-31T" + at + "Z " + text + "\n"
	}
	started := time.Date(2026, 12, 31, 18, 10, 0, 0, time.UTC)
	completed := started.Add(5 * time.Second)
	host := &fakeFailureHost{
		steps: map[string]scm.FailedStep{
			"1": {Name: "\x1b[31mBuild\x1b[0m\u009ball", StartedAt: started, CompletedAt: completed},
			"2": {Name: "Test", StartedAt: started, CompletedAt: completed},
			"3": {Name: "Unit", StartedAt: started, CompletedAt: completed},
			"4": {Name: "Quick", StartedAt: started, CompletedAt: started},
		},
		logs: map[string]scm.FailedCheckLog{"3": {Output: line("18:10:02.0000000", "error: refused") +
			line("18:10:05.1000000", "--- FAIL: TestB (0.00s)") +
			line("18:10:05.2000000", "##[error]Process completed with exit code 1.") +
			line("18:10:05.3000000", "##[error]neighbour after")}, "4": {Output: line("18:10:00.1000000", "##[error]Process completed with exit code 1.") +
			line("18:10:00.5000000", "error: quick failure")}, "2": {Output: line("18:10:00.3000000", "error: only in the shared second") +
			line("18:10:02.0000000", "##[error]Process completed with exit code 1.")}, "1": {Output: line("18:09:50.1000000", "##[error]unused variable") +
			line("18:09:59.9000000", "--- FAIL: TestAdvisory (0.00s)") +
			"##[error]more advisory output\n" +
			line("18:10:00.0500000", "##[error]neighbour before") +
			line("18:10:02.2000000", "error: cannot find module") +
			line("18:10:05.0500000", "##[error]Process completed with exit code 1.") +
			line("18:10:05.9000000", "##[error]neighbour after") +
			line("18:10:06.0000000", "##[error]cleanup failed")}},
	}
	got := describeFailures(t, host, true, []scm.Check{failedCheck("build", "1"), failedCheck("test", "2"), failedCheck("unit", "3"), failedCheck("quick", "4")})
	want := []string{
		`CI check failing: build - provider reported failure - https://ci.example/1 - step "Build all" - error: cannot find module`,
		`CI check failing: test - provider reported failure - https://ci.example/2 - step "Test" - error: only in the shared second`,
		`CI check failing: unit - provider reported failure - https://ci.example/3 - step "Unit" - --- FAIL: TestB (0.00s)`,
		`CI check failing: quick - provider reported failure - https://ci.example/4 - step "Quick" - error: quick failure`,
	}
	if !slices.Equal(got, want) {
		t.Errorf("descriptions = %q\nwant %q", got, want)
	}
}

func TestCIFailureDetails_UnreadableLogStillReportsTheCheck(t *testing.T) {
	t.Parallel()
	host := &fakeFailureHost{logsErr: errors.New("HTTP 502")}
	got := describeFailures(t, host, true, []scm.Check{failedCheck("test", "1")})
	if want := []string{"CI check failing: test - provider reported failure - https://ci.example/1"}; !slices.Equal(got, want) {
		t.Errorf("descriptions = %q, want %q", got, want)
	}
}

func TestCIFailureDetails_NeverReadsAReviewBotCheck(t *testing.T) {
	t.Parallel()
	bot := scm.Check{Name: "Greptile Review", ProviderID: "9", App: "greptile-apps", Bucket: scm.CheckBucketFail, State: "FAILURE"}
	host := &fakeFailureHost{}
	if _, err := ciFailureDetails(failureDetailsContext(true), host, nil, []scm.Check{bot}); err != nil {
		t.Fatal(err)
	}
	if host.stepReads != 0 || host.logReads != 0 {
		t.Errorf("reads = %d steps, %d logs for a review bot alone, want none", host.stepReads, host.logReads)
	}
	if _, err := ciFailureDetails(failureDetailsContext(true), host, nil, []scm.Check{bot, failedCheck("test", "1")}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(host.asked, []string{"test"}) {
		t.Errorf("logs requested for %q, want only the code check", host.asked)
	}
}

func TestFirstCIErrorLine(t *testing.T) {
	t.Parallel()
	const gh = "test (core)\tUNKNOWN STEP\t2026-12-31T18:09:46.4451018Z "
	for _, tc := range []struct{ name, log, want string }{
		{"empty log", "", ""},
		{"no error stated", gh + "PASS\n" + gh + "Post job cleanup.\n", ""},
		{"cause wins over the exit line", gh + "    --- FAIL: TestA/sub (0.00s)\n" + gh + "FAIL\n" + gh + "##[error]Process completed with exit code 1.\n", "--- FAIL: TestA/sub (0.00s)"},
		{"a passing test's error output does not hide the failure", gh + "error: refused\n" + gh + "--- PASS: TestA (0.00s)\n" + gh + "--- FAIL: TestB (0.00s)\n", "--- FAIL: TestB (0.00s)"},
		{"a test timeout is the cause, not the package verdict after it", gh + "error: refused\n" + gh + "panic: test timed out after 15m0s\n" + gh + "FAIL\tpkg/a\t900.051s\n", "panic: test timed out after 15m0s"},
		{"a passing test's panic output does not hide the failure", gh + "panic: provoked\n" + gh + "--- FAIL: TestB (0.00s)\n", "--- FAIL: TestB (0.00s)"},
		{"credentials are redacted", gh + "fatal: clone https://user:hunter2@example.com/r with ghp_" + strings.Repeat("a", 36) + "\n", "fatal: clone https://redacted@example.com/r with [REDACTED]"},
		{"exit line is the last resort", gh + "make: stopped\n" + gh + "##[error]Process completed with exit code 2.\n", "Process completed with exit code 2."},
		{"colored compiler error with a position", gh + "\x1b[31msrc/a.ts:3:7 error TS2322: Type mismatch\x1b[0m\n", "src/a.ts:3:7 error TS2322: Type mismatch"},
		{"gitlab timestamp and stream marker", "2026-12-31T18:09:46.445101Z 00O --- FAIL: TestX\n", "--- FAIL: TestX"},
		{"gitlab continuation on stderr", "2026-12-31T18:09:46.445101Z 01E+Error: boom\n", "Error: boom"},
		{"rust error code", "error[E0308]: mismatched types\n", "error[E0308]: mismatched types"},
		{"prose about errors is skipped", "0 errors found\nerror handling is enabled\nfailed: 0\nError: boom\n", "Error: boom"},
		{"control characters become spaces", "Error: a\x00b\x07\x7fc\u0085d\u009be\n", "Error: a b c d e"},
		{"charset selection is removed", "\x1b(BError: boom\x1b(B\x1b[m\n", "Error: boom"},
		{"hyperlinks ended by BEL or ST are removed", "\x1b]8;;https://a.example\x07Error\x1b]8;;\x07: \x1b]8;;https://b.example\x1b\\boom\x1b]8;;\x1b\\\n", "Error: boom"},
	} {
		if got := firstCIErrorLine(tc.log, scm.FailedStep{}); got != tc.want {
			t.Errorf("%s: firstCIErrorLine = %q, want %q", tc.name, got, tc.want)
		}
	}
	// The cut falls inside the token, which must not leave its start behind.
	cutToken := firstCIErrorLine("Error: "+strings.Repeat("x", 180)+" ghp_"+strings.Repeat("a", 36), scm.FailedStep{})
	if strings.Contains(cutToken, "ghp_") {
		t.Errorf("token at the cut = %q, want it redacted", cutToken)
	}
	long := firstCIErrorLine("Error: "+strings.Repeat("é", 5000), scm.FailedStep{})
	if n := utf8.RuneCountInString(long); n != ciFailureDetailMaxRunes || !utf8.ValidString(long) {
		t.Errorf("long line kept %d runes (valid UTF-8: %t), want %d", n, utf8.ValidString(long), ciFailureDetailMaxRunes)
	}
}
