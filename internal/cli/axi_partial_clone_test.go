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

type partialCloneLaunchFixture struct {
	origin         string
	local          string
	gateDir        string
	head           string
	branch         string
	beforeGateRefs string
	env            *axiEnv
	activeRun      atomic.Bool
	runInfo        *ipc.RunInfo
	launchCalls    chan string
}

// newPartialCloneLaunchFixture creates a real blob:none partial clone with two
// historical blobs absent from the checkout and an unreachable promisor remote.
func newPartialCloneLaunchFixture(t *testing.T, branch string, claimReceipt *ipc.LaunchReceipt) *partialCloneLaunchFixture {
	t.Helper()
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
	cliGit(t, local, "checkout", "-b", branch, "main")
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
	t.Cleanup(func() { _ = d.Close() })
	repo, err := d.InsertRepo(local, origin, "main")
	if err != nil {
		t.Fatal(err)
	}
	gateDir := p.RepoDir(repo.ID)
	cliGit(t, root, "init", "--bare", gateDir)
	cliGit(t, gateDir, "config", "receive.advertisePushOptions", "true")
	cliGit(t, local, "remote", "add", gate.RemoteName, gateDir)
	f := &partialCloneLaunchFixture{
		origin:         origin,
		local:          local,
		gateDir:        gateDir,
		head:           cliGit(t, local, "rev-parse", "HEAD"),
		branch:         branch,
		beforeGateRefs: cliGit(t, gateDir, "for-each-ref", "--format=%(refname) %(objectname)"),
		launchCalls:    make(chan string, 8),
	}
	f.runInfo = &ipc.RunInfo{ID: "01M1974PARTIALCLONE000000000", RepoID: repo.ID, Branch: branch, HeadSHA: f.head, Status: types.RunRunning}
	if claimReceipt != nil {
		claimReceipt.Branch = branch
		claimReceipt.HeadSHA = f.head
		claimReceipt.SubmittedHeadSHA = f.head
	}

	srv := ipc.NewServer()
	serveTranscriptHomesProbe(srv)
	srv.Handle(ipc.MethodGetRunsForHead, func(context.Context, json.RawMessage) (interface{}, error) {
		return &ipc.GetRunsResult{}, nil
	})
	srv.Handle(ipc.MethodGetActiveRun, func(context.Context, json.RawMessage) (interface{}, error) {
		if f.activeRun.Load() {
			return &ipc.GetActiveRunResult{Run: f.runInfo}, nil
		}
		return &ipc.GetActiveRunResult{}, nil
	})
	srv.Handle(ipc.MethodClaimLaunchReceipt, func(context.Context, json.RawMessage) (interface{}, error) {
		f.launchCalls <- ipc.MethodClaimLaunchReceipt
		return &ipc.ClaimLaunchReceiptResult{Receipt: claimReceipt}, nil
	})
	srv.Handle(ipc.MethodStartFreshRun, func(context.Context, json.RawMessage) (interface{}, error) {
		f.launchCalls <- ipc.MethodStartFreshRun
		return &ipc.StartFreshRunResult{Receipt: ipc.LaunchReceipt{RunID: "unexpected-start-fresh"}}, nil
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
	t.Cleanup(func() { _ = client.Close() })
	f.env = &axiEnv{p: p, d: d, repo: repo, cfg: config.DefaultGlobalConfig(), client: client}
	chdir(t, local)
	return f
}

func (f *partialCloneLaunchFixture) restorePromisor(t *testing.T) {
	t.Helper()
	cliGit(t, f.local, "remote", "set-url", "origin", f.origin)
}

func (f *partialCloneLaunchFixture) requireNoLaunchCalls(t *testing.T) {
	t.Helper()
	select {
	case method := <-f.launchCalls:
		t.Fatalf("refused launch sent %s", method)
	default:
	}
}

func (f *partialCloneLaunchFixture) requireGateHead(t *testing.T) {
	t.Helper()
	if got := cliGit(t, f.gateDir, "rev-parse", "refs/heads/"+f.branch); got != f.head {
		t.Fatalf("gate head after successful submission = %s, want %s", got, f.head)
	}
}

func assertPartialCloneRefusal(t *testing.T, err error, launch string) {
	t.Helper()
	if err == nil {
		t.Fatalf("%s succeeded with unreachable promisor objects", launch)
	}
	for _, want := range []string{
		"partial clone is missing",
		"promisor remote",
		"git rev-list --objects --missing=print HEAD | sed -n 's/^?//p' | git cat-file --batch-check",
		"The gate was not changed and no run was registered.",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("%s error = %q, want it to contain %q", launch, err, want)
		}
	}
}

// TestTriggerRunPartialCloneMissingPromisorRefusesBeforeGateMutation drives
// the ordinary initial-submission path on a real blob:none partial clone. The
// promisor remote is unreachable and two historical blobs are missing, so the
// submission must fail before it changes the gate or registers a run, and its
// error must name the owner-verified recovery command.
func TestTriggerRunPartialCloneMissingPromisorRefusesBeforeGateMutation(t *testing.T) {
	f := newPartialCloneLaunchFixture(t, "feature/partial", nil)

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	_, err := triggerRun(ctx, f.env, f.branch, nil, "submit local work", "", false, "", nil)
	assertPartialCloneRefusal(t, err, "triggerRun")
	f.requireNoLaunchCalls(t)
	if got := cliGit(t, f.gateDir, "for-each-ref", "--format=%(refname) %(objectname)"); got != f.beforeGateRefs {
		t.Fatalf("gate refs changed after refused submission:\nbefore: %s\nafter: %s", f.beforeGateRefs, got)
	}
	if got := cliGit(t, f.local, "rev-parse", "HEAD"); got == "" {
		t.Fatal("local HEAD disappeared after refused submission")
	}

	// Restoring the promisor and submitting again must prefetch, push to the
	// gate, and attach to the run that the push registers.
	f.restorePromisor(t)
	f.activeRun.Store(true)
	retryCtx, retryCancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer retryCancel()
	runID, retryErr := triggerRun(retryCtx, f.env, f.branch, nil, "submit local work", "", false, "", nil)
	if retryErr != nil || runID != f.runInfo.ID {
		t.Fatalf("retry after restoring promisor: run=%q err=%v", runID, retryErr)
	}
	f.requireGateHead(t)
}

// TestTriggerProofRunPartialCloneMissingPromisorRefusesBeforeLaunch drives the
// strict launch path on the same real partial-clone fixture. Refusal must
// happen before gate mutation and before any launch RPC; restoring the
// promisor must then push the submitted head and return the bound receipt.
func TestTriggerProofRunPartialCloneMissingPromisorRefusesBeforeLaunch(t *testing.T) {
	receipt := &ipc.LaunchReceipt{RunID: "01M1974STRICTLAUNCH0000000000", Disposition: "created", LaunchNonce: "nonce", ValidationGeneration: "generation"}
	f := newPartialCloneLaunchFixture(t, "feature/partial-proof", receipt)

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	_, err := triggerProofRun(ctx, f.env, f.branch, f.head, nil, "submit local work", "", false, "nonce", "generation", "", nil, db.RunPRText{})
	assertPartialCloneRefusal(t, err, "triggerProofRun")
	f.requireNoLaunchCalls(t)
	if got := cliGit(t, f.gateDir, "for-each-ref", "--format=%(refname) %(objectname)"); got != f.beforeGateRefs {
		t.Fatalf("gate refs changed after refused proof launch:\nbefore: %s\nafter: %s", f.beforeGateRefs, got)
	}

	f.restorePromisor(t)
	retryCtx, retryCancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer retryCancel()
	got, retryErr := triggerProofRun(retryCtx, f.env, f.branch, f.head, nil, "submit local work", "", false, "nonce", "generation", "", nil, db.RunPRText{})
	if retryErr != nil || got == nil || got.RunID != receipt.RunID {
		t.Fatalf("retry after restoring promisor: receipt=%+v err=%v", got, retryErr)
	}
	if got.SubmittedHeadSHA != f.head || got.HeadSHA != f.head {
		t.Fatalf("launch receipt head = submitted %q / head %q, want %q", got.SubmittedHeadSHA, got.HeadSHA, f.head)
	}
	f.requireGateHead(t)
	select {
	case method := <-f.launchCalls:
		if method != ipc.MethodClaimLaunchReceipt {
			t.Fatalf("successful proof launch sent %s, want %s", method, ipc.MethodClaimLaunchReceipt)
		}
	default:
		t.Fatal("successful proof launch sent no launch receipt claim")
	}
	select {
	case method := <-f.launchCalls:
		t.Fatalf("successful proof launch sent unexpected %s", method)
	default:
	}
}
