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
	cliGit(t, f.local, "push", f.remote, "HEAD:"+branchRef)

	out, err := executeCmd("axi", "sync", "--check")
	if err != nil || !strings.Contains(out, "code: adopt_published") {
		t.Fatalf("check: %v\n%s", err, out)
	}
	out, err = executeCmd("axi", "sync", "--adopt-published")
	if err != nil || !strings.Contains(out, "safety: gate_ready") || !strings.Contains(out, "code: run_pipeline") {
		t.Fatalf("adopt: %v\n%s", err, out)
	}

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
	// The gate already holds the adopted head, so the no-op push starts the
	// run through the existing rerun request.
	reruns := 0
	fresh := &ipc.RunInfo{ID: "01MADOPTEDTRIGGER0000000000", RepoID: repo.ID, Branch: "feature/recover", HeadSHA: rewritten, Status: types.RunRunning}
	srv.Handle(ipc.MethodGetActiveRun, func(context.Context, json.RawMessage) (interface{}, error) {
		if reruns == 0 {
			return &ipc.GetActiveRunResult{}, nil
		}
		return &ipc.GetActiveRunResult{Run: fresh}, nil
	})
	srv.Handle(ipc.MethodRerun, func(context.Context, json.RawMessage) (interface{}, error) {
		reruns++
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
	defer client.Close()
	env := &axiEnv{p: p, d: d, repo: repo, cfg: config.DefaultGlobalConfig(), client: client}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	runID, err := triggerRun(ctx, env, "feature/recover", nil, "validate replacement", "", false, "", nil)
	if err != nil || runID != fresh.ID || reruns != 1 {
		t.Fatalf("fresh run = %q after %d reruns, err=%v", runID, reruns, err)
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

// Returning custody can itself succeed while the gate lane needs manual work,
// so only a later check reports the lane as blocked.
func TestAxiSyncCheckBlocksOnUnadoptableLane(t *testing.T) {
	f := newCLIRecoverFixture(t)
	rebaseReturnedCustodyBranch(t, f, f.remote, true)
	tree := cliGit(t, f.gate, "rev-parse", f.base+"^{tree}")
	foreign := cliGit(t, f.gate, "-c", "user.name=Other", "-c", "user.email=other@example.com", "commit-tree", tree, "-p", f.base, "-m", "independent lane work")
	cliGit(t, f.gate, "update-ref", "refs/heads/feature/recover", foreign)

	out, err := executeCmd("axi", "sync", "--check")
	var ee *exitError
	if err == nil || !asExitError(err, &ee) || ee.code != 1 {
		t.Fatalf("check = %v, want exit 1\n%s", err, out)
	}
	for _, want := range []string{"safety: blocked_gate_lane_not_adoptable", "code: inspect_and_reconcile_manually", foreign} {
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
