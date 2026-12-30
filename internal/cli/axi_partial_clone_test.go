package cli

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kunchenguid/no-mistakes/internal/config"
	"github.com/kunchenguid/no-mistakes/internal/db"
	"github.com/kunchenguid/no-mistakes/internal/gate"
	"github.com/kunchenguid/no-mistakes/internal/ipc"
	"github.com/kunchenguid/no-mistakes/internal/paths"
	"github.com/kunchenguid/no-mistakes/internal/types"
)

// TestTriggerRunPartialCloneMissingPromisorRefusesBeforeGateMutation drives
// the reported initial-submission path on a real blob:none partial clone. The
// promisor remote is unreachable and two historical blobs are missing, so the
// submission must fail before it changes the gate or registers a run, and its
// error must name the owner-verified recovery command.
func TestTriggerRunPartialCloneMissingPromisorRefusesBeforeGateMutation(t *testing.T) {
	root := t.TempDir()
	origin := filepath.Join(root, "origin.git")
	work := filepath.Join(root, "work")
	cliGit(t, root, "init", "--bare", origin)
	cliGit(t, root, "init", "-b", "main", work)
	cliGit(t, work, "config", "user.name", "Test")
	cliGit(t, work, "config", "user.email", "test@example.com")
	if err := os.WriteFile(filepath.Join(work, "old-one.txt"), []byte("first historical blob\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "old-two.txt"), []byte("second historical blob\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cliGit(t, work, "add", ".")
	cliGit(t, work, "commit", "-m", "add historical files")
	cliGit(t, work, "rm", "old-one.txt", "old-two.txt")
	if err := os.WriteFile(filepath.Join(work, "current.txt"), []byte("current blob\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cliGit(t, work, "add", "current.txt")
	cliGit(t, work, "commit", "-m", "remove historical files")
	cliGit(t, work, "remote", "add", "origin", origin)
	cliGit(t, work, "push", "origin", "main")
	cliGit(t, origin, "config", "uploadpack.allowFilter", "true")
	cliGit(t, origin, "config", "uploadpack.allowAnySHA1InWant", "true")

	local := filepath.Join(root, "partial")
	cliGit(t, root, "clone", "--no-local", "--filter=blob:none", "--no-checkout", "--branch", "main", origin, local)
	cliGit(t, local, "config", "user.name", "Test")
	cliGit(t, local, "config", "user.email", "test@example.com")
	cliGit(t, local, "checkout", "-b", "feature/partial", "main")
	cliGit(t, local, "remote", "set-url", "origin", filepath.Join(root, "unreachable.git"))

	beforeMissing := cliGit(t, local, "rev-list", "--objects", "--missing=print", "HEAD")
	if !strings.Contains(beforeMissing, "\n?") && !strings.HasPrefix(beforeMissing, "?") {
		t.Fatalf("fixture has no promisor-missing objects: %s", beforeMissing)
	}

	p := paths.WithRoot(makeSocketSafeTempDir(t))
	t.Setenv("NM_HOME", p.Root())
	if err := p.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	d, err := db.Open(p.DB())
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	repo, err := d.InsertRepo(local, origin, "main")
	if err != nil {
		t.Fatal(err)
	}
	gateDir := p.RepoDir(repo.ID)
	cliGit(t, root, "init", "--bare", gateDir)
	cliGit(t, gateDir, "config", "receive.advertisePushOptions", "true")
	cliGit(t, local, "remote", "add", gate.RemoteName, gateDir)
	beforeGateRefs := cliGit(t, gateDir, "for-each-ref", "--format=%(refname) %(objectname)")
	head := cliGit(t, local, "rev-parse", "HEAD")
	var activeRun atomic.Bool
	runInfo := &ipc.RunInfo{ID: "01M1974PARTIALCLONE000000000", RepoID: repo.ID, Branch: "feature/partial", HeadSHA: head, Status: types.RunRunning}

	srv := ipc.NewServer()
	serveTranscriptHomesProbe(srv)
	srv.Handle(ipc.MethodGetRunsForHead, func(context.Context, json.RawMessage) (interface{}, error) {
		return &ipc.GetRunsResult{}, nil
	})
	srv.Handle(ipc.MethodGetActiveRun, func(context.Context, json.RawMessage) (interface{}, error) {
		if activeRun.Load() {
			return &ipc.GetActiveRunResult{Run: runInfo}, nil
		}
		return &ipc.GetActiveRunResult{}, nil
	})
	done := make(chan error, 1)
	go func() { done <- srv.Serve(p.Socket()) }()
	t.Cleanup(func() { srv.Close(); <-done })
	var client *ipc.Client
	for deadline := time.Now().Add(3 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if client, err = ipc.Dial(p.Socket()); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal(err)
		}
	}
	defer client.Close()
	env := &axiEnv{p: p, d: d, repo: repo, cfg: config.DefaultGlobalConfig(), client: client}

	chdir(t, local)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	_, err = triggerRun(ctx, env, "feature/partial", nil, "submit local work", "", false, "", nil)
	if err == nil {
		t.Fatal("triggerRun succeeded with unreachable promisor objects")
	}
	for _, want := range []string{
		"partial clone is missing",
		"promisor remote",
		"git rev-list --objects --missing=print HEAD | sed -n 's/^?//p' | git cat-file --batch-check",
		"The gate was not changed and no run was registered.",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("triggerRun error = %q, want it to contain %q", err, want)
		}
	}
	if got := cliGit(t, gateDir, "for-each-ref", "--format=%(refname) %(objectname)"); got != beforeGateRefs {
		t.Fatalf("gate refs changed after refused submission:\nbefore: %s\nafter: %s", beforeGateRefs, got)
	}
	if got := cliGit(t, local, "rev-parse", "HEAD"); got == "" {
		t.Fatal("local HEAD disappeared after refused submission")
	}

	// Restoring the promisor and submitting again must prefetch, push to the
	// gate, and attach to the run that the push registers.
	cliGit(t, local, "remote", "set-url", "origin", origin)
	activeRun.Store(true)
	retryCtx, retryCancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer retryCancel()
	runID, retryErr := triggerRun(retryCtx, env, "feature/partial", nil, "submit local work", "", false, "", nil)
	if retryErr != nil || runID != runInfo.ID {
		t.Fatalf("retry after restoring promisor: run=%q err=%v", runID, retryErr)
	}
	if got := cliGit(t, gateDir, "rev-parse", "refs/heads/feature/partial"); got != head {
		t.Fatalf("gate head after successful submission = %s, want %s", got, head)
	}
}
