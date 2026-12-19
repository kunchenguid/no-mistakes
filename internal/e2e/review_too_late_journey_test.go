//go:build e2e

package e2e

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kunchenguid/no-mistakes/internal/ipc"
	"github.com/kunchenguid/no-mistakes/internal/types"
)

// tooLateScenario builds a canned agent scenario whose Review step returns one
// ask-user finding and whose Test step returns its own ask-user findings, so a
// run parks at Review, closes it on approval, and then parks at the Test gate -
// the exact state a late accepted Review finding arrives in.
func tooLateScenario(t *testing.T, reviewID string, testIDs ...string) string {
	t.Helper()
	reviewFinding := "        - id: \"" + reviewID + "\"\n" +
		"          severity: warning\n" +
		"          file: \"feature.txt\"\n" +
		"          line: 1\n" +
		"          description: \"late review catch\"\n" +
		"          action: ask-user\n"
	testFindings := ""
	for _, id := range testIDs {
		testFindings += "        - id: \"" + id + "\"\n" +
			"          severity: warning\n" +
			"          file: \"feature.txt\"\n" +
			"          line: 2\n" +
			"          description: \"test gate finding\"\n" +
			"          action: ask-user\n"
	}
	cleanTail := "      summary: \"no issues found\"\n" +
		"      risk_level: low\n" +
		"      risk_rationale: \"no risks detected in the diff\"\n" +
		"      risk_scope: source-or-external\n" +
		"      tested:\n" +
		"        - \"fakeagent: simulated test run\"\n" +
		"      testing_summary: \"simulated tests passed\"\n" +
		"      scenarios:\n" +
		"        - name: \"fakeagent: simulated end-to-end scenario\"\n" +
		"          result: pass\n" +
		"          live: true\n" +
		"          evidence: \"fakeagent: simulated test run\"\n" +
		"          reason: \"\"\n" +
		"      verdict: go\n" +
		"      artifacts: []\n"
	content := "actions:\n" +
		"  - match: \"Review the code changes and return structured findings\"\n" +
		"    text: \"review found a late catch\"\n" +
		"    structured:\n" +
		"      findings:\n" +
		reviewFinding +
		"      summary: \"found 1 issue\"\n" +
		"      risk_level: medium\n" +
		"      risk_rationale: \"warning requires human review\"\n" +
		"      risk_scope: source-or-external\n" +
		"  - match: \"You are validating a code change by driving the product itself.\"\n" +
		"    text: \"test gate finding\"\n" +
		"    structured:\n" +
		"      findings:\n" +
		testFindings +
		"      summary: \"targeted test flagged issues\"\n" +
		"      tested:\n" +
		"        - \"fakeagent: simulated test run\"\n" +
		"      testing_summary: \"simulated tests ran\"\n" +
		"      scenarios:\n" +
		"        - name: \"fakeagent: simulated end-to-end scenario\"\n" +
		"          result: pass\n" +
		"          live: true\n" +
		"          evidence: \"fakeagent: simulated test run\"\n" +
		"          reason: \"\"\n" +
		"      verdict: go\n" +
		"      artifacts: []\n" +
		"  - text: \"no issues found\"\n" +
		"    structured:\n" +
		"      findings: []\n" +
		cleanTail
	path := t.TempDir() + "/too-late-scenario.yaml"
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write too-late scenario: %v", err)
	}
	return path
}

// axiRespondRun invokes the real `no-mistakes axi respond` binary and returns
// the combined output plus the process exit code, so the driver-visible
// refusal surface (message, help, exit class) is what the journey asserts on.
func axiRespondRun(t *testing.T, h *Harness, args ...string) (string, int) {
	t.Helper()
	out, err := h.Run(args...)
	code := 0
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		code = exitErr.ExitCode()
	} else if err != nil {
		t.Fatalf("axi respond %v: unexpected failure class: %v\n%s", args, err, out)
	}
	t.Logf("axi respond %v -> exit %d\n%s", args, code, out)
	return out, code
}

// driveToTestGate parks Review, approves it closed, and waits for the Test
// gate to park - the state every late accepted Review finding arrives in.
func driveToTestGate(t *testing.T, h *Harness, branch, intent string) string {
	t.Helper()
	if out, err := h.Run("axi", "run", "--intent", intent, "--skip", "document,lint,pr,ci"); err != nil {
		t.Fatalf("axi run: %v\n%s", err, out)
	}
	run := waitForStepStatus(t, h, branch, types.StepReview, types.StepStatusAwaitingApproval, 60*time.Second)
	if out, err := h.Run("axi", "respond", "--action", "approve"); err != nil {
		t.Fatalf("approve review: %v\n%s", err, out)
	}
	run = waitForStepStatus(t, h, branch, types.StepTest, types.StepStatusAwaitingApproval, 60*time.Second)
	return run.ID
}

// TestAxiReviewTooLateJourney drives the real binary, daemon, and pipeline
// through the late-accepted-Review-finding contract: after the Review gate
// closed, a fix response naming a finding that closed review showed is refused
// with the distinct too-late refusal, records nothing, and never releases or
// disturbs the later gate the run is parked on. An unnamed fix arrives at the
// parked Test gate and is adjudicated by the executor; after the run
// completes, the CLI refuses the same unnamed fix itself before the generic
// not-parked error, while an unknown finding ID keeps that generic refusal.
func TestAxiReviewTooLateJourney(t *testing.T) {
	h := NewHarness(t, SetupOpts{Agent: "claude", Scenario: tooLateScenario(t, "late-review-finding", "test-only")})
	if out, err := h.Run("init"); err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	head := h.CommitChange("late-review-guard", "feature.txt", "feature\n", "add feature")
	runID := driveToTestGate(t, h, "late-review-guard", "exercise the late review finding refusal")

	// 1. A response that names the Review step after it closed is refused with
	// the distinct too-late refusal, not the generic step mismatch.
	out, code := axiRespondRun(t, h, "axi", "respond", "--step", "review", "--action", "fix", "--findings", "late-review-finding")
	if code != 2 {
		t.Fatalf("late --step review fix exit = %d, want 2\n%s", code, out)
	}
	for _, want := range []string{"review has already closed", "too late and nothing was recorded", "late accepted Review finding"} {
		if !strings.Contains(out, want) {
			t.Errorf("late --step review fix output missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "step mismatch") {
		t.Errorf("late --step review fix degraded to the generic step mismatch:\n%s", out)
	}

	// 2. An unnamed fix naming the closed review's finding, sent at the parked
	// Test gate, is adjudicated by the executor and refused as too late with
	// the finding-ID wording.
	out, code = axiRespondRun(t, h, "axi", "respond", "--action", "fix", "--findings", "late-review-finding", "--ignore", "test-only")
	if code != 2 {
		t.Fatalf("unnamed late fix exit = %d, want 2\n%s", code, out)
	}
	for _, want := range []string{"review has already closed", "late-review-finding belongs to that closed review", "too late and nothing was recorded"} {
		if !strings.Contains(out, want) {
			t.Errorf("unnamed late fix output missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "not shown at this gate") {
		t.Errorf("unnamed late fix degraded to the generic unknown-ID refusal:\n%s", out)
	}

	// 3. The too-late responses recorded nothing: the Review gate is closed,
	// the Test gate is still parked, and the run head did not move.
	run := h.RunInfo(runID)
	if run == nil {
		t.Fatalf("run %s disappeared", runID)
	}
	reviewStep, ok := findStep(run.Steps, types.StepReview)
	if !ok || reviewStep.Status != types.StepStatusCompleted {
		t.Fatalf("review step after too-late refusals: %+v", reviewStep)
	}
	testStep, ok := findStep(run.Steps, types.StepTest)
	if !ok || testStep.Status != types.StepStatusAwaitingApproval {
		t.Fatalf("test step after too-late refusals = %+v, want still parked", testStep)
	}
	if run.HeadSHA != head {
		t.Fatalf("run head moved after too-late refusals: %s != %s", run.HeadSHA, head)
	}

	// 4. A --step review approve after the close is refused as too late too.
	out, code = axiRespondRun(t, h, "axi", "respond", "--step", "review", "--action", "approve")
	if code != 2 || !strings.Contains(out, "review has already closed") {
		t.Fatalf("late --step review approve = exit %d:\n%s", code, out)
	}

	// 5. The parked Test gate still answers normally.
	if out, err := h.Run("axi", "respond", "--step", "test", "--action", "approve"); err != nil {
		t.Fatalf("approve test gate: %v\n%s", err, out)
	}
	run = waitForRunIDStatus(t, h, runID, types.RunCompleted, 60*time.Second)
	if run.HeadSHA != head {
		t.Fatalf("completed run head = %s, want the authored %s", run.HeadSHA, head)
	}

	// 6. With no gate parked, the CLI itself refuses an unnamed fix naming a
	// finding the closed review showed, before the generic not-parked error.
	out, code = axiRespondRun(t, h, "axi", "respond", "--run", runID, "--action", "fix", "--findings", "late-review-finding")
	if code != 2 {
		t.Fatalf("completed-run late fix exit = %d, want 2\n%s", code, out)
	}
	for _, want := range []string{"review has already closed", "late-review-finding belongs to that closed review", "too late and nothing was recorded"} {
		if !strings.Contains(out, want) {
			t.Errorf("completed-run late fix output missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "not parked at a gate") {
		t.Errorf("completed-run late fix kept the generic not-parked refusal:\n%s", out)
	}

	// 7. The same unnamed fix naming an ID the closed review never showed
	// keeps the generic refusal: no false too-late positive.
	out, code = axiRespondRun(t, h, "axi", "respond", "--run", runID, "--action", "fix", "--findings", "never-shown-id")
	if code != 1 || !strings.Contains(out, "not parked at a gate") {
		t.Fatalf("unknown-ID unnamed fix = exit %d:\n%s", code, out)
	}
	if strings.Contains(out, "too late") {
		t.Errorf("unknown-ID unnamed fix was refused as too late:\n%s", out)
	}
}

// TestAxiReviewTooLateSharedIDJourney proves the boundary the refinement added:
// when the parked later gate itself shows the ID the closed review also showed,
// the bound gate's own fix validation decides the response, and the too-late
// refusal does not override it.
func TestAxiReviewTooLateSharedIDJourney(t *testing.T) {
	h := NewHarness(t, SetupOpts{Agent: "claude", Scenario: tooLateScenario(t, "shared-late-id", "shared-late-id", "test-only")})
	if out, err := h.Run("init"); err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	h.CommitChange("late-review-shared", "feature.txt", "feature\n", "add feature")
	runID := driveToTestGate(t, h, "late-review-shared", "exercise the shared-ID boundary")

	// A fix naming only the shared ID omits the bound gate's other finding, so
	// the parked Test gate's own validation refuses it - the correctable
	// missing-selection refusal, not the final too-late one.
	out, code := axiRespondRun(t, h, "axi", "respond", "--step", "test", "--action", "fix", "--findings", "shared-late-id")
	if code != 2 {
		t.Fatalf("shared-ID incomplete fix exit = %d, want 2\n%s", code, out)
	}
	if !strings.Contains(out, "test-only not addressed") {
		t.Errorf("shared-ID incomplete fix output missing the bound gate's own refusal:\n%s", out)
	}
	if strings.Contains(out, "too late") || strings.Contains(out, "belongs to that closed review") {
		t.Errorf("shared-ID incomplete fix was refused as too late:\n%s", out)
	}

	// The parked Test gate still answers normally after the refusal.
	if out, err := h.Run("axi", "respond", "--step", "test", "--action", "approve"); err != nil {
		t.Fatalf("approve test gate: %v\n%s", err, out)
	}
	waitForRunIDStatus(t, h, runID, types.RunCompleted, 60*time.Second)
}

// tooLateRetryScenario parks Review on one ask-user finding, passes Test's
// analyzer cleanly, and keeps everything else clean; the run failure the
// journey needs comes from the wrapped agent binary, not the scenario.
func tooLateRetryScenario(t *testing.T, reviewID string) string {
	t.Helper()
	content := "actions:\n" +
		"  - match: \"Review the code changes and return structured findings\"\n" +
		"    text: \"review found a late catch\"\n" +
		"    structured:\n" +
		"      findings:\n" +
		"        - id: \"" + reviewID + "\"\n" +
		"          severity: warning\n" +
		"          file: \"feature.txt\"\n" +
		"          line: 1\n" +
		"          description: \"late review catch\"\n" +
		"          action: ask-user\n" +
		"      summary: \"found 1 issue\"\n" +
		"      risk_level: medium\n" +
		"      risk_rationale: \"warning requires human review\"\n" +
		"      risk_scope: source-or-external\n" +
		"  - match: \"You are validating a code change by driving the product itself.\"\n" +
		"    text: \"tests passed\"\n" +
		"    structured:\n" +
		"      findings: []\n" +
		"      summary: \"targeted test passed\"\n" +
		"      tested:\n" +
		"        - \"fakeagent: simulated test run\"\n" +
		"      testing_summary: \"simulated tests passed\"\n" +
		"      scenarios:\n" +
		"        - name: \"fakeagent: simulated end-to-end scenario\"\n" +
		"          result: pass\n" +
		"          live: true\n" +
		"          evidence: \"fakeagent: simulated test run\"\n" +
		"          reason: \"\"\n" +
		"      verdict: go\n" +
		"      artifacts: []\n" +
		"  - text: \"no issues found\"\n" +
		"    structured:\n" +
		"      findings: []\n" +
		"      summary: \"no issues found\"\n" +
		"      risk_level: low\n" +
		"      risk_rationale: \"no risks detected in the diff\"\n" +
		"      risk_scope: source-or-external\n"
	path := t.TempDir() + "/too-late-retry-scenario.yaml"
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write too-late retry scenario: %v", err)
	}
	return path
}

// TestAxiReviewTooLateRetryJourney proves the carried-review resolution: a
// continuation run started by `axi retry` carries the closed review row
// without its findings payload, and the CLI still refuses an unnamed late fix
// naming that review's finding with the distinct too-late refusal, resolving
// the shown IDs through the source run the retry continues.
func TestAxiReviewTooLateRetryJourney(t *testing.T) {
	h := NewHarness(t, SetupOpts{Agent: "claude", Scenario: tooLateRetryScenario(t, "late-review-finding")})
	if out, err := h.Run("init"); err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	// Wrap the agent binary so the Test step's turn fails with a provider
	// error while the outage flag exists (making the failed run retry-eligible:
	// the carried rows stop before Test), and works normally once the flag is
	// removed - so the continuation run reaches its own Test step with the
	// closed review carried without its findings payload.
	agentLink := filepath.Join(h.BinDir, executableName("claude"))
	healthyDir := filepath.Join(h.BinDir, "healthy")
	if err := os.MkdirAll(healthyDir, 0o755); err != nil {
		t.Fatal(err)
	}
	healthy := filepath.Join(healthyDir, executableName("claude"))
	if err := os.Symlink(h.FakeAgent, healthy); err != nil {
		t.Fatalf("symlink healthy agent: %v", err)
	}
	failFlag := filepath.Join(h.BinDir, "provider-down")
	script := "#!/bin/sh\n" +
		"prompt=$(cat)\n" +
		"case \"$prompt\" in\n" +
		"  *\"You are validating a code change by driving the product itself.\"*)\n" +
		"    if [ -f " + shellQuote(failFlag) + " ]; then echo 'provider processing error' >&2; exit 1; fi ;;\n" +
		"esac\n" +
		"printf '%s' \"$prompt\" | " + shellQuote(healthy) + " \"$@\"\n"
	if err := os.Remove(agentLink); err != nil {
		t.Fatalf("remove agent link: %v", err)
	}
	if err := os.WriteFile(agentLink, []byte(script), 0o755); err != nil {
		t.Fatalf("write agent wrapper: %v", err)
	}
	if err := os.WriteFile(failFlag, nil, 0o600); err != nil {
		t.Fatalf("write outage flag: %v", err)
	}
	t.Cleanup(func() { _ = os.Remove(failFlag) })

	h.CommitChange("late-review-retry", "feature.txt", "feature\n", "add feature")
	if out, err := h.Run("axi", "run", "--intent", "exercise the retry too-late refusal", "--skip", "document,lint,pr,ci"); err != nil {
		t.Fatalf("axi run: %v\n%s", err, out)
	}
	first := waitForStepStatus(t, h, "late-review-retry", types.StepReview, types.StepStatusAwaitingApproval, 60*time.Second)
	// Approving Review closes it, and the respond command keeps driving the
	// run: the Test step's turn hits the outage and the run ends failed, which
	// the respond command reports with exit 1. Both are the journey's design,
	// so the outcome is only checked through the run state.
	if out, err := h.Run("axi", "respond", "--action", "approve"); err != nil {
		t.Logf("approve review drove the run to its designed outage failure: %v\n%s", err, out)
	}
	failed := waitForRunIDStatus(t, h, first.ID, types.RunFailed, 120*time.Second)
	if err := os.Remove(failFlag); err != nil {
		t.Fatalf("clear outage flag: %v", err)
	}

	if out, err := h.Run("axi", "retry", "--run", failed.ID); err != nil {
		t.Logf("retry drove the continuation run: %v\n%s", err, out)
	}
	var retried *ipc.RunInfo
	deadline := time.Now().Add(120 * time.Second)
	for time.Now().Before(deadline) {
		for _, r := range h.Runs() {
			if r.RetryOf != nil && r.RetryOf.RunID == failed.ID {
				r := r
				retried = &r
			}
		}
		if retried != nil && retried.Status.Terminal() {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	if retried == nil || !retried.Status.Terminal() {
		t.Fatalf("continuation run never became terminal; runs=%+v retried=%+v", h.Runs(), retried)
	}
	if retried.RetryOf == nil || retried.RetryOf.RunID != failed.ID {
		t.Fatalf("continuation run RetryOf = %+v, want %s", retried.RetryOf, failed.ID)
	}

	// The continuation run's own review row carries no findings payload, so
	// the shown IDs must resolve through the source run: the unnamed late fix
	// gets the distinct too-late refusal, not the generic not-parked one.
	out, code := axiRespondRun(t, h, "axi", "respond", "--run", retried.ID, "--action", "fix", "--findings", "late-review-finding")
	if code != 2 {
		t.Fatalf("retry-run late fix exit = %d, want 2\n%s", code, out)
	}
	for _, want := range []string{"review has already closed", "late-review-finding belongs to that closed review", "too late and nothing was recorded"} {
		if !strings.Contains(out, want) {
			t.Errorf("retry-run late fix output missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "not parked at a gate") || strings.Contains(out, "no step is awaiting approval") {
		t.Errorf("retry-run late fix kept the generic refusal:\n%s", out)
	}

	// A --step review response on the continuation run is refused as too late
	// through the carried closed review row as well.
	out, code = axiRespondRun(t, h, "axi", "respond", "--run", retried.ID, "--step", "review", "--action", "fix", "--findings", "late-review-finding")
	if code != 2 || !strings.Contains(out, "review has already closed") {
		t.Fatalf("retry-run --step review fix = exit %d:\n%s", code, out)
	}
}
