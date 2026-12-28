package gate

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	gitpkg "github.com/kunchenguid/no-mistakes/internal/git"
	"github.com/kunchenguid/no-mistakes/internal/paths"
)

func expectedRepoID(t *testing.T, workDir string) string {
	t.Helper()
	absPath, err := filepath.Abs(workDir)
	if err != nil {
		t.Fatalf("absolute checkout path: %v", err)
	}
	h := sha256.Sum256([]byte(absPath))
	return fmt.Sprintf("%x", h[:6])
}

func runGateTestGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	if dir != "" {
		args = append([]string{"-C", dir}, args...)
	}
	out, err := exec.Command("git", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v: %s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

func seedGateKeepRef(t *testing.T, workDir, gateDir string) string {
	t.Helper()
	head := runGateTestGit(t, workDir, "rev-parse", "HEAD")
	runGateTestGit(t, gateDir, "fetch", "--no-tags", workDir, "HEAD:refs/heads/gate-keep")
	return head
}

func assertGateKeepRef(t *testing.T, ctx context.Context, gateDir, wantSHA string) {
	t.Helper()
	got, err := gitpkg.RunBare(ctx, gateDir, "rev-parse", "--verify", "refs/heads/gate-keep")
	if err != nil {
		t.Fatalf("gate ref gate-keep is gone: %v", err)
	}
	if strings.TrimSpace(got) != wantSHA {
		t.Fatalf("gate ref gate-keep = %s, want %s", strings.TrimSpace(got), wantSHA)
	}
}

// Init creates the gate's parent directory itself; callers are not required to
// create p.ReposDir() before asking for a fresh gate.
func TestInitCreatesMissingReposDirectory(t *testing.T) {
	workDir := setupTestRepo(t)
	p := paths.WithRoot(t.TempDir())
	if _, err := os.Stat(p.ReposDir()); !os.IsNotExist(err) {
		t.Fatalf("test setup: repos directory already exists or cannot be inspected: %v", err)
	}
	d := openTestDB(t, p)
	ctx := context.Background()

	repo, created, err := Init(ctx, d, p, workDir)
	if err != nil || !created {
		t.Fatalf("init without a pre-created repos directory = %+v, created %v, err %v", repo, created, err)
	}
	if _, err := os.Stat(p.RepoDir(repo.ID)); err != nil {
		t.Fatalf("init did not leave a gate at %s: %v", p.RepoDir(repo.ID), err)
	}
}

// A checkout at a previously used path gets the same deterministic repo ID as
// the checkout that was moved away from it. Init must refuse that collision
// before provisioning anything, name the current owner of the ID, and leave
// the moved checkout's gate and its refs intact.
func TestInitRefusesCollidingIDOfRelocatedRepository(t *testing.T) {
	workDir := setupTestRepo(t)
	wantID := expectedRepoID(t, workDir)
	upstream := runGateTestGit(t, workDir, "remote", "get-url", "origin")
	p := paths.WithRoot(t.TempDir())
	if err := p.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	d := openTestDB(t, p)
	ctx := context.Background()

	first, created, err := Init(ctx, d, p, workDir)
	if err != nil || !created {
		t.Fatalf("first init = %+v, created %v, err %v", first, created, err)
	}
	if first.ID != wantID {
		t.Fatalf("first init ID = %s, want %s", first.ID, wantID)
	}
	gateDir := p.RepoDir(wantID)
	keepSHA := seedGateKeepRef(t, workDir, gateDir)

	movedDir := filepath.Join(filepath.Dir(workDir), "moved")
	if err := os.Rename(workDir, movedDir); err != nil {
		t.Fatalf("move checkout: %v", err)
	}
	moved, created, err := Init(ctx, d, p, movedDir)
	if err != nil || created {
		t.Fatalf("init after move = %+v, created %v, err %v", moved, created, err)
	}
	if moved.ID != first.ID {
		t.Fatalf("moved checkout ID = %s, want preserved %s", moved.ID, first.ID)
	}

	// Recreate the old path as a fresh clone of the same upstream.
	runGateTestGit(t, movedDir, "push", "origin", "HEAD:refs/heads/main")
	runGateTestGit(t, upstream, "symbolic-ref", "HEAD", "refs/heads/main")
	runGateTestGit(t, "", "clone", upstream, workDir)

	_, created, err = Init(ctx, d, p, workDir)
	if err == nil {
		t.Fatal("init at the old path succeeded; want a refusal naming the moved checkout")
	}
	if created {
		t.Fatal("refused init must report created=false")
	}
	if _, statErr := os.Stat(filepath.Join(gateDir, "HEAD")); statErr != nil {
		t.Fatalf("failed init deleted the moved checkout's gate: %v (init error: %v)", statErr, err)
	}
	assertGateKeepRef(t, ctx, gateDir, keepSHA)
	if !strings.Contains(err.Error(), movedDir) {
		t.Fatalf("refusal = %q; want the owning checkout path %q named", err, movedDir)
	}
	if got, getErr := d.GetRepoByPath(movedDir); getErr != nil || got == nil || got.ID != first.ID {
		t.Fatalf("moved checkout registration = %+v, %v; want ID %s", got, getErr, first.ID)
	}
	repos, err := d.GetRepos()
	if err != nil {
		t.Fatal(err)
	}
	if len(repos) != 1 {
		t.Fatalf("registered repositories = %d, want only the moved checkout", len(repos))
	}
	if _, remoteErr := gitpkg.GetRemoteURL(ctx, workDir, RemoteName); remoteErr == nil {
		t.Fatal("refused checkout received a no-mistakes remote")
	}

	// Repeating the attempt is stable, and the moved checkout can still refresh.
	if _, _, err := Init(ctx, d, p, workDir); err == nil || !strings.Contains(err.Error(), movedDir) {
		t.Fatalf("repeated init error = %v; want the same refusal naming %q", err, movedDir)
	}
	refreshed, created, err := Init(ctx, d, p, movedDir)
	if err != nil || created || refreshed.ID != first.ID {
		t.Fatalf("moving checkout refresh = %+v, created %v, err %v", refreshed, created, err)
	}
	assertGateKeepRef(t, ctx, gateDir, keepSHA)
}

// A fresh init can encounter a pre-existing gate directory without a DB row
// (for example after losing or rolling back the registration). A provisioning
// failure must leave that directory and its refs alone.
func TestInitProvisionFailureKeepsExistingGate(t *testing.T) {
	workDir := setupTestRepo(t)
	wantID := expectedRepoID(t, workDir)
	p := paths.WithRoot(t.TempDir())
	if err := p.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	d := openTestDB(t, p)
	ctx := context.Background()

	gateDir := p.RepoDir(wantID)
	if out, err := exec.Command("git", "init", "--bare", gateDir).CombinedOutput(); err != nil {
		t.Fatalf("create pre-existing gate: %v: %s", err, out)
	}
	keepSHA := seedGateKeepRef(t, workDir, gateDir)

	originalIsolation := ensureGateHooksPathIsolation
	t.Cleanup(func() { ensureGateHooksPathIsolation = originalIsolation })
	ensureGateHooksPathIsolation = func(context.Context, string) (bool, error) {
		return false, errors.New("injected provisioning failure")
	}

	_, created, err := Init(ctx, d, p, workDir)
	if err == nil {
		t.Fatal("init succeeded despite the injected provisioning failure")
	}
	if created {
		t.Fatal("failed init must report created=false")
	}
	if _, statErr := os.Stat(filepath.Join(gateDir, "HEAD")); statErr != nil {
		t.Fatalf("failed init deleted the pre-existing gate: %v", statErr)
	}
	assertGateKeepRef(t, ctx, gateDir, keepSHA)
	repos, err := d.GetRepos()
	if err != nil {
		t.Fatal(err)
	}
	if len(repos) != 0 {
		t.Fatalf("failed init registered %d repositories, want none", len(repos))
	}
	if _, remoteErr := gitpkg.GetRemoteURL(ctx, workDir, RemoteName); remoteErr == nil {
		t.Fatal("failed init left a no-mistakes remote behind")
	}

	// Restoring provisioning lets the same init reuse the surviving gate.
	ensureGateHooksPathIsolation = originalIsolation
	recovered, created, err := Init(ctx, d, p, workDir)
	if err != nil || !created {
		t.Fatalf("retry init = %+v, created %v, err %v", recovered, created, err)
	}
	if recovered.ID != wantID {
		t.Fatalf("retry registered ID %s, want %s", recovered.ID, wantID)
	}
	assertGateKeepRef(t, ctx, gateDir, keepSHA)
}

// A gate directory this init did create is still cleaned up when provisioning
// fails; keeping pre-existing gates must not leave fresh debris behind.
func TestInitRollbackRemovesGateItCreated(t *testing.T) {
	workDir := setupTestRepo(t)
	wantID := expectedRepoID(t, workDir)
	p := paths.WithRoot(t.TempDir())
	if err := p.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	d := openTestDB(t, p)
	ctx := context.Background()

	originalIsolation := ensureGateHooksPathIsolation
	t.Cleanup(func() { ensureGateHooksPathIsolation = originalIsolation })
	ensureGateHooksPathIsolation = func(context.Context, string) (bool, error) {
		return false, errors.New("injected provisioning failure")
	}

	_, created, err := Init(ctx, d, p, workDir)
	if err == nil || created {
		t.Fatalf("init = created %v, err %v; want a failed fresh init", created, err)
	}
	gateDir := p.RepoDir(wantID)
	if _, statErr := os.Stat(gateDir); !os.IsNotExist(statErr) {
		t.Fatalf("failed fresh init left its gate directory behind: %v", statErr)
	}
	repos, err := d.GetRepos()
	if err != nil {
		t.Fatal(err)
	}
	if len(repos) != 0 {
		t.Fatalf("failed fresh init registered %d repositories, want none", len(repos))
	}
}

// The directory might have existed before provisioning but the registration
// insert can still fail (for example due to a concurrent registration). That
// rollback must not delete the existing gate either.
func TestInitInsertFailureKeepsExistingGate(t *testing.T) {
	workDir := setupTestRepo(t)
	wantID := expectedRepoID(t, workDir)
	p := paths.WithRoot(t.TempDir())
	if err := p.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	d := openTestDB(t, p)
	ctx := context.Background()

	gateDir := p.RepoDir(wantID)
	if out, err := exec.Command("git", "init", "--bare", gateDir).CombinedOutput(); err != nil {
		t.Fatalf("create pre-existing gate: %v: %s", err, out)
	}
	keepSHA := seedGateKeepRef(t, workDir, gateDir)

	raw, err := sql.Open("sqlite", p.DB()+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatalf("open trigger connection: %v", err)
	}
	t.Cleanup(func() { raw.Close() })
	trigger := fmt.Sprintf(`CREATE TRIGGER init_insert_failure BEFORE INSERT ON repos
		WHEN NEW.id = '%s' BEGIN SELECT RAISE(ABORT, 'injected insert failure'); END`, wantID)
	if _, err := raw.Exec(trigger); err != nil {
		t.Fatalf("install insert-failure trigger: %v", err)
	}

	_, created, err := Init(ctx, d, p, workDir)
	if err == nil {
		t.Fatal("init succeeded despite the injected registration failure")
	}
	if created {
		t.Fatal("failed init must report created=false")
	}
	if !strings.Contains(err.Error(), "insert repo") {
		t.Fatalf("init error = %v; want the registration error", err)
	}
	if _, statErr := os.Stat(filepath.Join(gateDir, "HEAD")); statErr != nil {
		t.Fatalf("failed registration deleted the pre-existing gate: %v", statErr)
	}
	assertGateKeepRef(t, ctx, gateDir, keepSHA)
	repos, err := d.GetRepos()
	if err != nil {
		t.Fatal(err)
	}
	if len(repos) != 0 {
		t.Fatalf("failed registration stored %d repositories, want none", len(repos))
	}

	if _, err := raw.Exec("DROP TRIGGER init_insert_failure"); err != nil {
		t.Fatalf("drop insert-failure trigger: %v", err)
	}
	recovered, created, err := Init(ctx, d, p, workDir)
	if err != nil || !created {
		t.Fatalf("retry init = %+v, created %v, err %v", recovered, created, err)
	}
	if recovered.ID != wantID {
		t.Fatalf("retry registered ID %s, want %s", recovered.ID, wantID)
	}
	assertGateKeepRef(t, ctx, gateDir, keepSHA)
}
