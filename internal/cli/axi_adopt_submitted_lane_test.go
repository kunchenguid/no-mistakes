package cli

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kunchenguid/no-mistakes/internal/config"
	"github.com/kunchenguid/no-mistakes/internal/db"
	"github.com/kunchenguid/no-mistakes/internal/gate"
	"github.com/kunchenguid/no-mistakes/internal/ipc"
	"github.com/kunchenguid/no-mistakes/internal/paths"
	"github.com/kunchenguid/no-mistakes/internal/types"
)

// TestAxiSyncAdoptPublishedOverSubmittedLaneStartsFreshRun drives issue #1915
// end to end: the run ended before its first push, custody returned at the
// local head, and a hand-resolved rewrite of the submitted line was published.
// The advertised adoption must succeed and admit one fresh run.
func TestAxiSyncAdoptPublishedOverSubmittedLaneStartsFreshRun(t *testing.T) {
	f := newCLIRecoverFixture(t)
	p, err := paths.New()
	if err != nil {
		t.Fatal(err)
	}
	d, err := db.Open(p.DB())
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	// The fixture leaves the terminal head unverified; a run that ends normally
	// records it, which is what makes keep-local available.
	if err := d.UpdateRunStatusWithVerifiedHead(f.runID, types.RunCancelled, f.preserved); err != nil {
		t.Fatal(err)
	}
	if out, err := executeCmd("axi", "sync", "--recover", "--keep-local"); err != nil {
		t.Fatalf("return custody: %v\n%s", err, out)
	}
	branchRef := "refs/heads/feature/recover"
	if got := cliGit(t, f.gate, "rev-parse", branchRef); got != f.submitted {
		t.Fatalf("gate lane = %s, want submitted %s", got, f.submitted)
	}
	cliGit(t, f.local, "reset", "--hard", f.base)
	if err := os.WriteFile(filepath.Join(f.local, "file.txt"), []byte("hand-resolved feature\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cliGit(t, f.local, "commit", "-am", "resolved replacement")
	rewritten := cliGit(t, f.local, "rev-parse", "HEAD")
	cliGit(t, f.local, "remote", "add", "origin", f.remote)
	cliGit(t, f.local, "push", "origin", "HEAD:"+branchRef)

	out, err := executeCmd("axi", "sync", "--check")
	if err != nil || !strings.Contains(out, "code: adopt_published") {
		t.Fatalf("check: %v\n%s", err, out)
	}
	out, err = executeCmd("axi", "sync", "--adopt-published")
	if err != nil || !strings.Contains(out, "safety: gate_ready") || !strings.Contains(out, "code: run_pipeline") {
		t.Fatalf("adopt: %v\n%s", err, out)
	}

	env, fresh, reruns := newFreshRunEnv(t, f, p, d, rewritten)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	runID, err := triggerRun(ctx, env, "feature/recover", nil, "validate replacement", "", false, "", nil)
	if err != nil || runID != fresh.ID || *reruns != 1 {
		t.Fatalf("fresh run = %q after %d reruns, err=%v", runID, *reruns, err)
	}
	for ref, want := range map[string]string{
		branchRef:                                  rewritten,
		"refs/no-mistakes/recover/" + f.runID:      f.preserved,
		"refs/no-mistakes/recover-gate/" + f.runID: f.submitted,
	} {
		if got := cliGit(t, f.gate, "rev-parse", ref); got != want {
			t.Errorf("gate %s = %s, want %s", ref, got, want)
		}
	}
}

// newFreshRunEnv serves the daemon calls triggerRun makes for a submission of
// head and counts the reruns it requests.
func newFreshRunEnv(t *testing.T, f cliRecoverFixture, p *paths.Paths, d *db.DB, head string) (*axiEnv, *ipc.RunInfo, *int) {
	t.Helper()
	repo, err := d.GetRepo(f.repoID)
	if err != nil || repo == nil {
		t.Fatalf("get repo: %v", err)
	}
	cliGit(t, f.gate, "config", "receive.advertisePushOptions", "true")
	cliGit(t, f.local, "remote", "add", gate.RemoteName, f.gate)
	// Keep the IPC endpoint short enough for macOS's Unix socket limit.
	socketPaths := paths.WithRoot(makeSocketSafeTempDir(t))
	srv := ipc.NewServer()
	serveTranscriptHomesProbe(srv)
	srv.Handle(ipc.MethodGetRunsForHead, func(context.Context, json.RawMessage) (interface{}, error) {
		return &ipc.GetRunsResult{}, nil
	})
	// No daemon hook watches this gate, so the push starts the run through the
	// existing rerun request.
	reruns := new(int)
	fresh := &ipc.RunInfo{ID: "01MADOPTEDTRIGGER0000000000", RepoID: repo.ID, Branch: "feature/recover", HeadSHA: head, Status: types.RunRunning}
	srv.Handle(ipc.MethodGetActiveRun, func(context.Context, json.RawMessage) (interface{}, error) {
		if *reruns == 0 {
			return &ipc.GetActiveRunResult{}, nil
		}
		return &ipc.GetActiveRunResult{Run: fresh}, nil
	})
	srv.Handle(ipc.MethodRerun, func(context.Context, json.RawMessage) (interface{}, error) {
		*reruns++
		return &ipc.RerunResult{RunID: fresh.ID}, nil
	})
	done := make(chan error, 1)
	go func() { done <- srv.Serve(socketPaths.Socket()) }()
	t.Cleanup(func() { srv.Close(); <-done })
	var client *ipc.Client
	for deadline := time.Now().Add(3 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if client, err = ipc.Dial(socketPaths.Socket()); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { client.Close() })
	return &axiEnv{p: p, d: d, repo: repo, cfg: config.DefaultGlobalConfig(), client: client}, fresh, reruns
}

// A kept local head that is later rebased leaves the lane at a head the run
// never recorded. Status must send it to a fresh run, which replaces the lane
// only when its work survives in the submitted head.
func TestAxiSyncCheckSendsAnUnrecordedLaneToAFreshRun(t *testing.T) {
	branchRef := "refs/heads/feature/recover"
	for _, tt := range []struct {
		name     string
		dropWork bool
	}{
		{"clean rebase is accepted", false},
		{"lost lane work is refused", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newCLIRecoverFixture(t)
			p, err := paths.New()
			if err != nil {
				t.Fatal(err)
			}
			d, err := db.Open(p.DB())
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			if err := d.UpdateRunStatusWithVerifiedHead(f.runID, types.RunCancelled, f.preserved); err != nil {
				t.Fatal(err)
			}
			commit := func(name string) string {
				if err := os.WriteFile(filepath.Join(f.local, name), []byte(name+"\n"), 0o644); err != nil {
					t.Fatal(err)
				}
				cliGit(t, f.local, "add", name)
				cliGit(t, f.local, "commit", "-m", "add "+name)
				return cliGit(t, f.local, "rev-parse", "HEAD")
			}
			kept := commit("kept.txt")
			if out, err := executeCmd("axi", "sync", "--recover", "--keep-local"); err != nil {
				t.Fatalf("return custody: %v\n%s", err, out)
			}
			cliGit(t, f.local, "checkout", "main")
			commit("upstream.txt")
			cliGit(t, f.local, "checkout", "feature/recover")
			if tt.dropWork {
				cliGit(t, f.local, "reset", "--hard", f.submitted)
			}
			cliGit(t, f.local, "rebase", "main")
			head := cliGit(t, f.local, "rev-parse", "HEAD")

			out, err := executeCmd("axi", "sync", "--check")
			if err != nil {
				t.Fatalf("check: %v\n%s", err, out)
			}
			for _, want := range []string{"safety: gate_lane_run_reconciles", "code: run_pipeline", kept} {
				if !strings.Contains(out, want) {
					t.Errorf("check missing %q:\n%s", want, out)
				}
			}
			if strings.Contains(out, "error:") || strings.Contains(out, "code: adopt_published") {
				t.Errorf("check reports a blocked lane or adoption:\n%s", out)
			}
			human, err := executeCmd("sync", "--check")
			if err != nil || !strings.Contains(human, kept) || strings.Contains(human, "blocked:") {
				t.Errorf("human check: %v\n%s", err, human)
			}

			env, fresh, reruns := newFreshRunEnv(t, f, p, d, head)
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			runID, err := triggerRun(ctx, env, "feature/recover", nil, "validate rebase", "", false, "", nil)
			wantLane := head
			if tt.dropWork {
				wantLane = kept
				if err == nil || !strings.Contains(err.Error(), kept) || *reruns != 0 {
					t.Fatalf("fresh run = %q after %d reruns, err=%v, want a refusal naming %s", runID, *reruns, err, kept)
				}
			} else {
				if err != nil || runID != fresh.ID {
					t.Fatalf("fresh run = %q, err=%v", runID, err)
				}
				if got := cliGit(t, f.gate, "rev-parse", "refs/tags/no-mistakes-abandoned/feature/recover/"+kept); got != kept {
					t.Errorf("archived lane = %s, want %s", got, kept)
				}
			}
			if got := cliGit(t, f.gate, "rev-parse", branchRef); got != wantLane {
				t.Errorf("gate lane = %s, want %s", got, wantLane)
			}
			if got := cliGit(t, f.gate, "rev-parse", "refs/no-mistakes/recover/"+f.runID); got != f.preserved {
				t.Errorf("recovered head anchor = %s, want %s", got, f.preserved)
			}
		})
	}
}

// TestAxiSyncCheckSendsAnUnpublishedRebaseToAFreshRun drives issue #1959: the
// recovered branch was rebased but never published, so adoption can only
// refuse. Status must name the fresh run, and that run must be admitted with
// both the replaced lane and the recovered head preserved.
func TestAxiSyncCheckSendsAnUnpublishedRebaseToAFreshRun(t *testing.T) {
	f := newCLIRecoverFixture(t)
	p, err := paths.New()
	if err != nil {
		t.Fatal(err)
	}
	d, err := db.Open(p.DB())
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := d.UpdateRunStatusWithVerifiedHead(f.runID, types.RunCompleted, f.preserved); err != nil {
		t.Fatal(err)
	}
	branchRef := "refs/heads/feature/recover"
	// A completed run that skipped push leaves its lane at the submitted head.
	cliGit(t, f.gate, "update-ref", "refs/no-mistakes/recover/"+f.runID, f.preserved)
	cliGit(t, f.gate, "update-ref", branchRef, f.submitted)
	if out, err := executeCmd("axi", "sync", "--recover"); err != nil {
		t.Fatalf("return custody: %v\n%s", err, out)
	}
	cliGit(t, f.local, "checkout", "main")
	if err := os.WriteFile(filepath.Join(f.local, "upstream.txt"), []byte("newer main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cliGit(t, f.local, "add", "upstream.txt")
	cliGit(t, f.local, "commit", "-m", "advance main")
	cliGit(t, f.local, "checkout", "feature/recover")
	cliGit(t, f.local, "rebase", "main")
	head := cliGit(t, f.local, "rev-parse", "HEAD")
	if got := cliGit(t, f.gate, "rev-parse", branchRef); got != f.submitted {
		t.Fatalf("gate lane = %s, want submitted %s", got, f.submitted)
	}

	out, err := executeCmd("axi", "sync", "--check")
	if err != nil {
		t.Fatalf("check: %v\n%s", err, out)
	}
	for _, want := range []string{"relation: diverged", "safety: gate_lane_run_reconciles", "code: run_pipeline"} {
		if !strings.Contains(out, want) {
			t.Errorf("check missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "code: adopt_published") {
		t.Errorf("check offers an adoption that can only refuse:\n%s", out)
	}

	env, fresh, reruns := newFreshRunEnv(t, f, p, d, head)
	// Report the run as already active, as a gate hook would, so the trigger
	// does not wait out its timeout. The lane checks below prove the push.
	*reruns = 1
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	runID, err := triggerRun(ctx, env, "feature/recover", nil, "validate rebase", "", false, "", nil)
	if err != nil || runID != fresh.ID {
		t.Fatalf("fresh run = %q, err=%v", runID, err)
	}
	for ref, want := range map[string]string{
		branchRef: head,
		"refs/tags/no-mistakes-abandoned/feature/recover/" + f.submitted: f.submitted,
		"refs/no-mistakes/recover/" + f.runID:                            f.preserved,
	} {
		if got := cliGit(t, f.gate, "rev-parse", ref); got != want {
			t.Errorf("gate %s = %s, want %s", ref, got, want)
		}
	}
}

// Returning custody can itself succeed while a recovery anchor needs manual
// work, so only a later check reports the lane as blocked.
func TestAxiSyncCheckBlocksOnUnadoptableLane(t *testing.T) {
	f := newCLIRecoverFixture(t)
	rebaseReturnedCustodyBranch(t, f, f.remote, true)
	anchor := "refs/no-mistakes/recover/" + f.runID
	cliGit(t, f.gate, "update-ref", anchor, f.base)

	out, err := executeCmd("axi", "sync", "--check")
	var ee *exitError
	if err == nil || !asExitError(err, &ee) || ee.code != 1 {
		t.Fatalf("check = %v, want exit 1\n%s", err, out)
	}
	for _, want := range []string{"safety: blocked_gate_lane_not_adoptable", "code: inspect_and_reconcile_manually", anchor} {
		if !strings.Contains(out, want) {
			t.Errorf("check missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "adopt_published") {
		t.Errorf("check still offers adoption:\n%s", out)
	}
	human, err := executeCmd("sync", "--check")
	if err == nil || !strings.Contains(human, "the gate lane cannot adopt this head") {
		t.Errorf("human check: %v\n%s", err, human)
	}
}
