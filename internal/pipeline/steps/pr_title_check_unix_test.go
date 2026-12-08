//go:build unix

package steps

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kunchenguid/no-mistakes/internal/agent"
	"github.com/kunchenguid/no-mistakes/internal/config"
	"github.com/kunchenguid/no-mistakes/internal/pipeline"
)

// featOnlyTitleCheck accepts only titles of type feat, records every title it
// was given, and explains a rejection on stderr like a title linter does.
func featOnlyTitleCheck(t *testing.T) (command, seenFile string) {
	t.Helper()
	seenFile = filepath.Join(t.TempDir(), "titles.log")
	command = `title=$(cat); printf '%s\n' "$title" >> '` + seenFile + `'; case "$title" in "feat: "*) exit 0 ;; esac; echo "type must be feat" >&2; exit 1`
	return command, seenFile
}

// titleSequenceAgent answers the first draft with a full PR (title and body)
// and every later call, a title-only redraft, with the next title in order.
func titleSequenceAgent(titles ...string) *mockAgent {
	call := 0
	return &mockAgent{name: "test", runFn: func(context.Context, agent.RunOpts) (*agent.Result, error) {
		title := titles[len(titles)-1]
		if call < len(titles) {
			title = titles[call]
		}
		call++
		data, _ := json.Marshal(prContent{Title: title, Body: "## What Changed\n\n- drafted"})
		return &agent.Result{Output: data}, nil
	}}
}

func titleCheckedPRContext(t *testing.T, ag *mockAgent, command string, attempts int) (*pipeline.StepContext, []string, string) {
	t.Helper()
	sctx, env, logFile := suppliedPRContext(t, ag, "", "")
	sctx.Config.PR.TitleCheck = command
	sctx.Config.PR.TitleCheckAttempts = attempts
	return sctx, env, logFile
}

func ghLog(t *testing.T, logFile string) string {
	t.Helper()
	return string(mustRead(t, logFile))
}

func TestPRTitleCheck_PassingTitlePublishes(t *testing.T) {
	t.Parallel()
	command, seen := featOnlyTitleCheck(t)
	ag := titleSequenceAgent("feat: add widget export")
	sctx, _, logFile := titleCheckedPRContext(t, ag, command, 2)
	out, err := (&PRStep{}).Execute(sctx)
	if err != nil || out == nil || out.PRURL == "" {
		t.Fatalf("create: %+v, %v", out, err)
	}
	if logs := ghLog(t, logFile); !strings.Contains(logs, "--title feat: add widget export") {
		t.Fatalf("checked title was not published:\n%s", logs)
	}
	if got := string(mustRead(t, seen)); got != "feat: add widget export\n" {
		t.Fatalf("check saw %q on stdin, want the final title", got)
	}
	if len(ag.calls) != 1 {
		t.Fatalf("a passing title was redrafted: agent calls = %d", len(ag.calls))
	}
}

func TestPRTitleCheck_FailingTitleIsRedraftedUntilItPasses(t *testing.T) {
	t.Parallel()
	command, seen := featOnlyTitleCheck(t)
	ag := titleSequenceAgent("chore: add widget export", "feat: add widget export")
	sctx, env, logFile := titleCheckedPRContext(t, ag, command, 2)
	if _, err := (&PRStep{}).Execute(sctx); err != nil {
		t.Fatal(err)
	}
	if len(ag.calls) != 2 {
		t.Fatalf("agent calls = %d, want the draft plus one title redraft", len(ag.calls))
	}
	redraft := ag.calls[1]
	if !strings.Contains(redraft.Prompt, "chore: add widget export") || !strings.Contains(redraft.Prompt, "type must be feat") {
		t.Fatalf("redraft prompt lacks the rejected title or the check output:\n%s", redraft.Prompt)
	}
	if string(redraft.JSONSchema) != string(prTitleSchema) {
		t.Fatalf("redraft asked for more than the title: %s", redraft.JSONSchema)
	}
	logs := ghLog(t, logFile)
	if !strings.Contains(logs, "--title feat: add widget export") || strings.Contains(logs, "--title chore:") {
		t.Fatalf("published title is not the redrafted one:\n%s", logs)
	}
	if body := string(mustRead(t, envEntry(env, "FAKE_CLI_PR_BODY_FILE"))); !strings.Contains(body, "- drafted") {
		t.Fatalf("a title redraft changed the drafted body:\n%s", body)
	}
	if got := string(mustRead(t, seen)); got != "chore: add widget export\nfeat: add widget export\n" {
		t.Fatalf("checked titles = %q", got)
	}
}

func TestPRTitleCheck_ExhaustedBudgetCreatesNoPR(t *testing.T) {
	t.Parallel()
	command, _ := featOnlyTitleCheck(t)
	ag := titleSequenceAgent("chore: add widget export")
	sctx, _, logFile := titleCheckedPRContext(t, ag, command, 2)
	_, err := (&PRStep{}).Execute(sctx)
	if err == nil || !strings.Contains(err.Error(), "still fails pr.title_check after 2 redraft(s)") || !strings.Contains(err.Error(), "type must be feat") {
		t.Fatalf("exhausted budget error = %v", err)
	}
	if len(ag.calls) != 3 {
		t.Fatalf("agent calls = %d, want the draft plus 2 redrafts", len(ag.calls))
	}
	if logs := ghLog(t, logFile); strings.Contains(logs, "pr create") {
		t.Fatalf("a failing title was published:\n%s", logs)
	}
}

func TestPRTitleCheck_FailingSuppliedTitleStopsWithoutARewrite(t *testing.T) {
	t.Parallel()
	command, seen := featOnlyTitleCheck(t)
	t.Run("create", func(t *testing.T) {
		t.Parallel()
		sctx, _, logFile := suppliedPRContext(t, noDraftAgent(t), suppliedPRTitleText, suppliedPRBodyText)
		sctx.Config.PR.TitleCheck = command
		sctx.Config.PR.TitleCheckAttempts = 2
		_, err := (&PRStep{}).Execute(sctx)
		if err == nil || !strings.Contains(err.Error(), "supplied PR title") || !strings.Contains(err.Error(), "never rewritten") {
			t.Fatalf("supplied title failure = %v", err)
		}
		if logs := ghLog(t, logFile); strings.Contains(logs, "pr create") {
			t.Fatalf("a failing supplied title was published:\n%s", logs)
		}
	})
	t.Run("existing_pr", func(t *testing.T) {
		t.Parallel()
		sctx, _, _ := suppliedPRContext(t, noDraftAgent(t), suppliedPRTitleText, suppliedPRBodyText)
		env, logFile := fakeGH(t, "https://github.com/test/repo/pull/42")
		bodyFile := envEntry(env, "FAKE_CLI_PR_BODY_FILE")
		if err := os.WriteFile(bodyFile, []byte(keptAuthorBody), 0o644); err != nil {
			t.Fatal(err)
		}
		sctx.Env = append(env, "FAKE_CLI_PR_TITLE="+keptAuthorTitle)
		sctx.Run.PRTitleFresh, sctx.Run.PRBodyFresh = true, true
		sctx.Config.PR.TitleCheck = command
		_, err := (&PRStep{}).Execute(sctx)
		if err == nil || !strings.Contains(err.Error(), "never rewritten") {
			t.Fatalf("supplied title failure = %v", err)
		}
		if logs := ghLog(t, logFile); strings.Contains(logs, "pr edit") || strings.Contains(logs, "--method PATCH") || strings.Contains(logs, "--title") {
			t.Fatalf("a failing supplied title updated the PR:\n%s", logs)
		}
		if got := string(mustRead(t, bodyFile)); got != keptAuthorBody {
			t.Fatalf("live body changed: %q", got)
		}
	})
	t.Cleanup(func() {
		if got := string(mustRead(t, seen)); strings.Count(got, suppliedPRTitleText+"\n") != 2 {
			t.Errorf("check did not see the supplied title verbatim: %q", got)
		}
	})
}

func TestPRTitleCheck_AppliesWhenUpdatingAnExistingPRTitle(t *testing.T) {
	t.Parallel()
	command, _ := featOnlyTitleCheck(t)
	ag := titleSequenceAgent("chore: regenerated", "feat: regenerated")
	sctx, _, _ := titleCheckedPRContext(t, ag, command, 1)
	env, logFile := fakeGH(t, "https://github.com/test/repo/pull/42")
	if err := os.WriteFile(envEntry(env, "FAKE_CLI_PR_BODY_FILE"), []byte(keptAuthorBody), 0o644); err != nil {
		t.Fatal(err)
	}
	sctx.Env = append(env, "FAKE_CLI_PR_TITLE="+keptAuthorTitle)
	if _, err := (&PRStep{}).Execute(sctx); err != nil {
		t.Fatal(err)
	}
	logs := ghLog(t, logFile)
	if !strings.Contains(logs, "--title feat: regenerated") || strings.Contains(logs, "--title chore:") {
		t.Fatalf("existing PR title was not checked before the update:\n%s", logs)
	}
}

func TestPRTitleCheck_HangingOrMissingCommandIsAFailure(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, command, want string
	}{
		{name: "hanging", command: "sleep 30", want: "did not finish within"},
		{name: "missing", command: "no-mistakes-title-checker-that-does-not-exist", want: "exited with status 127"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ag := titleSequenceAgent("feat: add widget export")
			sctx, _, logFile := titleCheckedPRContext(t, ag, tc.command, 0)
			started := time.Now()
			_, err := (&PRStep{titleCheckTimeout: 500 * time.Millisecond}).Execute(sctx)
			if err == nil || !strings.Contains(err.Error(), "still fails pr.title_check after 0 redraft(s)") || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want a title check failure mentioning %q", err, tc.want)
			}
			if elapsed := time.Since(started); elapsed > 20*time.Second {
				t.Fatalf("title check held the step for %s", elapsed)
			}
			if logs := ghLog(t, logFile); strings.Contains(logs, "pr create") {
				t.Fatalf("an unchecked title was published:\n%s", logs)
			}
		})
	}
}

func TestPRTitleCheck_UnconfiguredRunsNothing(t *testing.T) {
	t.Parallel()
	ag := titleSequenceAgent("chore: add widget export")
	sctx, _, logFile := titleCheckedPRContext(t, ag, "", config.DefaultPRTitleCheckAttempts)
	var logged []string
	sctx.Log = func(s string) { logged = append(logged, s) }
	if _, err := (&PRStep{}).Execute(sctx); err != nil {
		t.Fatal(err)
	}
	if logs := ghLog(t, logFile); !strings.Contains(logs, "--title chore: add widget export") {
		t.Fatalf("unconfigured repository changed its title:\n%s", logs)
	}
	for _, line := range logged {
		if strings.Contains(line, "pr.title_check") {
			t.Fatalf("unconfigured repository ran a title check: %q", line)
		}
	}
	if len(ag.calls) != 1 {
		t.Fatalf("agent calls = %d", len(ag.calls))
	}
}

func TestPRTitleCheck_LongOutputStaysWholeInTheStepLogAndBoundedInFeedback(t *testing.T) {
	t.Parallel()
	const middle = "TITLE_CHECK_MIDDLE_ONLY_IN_THE_STEP_LOG"
	filler := configuredCommandFailureSummaryMaxBytes
	command := `cat >/dev/null; echo TITLE_CHECK_HEAD; head -c ` + strconv.Itoa(filler) + ` /dev/zero | tr '\0' a; echo; echo ` + middle +
		`; head -c ` + strconv.Itoa(filler) + ` /dev/zero | tr '\0' b; echo; echo TITLE_CHECK_TAIL; exit 1`
	ag := titleSequenceAgent("chore: add widget export", "chore: still rejected")
	sctx, _, logFile := titleCheckedPRContext(t, ag, command, 1)
	var fileLog strings.Builder
	sctx.LogFile = func(s string) { fileLog.WriteString(s) }

	_, err := (&PRStep{}).Execute(sctx)
	if err == nil || !strings.Contains(err.Error(), "still fails pr.title_check after 1 redraft(s)") {
		t.Fatalf("error = %v, want an exhausted title check", err)
	}
	if !strings.Contains(fileLog.String(), middle) || !strings.Contains(fileLog.String(), "TITLE_CHECK_TAIL") {
		t.Fatal("the step log does not keep the complete title check output")
	}
	if len(ag.calls) != 2 {
		t.Fatalf("agent calls = %d, want the draft plus one redraft", len(ag.calls))
	}
	feedback := map[string]string{"redraft prompt": ag.calls[1].Prompt, "step error": err.Error()}
	for name, text := range feedback {
		if strings.Contains(text, middle) {
			t.Errorf("%s carries the omitted middle of the check output", name)
		}
		for _, want := range []string{"TITLE_CHECK_HEAD", "TITLE_CHECK_TAIL", "no-mistakes axi logs --run " + sctx.Run.ID + " --step pr --full"} {
			if !strings.Contains(text, want) {
				t.Errorf("%s lacks %q", name, want)
			}
		}
	}
	if limit := configuredCommandFailureSummaryMaxBytes + 1024; len(err.Error()) > limit {
		t.Errorf("step error has %d bytes, want at most %d", len(err.Error()), limit)
	}
	if logs := ghLog(t, logFile); strings.Contains(logs, "pr create") {
		t.Fatalf("a rejected title was published:\n%s", logs)
	}
}
