package steps

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/kunchenguid/no-mistakes/internal/agent"
	"github.com/kunchenguid/no-mistakes/internal/config"
	"github.com/kunchenguid/no-mistakes/internal/pipeline"
	"github.com/kunchenguid/no-mistakes/internal/scm"
	"github.com/kunchenguid/no-mistakes/internal/types"
)

// operatorIntent reads like a real --intent: the goal plus operator-only
// instructions and orchestration context that must stay out of the public body.
const operatorIntent = "Add retry to the upload client. Do not merge or request reviewers; run 01J9 follows task-735. Treat consolidation findings as an ask-user escalation."

var operatorOnlyFragments = []string{"Do not merge", "request reviewers", "run 01J9", "task-735", "ask-user escalation"}

// newDefaultIntentPRContext returns a PR fixture on the unconfigured Intent
// rendering, with step log lines captured.
func newDefaultIntentPRContext(t *testing.T, ag *mockAgent) (*pipeline.StepContext, string, *[]string) {
	t.Helper()
	dir, baseSHA, headSHA := setupGitRepo(t)
	sctx := newPRTestContext(t, ag, dir, baseSHA, headSHA, config.Commands{})
	sctx.Config.PR.Intent.Format = ""
	sctx.UserIntent = operatorIntent
	var logs []string
	sctx.Log = func(line string) { logs = append(logs, line) }
	insertCompletedStep(t, sctx, types.StepReview, "", "")
	return sctx, baseSHA, &logs
}

func assertNoOperatorText(t *testing.T, body string) {
	t.Helper()
	for _, fragment := range operatorOnlyFragments {
		if strings.Contains(body, fragment) {
			t.Fatalf("operator-only intent text %q reached the public body:\n%s", fragment, body)
		}
	}
}

func TestPRStep_DefaultPublishesBriefAndKeepsFullIntentForDrafting(t *testing.T) {
	t.Parallel()
	ag := &mockAgent{name: "test", runFn: func(_ context.Context, opts agent.RunOpts) (*agent.Result, error) {
		if !strings.Contains(opts.Prompt, operatorIntent) || !hasPRIntentBriefSchema(t, opts.JSONSchema) {
			t.Fatalf("default PR draft lacks the full intent or the brief contract: %s", opts.Prompt)
		}
		return &agent.Result{Output: json.RawMessage(`{"title":"feat: retry uploads","body":"## What Changed\n\n- Retry failed uploads","intent_brief":{"goal":"Retry failed uploads","why":["Transient errors dropped files"],"scope":[],"out_of_scope":[]}}`)}, nil
	}}
	sctx, baseSHA, _ := newDefaultIntentPRContext(t, ag)

	content, err := (&PRStep{}).buildPRContent(sctx, "feature", "main", baseSHA, scm.ProviderGitHub, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(content.Body, "## Intent\n\nRetry failed uploads\n\n### Why\n- Transient errors dropped files") {
		t.Fatalf("default body lacks the brief:\n%s", content.Body)
	}
	assertNoOperatorText(t, content.Body)
	if len(ag.calls) != 1 {
		t.Fatalf("default brief must ride the existing PR draft turn: %d agent calls", len(ag.calls))
	}
	if sctx.UserIntent != operatorIntent {
		t.Fatalf("PR drafting changed the intent kept for validation: %q", sctx.UserIntent)
	}
}

func TestPRStep_DefaultBriefFailureOmitsIntentInsteadOfPublishingRaw(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		output string
		err    error
		// keepsDraft reports whether the turn's valid title and narrative
		// must survive the brief failure.
		keepsDraft bool
	}{
		{name: "missing brief", output: `{"title":"feat: retry uploads","body":"## What Changed\n\n- Retry failed uploads"}`, keepsDraft: true},
		{name: "invalid brief", output: `{"title":"feat: retry uploads","body":"## What Changed\n\n- Retry failed uploads","intent_brief":{"goal":"two\nlines"}}`, keepsDraft: true},
		{name: "brief of the wrong type", output: `{"title":"feat: retry uploads","body":"## What Changed\n\n- Retry failed uploads","intent_brief":"Retry failed uploads"}`, keepsDraft: true},
		{name: "brief field of the wrong type", output: `{"title":"feat: retry uploads","body":"## What Changed\n\n- Retry failed uploads","intent_brief":{"goal":7,"why":"not a list"}}`, keepsDraft: true},
		{name: "draft turn failed", err: errors.New("agent unavailable")},
	} {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ag := &mockAgent{name: "test", runFn: func(context.Context, agent.RunOpts) (*agent.Result, error) {
				if tc.err != nil {
					return nil, tc.err
				}
				return &agent.Result{Output: json.RawMessage(tc.output)}, nil
			}}
			sctx, baseSHA, logs := newDefaultIntentPRContext(t, ag)

			content, err := (&PRStep{}).buildPRContent(sctx, "feature", "main", baseSHA, scm.ProviderGitHub, 0)
			if err != nil {
				t.Fatalf("a defaulted brief failure must not fail the PR step: %v", err)
			}
			if strings.Contains(content.Body, "## Intent") || strings.Contains(content.Body, "Add retry to the upload client") {
				t.Fatalf("Intent was published after the default brief failed:\n%s", content.Body)
			}
			assertNoOperatorText(t, content.Body)
			if strings.Count(content.Body, pipelineAttestationCommentPrefix) != 1 {
				t.Fatalf("want exactly one attestation after omission:\n%s", content.Body)
			}
			if got := parsePipelineAttestationForTest(t, content.Body); got.HeadSHA != sctx.Run.HeadSHA || len(got.Steps) == 0 {
				t.Fatalf("attestation after omission = %+v, want head %s with recorded steps", got, sctx.Run.HeadSHA)
			}
			if tc.keepsDraft && (content.Title != "feat: retry uploads" || !strings.Contains(content.Body, "- Retry failed uploads")) {
				t.Fatalf("a brief failure discarded the valid title or narrative: %+v", content)
			}
			if !strings.Contains(strings.Join(*logs, "\n"), "Intent section omitted from the PR: the brief could not be drafted") {
				t.Fatalf("omission was not reported in the step log: %v", *logs)
			}
			if len(ag.calls) != 1 {
				t.Fatalf("omission must not add a retry turn: %d agent calls", len(ag.calls))
			}
		})
	}
}

func TestPRStep_DefaultBriefDoesNotMaskOtherFailures(t *testing.T) {
	t.Parallel()
	sctx := &pipeline.StepContext{Config: &config.Config{}, UserIntent: operatorIntent, Log: func(string) {}}
	other := errors.New("read final branch diff")
	if err := tolerateDefaultPRIntentBrief(sctx, other); !errors.Is(err, other) || sctx.PublicIntentBriefOmitted != "" {
		t.Fatalf("a non-brief error was tolerated: err=%v omitted=%q", err, sctx.PublicIntentBriefOmitted)
	}

	ag := &mockAgent{name: "test", runFn: func(context.Context, agent.RunOpts) (*agent.Result, error) {
		t.Fatal("brief turn ran despite an unreadable diff")
		return nil, nil
	}}
	pr, _, _ := newDefaultIntentPRContext(t, ag)
	err := tolerateDefaultPRIntentBrief(pr, (&PRStep{}).draftPRIntentBrief(pr, "feature", "main", strings.Repeat("0", 40)))
	if err == nil || pr.PublicIntentBriefOmitted != "" {
		t.Fatalf("a git failure while drafting the brief was swallowed: err=%v omitted=%q", err, pr.PublicIntentBriefOmitted)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	cancelled := &mockAgent{name: "test", runFn: func(ctx context.Context, _ agent.RunOpts) (*agent.Result, error) {
		return nil, ctx.Err()
	}}
	run, base, _ := newDefaultIntentPRContext(t, cancelled)
	run.Ctx = ctx
	if err := tolerateDefaultPRIntentBrief(run, (&PRStep{}).draftPRIntentBrief(run, "feature", "main", base)); !errors.Is(err, context.Canceled) || run.PublicIntentBriefOmitted != "" {
		t.Fatalf("cancellation was treated as a brief failure: err=%v omitted=%q", err, run.PublicIntentBriefOmitted)
	}
}

func TestPRStep_ExplicitBriefStillFailsClosedOnTheSameFailure(t *testing.T) {
	t.Parallel()
	ag := &mockAgent{name: "test", runFn: func(context.Context, agent.RunOpts) (*agent.Result, error) {
		return &agent.Result{Output: json.RawMessage(`{"title":"feat: retry uploads","body":"## What Changed\n\n- Retry failed uploads","intent_brief":{"goal":"two\nlines"}}`)}, nil
	}}
	sctx, baseSHA, _ := newDefaultIntentPRContext(t, ag)
	sctx.Config.PR.Intent.Format = "brief"
	if _, err := (&PRStep{}).buildPRContent(sctx, "feature", "main", baseSHA, scm.ProviderGitHub, 0); err == nil || strings.Contains(err.Error(), operatorIntent) {
		t.Fatalf("explicit brief error = %v, want a non-disclosing failure", err)
	}
}

func TestPRStep_DefaultBriefSkippedWhenCallerSuppliesTitleAndDescription(t *testing.T) {
	t.Parallel()
	ag := &mockAgent{name: "test", runFn: func(context.Context, agent.RunOpts) (*agent.Result, error) {
		t.Fatal("supplied title and description must not start an agent turn for a defaulted brief")
		return nil, nil
	}}
	sctx, baseSHA, logs := newDefaultIntentPRContext(t, ag)
	title, body := "Supplied title", "Supplied narrative."
	sctx.Run.PRTitle, sctx.Run.PRBody = &title, &body

	got, err := (&PRStep{}).buildSuppliedPRContent(sctx, "feature", "main", baseSHA, "", scm.ProviderGitHub, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(ag.calls) != 0 || strings.Contains(got.Body, "## Intent") || !strings.HasPrefix(got.Body, body+"\n\n") {
		t.Fatalf("calls=%d content=%+v", len(ag.calls), got)
	}
	assertNoOperatorText(t, got.Body)
	if !strings.Contains(strings.Join(*logs, "\n"), "Intent section omitted from the PR: the caller supplied the PR title and description") {
		t.Fatalf("supplied-text omission was not reported: %v", *logs)
	}
}

func TestPRStep_DefaultBriefHonorsEverySuppressionSignal(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		suppress func(*pipeline.StepContext)
	}{
		{name: "repository publish_intent false", suppress: func(sctx *pipeline.StepContext) {
			no := false
			sctx.Config.PR.PublishIntent = &no
		}},
		{name: "caller omission", suppress: func(sctx *pipeline.StepContext) { sctx.Run.OmitIntent = true }},
	} {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ag := &mockAgent{name: "test", runFn: func(_ context.Context, opts agent.RunOpts) (*agent.Result, error) {
				if hasPRIntentBriefSchema(t, opts.JSONSchema) || strings.Contains(opts.Prompt, "Public Intent brief") {
					t.Fatalf("a suppressed Intent still requested a brief: %s", opts.Prompt)
				}
				return &agent.Result{Output: json.RawMessage(`{"title":"feat: retry uploads","body":"## What Changed\n\n- Retry failed uploads"}`)}, nil
			}}
			sctx, baseSHA, _ := newDefaultIntentPRContext(t, ag)
			tc.suppress(sctx)
			content, err := (&PRStep{}).buildPRContent(sctx, "feature", "main", baseSHA, scm.ProviderGitHub, 0)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(content.Body, "## Intent") || len(ag.calls) != 1 {
				t.Fatalf("calls=%d body:\n%s", len(ag.calls), content.Body)
			}
			assertNoOperatorText(t, content.Body)
		})
	}
}

func TestPRStep_CancellationDuringDraftTurnFailsInsteadOfFallingBack(t *testing.T) {
	t.Parallel()
	for _, format := range []string{"", "raw", "brief"} {
		format := format
		t.Run("format="+format, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			ag := &mockAgent{name: "test", runFn: func(turnCtx context.Context, _ agent.RunOpts) (*agent.Result, error) {
				cancel()
				<-turnCtx.Done()
				return nil, turnCtx.Err()
			}}
			sctx, baseSHA, logs := newDefaultIntentPRContext(t, ag)
			sctx.Ctx = ctx
			sctx.Config.PR.Intent.Format = format
			content, err := (&PRStep{}).buildPRContent(sctx, "feature", "main", baseSHA, scm.ProviderGitHub, 0)
			if !errors.Is(err, context.Canceled) || content.Body != "" {
				t.Fatalf("cancelled draft turn = %+v, %v; want a context.Canceled failure and no content", content, err)
			}
			if sctx.PublicIntentBriefOmitted != "" || strings.Contains(strings.Join(*logs, "\n"), "Intent section omitted") {
				t.Fatalf("cancellation was reported as a brief omission: %v", *logs)
			}
		})
	}
}

func TestPRStep_SuppliedDescriptionOnlyPropagatesTitleTurnFailures(t *testing.T) {
	t.Parallel()
	body := "Supplied narrative."
	t.Run("unreadable diff", func(t *testing.T) {
		t.Parallel()
		ag := &mockAgent{name: "test", runFn: func(context.Context, agent.RunOpts) (*agent.Result, error) {
			t.Fatal("title turn ran despite an unreadable diff")
			return nil, nil
		}}
		sctx, _, logs := newDefaultIntentPRContext(t, ag)
		sctx.Run.PRBody = &body
		_, err := (&PRStep{}).buildSuppliedPRContent(sctx, "feature", "main", strings.Repeat("0", 40), "", scm.ProviderGitHub, 0)
		var titleErr *prTitleDraftError
		var briefErr *prIntentBriefError
		if err == nil || !strings.Contains(err.Error(), "read final branch diff for PR title") || errors.As(err, &titleErr) || errors.As(err, &briefErr) {
			t.Fatalf("diff failure = %v; want it propagated unclassified", err)
		}
		if sctx.PublicIntentBriefOmitted != "" || strings.Contains(strings.Join(*logs, "\n"), "Intent section omitted") {
			t.Fatalf("diff failure was reported as a brief omission: %v", *logs)
		}
	})
	t.Run("cancelled during the title turn", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		ag := &mockAgent{name: "test", runFn: func(turnCtx context.Context, _ agent.RunOpts) (*agent.Result, error) {
			cancel()
			<-turnCtx.Done()
			return nil, turnCtx.Err()
		}}
		sctx, baseSHA, _ := newDefaultIntentPRContext(t, ag)
		sctx.Ctx = ctx
		sctx.Run.PRBody = &body
		if _, err := (&PRStep{}).buildSuppliedPRContent(sctx, "feature", "main", baseSHA, "", scm.ProviderGitHub, 0); !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled title turn = %v; want context.Canceled", err)
		}
	})
	t.Run("title turn without a title still falls back", func(t *testing.T) {
		t.Parallel()
		ag := &mockAgent{name: "test", runFn: func(context.Context, agent.RunOpts) (*agent.Result, error) {
			return &agent.Result{Output: json.RawMessage(`{"title":""}`)}, nil
		}}
		sctx, baseSHA, _ := newDefaultIntentPRContext(t, ag)
		sctx.Run.PRBody = &body
		got, err := (&PRStep{}).buildSuppliedPRContent(sctx, "feature", "main", baseSHA, "", scm.ProviderGitHub, 0)
		if err != nil || !strings.Contains(got.Title, "update pull request") || strings.Contains(got.Body, "## Intent") {
			t.Fatalf("empty title turn = %+v, %v; want the fallback title and no Intent", got, err)
		}
	})
}

func TestPRStep_ExplicitBriefFailsOnABriefOfTheWrongType(t *testing.T) {
	t.Parallel()
	ag := &mockAgent{name: "test", runFn: func(context.Context, agent.RunOpts) (*agent.Result, error) {
		return &agent.Result{Output: json.RawMessage(`{"title":"feat: retry uploads","body":"## What Changed\n\n- Retry failed uploads","intent_brief":"Retry failed uploads"}`)}, nil
	}}
	sctx, baseSHA, _ := newDefaultIntentPRContext(t, ag)
	sctx.Config.PR.Intent.Format = "brief"
	var briefErr *prIntentBriefError
	if _, err := (&PRStep{}).buildPRContent(sctx, "feature", "main", baseSHA, scm.ProviderGitHub, 0); !errors.As(err, &briefErr) {
		t.Fatalf("explicit brief with a malformed brief = %v; want a brief failure", err)
	}
}

// The shared step fixture pins raw, so these cover the default on the update
// and appendix paths directly.
func TestPRStep_DefaultBriefOnUpdateAndAppendixPaths(t *testing.T) {
	t.Parallel()
	briefAgent := func() *mockAgent {
		return &mockAgent{name: "test", runFn: func(context.Context, agent.RunOpts) (*agent.Result, error) {
			return &agent.Result{Output: json.RawMessage(`{"title":"feat: retry uploads","body":"## What Changed\n\n- Retry failed uploads","intent_brief":{"goal":"Retry failed uploads","why":[],"scope":[],"out_of_scope":[]}}`)}, nil
		}}
	}
	assertBrief := func(t *testing.T, body string) {
		t.Helper()
		if strings.Count(body, "## Intent") != 1 || !strings.Contains(body, "## Intent\n\nRetry failed uploads") {
			t.Fatalf("want exactly one default brief Intent section:\n%s", body)
		}
		assertNoOperatorText(t, body)
	}
	t.Run("regenerate update of an existing PR", func(t *testing.T) {
		t.Parallel()
		sctx, _, _ := newDefaultIntentPRContext(t, briefAgent())
		env, _ := fakeGH(t, "https://github.com/test/repo/pull/42")
		bodyFile := envEntry(env, "FAKE_CLI_PR_BODY_FILE")
		if err := os.WriteFile(bodyFile, []byte("## Intent\n\n"+operatorIntent+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		sctx.Env = env
		if _, err := (&PRStep{}).Execute(sctx); err != nil {
			t.Fatal(err)
		}
		assertBrief(t, string(mustRead(t, bodyFile)))
	})
	t.Run("keep refresh of an owned appendix", func(t *testing.T) {
		t.Parallel()
		ag := briefAgent()
		sctx, _, _ := newDefaultIntentPRContext(t, ag)
		sctx.Config.PR.UpdateText = config.PRUpdateTextKeep
		createEnv, _ := fakeGH(t, "")
		sctx.Env = createEnv
		if _, err := (&PRStep{}).Execute(sctx); err != nil {
			t.Fatal(err)
		}
		created := mustRead(t, envEntry(createEnv, "FAKE_CLI_PR_BODY_FILE"))
		updateEnv, _ := fakeGH(t, "https://github.com/test/repo/pull/42")
		bodyFile := envEntry(updateEnv, "FAKE_CLI_PR_BODY_FILE")
		if err := os.WriteFile(bodyFile, created, 0o644); err != nil {
			t.Fatal(err)
		}
		sctx.Env = updateEnv
		if _, err := (&PRStep{}).Execute(sctx); err != nil {
			t.Fatal(err)
		}
		updated := string(mustRead(t, bodyFile))
		assertBrief(t, updated)
		if got := parsePipelineAttestationForTest(t, updated); got.HeadSHA != sctx.Run.HeadSHA {
			t.Fatalf("refreshed attestation head = %s, want %s", got.HeadSHA, sctx.Run.HeadSHA)
		}
	})
	for _, mode := range []string{config.PRAppendixCollapsed, config.PRAppendixMinimal} {
		mode := mode
		t.Run("appendix "+mode, func(t *testing.T) {
			t.Parallel()
			sctx, baseSHA, _ := newDefaultIntentPRContext(t, briefAgent())
			sctx.Config.PR.Appendix = mode
			content, err := (&PRStep{}).buildPRContent(sctx, "feature", "main", baseSHA, scm.ProviderGitHub, 0)
			if err != nil {
				t.Fatal(err)
			}
			assertBrief(t, content.Body)
		})
	}
}
