package steps

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kunchenguid/no-mistakes/internal/agent"
	"github.com/kunchenguid/no-mistakes/internal/pipeline"
	"github.com/kunchenguid/no-mistakes/internal/scm"
	"github.com/kunchenguid/no-mistakes/internal/types"
)

// Drive the real CI fix entrypoint through a native Pi process which exits
// zero after submitting its structured result. Git's trace records attempted
// commands, so a rejecting hook cannot masquerade as a controller refusal.
func TestCIRepair_ResultContract(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name       string
		output     string
		merge      bool
		wantCommit bool
		wantPark   bool
	}{
		{"blocked_dirty", `{"status":"blocked","summary":"operator authorization required","code_change_needed":true}`, false, false, true},
		{"failed_dirty", `{"status":"failed","summary":"verification failed","code_change_needed":true}`, false, false, true},
		{"blocked_unfinished_merge", `{"status":"blocked","summary":"operator authorization required","code_change_needed":false}`, true, false, true},
		{"completed", `{"status":"completed","summary":"fix the BLOCKED check","code_change_needed":true}`, false, true, false},
		{"no_change", `{"status":"completed","summary":"external failure","code_change_needed":false}`, false, false, true},
		{"missing_status", `{"summary":"repair checks","code_change_needed":true}`, false, false, true},
		{"unknown_status", `{"status":"unknown","summary":"repair checks","code_change_needed":true}`, false, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newCIGuardFixture(t, true, func(string) {}, `{}`)
			f.sctx.PreviousFindings = `{"findings":[{"id":"ci-1","severity":"error","description":"failed","action":"auto-fix","category":"ci-check","check":"test"}]}`
			if tc.merge {
				if _, err := runGit(t, f.dir, "merge", "--no-edit", "main"); err == nil {
					t.Fatal("fixture did not conflict")
				}
				// Match the incident: conflict delimiters remain, but the index
				// has no unmerged entries and matches the worktree.
				gitCmd(t, f.dir, "add", "feature.txt")
				if got := gitCmd(t, f.dir, "ls-files", "-u"); got != "" {
					t.Fatalf("fixture still has unmerged entries: %s", got)
				}
				f.sctx.PreviousFindings = `{"findings":[{"id":"ci-1","severity":"error","description":"merge conflict","action":"auto-fix","category":"ci-merge-conflict"}]}`
			} else {
				if err := os.WriteFile(filepath.Join(f.dir, "partial.txt"), []byte("preserve unfinished work\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			// The fake Pi copies its declared schema here; it is fixture
			// instrumentation, excluded from pipeline changes.
			exclude := filepath.Join(f.dir, ".git", "info", "exclude")
			if err := os.WriteFile(exclude, []byte("pi-extension.ts\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			pi, err := agent.New(types.AgentPi, writeStrictPi(t, tc.output), nil)
			if err != nil {
				t.Fatal(err)
			}
			var nativeErr error
			calls := 0
			f.sctx.Agent = &mockAgent{name: "pi", runFn: func(ctx context.Context, opts agent.RunOpts) (*agent.Result, error) {
				calls++
				result, err := pi.Run(ctx, opts)
				nativeErr = err
				return result, err
			}}
			before := gitCmd(t, f.dir, "status", "--porcelain")
			partialPath := filepath.Join(f.dir, "partial.txt")
			if tc.merge {
				partialPath = filepath.Join(f.dir, "feature.txt")
			}
			partialBefore, err := os.ReadFile(partialPath)
			if err != nil {
				t.Fatal(err)
			}
			baseBefore := gitCmd(t, f.dir, "rev-parse", "main")
			indexBefore, err := os.ReadFile(filepath.Join(f.dir, ".git", "index"))
			if err != nil {
				t.Fatal(err)
			}
			trace := filepath.Join(t.TempDir(), "git.jsonl")
			f.sctx.Env = append(f.sctx.Env, "GIT_TRACE2_EVENT="+filepath.ToSlash(trace))
			f.sctx.Fixing = true
			step := &CIStep{waitForNextPoll: func(context.Context, time.Duration) error { return context.Canceled }}
			outcome, err := step.Execute(f.sctx)
			if errors.Is(err, context.Canceled) {
				outcome, err = &pipeline.StepOutcome{}, nil
			}
			if err != nil {
				t.Fatalf("CI execution: %v\n%s", err, f.log())
			}
			t.Logf("outcome=%+v\n%s", outcome, f.log())
			ops := tracedGitMutations(t, trace)
			t.Logf("native result error=%v, calls=%d, attempted mutations=%v, local=%s remote=%s, approval=%v\n%s", nativeErr, calls, ops, f.localHead(t), f.remoteHead(t), outcome.NeedsApproval, f.log())
			if tc.wantCommit {
				if !containsGitOperation(ops, "commit") || !containsGitOperation(ops, "push") || f.remoteHead(t) == f.headSHA {
					t.Fatalf("successful repair did not commit and publish: %v", ops)
				}
			} else {
				if len(ops) != 0 {
					t.Errorf("controller attempted mutations after unsuccessful/no-change result: %v", ops)
				}
				if f.localHead(t) != f.headSHA || f.remoteHead(t) != f.headSHA {
					t.Error("repair moved a local or published head")
				}
				partialAfter, err := os.ReadFile(partialPath)
				if err != nil || !reflect.DeepEqual(partialAfter, partialBefore) {
					t.Errorf("partial work changed: %v", err)
				}
				if got := gitCmd(t, f.dir, "rev-parse", "main"); got != baseBefore {
					t.Errorf("base history moved: %s", got)
				}
				if got := gitCmd(t, f.dir, "status", "--porcelain"); got != before {
					t.Errorf("worktree status changed: before %q, after %q", before, got)
				}
				indexAfter, err := os.ReadFile(filepath.Join(f.dir, ".git", "index"))
				if err != nil || !reflect.DeepEqual(indexAfter, indexBefore) {
					t.Errorf("index changed: %v", err)
				}
				if tc.merge && !gitPathPresent(t, f.dir, "MERGE_HEAD") {
					t.Error("unfinished merge was discarded")
				}
			}
			if outcome.NeedsApproval != tc.wantPark {
				t.Errorf("NeedsApproval=%v, want %v", outcome.NeedsApproval, tc.wantPark)
			}
			if tc.wantPark {
				findings, err := types.ParseFindingsJSON(outcome.Findings)
				if err != nil || !types.HasAskUserFindings(findings) {
					t.Errorf("result must park for a decision: %s (%v)", outcome.Findings, err)
				}
			}
			if calls != 1 {
				t.Errorf("repair child ran %d times, want once", calls)
			}
			if tc.name != "missing_status" && tc.name != "unknown_status" && nativeErr != nil {
				t.Errorf("valid structured result must survive native exit zero: %v", nativeErr)
			}
		})
	}
}

// Some adapters return output without enforcing the schema themselves. The
// consumer must enforce the same completion contract before any mutation,
// including publication of a commit the child made before it was blocked.
func TestCIRepair_UnsuccessfulResultConsumer(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		result *agent.Result
	}{
		{"blocked_agent_commit", &agent.Result{Output: json.RawMessage(`{"status":"blocked","summary":"authorization required","code_change_needed":true}`)}},
		{"failed", &agent.Result{Output: json.RawMessage(`{"status":"failed","summary":"verification failed","code_change_needed":true}`)}},
		{"missing_status", &agent.Result{Output: json.RawMessage(`{"summary":"repair checks","code_change_needed":true}`)}},
		{"unknown_status", &agent.Result{Output: json.RawMessage(`{"status":"other","summary":"repair checks","code_change_needed":true}`)}},
		{"missing_change_flag", &agent.Result{Output: json.RawMessage(`{"status":"completed","summary":"repair checks"}`)}},
		{"malformed", &agent.Result{Output: json.RawMessage(`{"status":`)}},
		{"null", &agent.Result{Output: json.RawMessage(`null`)}},
		{"nil", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newCIGuardFixture(t, false, func(string) {}, `{}`)
			writeCIFix(f.dir)
			if tc.name == "blocked_agent_commit" {
				gitCmd(t, f.dir, "add", "ci-fix.txt")
				gitCmd(t, f.dir, "commit", "-m", "partial agent work")
			}
			localBefore := f.localHead(t)
			statusBefore := gitCmd(t, f.dir, "status", "--porcelain")
			trace := filepath.Join(t.TempDir(), "git.jsonl")
			f.sctx.Env = append(f.sctx.Env, "GIT_TRACE2_EVENT="+filepath.ToSlash(trace))
			f.sctx.Agent = &mockAgent{name: "unvalidated", runFn: func(context.Context, agent.RunOpts) (*agent.Result, error) { return tc.result, nil }}
			outcome := f.repairRound(t)
			if outcome == nil || !outcome.NeedsApproval || outcome.RestartFrom != "" || outcome.RepairPublished {
				t.Fatalf("unsuccessful result accepted: %+v", outcome)
			}
			if ops := tracedGitMutations(t, trace); len(ops) != 0 {
				t.Errorf("attempted mutations: %v", ops)
			}
			if f.localHead(t) != localBefore || f.remoteHead(t) != f.headSHA || gitCmd(t, f.dir, "status", "--porcelain") != statusBefore {
				t.Error("partial local work or published history changed")
			}
			run, err := f.sctx.DB.GetRun(f.sctx.Run.ID)
			if err != nil || run.HeadSHA != f.headSHA || run.ReviewApprovedHeadSHA == nil || *run.ReviewApprovedHeadSHA != f.headSHA {
				t.Fatalf("unsuccessful work was recorded as a repair: %+v, %v", run, err)
			}
		})
	}
}

func TestCIRepair_AgentErrorsNeverCommitPartialWork(t *testing.T) {
	t.Parallel()
	for _, cause := range []error{
		errors.New("provider refused repair"),
		context.Canceled,
		errors.Join(agent.RejectStructuredOutput(errors.New("missing result")), context.Canceled),
		errors.Join(agent.RejectStructuredOutput(errors.New("missing result")), context.DeadlineExceeded),
	} {
		t.Run(cause.Error(), func(t *testing.T) {
			f := newCIGuardFixture(t, false, func(string) {}, `{}`)
			writeCIFix(f.dir)
			trace := filepath.Join(t.TempDir(), "git.jsonl")
			f.sctx.Env = append(f.sctx.Env, "GIT_TRACE2_EVENT="+filepath.ToSlash(trace))
			f.sctx.Agent = &mockAgent{name: "failure", runFn: func(context.Context, agent.RunOpts) (*agent.Result, error) {
				return &agent.Result{Output: json.RawMessage(`{"status":"completed","summary":"partial result","code_change_needed":true}`)}, cause
			}}
			_, err := (&CIStep{}).autoFixCI(f.sctx, &completionSnapshotHost{}, &scm.PR{Number: "42"}, ciTargetsFor([]string{"test"}, false))
			if !errors.Is(err, cause) {
				t.Fatalf("lost original agent error: %v", err)
			}
			if errors.Is(err, errCIFixIncomplete) {
				t.Errorf("agent failure was mistaken for an incomplete successful invocation: %v", err)
			}
			if ops := tracedGitMutations(t, trace); len(ops) != 0 || f.localHead(t) != f.headSHA || f.remoteHead(t) != f.headSHA {
				t.Errorf("agent error caused mutation: %v", ops)
			}
		})
	}
}

func TestCIRepair_CanceledParentPreservesItsCause(t *testing.T) {
	t.Parallel()
	f := newCIGuardFixture(t, false, func(string) {}, `{}`)
	writeCIFix(f.dir)
	trace := filepath.Join(t.TempDir(), "git.jsonl")
	f.sctx.Env = append(f.sctx.Env, "GIT_TRACE2_EVENT="+filepath.ToSlash(trace))
	cause := errors.New("operator stopped this run")
	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	f.sctx.Ctx = ctx
	f.sctx.Agent = &mockAgent{name: "canceled", runFn: func(context.Context, agent.RunOpts) (*agent.Result, error) {
		cancel(cause)
		return nil, agent.RejectStructuredOutput(errors.New("output interrupted"))
	}}
	_, err := (&CIStep{}).autoFixCI(f.sctx, &completionSnapshotHost{}, &scm.PR{Number: "42"}, ciTargetsFor([]string{"test"}, false))
	if !errors.Is(err, cause) || errors.Is(err, errCIFixIncomplete) {
		t.Fatalf("cancellation was mistaken for an incomplete successful invocation: %v", err)
	}
	if ops := tracedGitMutations(t, trace); len(ops) != 0 || f.localHead(t) != f.headSHA || f.remoteHead(t) != f.headSHA {
		t.Errorf("cancellation caused mutation: %v", ops)
	}
}

func tracedGitMutations(t *testing.T, path string) []string {
	t.Helper()
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var ops []string
	scan := bufio.NewScanner(f)
	for scan.Scan() {
		var event struct {
			Event string   `json:"event"`
			Argv  []string `json:"argv"`
		}
		if err := json.Unmarshal(scan.Bytes(), &event); err != nil {
			t.Fatal(err)
		}
		if event.Event != "start" {
			continue
		}
		for _, arg := range event.Argv[1:] {
			switch arg {
			case "add", "commit", "push", "reset", "update-ref":
				ops = append(ops, strings.Join(event.Argv[1:], " "))
			}
		}
	}
	if err := scan.Err(); err != nil {
		t.Fatal(err)
	}
	return ops
}

func containsGitOperation(ops []string, op string) bool {
	for _, args := range ops {
		if strings.HasPrefix(args, op+" ") {
			return true
		}
	}
	return false
}
