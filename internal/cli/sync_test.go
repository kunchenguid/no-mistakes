package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	toon "github.com/toon-format/toon-go"

	"github.com/kunchenguid/no-mistakes/internal/branchsync"
	"github.com/kunchenguid/no-mistakes/internal/db"
	"github.com/kunchenguid/no-mistakes/internal/git"
	"github.com/kunchenguid/no-mistakes/internal/ipc"
	"github.com/kunchenguid/no-mistakes/internal/paths"
	"github.com/kunchenguid/no-mistakes/internal/telemetry"
	"github.com/kunchenguid/no-mistakes/internal/types"
)

type cliSyncFixture struct {
	local, remote, base, old, pushed, runID string
}

func newCLISyncFixture(t *testing.T) cliSyncFixture {
	t.Helper()
	nmHome := filepath.Join(t.TempDir(), "nm-home")
	t.Setenv("NM_HOME", nmHome)
	root := t.TempDir()
	remote := filepath.Join(root, "remote.git")
	cliGit(t, root, "init", "--bare", remote)
	local := filepath.Join(root, "operator")
	cliGit(t, root, "init", "-b", "main", local)
	cliGit(t, local, "config", "user.name", "Test")
	cliGit(t, local, "config", "user.email", "test@example.com")
	if err := os.WriteFile(filepath.Join(local, "file.txt"), []byte("base\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cliGit(t, local, "add", "file.txt")
	cliGit(t, local, "commit", "-m", "base")
	base := cliGit(t, local, "rev-parse", "HEAD")
	cliGit(t, local, "checkout", "-b", "feature/sync")
	if err := os.WriteFile(filepath.Join(local, "file.txt"), []byte("feature\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cliGit(t, local, "commit", "-am", "feature")
	old := cliGit(t, local, "rev-parse", "HEAD")

	pipeline := filepath.Join(root, "pipeline")
	cliGit(t, root, "-c", "core.autocrlf=false", "clone", local, pipeline)
	cliGit(t, pipeline, "config", "user.name", "Pipeline")
	cliGit(t, pipeline, "config", "user.email", "pipeline@example.com")
	cliGit(t, pipeline, "checkout", "feature/sync")
	if err := os.WriteFile(filepath.Join(pipeline, "fix.txt"), []byte("fix\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cliGit(t, pipeline, "add", "fix.txt")
	cliGit(t, pipeline, "commit", "-m", "pipeline fix")
	pushed := cliGit(t, pipeline, "rev-parse", "HEAD")
	cliGit(t, pipeline, "push", remote, "HEAD:refs/heads/feature/sync")

	p, err := paths.New()
	if err != nil {
		t.Fatal(err)
	}
	if err := p.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	database, err := db.Open(p.DB())
	if err != nil {
		t.Fatal(err)
	}
	registeredRoot, err := git.FindGitRoot(local)
	if err != nil {
		t.Fatal(err)
	}
	repo, err := database.InsertRepo(registeredRoot, remote, "main")
	if err != nil {
		t.Fatal(err)
	}
	run, err := database.InsertRun(repo.ID, "feature/sync", old, base)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.UpdateRunHeadSHA(run.ID, pushed); err != nil {
		t.Fatal(err)
	}
	if err := database.UpdateRunPushBinding(run.ID, db.PushBinding{HeadSHA: pushed, TargetKind: "upstream", TargetFingerprint: branchsync.TargetFingerprint(remote), Ref: "refs/heads/feature/sync"}); err != nil {
		t.Fatal(err)
	}
	if err := database.UpdateRunStatus(run.ID, types.RunCompleted); err != nil {
		t.Fatal(err)
	}
	if err := database.Close(); err != nil {
		t.Fatal(err)
	}
	chdir(t, local)
	return cliSyncFixture{local: local, remote: remote, base: base, old: old, pushed: pushed, runID: run.ID}
}

func rewriteCLIPipelineHead(t *testing.T, f *cliSyncFixture, commits []pipelineCommitForCLI) {
	t.Helper()
	root := filepath.Dir(f.local)
	pipeline := filepath.Join(root, "pipeline-rewrite")
	cliGit(t, root, "-c", "core.autocrlf=false", "clone", f.local, pipeline)
	cliGit(t, pipeline, "config", "user.name", "Pipeline")
	cliGit(t, pipeline, "config", "user.email", "pipeline@example.com")
	cliGit(t, pipeline, "checkout", "-B", "feature/sync", f.base)
	for _, commit := range commits {
		for name, contents := range commit.files {
			if err := os.WriteFile(filepath.Join(pipeline, name), []byte(contents), 0o644); err != nil {
				t.Fatal(err)
			}
			cliGit(t, pipeline, "add", name)
		}
		cliGit(t, pipeline, "commit", "-m", commit.message)
	}
	f.pushed = cliGit(t, pipeline, "rev-parse", "HEAD")
	cliGit(t, pipeline, "push", "--force", f.remote, "HEAD:refs/heads/feature/sync")

	p, err := paths.New()
	if err != nil {
		t.Fatal(err)
	}
	database, err := db.Open(p.DB())
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if err := database.UpdateRunHeadSHA(f.runID, f.pushed); err != nil {
		t.Fatal(err)
	}
	if err := database.UpdateRunPushBinding(f.runID, db.PushBinding{HeadSHA: f.pushed, TargetKind: "upstream", TargetFingerprint: branchsync.TargetFingerprint(f.remote), Ref: "refs/heads/feature/sync"}); err != nil {
		t.Fatal(err)
	}
}

type pipelineCommitForCLI struct {
	message string
	files   map[string]string
}

func TestSyncHelpExposesGuardedModes(t *testing.T) {
	for _, args := range [][]string{{"sync", "--help"}, {"axi", "sync", "--help"}} {
		out, err := executeCmd(args...)
		if err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
		for _, want := range []string{
			"fast-forward", "equivalent", "reset semantics",
			"--bind-archive-ref", "never creates or moves",
			"--keep-local", "--take-preserved",
		} {
			if !strings.Contains(out, want) {
				t.Errorf("%v help missing %q:\n%s", args, want, out)
			}
		}
	}
}

func TestAxiSyncCheckAndApplyReturnFullStructuredState(t *testing.T) {
	f := newCLISyncFixture(t)
	fetchHeadPath := filepath.Join(f.local, ".git", "FETCH_HEAD")
	fetchHeadBefore, _ := os.ReadFile(fetchHeadPath)
	out, err := executeCmd("axi", "sync", "--check")
	if err != nil {
		t.Fatalf("check: %v\n%s", err, out)
	}
	for _, want := range []string{"branch_sync:", "state: behind", "safety: safe_fast_forward", "freshness: live", f.old, f.pushed, "refs/heads/feature/sync", "command: no-mistakes axi sync"} {
		if !strings.Contains(out, want) {
			t.Errorf("check missing %q:\n%s", want, out)
		}
	}
	fetchHeadAfter, _ := os.ReadFile(fetchHeadPath)
	if !bytes.Equal(fetchHeadBefore, fetchHeadAfter) {
		t.Fatal("explicit check mutated FETCH_HEAD")
	}
	out, err = executeCmd("axi", "sync")
	if err != nil {
		t.Fatalf("apply: %v\n%s", err, out)
	}
	for _, want := range []string{"state: synchronized", "changed: true", "relation: equal"} {
		if !strings.Contains(out, want) {
			t.Errorf("apply missing %q:\n%s", want, out)
		}
	}
	if got := cliGit(t, f.local, "rev-parse", "HEAD"); got != f.pushed {
		t.Fatalf("HEAD = %s", got)
	}
}

func TestAxiSyncEquivalentDivergedCheckAndApply(t *testing.T) {
	f := newCLISyncFixture(t)
	rewriteCLIPipelineHead(t, &f, []pipelineCommitForCLI{
		{message: "feature rebased", files: map[string]string{"file.txt": "feature\n"}},
		{message: "pipeline doc", files: map[string]string{"doc.txt": "pipeline doc\n"}},
	})

	out, err := executeCmd("axi", "sync", "--check")
	if err != nil {
		t.Fatalf("check: %v\n%s", err, out)
	}
	for _, want := range []string{"state: diverged", "safety: safe_equivalent_advance", "relation: diverged", "command: no-mistakes axi sync"} {
		if !strings.Contains(out, want) {
			t.Errorf("check missing %q:\n%s", want, out)
		}
	}

	out, err = executeCmd("axi", "sync")
	if err != nil {
		t.Fatalf("apply: %v\n%s", err, out)
	}
	for _, want := range []string{"state: synchronized", "changed: true", "relation: equal"} {
		if !strings.Contains(out, want) {
			t.Errorf("apply missing %q:\n%s", want, out)
		}
	}
	if got := cliGit(t, f.local, "rev-parse", "HEAD"); got != f.pushed {
		t.Fatalf("HEAD = %s, want %s", got, f.pushed)
	}
	if got := cliGit(t, f.local, "rev-parse", "refs/no-mistakes/sync-anchor/"+f.runID); got != f.old {
		t.Fatalf("anchor = %s, want %s", got, f.old)
	}
}

func TestAxiSyncBlockedDirtyUsesExitOneAndStructuredError(t *testing.T) {
	f := newCLISyncFixture(t)
	if err := os.WriteFile(filepath.Join(f.local, "dirty.txt"), []byte("dirty\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := executeCmd("axi", "sync")
	var ee *exitError
	if err == nil || !asExitError(err, &ee) || ee.code != 1 {
		t.Fatalf("error = %#v", err)
	}
	for _, want := range []string{"state: dirty", "safety: blocked_dirty", "error:", "command: git status", f.old, f.pushed} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
	if got := cliGit(t, f.local, "rev-parse", "HEAD"); got != f.old {
		t.Fatal("HEAD changed")
	}
}

func TestHumanSyncRequiresConfirmationOutsideTTY(t *testing.T) {
	f := newCLISyncFixture(t)
	previous := syncInteractive
	syncInteractive = func() bool { return false }
	t.Cleanup(func() { syncInteractive = previous })
	out, err := executeCmd("sync")
	if err == nil {
		t.Fatalf("expected refusal:\n%s", out)
	}
	if !strings.Contains(out, "Re-run with `no-mistakes sync --yes`") {
		t.Fatalf("output:\n%s", out)
	}
	if got := cliGit(t, f.local, "rev-parse", "HEAD"); got != f.old {
		t.Fatal("HEAD changed")
	}

	out, err = executeCmd("sync", "--yes")
	if err != nil {
		t.Fatalf("--yes: %v\n%s", err, out)
	}
	if got := cliGit(t, f.local, "rev-parse", "HEAD"); got != f.pushed {
		t.Fatal("HEAD not synchronized")
	}
}

func TestHumanSyncTTYConfirmationAppliesOnlyAfterYes(t *testing.T) {
	f := newCLISyncFixture(t)
	previous := syncInteractive
	syncInteractive = func() bool { return true }
	t.Cleanup(func() { syncInteractive = previous })
	cmd := newRootCmd()
	buf := new(bytes.Buffer)
	cmd.SetOut(buf)
	cmd.SetErr(buf)
	cmd.SetIn(strings.NewReader("yes\n"))
	cmd.SetArgs([]string{"sync"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("interactive sync: %v\n%s", err, buf.String())
	}
	if !strings.Contains(buf.String(), "Apply this exact strict fast-forward?") {
		t.Fatalf("confirmation plan was not shown:\n%s", buf.String())
	}
	if got := cliGit(t, f.local, "rev-parse", "HEAD"); got != f.pushed {
		t.Fatal("confirmed sync did not advance HEAD")
	}
}

func TestSyncTelemetryIsOneBoundedPrivacySafeEvent(t *testing.T) {
	f := newCLISyncFixture(t)
	recorder := &telemetryRecorder{}
	restore := telemetry.SetDefaultForTesting(recorder)
	defer restore()
	if out, err := executeCmd("axi", "sync", "--check"); err != nil {
		t.Fatalf("sync check: %v\n%s", err, out)
	}
	event := recorder.find("command", "command", "axi-sync")
	if event == nil {
		t.Fatal("missing explicit sync command event")
	}
	count := 0
	for _, candidate := range recorder.events {
		if candidate.name == "command" && candidate.fields["command"] == "axi-sync" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("sync command events = %d, want 1", count)
	}
	serialized := fmt.Sprint(event.fields)
	for _, forbidden := range []string{f.old, f.pushed, f.local, f.remote, "feature/sync", "refs/heads/feature/sync"} {
		if strings.Contains(serialized, forbidden) {
			t.Fatalf("telemetry leaked %q: %s", forbidden, serialized)
		}
	}
	for _, want := range []string{"surface:axi", "mode:check", "state_before:behind", "target_kind:upstream", "result:noop"} {
		if !strings.Contains(serialized, want) {
			t.Errorf("telemetry missing %q: %s", want, serialized)
		}
	}
}

func TestAxiStatusCachedBranchSyncDoesNotFetch(t *testing.T) {
	f := newCLISyncFixture(t)
	fetchHead := filepath.Join(f.local, ".git", "FETCH_HEAD")
	before, _ := os.ReadFile(fetchHead)
	out, err := executeCmd("axi", "status")
	if err != nil {
		t.Fatalf("status: %v\n%s", err, out)
	}
	if !strings.Contains(out, "branch_sync:") || !strings.Contains(out, "freshness: pipeline_push") || !strings.Contains(out, "safety: refresh_required") {
		t.Fatalf("cached state missing:\n%s", out)
	}
	after, _ := os.ReadFile(fetchHead)
	if !bytes.Equal(before, after) {
		t.Fatal("passive status mutated FETCH_HEAD")
	}
}

type cliRecoverFixture struct {
	local, gate, remote, base, submitted, preserved, runID, archiveRef, repoID string
}

// newCLIRecoverFixture reproduces the stranded custody state end to end for
// the CLI surface: a cancelled pre-push run whose pipeline fix commit exists
// only in the repo's local gate at <NM_HOME>/repos/<id>.git, while the
// operator worktree sits at the submitted head with no push binding.
func newCLIRecoverFixture(t *testing.T) cliRecoverFixture {
	t.Helper()
	nmHome := filepath.Join(t.TempDir(), "nm-home")
	t.Setenv("NM_HOME", nmHome)
	root := t.TempDir()
	remote := filepath.Join(root, "remote.git")
	cliGit(t, root, "init", "--bare", remote)
	local := filepath.Join(root, "operator")
	cliGit(t, root, "init", "-b", "main", local)
	cliGit(t, local, "config", "user.name", "Test")
	cliGit(t, local, "config", "user.email", "test@example.com")
	if err := os.WriteFile(filepath.Join(local, "file.txt"), []byte("base\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cliGit(t, local, "add", "file.txt")
	cliGit(t, local, "commit", "-m", "base")
	base := cliGit(t, local, "rev-parse", "HEAD")
	cliGit(t, local, "checkout", "-b", "feature/recover")
	if err := os.WriteFile(filepath.Join(local, "file.txt"), []byte("feature\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cliGit(t, local, "commit", "-am", "feature")
	submitted := cliGit(t, local, "rev-parse", "HEAD")

	p, err := paths.New()
	if err != nil {
		t.Fatal(err)
	}
	if err := p.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	database, err := db.Open(p.DB())
	if err != nil {
		t.Fatal(err)
	}
	registeredRoot, err := git.FindGitRoot(local)
	if err != nil {
		t.Fatal(err)
	}
	repo, err := database.InsertRepo(registeredRoot, remote, "main")
	if err != nil {
		t.Fatal(err)
	}

	gate := p.RepoDir(repo.ID)
	cliGit(t, filepath.Dir(gate), "init", "--bare", gate)
	cliGit(t, local, "push", gate, "refs/heads/feature/recover:refs/heads/feature/recover")
	pipeline := filepath.Join(root, "pipeline")
	cliGit(t, root, "-c", "core.autocrlf=false", "clone", gate, pipeline)
	cliGit(t, pipeline, "config", "user.name", "Pipeline")
	cliGit(t, pipeline, "config", "user.email", "pipeline@example.com")
	cliGit(t, pipeline, "checkout", "feature/recover")
	if err := os.WriteFile(filepath.Join(pipeline, "fix.txt"), []byte("fix\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cliGit(t, pipeline, "add", "fix.txt")
	cliGit(t, pipeline, "commit", "-m", "no-mistakes(review): fix")
	preserved := cliGit(t, pipeline, "rev-parse", "HEAD")
	cliGit(t, pipeline, "push", "origin", "HEAD:refs/heads/feature/recover")

	run, err := database.InsertRun(repo.ID, "feature/recover", submitted, base)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.UpdateRunHeadSHA(run.ID, preserved); err != nil {
		t.Fatal(err)
	}
	if err := database.UpdateRunStatus(run.ID, types.RunCancelled); err != nil {
		t.Fatal(err)
	}
	if err := database.Close(); err != nil {
		t.Fatal(err)
	}
	chdir(t, local)
	return cliRecoverFixture{
		local: local, gate: gate, remote: remote, base: base, submitted: submitted,
		preserved: preserved, runID: run.ID, repoID: repo.ID,
	}
}

// newCLIRebasedRecoverFixture models an unpublished terminal run whose
// preserved pipeline head was rebased onto a newer base and is not a
// descendant of the submitted local head.
func newCLIRebasedRecoverFixture(t *testing.T) cliRecoverFixture {
	t.Helper()
	return newCLIRebasedRecoverFixtureWithHome(t, filepath.Join(t.TempDir(), "nm-home"))
}

func newCLIRebasedRecoverFixtureWithHome(t *testing.T, nmHome string) cliRecoverFixture {
	t.Helper()
	t.Setenv("NM_HOME", nmHome)
	root := t.TempDir()
	remote := filepath.Join(root, "remote.git")
	cliGit(t, root, "init", "--bare", remote)
	local := filepath.Join(root, "operator")
	cliGit(t, root, "init", "-b", "main", local)
	cliGit(t, local, "config", "user.name", "Test")
	cliGit(t, local, "config", "user.email", "test@example.com")

	if err := os.WriteFile(filepath.Join(local, "base.txt"), []byte("base\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cliGit(t, local, "add", "base.txt")
	cliGit(t, local, "commit", "-m", "base")
	base := cliGit(t, local, "rev-parse", "HEAD")

	cliGit(t, local, "checkout", "-b", "feature/recover")
	if err := os.WriteFile(filepath.Join(local, "feature.txt"), []byte("feature\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cliGit(t, local, "add", "feature.txt")
	cliGit(t, local, "commit", "-m", "feature")
	submitted := cliGit(t, local, "rev-parse", "HEAD")

	cliGit(t, local, "checkout", "main")
	if err := os.WriteFile(filepath.Join(local, "upstream.txt"), []byte("new base\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cliGit(t, local, "add", "upstream.txt")
	cliGit(t, local, "commit", "-m", "advance base")
	cliGit(t, local, "push", remote, "refs/heads/main:refs/heads/main")
	cliGit(t, local, "checkout", "feature/recover")

	p, err := paths.New()
	if err != nil {
		t.Fatal(err)
	}
	if err := p.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	database, err := db.Open(p.DB())
	if err != nil {
		t.Fatal(err)
	}
	registeredRoot, err := git.FindGitRoot(local)
	if err != nil {
		t.Fatal(err)
	}
	repo, err := database.InsertRepo(registeredRoot, remote, "main")
	if err != nil {
		t.Fatal(err)
	}
	gate := p.RepoDir(repo.ID)
	cliGit(t, filepath.Dir(gate), "init", "--bare", gate)
	cliGit(t, local, "push", gate,
		"refs/heads/main:refs/heads/main",
		"refs/heads/feature/recover:refs/heads/feature/recover",
	)

	run, err := database.InsertRun(repo.ID, "feature/recover", submitted, base)
	if err != nil {
		t.Fatal(err)
	}
	pipeline := filepath.Join(root, "pipeline")
	cliGit(t, root, "-c", "core.autocrlf=false", "clone", gate, pipeline)
	cliGit(t, pipeline, "config", "user.name", "Pipeline")
	cliGit(t, pipeline, "config", "user.email", "pipeline@example.com")
	cliGit(t, pipeline, "checkout", "feature/recover")
	cliGit(t, pipeline, "rebase", "origin/main")
	// Model a pipeline review fix that rewrites the same file as the
	// submitted local commit. A plain rebase preserves local content and
	// can be proven automatically; this follow-up makes containment
	// ambiguous and requires an explicit recovery choice.
	if err := os.WriteFile(filepath.Join(pipeline, "feature.txt"), []byte("reviewed feature\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cliGit(t, pipeline, "add", "feature.txt")
	cliGit(t, pipeline, "commit", "-m", "review fix")
	preserved := cliGit(t, pipeline, "rev-parse", "HEAD")
	if mergeBase := cliGit(t, pipeline, "merge-base", submitted, preserved); mergeBase == submitted {
		t.Fatal("expected rebased preserved head not to contain the submitted head")
	}
	gateRecovery := "refs/no-mistakes/recover/" + run.ID
	cliGit(t, pipeline, "push", "--force", "origin",
		"HEAD:refs/heads/feature/recover",
		"HEAD:"+gateRecovery,
	)
	if err := database.UpdateRunStatusWithVerifiedHead(run.ID, types.RunFailed, preserved); err != nil {
		t.Fatal(err)
	}
	if err := database.Close(); err != nil {
		t.Fatal(err)
	}
	chdir(t, local)
	return cliRecoverFixture{
		local: local, gate: gate, remote: remote, base: base, submitted: submitted,
		preserved: preserved, runID: run.ID, repoID: repo.ID,
	}
}

// newCLIDivergentArchiveFixture models a terminal validation whose exact
// required head remains checked out while a later, genuinely divergent head is
// durable under both the gate recovery ref and an imported archive ref. The
// setup uses no reset, force update, or deleted ref.
func newCLIDivergentArchiveFixture(t *testing.T) cliRecoverFixture {
	t.Helper()
	nmHome := filepath.Join(t.TempDir(), "nm-home")
	t.Setenv("NM_HOME", nmHome)
	root := t.TempDir()
	remote := filepath.Join(root, "remote.git")
	cliGit(t, root, "init", "--bare", remote)
	local := filepath.Join(root, "operator")
	cliGit(t, root, "init", "-b", "main", local)
	cliGit(t, local, "config", "user.name", "Test")
	cliGit(t, local, "config", "user.email", "test@example.com")
	if err := os.WriteFile(filepath.Join(local, "file.txt"), []byte("base\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cliGit(t, local, "add", "file.txt")
	cliGit(t, local, "commit", "-m", "base")
	base := cliGit(t, local, "rev-parse", "HEAD")
	cliGit(t, local, "checkout", "-b", "feature/recover")
	if err := os.WriteFile(filepath.Join(local, "required.txt"), []byte("required reviewed work\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cliGit(t, local, "add", "required.txt")
	cliGit(t, local, "commit", "-m", "required reviewed head 354d610")
	submitted := cliGit(t, local, "rev-parse", "HEAD")
	cliGit(t, local, "push", remote, "refs/heads/feature/recover:refs/heads/feature/recover")

	p, err := paths.New()
	if err != nil {
		t.Fatal(err)
	}
	if err := p.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	database, err := db.Open(p.DB())
	if err != nil {
		t.Fatal(err)
	}
	registeredRoot, err := git.FindGitRoot(local)
	if err != nil {
		t.Fatal(err)
	}
	repo, err := database.InsertRepo(registeredRoot, remote, "main")
	if err != nil {
		t.Fatal(err)
	}
	gate := p.RepoDir(repo.ID)
	cliGit(t, filepath.Dir(gate), "init", "--bare", gate)
	run, err := database.InsertRun(repo.ID, "feature/recover", submitted, base)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.UpdateRunPushBinding(run.ID, db.PushBinding{
		HeadSHA: submitted, TargetKind: "upstream", TargetFingerprint: branchsync.TargetFingerprint(remote), Ref: "refs/heads/feature/recover",
	}); err != nil {
		t.Fatal(err)
	}

	writer := filepath.Join(root, "divergent-pipeline")
	cliGit(t, root, "-c", "core.autocrlf=false", "clone", local, writer)
	cliGit(t, writer, "config", "user.name", "Pipeline")
	cliGit(t, writer, "config", "user.email", "pipeline@example.com")
	cliGit(t, writer, "checkout", "-b", "divergent-later", base)
	if err := os.WriteFile(filepath.Join(writer, "later.txt"), []byte("divergent later validation work\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cliGit(t, writer, "add", "later.txt")
	cliGit(t, writer, "commit", "-m", "preserved later head 2a972a5")
	preserved := cliGit(t, writer, "rev-parse", "HEAD")
	gateRecovery := "refs/no-mistakes/recover/" + run.ID
	archiveRef := "refs/heads/archive/validation-" + run.ID + "-2a972a5"
	cliGit(t, writer, "push", gate,
		preserved+":refs/heads/feature/recover",
		preserved+":"+gateRecovery,
	)
	cliGit(t, local, "fetch", "--no-tags", gate, gateRecovery+":"+archiveRef)
	if err := database.UpdateRunStatusWithVerifiedHead(run.ID, types.RunCancelled, preserved); err != nil {
		t.Fatal(err)
	}
	if err := database.Close(); err != nil {
		t.Fatal(err)
	}
	chdir(t, local)
	return cliRecoverFixture{
		local: local, gate: gate, remote: remote, base: base, submitted: submitted,
		preserved: preserved, runID: run.ID, archiveRef: archiveRef, repoID: repo.ID,
	}
}

func cliRecoveryGitSnapshot(t *testing.T, f cliRecoverFixture) string {
	t.Helper()
	return strings.Join([]string{
		cliGit(t, f.local, "rev-parse", "HEAD"),
		cliGit(t, f.local, "status", "--porcelain=v1", "--untracked-files=all"),
		cliGit(t, f.local, "for-each-ref", "--format=%(refname) %(objectname) %(symref)"),
		cliGit(t, f.gate, "for-each-ref", "--format=%(refname) %(objectname) %(symref)"),
	}, "\n---\n")
}

// newCLIMissingPreservedHeadFixture reproduces the wedged custody state from
// a cancelled pre-push run whose recorded pipeline heads were then rebuilt
// out of the operator worktree: the run still holds the branch, but the
// preserved SHA is not a valid local or gate object.
func newCLIMissingPreservedHeadFixture(t *testing.T, extraStranded int) cliRecoverFixture {
	t.Helper()
	f := newCLIRecoverFixture(t)
	if err := os.WriteFile(filepath.Join(f.local, "rebuild.txt"), []byte("rebuilt\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cliGit(t, f.local, "add", "rebuild.txt")
	cliGit(t, f.local, "commit", "-m", "rebuild branch head")

	p, err := paths.New()
	if err != nil {
		t.Fatal(err)
	}
	database, err := db.Open(p.DB())
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	run, err := database.GetRun(f.runID)
	if err != nil || run == nil {
		t.Fatalf("load stranded run: %#v, %v", run, err)
	}
	missing := strings.Repeat("f", 40)
	if err := database.UpdateRunStatusWithVerifiedHead(run.ID, types.RunCancelled, missing); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < extraStranded; i++ {
		extra, err := database.InsertRun(run.RepoID, "feature/recover", f.submitted, run.BaseSHA)
		if err != nil {
			t.Fatal(err)
		}
		extraMissing := strings.Repeat(fmt.Sprintf("%x", i+10), 40)[:40]
		if err := database.UpdateRunStatusWithVerifiedHead(extra.ID, types.RunFailed, extraMissing); err != nil {
			t.Fatal(err)
		}
	}
	return f
}

func cliRecoverRunCustodyStamps(t *testing.T, runID string) (stamped, total int) {
	t.Helper()
	p, err := paths.New()
	if err != nil {
		t.Fatal(err)
	}
	database, err := db.Open(p.DB())
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	seed, err := database.GetRun(runID)
	if err != nil || seed == nil {
		t.Fatalf("load seed run: %#v, %v", seed, err)
	}
	runs, err := database.GetRunsByRepo(seed.RepoID)
	if err != nil {
		t.Fatal(err)
	}
	for _, run := range runs {
		if run.Branch != seed.Branch {
			continue
		}
		total++
		if run.CustodyReturnedAt != nil {
			stamped++
		}
	}
	return stamped, total
}

// newCLIUnmovedAbortFixture reproduces the pre-push abort taken when delivery
// switches away from the pipeline: the gate holds the submitted branch, the
// run is terminal with head_sha still equal to submitted_head_sha, and no push
// provenance or custody stamp exists.
func newCLIUnmovedAbortFixture(t *testing.T) cliRecoverFixture {
	t.Helper()
	nmHome := filepath.Join(t.TempDir(), "nm-home")
	t.Setenv("NM_HOME", nmHome)
	root := t.TempDir()
	remote := filepath.Join(root, "remote.git")
	cliGit(t, root, "init", "--bare", remote)
	local := filepath.Join(root, "operator")
	cliGit(t, root, "init", "-b", "main", local)
	cliGit(t, local, "config", "user.name", "Test")
	cliGit(t, local, "config", "user.email", "test@example.com")
	if err := os.WriteFile(filepath.Join(local, "file.txt"), []byte("base\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cliGit(t, local, "add", "file.txt")
	cliGit(t, local, "commit", "-m", "base")
	base := cliGit(t, local, "rev-parse", "HEAD")
	cliGit(t, local, "checkout", "-b", "feature/recover")
	if err := os.WriteFile(filepath.Join(local, "file.txt"), []byte("feature\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cliGit(t, local, "commit", "-am", "feature")
	submitted := cliGit(t, local, "rev-parse", "HEAD")

	p, err := paths.New()
	if err != nil {
		t.Fatal(err)
	}
	if err := p.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	database, err := db.Open(p.DB())
	if err != nil {
		t.Fatal(err)
	}
	registeredRoot, err := git.FindGitRoot(local)
	if err != nil {
		t.Fatal(err)
	}
	repo, err := database.InsertRepo(registeredRoot, remote, "main")
	if err != nil {
		t.Fatal(err)
	}

	gate := p.RepoDir(repo.ID)
	cliGit(t, filepath.Dir(gate), "init", "--bare", gate)
	cliGit(t, local, "push", gate, "refs/heads/feature/recover:refs/heads/feature/recover")

	run, err := database.InsertRun(repo.ID, "feature/recover", submitted, base)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.UpdateRunStatusWithVerifiedHead(run.ID, types.RunCancelled, submitted); err != nil {
		t.Fatal(err)
	}
	if err := database.Close(); err != nil {
		t.Fatal(err)
	}
	chdir(t, local)
	return cliRecoverFixture{
		local: local, gate: gate, remote: remote, base: base, submitted: submitted,
		preserved: submitted, runID: run.ID, repoID: repo.ID,
	}
}

// TestAxiSurfacesReportUserOwnedReleaseAfterUnmovedPrePushAbort walks the
// public CLI surfaces through the pre-push-abort-with-unmoved-head shape:
// cancellation releases ownership, so status must identify the terminal run
// and report the exact branch and head as user-owned and immediately usable
// with no sync action, the check must be a non-blocking no-op instead of
// wrong-branch ambiguity, and a recovery request must be an idempotent no-op
// that mutates nothing.
func TestAxiSurfacesReportUserOwnedReleaseAfterUnmovedPrePushAbort(t *testing.T) {
	f := newCLIUnmovedAbortFixture(t)

	status, err := executeCmd("axi", "status")
	if err != nil {
		t.Fatalf("status: %v\n%s", err, status)
	}
	var document struct {
		Run struct {
			Status string `toon:"status"`
		} `toon:"run"`
		BranchSync struct {
			State string `toon:"state"`
			Local struct {
				Branch string `toon:"branch"`
				Head   string `toon:"head"`
			} `toon:"local"`
			Pipeline struct {
				SubmittedHead string `toon:"submitted_head"`
				CurrentHead   string `toon:"current_head"`
			} `toon:"pipeline"`
			Relation string `toon:"relation"`
			Safety   string `toon:"safety"`
		} `toon:"branch_sync"`
	}
	if err := toon.UnmarshalString(status, &document); err != nil {
		t.Fatalf("decode status: %v\n%s", err, status)
	}
	if got, want := document.Run.Status, string(types.RunCancelled); got != want {
		t.Errorf("run status = %q, want %q", got, want)
	}
	if got, want := document.BranchSync.State, "user_owned"; got != want {
		t.Errorf("branch sync state = %q, want %q", got, want)
	}
	if got, want := document.BranchSync.Local.Branch, "feature/recover"; got != want {
		t.Errorf("local branch = %q, want %q", got, want)
	}
	if got, want := document.BranchSync.Local.Head, f.submitted; got != want {
		t.Errorf("local head = %q, want %q", got, want)
	}
	if got, want := document.BranchSync.Pipeline.SubmittedHead, f.submitted; got != want {
		t.Errorf("submitted head = %q, want %q", got, want)
	}
	if got, want := document.BranchSync.Pipeline.CurrentHead, f.submitted; got != want {
		t.Errorf("current head = %q, want %q", got, want)
	}
	if got, want := document.BranchSync.Relation, "equal"; got != want {
		t.Errorf("relation = %q, want %q", got, want)
	}
	if got, want := document.BranchSync.Safety, "user_owned"; got != want {
		t.Errorf("safety = %q, want %q", got, want)
	}
	for _, forbidden := range []string{"recover_custody", "next_action", "blocked_wrong_branch", "pipeline_owned"} {
		if strings.Contains(status, forbidden) {
			t.Errorf("released status must not contain %q:\n%s", forbidden, status)
		}
	}

	check, err := executeCmd("axi", "sync", "--check")
	if err != nil {
		t.Fatalf("released check must be a non-blocking no-op: %v\n%s", err, check)
	}
	if !strings.Contains(check, "state: user_owned") {
		t.Errorf("check missing user_owned state:\n%s", check)
	}
	if strings.Contains(check, "blocked_wrong_branch") || strings.Contains(check, "recover_custody") {
		t.Errorf("released check reports stale custody semantics:\n%s", check)
	}

	apply, err := executeCmd("axi", "sync")
	if err != nil {
		t.Fatalf("released sync must be a non-blocking no-op: %v\n%s", err, apply)
	}
	if !strings.Contains(apply, "state: user_owned") || !strings.Contains(apply, "changed: false") {
		t.Errorf("released sync output unexpected:\n%s", apply)
	}

	for round := 0; round < 2; round++ {
		recover, err := executeCmd("axi", "sync", "--recover")
		if err != nil {
			t.Fatalf("released recover round %d: %v\n%s", round, err, recover)
		}
		for _, want := range []string{"recovered: true", "state: user_owned", "changed: false"} {
			if !strings.Contains(recover, want) {
				t.Errorf("released recover round %d missing %q:\n%s", round, want, recover)
			}
		}
	}
	if got := cliGit(t, f.local, "rev-parse", "HEAD"); got != f.submitted {
		t.Fatalf("HEAD after released recover = %s, want %s", got, f.submitted)
	}
	if got := cliGit(t, f.local, "branch", "--show-current"); got != "feature/recover" {
		t.Fatalf("branch after released recover = %q", got)
	}

	p, err := paths.New()
	if err != nil {
		t.Fatal(err)
	}
	database, err := db.Open(p.DB())
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	run, err := database.GetRun(f.runID)
	if err != nil || run == nil {
		t.Fatalf("reload run: %#v, %v", run, err)
	}
	if run.CustodyReturnedAt != nil {
		t.Fatal("released recover stamped custody on the run row")
	}
}

type cliStaleUnpublishedFixture struct {
	local, gate, base, localHead, unpublished, pushed string
}

type olderTargetProvenance int

const (
	olderTargetMatching olderTargetProvenance = iota
	olderTargetConflicting
	olderTargetMissing
)

// newCLIStaleUnpublishedFixture builds the exact same-branch provenance race:
// an older terminal run owns U, while a newer run has an exact pushed
// descendant P. The gate and remote are both at P, and the clean worktree is
// still at L, the ancestor before U.
func newCLIStaleUnpublishedFixture(t *testing.T) cliStaleUnpublishedFixture {
	t.Helper()
	return newCLIStaleUnpublishedFixtureWithOptions(t, true, olderTargetMatching)
}

func newCLIStaleUnpublishedFixtureWithRelation(t *testing.T, pushedDescendant bool) cliStaleUnpublishedFixture {
	t.Helper()
	return newCLIStaleUnpublishedFixtureWithOptions(t, pushedDescendant, olderTargetMatching)
}

func newCLIStaleUnpublishedFixtureWithOptions(t *testing.T, pushedDescendant bool, provenance olderTargetProvenance) cliStaleUnpublishedFixture {
	t.Helper()
	nmHome := filepath.Join(t.TempDir(), "nm-home")
	t.Setenv("NM_HOME", nmHome)
	root := t.TempDir()
	remote := filepath.Join(root, "remote.git")
	cliGit(t, root, "init", "--bare", remote)
	local := filepath.Join(root, "operator")
	cliGit(t, root, "init", "-b", "main", local)
	cliGit(t, local, "config", "user.name", "Test")
	cliGit(t, local, "config", "user.email", "test@example.com")
	if err := os.WriteFile(filepath.Join(local, "file.txt"), []byte("base\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cliGit(t, local, "add", "file.txt")
	cliGit(t, local, "commit", "-m", "base")
	base := cliGit(t, local, "rev-parse", "HEAD")
	cliGit(t, local, "checkout", "-b", "feature/sync")
	if err := os.WriteFile(filepath.Join(local, "file.txt"), []byte("feature\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cliGit(t, local, "commit", "-am", "feature")
	localHead := cliGit(t, local, "rev-parse", "HEAD")

	p, err := paths.New()
	if err != nil {
		t.Fatal(err)
	}
	if err := p.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	database, err := db.Open(p.DB())
	if err != nil {
		t.Fatal(err)
	}
	registeredRoot, err := git.FindGitRoot(local)
	if err != nil {
		t.Fatal(err)
	}
	repo, err := database.InsertRepo(registeredRoot, remote, "main")
	if err != nil {
		t.Fatal(err)
	}
	gate := p.RepoDir(repo.ID)
	cliGit(t, filepath.Dir(gate), "init", "--bare", gate)

	pipeline := filepath.Join(root, "pipeline-old")
	cliGit(t, root, "-c", "core.autocrlf=false", "clone", local, pipeline)
	cliGit(t, pipeline, "config", "user.name", "Pipeline")
	cliGit(t, pipeline, "config", "user.email", "pipeline@example.com")
	cliGit(t, pipeline, "checkout", "feature/sync")
	if err := os.WriteFile(filepath.Join(pipeline, "older-fix.txt"), []byte("older\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cliGit(t, pipeline, "add", "older-fix.txt")
	cliGit(t, pipeline, "commit", "-m", "older pipeline fix")
	unpublished := cliGit(t, pipeline, "rev-parse", "HEAD")
	cliGit(t, pipeline, "push", gate, "HEAD:refs/heads/feature/sync")

	older, err := database.InsertRun(repo.ID, "feature/sync", localHead, base)
	if err != nil {
		t.Fatal(err)
	}
	if provenance != olderTargetMissing {
		fingerprint := branchsync.TargetFingerprint(remote)
		if provenance == olderTargetConflicting {
			fingerprint = branchsync.TargetFingerprint(remote + "-previous")
		}
		if err := database.UpdateRunPushBinding(older.ID, db.PushBinding{HeadSHA: localHead, TargetKind: "upstream", TargetFingerprint: fingerprint, Ref: "refs/heads/feature/sync"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := database.UpdateRunHeadSHA(older.ID, unpublished); err != nil {
		t.Fatal(err)
	}
	if err := database.UpdateRunStatus(older.ID, types.RunFailed); err != nil {
		t.Fatal(err)
	}

	// Ensure the database's created_at ordering cannot depend on ULID tie
	// breaking: the pushed rerun is definitively newer than the failed run.
	time.Sleep(1100 * time.Millisecond)
	newer := filepath.Join(root, "pipeline-new")
	pipelineSource := gate
	if !pushedDescendant {
		pipelineSource = local
	}
	cliGit(t, root, "-c", "core.autocrlf=false", "clone", pipelineSource, newer)
	cliGit(t, newer, "config", "user.name", "Pipeline")
	cliGit(t, newer, "config", "user.email", "pipeline@example.com")
	cliGit(t, newer, "checkout", "feature/sync")
	if err := os.WriteFile(filepath.Join(newer, "newer-fix.txt"), []byte("newer\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cliGit(t, newer, "add", "newer-fix.txt")
	cliGit(t, newer, "commit", "-m", "newer pipeline fix")
	pushed := cliGit(t, newer, "rev-parse", "HEAD")
	cliGit(t, newer, "push", remote, "HEAD:refs/heads/feature/sync")
	gatePushArgs := []string{"push", gate, "HEAD:refs/heads/feature/sync"}
	if !pushedDescendant {
		gatePushArgs = []string{"push", "--force", gate, "HEAD:refs/heads/feature/sync"}
	}
	cliGit(t, newer, gatePushArgs...)

	latestSubmitted := unpublished
	if !pushedDescendant {
		latestSubmitted = localHead
	}
	latest, err := database.InsertRun(repo.ID, "feature/sync", latestSubmitted, base)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.UpdateRunHeadSHA(latest.ID, pushed); err != nil {
		t.Fatal(err)
	}
	if err := database.UpdateRunPushBinding(latest.ID, db.PushBinding{HeadSHA: pushed, TargetKind: "upstream", TargetFingerprint: branchsync.TargetFingerprint(remote), Ref: "refs/heads/feature/sync"}); err != nil {
		t.Fatal(err)
	}
	if err := database.UpdateRunStatus(latest.ID, types.RunCompleted); err != nil {
		t.Fatal(err)
	}
	if err := database.Close(); err != nil {
		t.Fatal(err)
	}
	chdir(t, local)
	return cliStaleUnpublishedFixture{local: local, gate: gate, base: base, localHead: localHead, unpublished: unpublished, pushed: pushed}
}

func TestAxiSyncOlderUnpublishedRunSelectsNewerPushedDescendant(t *testing.T) {
	f := newCLIStaleUnpublishedFixture(t)
	out, err := executeCmd("axi", "sync")
	if err != nil {
		t.Fatalf("descendant sync: %v\n%s", err, out)
	}
	for _, want := range []string{"state: synchronized", "status: completed", f.pushed, "changed: true"} {
		if !strings.Contains(out, want) {
			t.Errorf("descendant sync missing %q:\n%s", want, out)
		}
	}
	if got := cliGit(t, f.local, "rev-parse", "HEAD"); got != f.pushed {
		t.Fatalf("sync HEAD = %s, want pushed descendant %s", got, f.pushed)
	}
	if got := cliGit(t, f.gate, "rev-parse", "refs/heads/feature/sync"); got != f.pushed {
		t.Fatalf("sync moved gate to %s, want unchanged pushed head %s", got, f.pushed)
	}
}

func TestAxiSyncOlderUnpublishedNonAncestorStillRefuses(t *testing.T) {
	f := newCLIStaleUnpublishedFixtureWithRelation(t, false)
	out, err := executeCmd("axi", "sync")
	var ee *exitError
	if err == nil || !asExitError(err, &ee) || ee.code != 1 {
		t.Fatalf("non-ancestor sync should refuse, got %#v\n%s", err, out)
	}
	for _, want := range []string{"state: pipeline_owned", "status: failed", f.unpublished} {
		if !strings.Contains(out, want) {
			t.Errorf("non-ancestor sync missing refusal evidence %q:\n%s", want, out)
		}
	}
	if got := cliGit(t, f.local, "rev-parse", "HEAD"); got != f.localHead {
		t.Fatalf("refused non-ancestor sync moved HEAD to %s", got)
	}

	out, err = executeCmd("axi", "sync", "--recover")
	if err == nil || !asExitError(err, &ee) || ee.code != 1 {
		t.Fatalf("non-ancestor recovery should refuse, got %#v\n%s", err, out)
	}
	if !strings.Contains(out, "safety: blocked_recover_unverified_head") {
		t.Fatalf("non-ancestor recovery did not remain fail-closed:\n%s", out)
	}
	if got := cliGit(t, f.local, "rev-parse", "HEAD"); got != f.localHead {
		t.Fatalf("refused non-ancestor recovery moved HEAD to %s", got)
	}
	if got := cliGit(t, f.gate, "rev-parse", "refs/heads/feature/sync"); got != f.pushed {
		t.Fatalf("refused non-ancestor recovery moved gate to %s", got)
	}
}

func TestAxiSyncOlderUnpublishedMissingGateDoesNotSupersede(t *testing.T) {
	f := newCLIStaleUnpublishedFixture(t)
	cliGit(t, f.gate, "update-ref", "-d", "refs/heads/feature/sync")

	out, err := executeCmd("axi", "sync")
	var ee *exitError
	if err == nil || !asExitError(err, &ee) || ee.code != 1 {
		t.Fatalf("missing-gate sync should refuse, got %#v\n%s", err, out)
	}
	for _, want := range []string{"state: pipeline_owned", "status: failed", f.unpublished} {
		if !strings.Contains(out, want) {
			t.Errorf("missing-gate sync missing refusal evidence %q:\n%s", want, out)
		}
	}
	if got := cliGit(t, f.local, "rev-parse", "HEAD"); got != f.localHead {
		t.Fatalf("missing-gate refusal moved HEAD to %s", got)
	}
}

func TestAxiSyncOlderUnpublishedTargetProvenanceRefusesTakeover(t *testing.T) {
	for _, tc := range []struct {
		name       string
		provenance olderTargetProvenance
	}{
		{name: "conflicting", provenance: olderTargetConflicting},
		{name: "missing", provenance: olderTargetMissing},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newCLIStaleUnpublishedFixtureWithOptions(t, true, tc.provenance)
			out, err := executeCmd("axi", "sync")
			var ee *exitError
			if err == nil || !asExitError(err, &ee) || ee.code != 1 {
				t.Fatalf("%s target provenance should refuse, got %#v\n%s", tc.name, err, out)
			}
			for _, want := range []string{"state: pipeline_owned", "status: failed", f.unpublished} {
				if !strings.Contains(out, want) {
					t.Errorf("%s target provenance missing refusal evidence %q:\n%s", tc.name, want, out)
				}
			}
			if got := cliGit(t, f.local, "rev-parse", "HEAD"); got != f.localHead {
				t.Fatalf("refused %s target provenance moved HEAD to %s", tc.name, got)
			}
			if got := cliGit(t, f.gate, "rev-parse", "refs/heads/feature/sync"); got != f.pushed {
				t.Fatalf("refused %s target provenance moved gate to %s", tc.name, got)
			}
		})
	}
}

// This ordinary descendant fixture is the smallest counterfactual to the
// archive regression: when only the later head's parent changes so it descends
// from the required head, the established default recovery remains correct.
func TestAxiSyncCheckSurfacesRecoveryForTerminalPrePushRun(t *testing.T) {
	f := newCLIRecoverFixture(t)
	out, err := executeCmd("axi", "sync", "--check")
	var ee *exitError
	if err == nil || !asExitError(err, &ee) || ee.code != 1 {
		t.Fatalf("stranded check should exit 1, got %#v\n%s", err, out)
	}
	for _, want := range append([]string{
		"state: pipeline_owned",
		"status: cancelled",
		"safety: blocked_pipeline_owned_recoverable",
		"code: recover_custody",
		"command: no-mistakes axi sync --recover",
		"no-mistakes rerun",
	}, canonicalRerunRecoveryPhrases...) {
		if !strings.Contains(out, want) {
			t.Errorf("stranded check missing %q:\n%s", want, out)
		}
	}
	for _, forbidden := range []string{"source: bound_archive", "command: no-mistakes axi sync --recover --keep-local"} {
		if strings.Contains(out, forbidden) {
			t.Errorf("ordinary preserved-head path unexpectedly contains %q:\n%s", forbidden, out)
		}
	}
	if got := cliGit(t, f.local, "rev-parse", "HEAD"); got != f.submitted {
		t.Fatal("check moved HEAD")
	}
}

// TestAxiSyncRecoversRemoteRewrittenBindingEndToEnd reproduces issue #652:
// after an operator synchronized to the pipeline head, the push target was
// force-rewritten outside the pipeline. The check must name the explicit
// recovery, and that recovery must anchor the superseded pipeline head and
// rebind the push binding without touching the worktree or the remote.
func TestAxiSyncRecoversRemoteRewrittenBindingEndToEnd(t *testing.T) {
	f := newCLISyncFixture(t)
	if out, err := executeCmd("axi", "sync"); err != nil {
		t.Fatalf("initial sync: %v\n%s", err, out)
	}
	writer := filepath.Join(t.TempDir(), "writer")
	cliGit(t, filepath.Dir(writer), "-c", "core.autocrlf=false", "clone", f.remote, writer)
	cliGit(t, writer, "config", "user.name", "Writer")
	cliGit(t, writer, "config", "user.email", "writer@example.com")
	cliGit(t, writer, "checkout", "feature/sync")
	cliGit(t, writer, "checkout", "--orphan", "rewrite")
	cliGit(t, writer, "rm", "-rf", ".")
	if err := os.WriteFile(filepath.Join(writer, "rewrite.txt"), []byte("rewrite\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cliGit(t, writer, "add", "rewrite.txt")
	cliGit(t, writer, "commit", "-m", "rewrite")
	cliGit(t, writer, "push", "--force", "origin", "HEAD:refs/heads/feature/sync")
	rewritten := cliGit(t, writer, "rev-parse", "HEAD")

	out, err := executeCmd("axi", "sync", "--check")
	var ee *exitError
	if err == nil || !asExitError(err, &ee) || ee.code != 1 {
		t.Fatalf("rewritten check should exit 1, got %#v\n%s", err, out)
	}
	for _, want := range []string{"state: remote_rewritten", "safety: blocked_remote_rewritten", "code: recover_remote_rewritten", "command: no-mistakes axi sync --recover"} {
		if !strings.Contains(out, want) {
			t.Errorf("rewritten check missing %q:\n%s", want, out)
		}
	}
	t.Logf("operator check before recovery:\n%s", out)
	previousInteractive := syncInteractive
	syncInteractive = func() bool { return true }
	t.Cleanup(func() { syncInteractive = previousInteractive })
	human := newRootCmd()
	humanOut := new(bytes.Buffer)
	human.SetOut(humanOut)
	human.SetErr(humanOut)
	human.SetIn(strings.NewReader("no\n"))
	human.SetArgs([]string{"sync", "--recover"})
	if err := human.Execute(); err != nil {
		t.Fatalf("human recovery confirmation: %v\n%s", err, humanOut.String())
	}
	for _, want := range []string{"anchors the superseded pipeline head in a ref", "rebinds the recorded", "push binding to the verified live head without moving the worktree", "Cancelled"} {
		if !strings.Contains(humanOut.String(), want) {
			t.Errorf("human recovery confirmation missing %q:\n%s", want, humanOut.String())
		}
	}
	t.Logf("human confirmation (declined):\n%s", humanOut.String())
	out, err = executeCmd("axi", "sync", "--recover")
	if err != nil {
		t.Fatalf("recover: %v\n%s", err, out)
	}
	if strings.Contains(out, "\nerror:") || !strings.Contains(out, "the superseded pipeline head was anchored at "+"refs/no-mistakes/recover-rewritten/"+f.runID+"/1") || !strings.Contains(out, "the branch, worktree, and remote were not changed") || !strings.Contains(out, "local and pipeline-pushed histories have diverged") || strings.Contains(out, "no files or refs were changed") {
		t.Errorf("successful rebind must keep divergence in branch_sync.note without a top-level error:\n%s", out)
	}
	anchor := "refs/no-mistakes/recover-rewritten/" + f.runID + "/1"
	for _, want := range []string{"recovered: true", "changed: false", "source: remote_rewritten", "archive_ref: " + anchor, "proof: worktree"} {
		if !strings.Contains(out, want) {
			t.Errorf("recover output missing %q:\n%s", want, out)
		}
	}
	for key, sha := range map[string]string{"pushed_head": rewritten, "preserved_head": f.pushed} {
		if !toonHasValue(out, key, sha) {
			t.Errorf("recover output missing %s %s:\n%s", key, sha, out)
		}
	}
	t.Logf("operator recovery result:\n%s", out)
	if got := cliGit(t, f.local, "rev-parse", anchor); got != f.pushed {
		t.Fatalf("anchor = %s, want superseded pipeline head %s", got, f.pushed)
	}
	if got := cliGit(t, f.local, "rev-parse", "HEAD"); got != f.pushed {
		t.Fatalf("recover moved HEAD to %s", got)
	}
	if got := cliGit(t, f.remote, "rev-parse", "refs/heads/feature/sync"); got != rewritten {
		t.Fatalf("recover moved the remote to %s", got)
	}

	out, _ = executeCmd("axi", "sync", "--check")
	if strings.Contains(out, "blocked_remote_rewritten") || !toonHasValue(out, "pushed_head", rewritten) {
		t.Fatalf("post-recover check still stranded:\n%s", out)
	}
	t.Logf("operator check after recovery:\n%s", out)
}

// toonHasValue reports whether TOON output renders key with value, which the
// encoder quotes when a SHA could otherwise read as a number.
func toonHasValue(out, key, value string) bool {
	return strings.Contains(out, key+": "+value+"\n") || strings.Contains(out, key+": \""+value+"\"\n")
}

func TestAxiSyncOffersExplicitChoicesForRebasedPreservedHead(t *testing.T) {
	f := newCLIRebasedRecoverFixture(t)

	out, err := executeCmd("axi", "sync", "--check")
	if err == nil {
		t.Fatalf("expected blocked check to return non-zero; output:\n%s", out)
	}
	for _, want := range []string{
		"recovery_choices[2]{code,command}:",
		"recover_keep_local,no-mistakes axi sync --recover --keep-local",
		"recover_take_preserved,no-mistakes axi sync --recover --take-preserved",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("expected %q in check output:\n%s", want, out)
		}
	}

	before := cliRecoveryGitSnapshot(t, f)
	out, err = executeCmd("axi", "sync", "--recover")
	if err == nil || !strings.Contains(out, "blocked_recover_diverged") {
		t.Fatalf("expected default recovery to refuse divergence, got err=%v:\n%s", err, out)
	}
	if after := cliRecoveryGitSnapshot(t, f); after != before {
		t.Fatalf("default recovery mutated Git state:\nbefore:\n%s\nafter:\n%s", before, after)
	}

	out, err = executeCmd("axi", "sync", "--recover", "--take-preserved")
	if err != nil {
		t.Fatalf("explicit take-preserved recovery: %v\n%s", err, out)
	}
	if !strings.Contains(out, "recovered: true") {
		t.Fatalf("expected successful recovery output:\n%s", out)
	}
	head := cliGit(t, f.local, "rev-parse", "HEAD")
	if head != f.preserved {
		t.Fatalf("HEAD = %s, want preserved %s", head, f.preserved)
	}
	localAnchor := cliGit(t, f.local, "rev-parse", "refs/no-mistakes/recover-local/"+f.runID)
	if localAnchor != f.submitted {
		t.Fatalf("local recovery anchor = %s, want submitted %s", localAnchor, f.submitted)
	}
}

func TestAxiSyncTakePreservedRefusesDirtyWorktree(t *testing.T) {
	f := newCLIRebasedRecoverFixture(t)

	out, err := executeCmd("axi", "sync", "--check")
	if err == nil || !strings.Contains(out, "recover_take_preserved") {
		t.Fatalf("expected verified recovery choices, got err=%v:\n%s", err, out)
	}

	if err := os.WriteFile(filepath.Join(f.local, "uncommitted.txt"), []byte("keep me\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	before := cliRecoveryGitSnapshot(t, f)

	out, err = executeCmd("axi", "sync", "--recover", "--take-preserved")
	if err == nil || !strings.Contains(out, "blocked_recover_dirty") {
		t.Fatalf("expected dirty worktree refusal, got err=%v:\n%s", err, out)
	}
	if after := cliRecoveryGitSnapshot(t, f); after != before {
		t.Fatalf("dirty recovery mutated Git state:\nbefore:\n%s\nafter:\n%s", before, after)
	}
	if got, readErr := os.ReadFile(filepath.Join(f.local, "uncommitted.txt")); readErr != nil || string(got) != "keep me\n" {
		t.Fatalf("uncommitted file changed: content=%q err=%v", got, readErr)
	}
}

func TestAxiSyncRecoverReturnsCustodyEndToEnd(t *testing.T) {
	f := newCLIRecoverFixture(t)
	out, err := executeCmd("axi", "sync", "--recover")
	if err != nil {
		t.Fatalf("recover: %v\n%s", err, out)
	}
	for _, want := range []string{"recovered: true", "state: custody_returned", "changed: true", "relation: equal", "no-mistakes axi run --intent"} {
		if !strings.Contains(out, want) {
			t.Errorf("recover output missing %q:\n%s", want, out)
		}
	}
	if got := cliGit(t, f.local, "rev-parse", "HEAD"); got != f.preserved {
		t.Fatalf("HEAD = %s, want preserved %s", got, f.preserved)
	}
	// The recovered branch is no longer a blocked dead end.
	out, err = executeCmd("axi", "sync", "--check")
	if err != nil {
		t.Fatalf("post-recover check should exit 0: %v\n%s", err, out)
	}
	if !strings.Contains(out, "state: custody_returned") {
		t.Fatalf("post-recover check:\n%s", out)
	}
}

// rebaseReturnedCustodyBranch recreates the reported lane-staleness shape: a
// recovered branch is published, rebased onto a newer main, given a follow-up
// commit, then force-with-lease pushed to originURL. The gate still holds the
// pre-rebase head because no pipeline run has yet seen the rewrite.
func rebaseReturnedCustodyBranch(t *testing.T, f cliRecoverFixture, originURL string, publishRebase bool) string {
	t.Helper()
	if out, err := executeCmd("axi", "sync", "--recover"); err != nil {
		t.Fatalf("return custody: %v\n%s", err, out)
	}
	cliGit(t, f.local, "remote", "add", "origin", originURL)
	cliGit(t, f.local, "push", "origin", "main:refs/heads/main")
	cliGit(t, f.local, "push", "origin", "HEAD:refs/heads/feature/recover")

	cliGit(t, f.local, "checkout", "main")
	if err := os.WriteFile(filepath.Join(f.local, "upstream.txt"), []byte("newer main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cliGit(t, f.local, "add", "upstream.txt")
	cliGit(t, f.local, "commit", "-m", "advance main")
	cliGit(t, f.local, "push", "origin", "main:refs/heads/main")

	cliGit(t, f.local, "checkout", "feature/recover")
	cliGit(t, f.local, "rebase", "main")
	if err := os.WriteFile(filepath.Join(f.local, "follow-up.txt"), []byte("post-rebase follow-up\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cliGit(t, f.local, "add", "follow-up.txt")
	cliGit(t, f.local, "commit", "-m", "post-rebase follow-up")
	rebased := cliGit(t, f.local, "rev-parse", "HEAD")
	if publishRebase {
		cliGit(t, f.local, "push", "--force-with-lease=refs/heads/feature/recover:"+f.preserved, "origin", "HEAD:refs/heads/feature/recover")
	}
	return rebased
}

// TestAxiSyncAdoptPublishedRebasedLane reproduces the observed ordinary Git
// failure before it tests the supported recovery. `axi run` uses the same
// unforced HEAD-to-gate push, so this non-fast-forward is the failure that
// previously stopped it before a run could be created.
func TestAxiSyncAdoptPublishedRebasedLane(t *testing.T) {
	f := newCLIRecoverFixture(t)
	rebased := rebaseReturnedCustodyBranch(t, f, f.remote, true)
	cliGit(t, f.local, "push", f.gate, f.preserved+":refs/heads/feature/sibling")
	sibling := cliGit(t, f.gate, "rev-parse", "refs/heads/feature/sibling")

	if err := git.Push(context.Background(), f.local, f.gate, "refs/heads/feature/recover", "", false); err == nil {
		t.Fatal("unforced push to the stale gate unexpectedly succeeded")
	}
	if got := cliGit(t, f.gate, "rev-parse", "refs/heads/feature/recover"); got != f.preserved {
		t.Fatalf("rejected gate push moved lane to %s, want pre-rebase %s", got, f.preserved)
	}

	status, err := executeCmd("axi", "status")
	if err != nil {
		t.Fatalf("status: %v\n%s", err, status)
	}
	for _, want := range []string{
		"state: custody_returned",
		"relation: diverged",
		"code: adopt_published",
		"command: no-mistakes axi sync --adopt-published",
	} {
		if !strings.Contains(status, want) {
			t.Errorf("rebased status missing %q:\n%s", want, status)
		}
	}

	out, err := executeCmd("axi", "sync", "--adopt-published")
	if err != nil {
		t.Fatalf("adopt published rebased head: %v\n%s", err, out)
	}
	for _, want := range []string{"state: custody_returned", "safety: gate_ready", "changed: true", "code: run_pipeline"} {
		if !strings.Contains(out, want) {
			t.Errorf("adoption output missing %q:\n%s", want, out)
		}
	}
	if got := cliGit(t, f.gate, "rev-parse", "refs/heads/feature/recover"); got != rebased {
		t.Fatalf("gate lane = %s, want published rebased head %s", got, rebased)
	}
	if got := cliGit(t, f.gate, "rev-parse", "refs/heads/feature/sibling"); got != sibling {
		t.Fatalf("adoption changed sibling lane to %s, want %s", got, sibling)
	}
	// The exact no-op push lets axi run take its existing rerun path instead of
	// failing before the daemon observes the lane.
	if err := git.Push(context.Background(), f.local, f.gate, "refs/heads/feature/recover", "", false); err != nil {
		t.Fatalf("gate push after adoption: %v", err)
	}
}

func TestAxiSyncAdoptPublishedRefusesUnpublishedRebase(t *testing.T) {
	f := newCLIRecoverFixture(t)
	rebased := rebaseReturnedCustodyBranch(t, f, f.remote, false)

	out, err := executeCmd("axi", "sync", "--adopt-published")
	var ee *exitError
	if err == nil || !asExitError(err, &ee) || ee.code != 1 {
		t.Fatalf("unpublished rebase recovery should refuse, got %#v\n%s", err, out)
	}
	for _, want := range []string{"safety: blocked_published_head_mismatch", "no files or gate refs were changed"} {
		if !strings.Contains(out, want) {
			t.Errorf("unpublished rebase refusal missing %q:\n%s", want, out)
		}
	}
	if got := cliGit(t, f.local, "rev-parse", "HEAD"); got != rebased {
		t.Fatalf("refused recovery moved local branch to %s, want %s", got, rebased)
	}
	if got := cliGit(t, f.gate, "rev-parse", "refs/heads/feature/recover"); got != f.preserved {
		t.Fatalf("refused recovery moved gate lane to %s, want %s", got, f.preserved)
	}
}

// TestAxiSyncAdoptPublishedIgnoresForeignWorktreeOrigin proves the published
// head is verified against the registered push target and not against whatever
// the invoking worktree calls origin. Here the rebase is published only to an
// unrelated remote that origin points at, so adoption must refuse: the target
// the pipeline publishes to has never seen this head.
func TestAxiSyncAdoptPublishedIgnoresForeignWorktreeOrigin(t *testing.T) {
	f := newCLIRecoverFixture(t)
	foreign := filepath.Join(t.TempDir(), "foreign.git")
	cliGit(t, filepath.Dir(foreign), "init", "--bare", foreign)
	rebased := rebaseReturnedCustodyBranch(t, f, foreign, true)
	// The registered push target still carries only the pre-rebase head.
	cliGit(t, f.local, "push", f.remote, f.preserved+":refs/heads/feature/recover")

	if got := cliGit(t, foreign, "rev-parse", "refs/heads/feature/recover"); got != rebased {
		t.Fatalf("foreign remote = %s, want the published rebase %s", got, rebased)
	}
	if got := cliGit(t, f.remote, "rev-parse", "refs/heads/feature/recover"); got != f.preserved {
		t.Fatalf("registered push target = %s, want the pre-rebase head %s", got, f.preserved)
	}

	out, err := executeCmd("axi", "sync", "--adopt-published")
	var ee *exitError
	if err == nil || !asExitError(err, &ee) || ee.code != 1 {
		t.Fatalf("foreign-origin adoption should refuse, got %#v\n%s", err, out)
	}
	if !strings.Contains(out, "safety: blocked_published_head_mismatch") {
		t.Errorf("foreign-origin refusal missing the target mismatch:\n%s", out)
	}
	if got := cliGit(t, f.gate, "rev-parse", "refs/heads/feature/recover"); got != f.preserved {
		t.Fatalf("foreign-origin refusal moved gate lane to %s, want %s", got, f.preserved)
	}
}

func TestAxiSyncRecoverDivergedRefusesThenKeepLocalSucceeds(t *testing.T) {
	f := newCLIRecoverFixture(t)
	if err := os.WriteFile(filepath.Join(f.local, "rescope.txt"), []byte("rescope\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cliGit(t, f.local, "add", "rescope.txt")
	cliGit(t, f.local, "commit", "-m", "diverging rescope")
	divergedHead := cliGit(t, f.local, "rev-parse", "HEAD")

	out, err := executeCmd("axi", "sync", "--recover")
	var ee *exitError
	if err == nil || !asExitError(err, &ee) || ee.code != 1 {
		t.Fatalf("diverged recover should exit 1, got %#v\n%s", err, out)
	}
	for _, want := range append([]string{"safety: blocked_recover_diverged", "refs/no-mistakes/recover/", "--keep-local"}, canonicalRerunRecoveryPhrases...) {
		if !strings.Contains(out, want) {
			t.Errorf("diverged refusal missing %q:\n%s", want, out)
		}
	}

	out, err = executeCmd("axi", "sync", "--recover", "--keep-local")
	if err != nil {
		t.Fatalf("keep-local recover: %v\n%s", err, out)
	}
	if !strings.Contains(out, "recovered: true") {
		t.Fatalf("keep-local output:\n%s", out)
	}
	if got := cliGit(t, f.local, "rev-parse", "HEAD"); got != divergedHead {
		t.Fatal("keep-local moved the worktree")
	}
	if got := cliGit(t, f.gate, "rev-parse", "refs/heads/feature/recover"); got != divergedHead {
		t.Fatalf("gate branch = %s, want kept head %s", got, divergedHead)
	}
}

func TestAxiArchiveBackedRecoveryKeepsExactRequiredHeadAndBothHistories(t *testing.T) {
	f := newCLIDivergentArchiveFixture(t)
	if _, err := git.Run(context.Background(), f.local, "merge-base", "--is-ancestor", f.submitted, f.preserved); err == nil {
		t.Fatal("synthetic later head unexpectedly descends from required head")
	}
	if _, err := git.Run(context.Background(), f.local, "merge-base", "--is-ancestor", f.preserved, f.submitted); err == nil {
		t.Fatal("synthetic required head unexpectedly descends from later head")
	}

	// Initiating trigger: a terminal run recorded a divergent later head.
	// Masking condition: ordinary take-the-preserved-head eligibility cannot
	// prove containment. Status offers keep-local from the pinned run anchor only,
	// never from the unbound archive. blocked_recover_preserved_head_missing is
	// reserved for a verified head that is truly absent (#958); the archive
	// target and gate anchor below are disconfirming evidence for that, and
	// without a binding they still must not be treated as authority.
	beforeDetection := cliRecoveryGitSnapshot(t, f)
	status, err := executeCmd("axi", "status", "--run", f.runID)
	if err != nil {
		t.Fatalf("initial status: %v\n%s", err, status)
	}
	for _, want := range []string{
		"relation: diverged",
		"safety: blocked_pipeline_owned_recoverable",
		"source: pinned_head",
		"code: recover_custody",
	} {
		if !strings.Contains(status, want) {
			t.Errorf("initial status missing %q:\n%s", want, status)
		}
	}
	if strings.Contains(status, "bound_archive") || strings.Contains(status, "archive_ref: "+f.archiveRef) {
		t.Fatalf("unbound archive was trusted:\n%s", status)
	}
	if after := cliRecoveryGitSnapshot(t, f); after != beforeDetection {
		t.Fatal("cached detection changed a branch, ref, or worktree")
	}

	beforeBind := cliRecoveryGitSnapshot(t, f)
	bound, err := executeCmd("axi", "sync", "--bind-archive-ref", f.archiveRef)
	if err != nil {
		t.Fatalf("bind archive: %v\n%s", err, bound)
	}
	for _, want := range []string{
		"safety: blocked_pipeline_owned_recoverable",
		"source: bound_archive",
		"required_head:",
		f.submitted,
		"preserved_head:",
		f.preserved,
		"archive_ref: " + f.archiveRef,
		"keep_local: true",
		"proof: verified",
		"code: recover_custody",
		"command: no-mistakes axi sync --recover --keep-local",
	} {
		if !strings.Contains(bound, want) {
			t.Errorf("bound state missing %q:\n%s", want, bound)
		}
	}
	if strings.Contains(bound, "no-mistakes rerun") {
		t.Fatalf("archive plan offered a second action instead of exact custody restoration:\n%s", bound)
	}
	if after := cliRecoveryGitSnapshot(t, f); after != beforeBind {
		t.Fatal("binding archive evidence changed a branch, ref, or worktree")
	}

	// The executable surface rechecks the immutable binding on both detection
	// and recovery. A moved archive refuses, and restoring its exact target
	// makes the same append-only record usable again.
	cliGit(t, f.local, "update-ref", f.archiveRef, f.submitted)
	movedSnapshot := cliRecoveryGitSnapshot(t, f)
	moved, err := executeCmd("axi", "status", "--run", f.runID)
	if err != nil {
		t.Fatalf("moved archive status: %v\n%s", err, moved)
	}
	for _, want := range []string{"safety: blocked_recover_archive_moved", "code: inspect_and_reconcile_manually"} {
		if !strings.Contains(moved, want) {
			t.Errorf("moved archive status missing %q:\n%s", want, moved)
		}
	}
	movedRecovery, movedErr := executeCmd("axi", "sync", "--recover", "--keep-local")
	var movedExit *exitError
	if movedErr == nil || !asExitError(movedErr, &movedExit) || movedExit.code != 1 || !strings.Contains(movedRecovery, "safety: blocked_recover_archive_moved") {
		t.Fatalf("moved archive recovery should refuse, got %#v\n%s", movedErr, movedRecovery)
	}
	if after := cliRecoveryGitSnapshot(t, f); after != movedSnapshot {
		t.Fatal("moved archive detection or recovery refusal changed a branch, ref, or worktree")
	}
	cliGit(t, f.local, "update-ref", f.archiveRef, f.preserved)

	beforeWrongAction := cliRecoveryGitSnapshot(t, f)
	refused, err := executeCmd("axi", "sync", "--recover")
	var ee *exitError
	if err == nil || !asExitError(err, &ee) || ee.code != 1 {
		t.Fatalf("default recovery should refuse, got %#v\n%s", err, refused)
	}
	for _, want := range []string{"safety: blocked_recover_archive_requires_keep_local", "code: recover_custody", "command: no-mistakes axi sync --recover --keep-local"} {
		if !strings.Contains(refused, want) {
			t.Errorf("default recovery refusal missing %q:\n%s", want, refused)
		}
	}
	if after := cliRecoveryGitSnapshot(t, f); after != beforeWrongAction {
		t.Fatal("refused default recovery changed a branch, ref, or worktree")
	}

	gateBefore := cliGit(t, f.gate, "rev-parse", "refs/heads/feature/recover")
	recovered, err := executeCmd("axi", "sync", "--recover", "--keep-local")
	if err != nil {
		t.Fatalf("keep-local archive recovery: %v\n%s", err, recovered)
	}
	for _, want := range []string{"recovered: true", "changed: false", "state: synchronized", "relation: equal"} {
		if !strings.Contains(recovered, want) {
			t.Errorf("recovered state missing %q:\n%s", want, recovered)
		}
	}
	if got := cliGit(t, f.local, "rev-parse", "HEAD"); got != f.submitted {
		t.Fatalf("archive recovery selected %s, want exact required head %s", got, f.submitted)
	}
	if got := cliGit(t, f.local, "rev-parse", f.archiveRef); got != f.preserved {
		t.Fatalf("archive moved to %s, want preserved later head %s", got, f.preserved)
	}
	if got := cliGit(t, f.gate, "rev-parse", "refs/no-mistakes/recover/"+f.runID); got != f.preserved {
		t.Fatalf("gate recovery ref = %s, want preserved later head %s", got, f.preserved)
	}
	if got := cliGit(t, f.gate, "rev-parse", "refs/heads/feature/recover"); got != f.submitted {
		t.Fatalf("gate branch = %s, want exact required head %s", got, f.submitted)
	}
	if gateBefore != f.submitted && gateBefore != f.preserved {
		if got := cliGit(t, f.gate, "rev-parse", "refs/no-mistakes/recover-gate/"+f.runID); got != gateBefore {
			t.Fatalf("independent pre-recovery gate head = %s, want %s", got, gateBefore)
		}
	}
}

func TestAxiBindRecoveryArchiveRejectsTagsAndRemoteTrackingRefs(t *testing.T) {
	f := newCLIDivergentArchiveFixture(t)
	tagRef := "refs/tags/archive-candidate"
	remoteRef := "refs/remotes/operator/archive-candidate"
	cliGit(t, f.local, "update-ref", tagRef, f.preserved)
	cliGit(t, f.local, "update-ref", remoteRef, f.preserved)
	before := cliRecoveryGitSnapshot(t, f)

	for _, ref := range []string{tagRef, remoteRef} {
		out, err := executeCmd("axi", "sync", "--bind-archive-ref", ref)
		var ee *exitError
		if err == nil || !asExitError(err, &ee) || ee.code != 1 {
			t.Fatalf("binding %s should refuse, got %#v\n%s", ref, err, out)
		}
		for _, want := range []string{"safety: blocked_recover_archive_malformed", "code: inspect_and_reconcile_manually"} {
			if !strings.Contains(out, want) {
				t.Errorf("binding %s missing %q:\n%s", ref, want, out)
			}
		}
	}
	if after := cliRecoveryGitSnapshot(t, f); after != before {
		t.Fatal("refused archive bindings changed a branch, ref, or worktree")
	}
	p, err := paths.New()
	if err != nil {
		t.Fatal(err)
	}
	database, err := db.Open(p.DB())
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	records, err := database.GetRecoveryArchivesByRun(f.runID)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 0 {
		t.Fatalf("refused binding recorded %d archive candidates", len(records))
	}
}

func TestSyncRecoverFlagValidation(t *testing.T) {
	newCLIRecoverFixture(t)
	for _, args := range [][]string{
		{"sync", "--check", "--recover"},
		{"sync", "--check", "--adopt-published"},
		{"sync", "--recover", "--adopt-published"},
		{"sync", "--keep-local"},
		{"sync", "--take-preserved"},
		{"sync", "--recover", "--keep-local", "--take-preserved"},
		{"sync", "--bind-archive-ref", "refs/heads/archive/test", "--recover"},
		{"sync", "--bind-archive-ref", "refs/heads/archive/test", "--recover", "--take-preserved"},
		{"sync", "--bind-archive-ref", "refs/heads/archive/test", "--yes"},
		{"axi", "sync", "--check", "--recover"},
		{"axi", "sync", "--check", "--adopt-published"},
		{"axi", "sync", "--recover", "--adopt-published"},
		{"axi", "sync", "--keep-local"},
		{"axi", "sync", "--take-preserved"},
		{"axi", "sync", "--recover", "--keep-local", "--take-preserved"},
		{"axi", "sync", "--bind-archive-ref", "refs/heads/archive/test", "--recover", "--take-preserved"},
		{"axi", "sync", "--bind-archive-ref", "refs/heads/archive/test", "--check"},
	} {
		out, err := executeCmd(args...)
		var ee *exitError
		if err == nil || !asExitError(err, &ee) || ee.code != 2 {
			t.Errorf("%v should exit 2, got %#v\n%s", args, err, out)
		}
	}
}

func TestSyncServicesRejectInvalidGlobalRemoteTimeout(t *testing.T) {
	newCLISyncFixture(t)
	p, err := paths.New()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p.ConfigFile(), []byte("branch_sync_remote_timeout: \"0s\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	service, closeFn, err := openSyncService()
	if err == nil {
		closeFn()
		t.Fatal("openSyncService accepted an invalid branch sync timeout")
	}
	if service != nil || closeFn != nil {
		t.Fatal("openSyncService returned resources with its configuration error")
	}
	if !strings.Contains(err.Error(), "branch_sync_remote_timeout") || !strings.Contains(err.Error(), "duration must be positive") {
		t.Fatalf("openSyncService error = %v", err)
	}

	service, closeFn, err = branchsync.OpenCurrent()
	if err == nil {
		closeFn()
		t.Fatal("branchsync.OpenCurrent accepted an invalid branch sync timeout")
	}
	if service != nil || closeFn != nil {
		t.Fatal("branchsync.OpenCurrent returned resources with its configuration error")
	}
	if !strings.Contains(err.Error(), "branch_sync_remote_timeout") || !strings.Contains(err.Error(), "duration must be positive") {
		t.Fatalf("branchsync.OpenCurrent error = %v", err)
	}
}

func TestAxiStatusOffersKeepLocalWhenPreservedHeadIsMissing(t *testing.T) {
	newCLIMissingPreservedHeadFixture(t, 0)
	localHead := cliGit(t, ".", "rev-parse", "HEAD")

	out, err := executeCmd("axi", "status")
	var ee *exitError
	if err != nil && (!asExitError(err, &ee) || ee.code != 1) {
		t.Fatalf("axi status: %v\n%s", err, out)
	}
	for _, want := range []string{
		"state: pipeline_owned",
		"safety: blocked_recover_preserved_head_missing",
		"code: recover_custody",
		"command: no-mistakes axi sync --recover --keep-local",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing-head status missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "code: inspect_and_reconcile_manually") {
		t.Fatalf("missing-head status still offered the status dead-end:\n%s", out)
	}

	check, err := executeCmd("axi", "sync", "--check")
	if err == nil || !asExitError(err, &ee) || ee.code != 1 {
		t.Fatalf("missing-head check should exit 1, got %#v\n%s", err, check)
	}
	if !strings.Contains(check, "command: no-mistakes axi sync --recover --keep-local") {
		t.Fatalf("missing-head check did not offer keep-local:\n%s", check)
	}

	refused, err := executeCmd("axi", "sync", "--recover")
	if err == nil || !asExitError(err, &ee) || ee.code != 1 {
		t.Fatalf("plain recover should still refuse a missing preserved head, got %#v\n%s", err, refused)
	}
	if !strings.Contains(refused, "blocked_recover_preserved_head_missing") {
		t.Fatalf("plain recover safety:\n%s", refused)
	}
	if got := cliGit(t, ".", "rev-parse", "HEAD"); got != localHead {
		t.Fatal("plain recover moved the rebuilt local head")
	}
	t.Logf("axi status before recovery:\n%s\naxi sync --check before recovery:\n%s\nplain recovery refusal:\n%s", out, check, refused)
}

func TestAxiSyncRecoverKeepLocalReturnsCustodyWhenPreservedHeadIsMissing(t *testing.T) {
	f := newCLIMissingPreservedHeadFixture(t, 0)
	localHead := cliGit(t, f.local, "rev-parse", "HEAD")

	out, err := executeCmd("axi", "sync", "--recover", "--keep-local")
	if err != nil {
		t.Fatalf("keep-local recover: %v\n%s", err, out)
	}
	for _, want := range []string{"recovered: true", "state: custody_returned"} {
		if !strings.Contains(out, want) {
			t.Errorf("keep-local output missing %q:\n%s", want, out)
		}
	}
	if got := cliGit(t, f.local, "rev-parse", "HEAD"); got != localHead {
		t.Fatal("keep-local moved the rebuilt local head")
	}
	stamped, total := cliRecoverRunCustodyStamps(t, f.runID)
	if total != 1 || stamped != 1 {
		t.Fatalf("custody stamps = %d/%d, want 1/1", stamped, total)
	}

	status, err := executeCmd("axi", "status")
	if err != nil {
		t.Fatalf("post-recover axi status: %v\n%s", err, status)
	}
	if !strings.Contains(status, "state: custody_returned") || !strings.Contains(status, "no-mistakes axi run --intent") {
		t.Fatalf("post-recover status should unblock axi run:\n%s", status)
	}
	check, err := executeCmd("axi", "sync", "--check")
	if err != nil {
		t.Fatalf("post-recover check should exit 0: %v\n%s", err, check)
	}
	if !strings.Contains(check, "state: custody_returned") {
		t.Fatalf("post-recover check:\n%s", check)
	}
	t.Logf("keep-local recovery:\n%s\naxi status after recovery:\n%s\naxi sync --check after recovery:\n%s", out, status, check)
}

func TestAxiSyncRecoverKeepLocalClearsStackedStrandedRuns(t *testing.T) {
	f := newCLIMissingPreservedHeadFixture(t, 2)
	localHead := cliGit(t, f.local, "rev-parse", "HEAD")

	out, err := executeCmd("axi", "sync", "--recover", "--keep-local")
	if err != nil {
		t.Fatalf("stacked keep-local recover: %v\n%s", err, out)
	}
	if !strings.Contains(out, "recovered: true") || !strings.Contains(out, "state: custody_returned") {
		t.Fatalf("stacked keep-local output:\n%s", out)
	}
	if got := cliGit(t, f.local, "rev-parse", "HEAD"); got != localHead {
		t.Fatal("stacked keep-local moved the rebuilt local head")
	}
	stamped, total := cliRecoverRunCustodyStamps(t, f.runID)
	if total != 3 || stamped != 3 {
		t.Fatalf("stacked custody stamps = %d/%d, want 3/3", stamped, total)
	}

	status, err := executeCmd("axi", "status")
	if err != nil {
		t.Fatalf("stacked post-recover status: %v\n%s", err, status)
	}
	if strings.Contains(status, "state: pipeline_owned") || strings.Contains(status, "blocked_recover_preserved_head_missing") {
		t.Fatalf("stacked keep-local left a stranded run:\n%s", status)
	}
	t.Logf("stacked keep-local recovery (%d/%d custody stamps):\n%s\naxi status after recovery:\n%s", stamped, total, out, status)
}

func TestHumanSyncRecoverRequiresConfirmationOutsideTTY(t *testing.T) {
	f := newCLIRecoverFixture(t)
	previous := syncInteractive
	syncInteractive = func() bool { return false }
	t.Cleanup(func() { syncInteractive = previous })
	out, err := executeCmd("sync", "--recover")
	if err == nil {
		t.Fatalf("expected refusal:\n%s", out)
	}
	if !strings.Contains(out, "Re-run with `no-mistakes sync --recover --yes`") {
		t.Fatalf("output:\n%s", out)
	}
	if got := cliGit(t, f.local, "rev-parse", "HEAD"); got != f.submitted {
		t.Fatal("HEAD changed")
	}

	out, err = executeCmd("sync", "--recover", "--yes")
	if err != nil {
		t.Fatalf("--recover --yes: %v\n%s", err, out)
	}
	if !strings.Contains(out, "Custody returned") {
		t.Fatalf("human recover output:\n%s", out)
	}
	if got := cliGit(t, f.local, "rev-parse", "HEAD"); got != f.preserved {
		t.Fatal("HEAD not recovered to preserved head")
	}
}

func TestHumanSyncTakePreservedRequiresExplicitConfirmation(t *testing.T) {
	f := newCLIRebasedRecoverFixture(t)
	previous := syncInteractive
	syncInteractive = func() bool { return false }
	t.Cleanup(func() { syncInteractive = previous })

	before := cliRecoveryGitSnapshot(t, f)
	out, err := executeCmd("sync", "--recover", "--take-preserved")
	if err == nil {
		t.Fatalf("expected non-interactive refusal:\n%s", out)
	}
	if !strings.Contains(out, "Re-run with `no-mistakes sync --recover --take-preserved --yes`") {
		t.Fatalf("missing explicit confirmation guidance:\n%s", out)
	}
	if !strings.Contains(out, "`no-mistakes sync --recover --keep-local` to keep the current local head or `no-mistakes sync --recover --take-preserved` to adopt the verified preserved head") {
		t.Fatalf("human summary did not present both recovery choices:\n%s", out)
	}
	if after := cliRecoveryGitSnapshot(t, f); after != before {
		t.Fatalf("refusal mutated Git state:\nbefore:\n%s\nafter:\n%s", before, after)
	}

	out, err = executeCmd("sync", "--recover", "--take-preserved", "--yes")
	if err != nil {
		t.Fatalf("explicit take-preserved with --yes: %v\n%s", err, out)
	}
	if !strings.Contains(out, "Custody returned") {
		t.Fatalf("human recovery output:\n%s", out)
	}
	if got := cliGit(t, f.local, "rev-parse", "HEAD"); got != f.preserved {
		t.Fatalf("HEAD = %s, want preserved %s", got, f.preserved)
	}
	if got := cliGit(t, f.local, "rev-parse", "refs/no-mistakes/recover-local/"+f.runID); got != f.submitted {
		t.Fatalf("local recovery anchor = %s, want submitted %s", got, f.submitted)
	}
}

func TestHumanSyncTakePreservedTTYConfirmation(t *testing.T) {
	f := newCLIRebasedRecoverFixture(t)
	previous := syncInteractive
	syncInteractive = func() bool { return true }
	t.Cleanup(func() { syncInteractive = previous })

	cmd := newRootCmd()
	buf := new(bytes.Buffer)
	cmd.SetOut(buf)
	cmd.SetErr(buf)
	cmd.SetIn(strings.NewReader("yes\n"))
	cmd.SetArgs([]string{"sync", "--recover", "--take-preserved"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("interactive take-preserved: %v\n%s", err, buf.String())
	}
	if !strings.Contains(buf.String(), "Move to the exact preserved pipeline head? [y/N]") {
		t.Fatalf("explicit confirmation prompt missing:\n%s", buf.String())
	}
	if got := cliGit(t, f.local, "rev-parse", "HEAD"); got != f.preserved {
		t.Fatalf("confirmed HEAD = %s, want preserved %s", got, f.preserved)
	}
}

func TestHumanSyncTakePreservedShowsPreservedHeadWhenEarlierPushExists(t *testing.T) {
	f := newCLIRebasedRecoverFixture(t)
	cliGit(t, f.local, "push", f.remote, "refs/heads/feature/recover:refs/heads/feature/recover")
	p, err := paths.New()
	if err != nil {
		t.Fatal(err)
	}
	database, err := db.Open(p.DB())
	if err != nil {
		t.Fatal(err)
	}
	if err := database.UpdateRunPushBinding(f.runID, db.PushBinding{
		HeadSHA: f.submitted, TargetKind: "upstream", TargetFingerprint: branchsync.TargetFingerprint(f.remote), Ref: "refs/heads/feature/recover",
	}); err != nil {
		t.Fatal(err)
	}
	if err := database.Close(); err != nil {
		t.Fatal(err)
	}

	previous := syncInteractive
	syncInteractive = func() bool { return true }
	t.Cleanup(func() { syncInteractive = previous })

	cmd := newRootCmd()
	buf := new(bytes.Buffer)
	cmd.SetOut(buf)
	cmd.SetErr(buf)
	cmd.SetIn(strings.NewReader("n\n"))
	cmd.SetArgs([]string{"sync", "--recover", "--take-preserved"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("cancelled interactive take-preserved: %v\n%s", err, buf.String())
	}
	out := buf.String()
	wantPushed := "pipeline: " + f.submitted
	wantPreserved := fmt.Sprintf("preserved: %s (run %s, failed)", f.preserved, f.runID)
	prompt := "Move to the exact preserved pipeline head? [y/N]"
	if !strings.Contains(out, wantPushed) {
		t.Fatalf("confirmation output missing pushed head %q:\n%s", wantPushed, out)
	}
	preservedIdx := strings.Index(out, wantPreserved)
	promptIdx := strings.Index(out, prompt)
	if preservedIdx < 0 || promptIdx < 0 || preservedIdx >= promptIdx {
		t.Fatalf("confirmation output did not show %q before prompt %q:\n%s", wantPreserved, prompt, out)
	}
	if got := cliGit(t, f.local, "rev-parse", "HEAD"); got != f.submitted {
		t.Fatalf("cancelled confirmation changed HEAD: got %s, want %s", got, f.submitted)
	}

	confirmCmd := newRootCmd()
	confirmBuf := new(bytes.Buffer)
	confirmCmd.SetOut(confirmBuf)
	confirmCmd.SetErr(confirmBuf)
	confirmCmd.SetIn(strings.NewReader("yes\n"))
	confirmCmd.SetArgs([]string{"sync", "--recover", "--take-preserved"})
	if err := confirmCmd.Execute(); err != nil {
		t.Fatalf("confirmed interactive take-preserved: %v\n%s", err, confirmBuf.String())
	}
	if got := cliGit(t, f.local, "rev-parse", "HEAD"); got != f.preserved {
		t.Fatalf("confirmed HEAD = %s, want preserved %s", got, f.preserved)
	}
}

func TestAxiAbortPresentsRecoveryChoicesForPinnedDivergence(t *testing.T) {
	f := newCLIRebasedRecoverFixtureWithHome(t, makeSocketSafeTempDir(t))
	p, err := paths.New()
	if err != nil {
		t.Fatal(err)
	}
	database, err := db.Open(p.DB())
	if err != nil {
		t.Fatal(err)
	}
	if err := database.UpdateRunStatus(f.runID, types.RunRunning); err != nil {
		t.Fatal(err)
	}
	if err := database.Close(); err != nil {
		t.Fatal(err)
	}

	srv := ipc.NewServer()
	srv.Handle(ipc.MethodHealth, func(context.Context, json.RawMessage) (interface{}, error) {
		return &ipc.HealthResult{Status: "ok"}, nil
	})
	srv.Handle(ipc.MethodGateContext, func(context.Context, json.RawMessage) (interface{}, error) {
		return &ipc.GateContextResult{Nested: false}, nil
	})
	srv.Handle(ipc.MethodGetActiveRun, func(context.Context, json.RawMessage) (interface{}, error) {
		return &ipc.GetActiveRunResult{Run: &ipc.RunInfo{
			ID: f.runID, Branch: "feature/recover", Status: types.RunRunning,
		}}, nil
	})
	srv.Handle(ipc.MethodCancelRun, func(context.Context, json.RawMessage) (interface{}, error) {
		d, openErr := db.Open(p.DB())
		if openErr != nil {
			return nil, openErr
		}
		defer d.Close()
		if err := d.UpdateRunStatusWithVerifiedHead(f.runID, types.RunCancelled, f.preserved); err != nil {
			return nil, err
		}
		return &ipc.CancelRunResult{OK: true}, nil
	})
	srv.Handle(ipc.MethodGetRun, func(context.Context, json.RawMessage) (interface{}, error) {
		return &ipc.GetRunResult{Run: &ipc.RunInfo{
			ID: f.runID, Branch: "feature/recover", Status: types.RunCancelled,
		}}, nil
	})
	if err := srv.Listen(p.Socket()); err != nil {
		t.Fatal(err)
	}
	errCh := make(chan error, 1)
	go func() { errCh <- srv.ServeReady() }()
	t.Cleanup(func() {
		srv.Close()
		select {
		case <-errCh:
		case <-time.After(time.Second):
			t.Error("fake daemon did not stop")
		}
	})

	out, err := executeCmd("axi", "abort")
	if err != nil {
		t.Fatalf("axi abort: %v\n%s", err, out)
	}
	for _, want := range []string{
		"recovery_choices[2]{code,command}:",
		"Choose one recovery option; no option is selected automatically:",
		"no-mistakes axi sync --recover --keep-local",
		"no-mistakes axi sync --recover --take-preserved",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("axi abort output missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "Run `no-mistakes axi sync --recover --keep-local`") {
		t.Fatalf("axi abort output directed exclusively to keep-local despite choices:\n%s", out)
	}
}

func cliGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := git.Run(context.Background(), dir, args...)
	if err != nil {
		t.Fatalf("git %s: %v", strings.Join(args, " "), err)
	}
	return strings.TrimSpace(out)
}

func asExitError(err error, target **exitError) bool {
	for err != nil {
		if typed, ok := err.(*exitError); ok {
			*target = typed
			return true
		}
		type unwrapper interface{ Unwrap() error }
		u, ok := err.(unwrapper)
		if !ok {
			return false
		}
		err = u.Unwrap()
	}
	return false
}
