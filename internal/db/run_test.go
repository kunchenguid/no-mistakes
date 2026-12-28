package db

import (
	"database/sql"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/kunchenguid/no-mistakes/internal/buildinfo"
	"github.com/kunchenguid/no-mistakes/internal/types"
)

func TestReadOnlyRunsBeforeAdditiveMigrations(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.sqlite")
	legacy, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer legacy.Close()
	if _, err := legacy.Exec(`
		CREATE TABLE runs (
			id TEXT PRIMARY KEY, repo_id TEXT NOT NULL, branch TEXT NOT NULL,
			head_sha TEXT NOT NULL, base_sha TEXT NOT NULL, status TEXT NOT NULL,
			pr_url TEXT, error TEXT, created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL
		);
		INSERT INTO runs VALUES ('run-1', 'repo-1', 'feature', 'head', 'base', 'running', NULL, NULL, 1, 2);
	`); err != nil {
		t.Fatal(err)
	}
	reader, err := OpenReadOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	want := &Run{ID: "run-1", RepoID: "repo-1", Branch: "feature", HeadSHA: "head", BaseSHA: "base", Status: types.RunRunning, CreatedAt: 1, UpdatedAt: 2}
	for name, read := range map[string]func() ([]*Run, error){
		"id": func() ([]*Run, error) {
			r, err := reader.GetRun("run-1")
			return []*Run{r}, err
		},
		"repository": func() ([]*Run, error) { return reader.GetRunsByRepo("repo-1") },
		"head":       func() ([]*Run, error) { return reader.GetRunsByRepoHead("repo-1", "feature", "head") },
		"active branch": func() ([]*Run, error) {
			r, err := reader.GetActiveRun("repo-1", "feature")
			return []*Run{r}, err
		},
		"active repository": func() ([]*Run, error) {
			r, err := reader.GetActiveRun("repo-1", "")
			return []*Run{r}, err
		},
		"all active": reader.GetActiveRuns,
	} {
		t.Run(name, func(t *testing.T) {
			got, err := read()
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != 1 || !reflect.DeepEqual(got[0], want) {
				t.Fatalf("read = %+v, want original run with zero-valued added fields %+v", got, want)
			}
		})
	}
	var columns int
	if err := legacy.QueryRow("SELECT count(*) FROM pragma_table_info('runs')").Scan(&columns); err != nil {
		t.Fatal(err)
	}
	if columns != 10 {
		t.Fatalf("read-only queries migrated the runs table to %d columns", columns)
	}
}

func TestRunInsertAndGet(t *testing.T) {
	d := openTestDB(t)
	repo, _ := d.InsertRepo("/home/user/project", "git@github.com:user/project.git", "main")

	run, err := d.InsertRun(repo.ID, "feature", "abc123", "def456")
	if err != nil {
		t.Fatalf("insert run: %v", err)
	}
	if run.ID == "" {
		t.Fatal("expected non-empty ID")
	}
	if run.Status != types.RunPending {
		t.Errorf("status = %q, want %q", run.Status, types.RunPending)
	}

	got, err := d.GetRun(run.ID)
	if err != nil {
		t.Fatalf("get run: %v", err)
	}
	if got.Branch != "feature" {
		t.Errorf("branch = %q, want %q", got.Branch, "feature")
	}
	if got.HeadSHA != "abc123" {
		t.Errorf("head sha = %q, want %q", got.HeadSHA, "abc123")
	}
}

func TestRunInsertAndUpdatePreserveBuildIdentity(t *testing.T) {
	d := openTestDB(t)
	repo, err := d.InsertRepo("/home/user/project", "git@github.com:user/project.git", "main")
	if err != nil {
		t.Fatalf("insert repo: %v", err)
	}

	run, err := d.InsertRun(repo.ID, "feature", "abc123", "def456")
	if err != nil {
		t.Fatalf("insert run: %v", err)
	}
	if err := d.UpdateRunStatus(run.ID, types.RunRunning); err != nil {
		t.Fatalf("update run: %v", err)
	}
	got, err := d.GetRun(run.ID)
	if err != nil {
		t.Fatalf("get run: %v", err)
	}
	if got.NoMistakesVersion == nil || *got.NoMistakesVersion != buildinfo.CurrentVersion() {
		t.Fatalf("no-mistakes version = %v, want %q", got.NoMistakesVersion, buildinfo.CurrentVersion())
	}
	if got.NoMistakesBuildSHA == nil || *got.NoMistakesBuildSHA != buildinfo.Commit {
		t.Fatalf("no-mistakes build SHA = %v, want %q", got.NoMistakesBuildSHA, buildinfo.Commit)
	}
}

func TestUpdateRunClosingIssueRefsNormalizesAndPersists(t *testing.T) {
	d := openTestDB(t)
	repo, _ := d.InsertRepo("/home/user/project", "git@github.com:user/project.git", "main")
	run, err := d.InsertRun(repo.ID, "feature", "abc123", "def456")
	if err != nil {
		t.Fatalf("insert run: %v", err)
	}

	if err := d.UpdateRunClosingIssueRefs(run.ID, []string{" 42 ", "owner/repo#7", "42"}); err != nil {
		t.Fatalf("update closing issue references: %v", err)
	}
	got, err := d.GetRun(run.ID)
	if err != nil {
		t.Fatalf("get run: %v", err)
	}
	if refs := strings.Join(got.ClosingIssueRefs, ","); refs != "42,owner/repo#7" {
		t.Fatalf("closing issue references = %q, want canonical deduplicated refs", refs)
	}
}

func TestMergeRunClosingIssueRefsPreservesEarlierValues(t *testing.T) {
	d := openTestDB(t)
	repo, _ := d.InsertRepo("/home/user/project", "git@github.com:user/project.git", "main")
	run, err := d.InsertRun(repo.ID, "feature", "abc123", "def456")
	if err != nil {
		t.Fatalf("insert run: %v", err)
	}
	if err := d.UpdateRunClosingIssueRefs(run.ID, []string{"42", "owner/repo#7"}); err != nil {
		t.Fatal(err)
	}
	if err := d.MergeRunClosingIssueRefs(run.ID, []string{"99", "OWNER/REPO#7"}); err != nil {
		t.Fatal(err)
	}
	got, err := d.GetRun(run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if refs := strings.Join(got.ClosingIssueRefs, ","); refs != "42,99,owner/repo#7" {
		t.Fatalf("merged closing issue references = %q", refs)
	}
}

// `axi run --closes` re-sends the same references after a fresh run already
// recorded them from its push options. Once claimed, a reference that is
// already recorded is accepted (it is in the composed body); only a NEW one
// is refused.
func TestMergeRunClosingIssueRefsAfterClaimAcceptsOnlyRecordedRefs(t *testing.T) {
	d := openTestDB(t)
	repo, _ := d.InsertRepo("/home/user/project", "git@github.com:user/project.git", "main")
	run, err := d.InsertRun(repo.ID, "feature", "abc123", "def456")
	if err != nil {
		t.Fatalf("insert run: %v", err)
	}
	if err := d.UpdateRunClosingIssueRefs(run.ID, []string{"42", "owner/repo#7"}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.ClaimClosingIssueRefsForPRBody(run.ID); err != nil {
		t.Fatal(err)
	}
	if err := d.MergeRunClosingIssueRefs(run.ID, []string{"OWNER/REPO#7", "42"}); err != nil {
		t.Fatalf("recorded refs after claim = %v, want accepted", err)
	}
	if err := d.MergeRunClosingIssueRefs(run.ID, []string{"42", "99"}); !errors.Is(err, ErrClosingIssueRefsLocked) {
		t.Fatalf("new ref after claim = %v, want ErrClosingIssueRefsLocked", err)
	}
}

// The reattach race: an `axi run --closes` update that lands after the PR step
// has already sampled the closing issue references can no longer reach the composed body,
// so it must fail closed instead of reporting a write the PR will never show.
func TestUpdateRunClosingIssueRefsFailsClosedAfterPRBodyClaim(t *testing.T) {
	d := openTestDB(t)
	repo, _ := d.InsertRepo("/home/user/project", "git@github.com:user/project.git", "main")
	run, err := d.InsertRun(repo.ID, "feature", "abc123", "def456")
	if err != nil {
		t.Fatalf("insert run: %v", err)
	}

	// The PR step composes the body, claiming whatever was set at that moment.
	claimed, err := d.ClaimClosingIssueRefsForPRBody(run.ID)
	if err != nil {
		t.Fatalf("claim closing issue references: %v", err)
	}
	if len(claimed) != 0 {
		t.Fatalf("claimed = %q, want empty", claimed)
	}

	// The reattach update arrives too late.
	err = d.UpdateRunClosingIssueRefs(run.ID, []string{"42"})
	if !errors.Is(err, ErrClosingIssueRefsLocked) {
		t.Fatalf("update after claim = %v, want ErrClosingIssueRefsLocked", err)
	}
	if err := d.MergeRunClosingIssueRefs(run.ID, []string{"42"}); !errors.Is(err, ErrClosingIssueRefsLocked) {
		t.Fatalf("merge after claim = %v, want ErrClosingIssueRefsLocked", err)
	}
	got, err := d.GetRun(run.ID)
	if err != nil {
		t.Fatalf("get run: %v", err)
	}
	if len(got.ClosingIssueRefs) != 0 {
		t.Fatalf("closing issue references = %#v, want empty: a refused update must not persist", got.ClosingIssueRefs)
	}
}

// A database created before the claim column gains it on reopen, and its
// pre-existing runs read back as unclaimed so a run that was already in flight
// during an upgrade can still receive its closing issue references.
func TestOpenMigratesClosingIssueRefsLockedAtColumn(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.sqlite")
	d, err := Open(path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	repo, err := d.InsertRepo("/tmp/repo", "https://github.com/test/repo", "main")
	if err != nil {
		t.Fatalf("insert repo: %v", err)
	}
	run, err := d.InsertRun(repo.ID, "feature", "abc123", "def456")
	if err != nil {
		t.Fatalf("insert run: %v", err)
	}
	// Simulate a pre-claim database.
	if _, err := d.sql.Exec(`ALTER TABLE runs DROP COLUMN closing_issue_refs_locked_at`); err != nil {
		t.Fatalf("drop column: %v", err)
	}
	if err := d.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	d, err = Open(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer d.Close()

	got, err := d.GetRun(run.ID)
	if err != nil {
		t.Fatalf("get after migration: %v", err)
	}
	if got.ClosingIssueRefsLockedAt != nil {
		t.Fatalf("migrated run = %#v, want unclaimed", got.ClosingIssueRefsLockedAt)
	}
	// An in-flight run from before the upgrade still accepts its closing issue references.
	if err := d.UpdateRunClosingIssueRefs(run.ID, []string{"42"}); err != nil {
		t.Fatalf("update after migration: %v", err)
	}
	claimed, err := d.ClaimClosingIssueRefsForPRBody(run.ID)
	if err != nil {
		t.Fatalf("claim after migration: %v", err)
	}
	if strings.Join(claimed, ",") != "42" {
		t.Fatalf("claimed = %q, want 42", claimed)
	}
}

// An update that wins the race must still apply, and the claim must observe it.
func TestClaimClosingIssueRefsForPRBodyObservesEarlierUpdate(t *testing.T) {
	d := openTestDB(t)
	repo, _ := d.InsertRepo("/home/user/project", "git@github.com:user/project.git", "main")
	run, err := d.InsertRun(repo.ID, "feature", "abc123", "def456")
	if err != nil {
		t.Fatalf("insert run: %v", err)
	}

	if err := d.UpdateRunClosingIssueRefs(run.ID, []string{"42"}); err != nil {
		t.Fatalf("update closing issue references: %v", err)
	}
	claimed, err := d.ClaimClosingIssueRefsForPRBody(run.ID)
	if err != nil {
		t.Fatalf("claim closing issue references: %v", err)
	}
	if strings.Join(claimed, ",") != "42" {
		t.Fatalf("claimed = %q, want 42", claimed)
	}
}

// The claim is idempotent: a PR step that runs again (resume, or updating an
// existing PR) recomposes from the value it already claimed.
func TestClaimClosingIssueRefsForPRBodyIsIdempotent(t *testing.T) {
	d := openTestDB(t)
	repo, _ := d.InsertRepo("/home/user/project", "git@github.com:user/project.git", "main")
	run, err := d.InsertRun(repo.ID, "feature", "abc123", "def456")
	if err != nil {
		t.Fatalf("insert run: %v", err)
	}
	if err := d.UpdateRunClosingIssueRefs(run.ID, []string{"42"}); err != nil {
		t.Fatalf("update closing issue references: %v", err)
	}

	first, err := d.ClaimClosingIssueRefsForPRBody(run.ID)
	if err != nil {
		t.Fatalf("first claim: %v", err)
	}
	second, err := d.ClaimClosingIssueRefsForPRBody(run.ID)
	if err != nil {
		t.Fatalf("second claim: %v", err)
	}
	if strings.Join(first, ",") != "42" || strings.Join(second, ",") != "42" {
		t.Fatalf("claims = %q/%q, want 42/42", first, second)
	}
}

// Exactly one of N concurrent reattach updates racing a claim may report
// success, and the composed body must carry whatever the claim returned.
func TestUpdateRunClosingIssueRefsConcurrentWithClaimNeverReportsAPhantomWrite(t *testing.T) {
	d := openTestDB(t)
	repo, _ := d.InsertRepo("/home/user/project", "git@github.com:user/project.git", "main")
	run, err := d.InsertRun(repo.ID, "feature", "abc123", "def456")
	if err != nil {
		t.Fatalf("insert run: %v", err)
	}

	var wg sync.WaitGroup
	var mu sync.Mutex
	accepted := 0
	var claimed []string

	wg.Add(2)
	go func() {
		defer wg.Done()
		got, err := d.ClaimClosingIssueRefsForPRBody(run.ID)
		if err != nil {
			t.Errorf("claim closing issue references: %v", err)
			return
		}
		mu.Lock()
		claimed = got
		mu.Unlock()
	}()
	go func() {
		defer wg.Done()
		switch err := d.UpdateRunClosingIssueRefs(run.ID, []string{"42"}); {
		case err == nil:
			mu.Lock()
			accepted++
			mu.Unlock()
		case errors.Is(err, ErrClosingIssueRefsLocked):
			// Correctly refused: it lost the race to the claim.
		default:
			t.Errorf("update closing issue references: %v", err)
		}
	}()
	wg.Wait()

	mu.Lock()
	defer mu.Unlock()
	// The invariant: a reported success must be visible to the PR body.
	if accepted == 1 && strings.Join(claimed, ",") != "42" {
		t.Fatalf("update reported success but claim saw %q: the PR body would omit the reference", claimed)
	}
	if accepted == 0 && len(claimed) != 0 {
		t.Fatalf("update was refused but claim saw %q", claimed)
	}
}

func TestUpdateRunClosingIssueRefsClearsBlankValue(t *testing.T) {
	d := openTestDB(t)
	repo, _ := d.InsertRepo("/home/user/project", "git@github.com:user/project.git", "main")
	run, err := d.InsertRun(repo.ID, "feature", "abc123", "def456")
	if err != nil {
		t.Fatalf("insert run: %v", err)
	}
	if err := d.UpdateRunClosingIssueRefs(run.ID, []string{"42"}); err != nil {
		t.Fatalf("set closing issue references: %v", err)
	}

	if err := d.UpdateRunClosingIssueRefs(run.ID, nil); err != nil {
		t.Fatalf("clear closing issue references: %v", err)
	}
	got, err := d.GetRun(run.ID)
	if err != nil {
		t.Fatalf("get run: %v", err)
	}
	if len(got.ClosingIssueRefs) != 0 {
		t.Fatalf("closing issue references = %#v, want empty", got.ClosingIssueRefs)
	}
}

func TestUpdateRunClosingIssueRefsRejectsNonDecimalInput(t *testing.T) {
	d := openTestDB(t)
	repo, _ := d.InsertRepo("/home/user/project", "git@github.com:user/project.git", "main")
	run, err := d.InsertRun(repo.ID, "feature", "abc123", "def456")
	if err != nil {
		t.Fatalf("insert run: %v", err)
	}

	if err := d.UpdateRunClosingIssueRefs(run.ID, []string{"42 Fixes #99"}); err == nil {
		t.Fatal("expected malformed closing issue references to fail")
	}
	got, err := d.GetRun(run.ID)
	if err != nil {
		t.Fatalf("get run: %v", err)
	}
	if len(got.ClosingIssueRefs) != 0 {
		t.Fatalf("invalid closing issue references were persisted: %#v", got.ClosingIssueRefs)
	}
}

func TestInsertRunWithIntent(t *testing.T) {
	d := openTestDB(t)
	repo, _ := d.InsertRepo("/home/user/project", "git@github.com:user/project.git", "main")
	intent := RunIntent{Summary: "  exact requirements\n", Source: RunIntentSourceRerun, Score: 1}

	run, err := d.InsertRunWithIntent(repo.ID, "feature", "abc123", "def456", &intent, "epic/feature")
	if err != nil {
		t.Fatalf("insert run with intent: %v", err)
	}
	got, err := d.GetRun(run.ID)
	if err != nil {
		t.Fatalf("get run: %v", err)
	}
	if got.Intent == nil || *got.Intent != intent.Summary {
		t.Fatalf("intent = %v, want %q", got.Intent, intent.Summary)
	}
	if got.IntentSource == nil || *got.IntentSource != intent.Source {
		t.Fatalf("intent source = %v, want %q", got.IntentSource, intent.Source)
	}
	if got.PRBaseBranch == nil || *got.PRBaseBranch != "epic/feature" {
		t.Fatalf("PRBaseBranch = %#v, want epic/feature", got.PRBaseBranch)
	}
}

func TestLaunchNonceBindingClaimsOnceAndPreservesLegacyRows(t *testing.T) {
	d := openTestDB(t)
	repo, err := d.InsertRepo("/home/user/project", "git@github.com:user/project.git", "main")
	if err != nil {
		t.Fatal(err)
	}
	legacy, err := d.InsertRun(repo.ID, "feature", "legacy-head", "base")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := d.GetRun(legacy.ID); err != nil || got.LaunchNonce != nil || got.LaunchValidationGeneration != nil || got.LaunchIntentDigest != nil {
		t.Fatalf("legacy launch binding = %#v, err = %v", got, err)
	}
	if claim, claimed, err := d.ClaimLaunchReceipt(repo.ID, "feature", "legacy-nonce", "legacy-head", "generation-1", "digest", "", false); err != nil || claimed || claim != nil {
		t.Fatalf("legacy receipt claim = %#v, claimed=%v, err=%v", claim, claimed, err)
	}

	const generation = "generation-001"
	const intentDigest = "intent-digest"
	intent := RunIntent{Summary: "exact persisted intent\n", Source: RunIntentSourceAgent, Score: 1}
	run, err := d.InsertRunWithIntentAndLaunchNonce(repo.ID, "feature", "head", "base", &intent, "nonce-1", generation, intentDigest, "", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if run.LaunchNonce == nil || *run.LaunchNonce != "nonce-1" || run.LaunchValidationGeneration == nil || *run.LaunchValidationGeneration != generation || run.LaunchIntentDigest == nil || *run.LaunchIntentDigest != intentDigest {
		t.Fatalf("launch binding = %#v", run)
	}
	if _, err := d.InsertRunWithIntentAndLaunchNonce(repo.ID, "feature", "head", "base", &intent, "nonce-1", generation, intentDigest, "", false, nil); err == nil {
		t.Fatal("duplicate nonce insert succeeded")
	}

	conflicting, claimed, err := d.ClaimLaunchReceipt(repo.ID, "feature", "nonce-1", "head", "generation-002", intentDigest, "", false)
	if err != nil || claimed || conflicting == nil || conflicting.ID != run.ID {
		t.Fatalf("conflicting generation claim = %#v, claimed=%v, err=%v", conflicting, claimed, err)
	}
	stored, err := d.GetRun(run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.LaunchReceiptClaimedAt != nil {
		t.Fatal("conflicting generation claim consumed created disposition")
	}
	first, claimed, err := d.ClaimLaunchReceipt(repo.ID, "feature", "nonce-1", "head", generation, intentDigest, "", false)
	if err != nil || !claimed || first.ID != run.ID {
		t.Fatalf("first claim = %#v, claimed=%v, err=%v", first, claimed, err)
	}
	replay, claimed, err := d.ClaimLaunchReceipt(repo.ID, "feature", "nonce-1", "head", generation, intentDigest, "", false)
	if err != nil || claimed || replay.ID != run.ID {
		t.Fatalf("replay claim = %#v, claimed=%v, err=%v", replay, claimed, err)
	}
}

func TestClaimLaunchReceiptRejectsMismatchedPRBaseBranch(t *testing.T) {
	d := openTestDB(t)
	repo, err := d.InsertRepo("/home/user/project", "git@github.com:user/project.git", "main")
	if err != nil {
		t.Fatal(err)
	}
	intent := RunIntent{Summary: "exact persisted intent", Source: RunIntentSourceAgent, Score: 1}
	const generation = "generation-base-001"
	const intentDigest = "base-intent-digest"
	const prBaseBranch = "release/v1"
	run, err := d.InsertRunWithIntentAndLaunchNonce(repo.ID, "feature", "head", "base", &intent, "nonce-base", generation, intentDigest, prBaseBranch, false, nil)
	if err != nil {
		t.Fatal(err)
	}

	conflicting, claimed, err := d.ClaimLaunchReceipt(repo.ID, "feature", "nonce-base", "head", generation, intentDigest, "other-target", false)
	if err != nil || claimed || conflicting == nil || conflicting.ID != run.ID {
		t.Fatalf("conflicting base claim = %#v, claimed=%v, err=%v", conflicting, claimed, err)
	}
	stored, err := d.GetRun(run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.LaunchReceiptClaimedAt != nil {
		t.Fatal("conflicting base claim consumed created disposition")
	}

	first, claimed, err := d.ClaimLaunchReceipt(repo.ID, "feature", "nonce-base", "head", generation, intentDigest, " release/v1 ", false)
	if err != nil || !claimed || first.ID != run.ID {
		t.Fatalf("matching base claim = %#v, claimed=%v, err=%v", first, claimed, err)
	}
	if first.PRBaseBranch == nil || *first.PRBaseBranch != prBaseBranch {
		t.Fatalf("claimed PR base branch = %#v, want %q", first.PRBaseBranch, prBaseBranch)
	}
	replay, claimed, err := d.ClaimLaunchReceipt(repo.ID, "feature", "nonce-base", "head", generation, intentDigest, "", false)
	if err != nil || claimed || replay == nil || replay.ID != run.ID {
		t.Fatalf("omitted base replay = %#v, claimed=%v, err=%v", replay, claimed, err)
	}
}

func TestOmitIntentRoundTripAndClaimMatching(t *testing.T) {
	d := openTestDB(t)
	repo, err := d.InsertRepo("/home/user/project", "git@github.com:user/project.git", "main")
	if err != nil {
		t.Fatal(err)
	}
	intent := RunIntent{Summary: "exact persisted intent", Source: RunIntentSourceAgent, Score: 1}
	const generation = "generation-omit-001"
	const intentDigest = "omit-intent-digest"

	// The omit decision is stamped on the row at creation and read back
	// through every path (GetRun and receipt claims) so recovery and reruns
	// inherit it instead of re-reading a since-changed config.
	run, err := d.InsertRunWithIntentAndLaunchNonce(repo.ID, "feature", "head", "base", &intent, "nonce-omit", generation, intentDigest, "", true, nil)
	if err != nil {
		t.Fatal(err)
	}
	stored, err := d.GetRun(run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !stored.OmitIntent {
		t.Fatal("omit_intent stamp lost on round trip")
	}

	// A claim requesting omission against a run that publishes is a genuine
	// conflict and must not consume the created disposition.
	publishing, err := d.InsertRunWithIntentAndLaunchNonce(repo.ID, "feature", "head", "base", &intent, "nonce-publish", generation, intentDigest, "", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	conflicting, claimed, err := d.ClaimLaunchReceipt(repo.ID, "feature", "nonce-publish", "head", generation, intentDigest, "", true)
	if err != nil || claimed || conflicting == nil || conflicting.ID != publishing.ID || conflicting.OmitIntent {
		t.Fatalf("conflicting omit claim = %#v, claimed=%v, err=%v", conflicting, claimed, err)
	}
	still, err := d.GetRun(publishing.ID)
	if err != nil {
		t.Fatal(err)
	}
	if still.LaunchReceiptClaimedAt != nil {
		t.Fatal("conflicting omit claim consumed created disposition")
	}

	// A matching omit claim returns the run with the stamp intact.
	claimedRun, claimed, err := d.ClaimLaunchReceipt(repo.ID, "feature", "nonce-omit", "head", generation, intentDigest, "", true)
	if err != nil || !claimed || claimedRun == nil || claimedRun.ID != run.ID || !claimedRun.OmitIntent {
		t.Fatalf("matching omit claim = %#v, claimed=%v, err=%v", claimedRun, claimed, err)
	}

	// The reverse is not a conflict: the stored value folds the operator's
	// global tighten-only default in, so a claim without the flag can serve
	// a run whose row omits publication.
	folded, claimed, err := d.ClaimLaunchReceipt(repo.ID, "feature", "nonce-publish", "head", generation, intentDigest, "", false)
	if err != nil || !claimed || folded == nil || folded.ID != publishing.ID {
		t.Fatalf("folded-tolerance claim = %#v, claimed=%v, err=%v", folded, claimed, err)
	}
}

func TestRunPRTextRoundTripAndClaimMatching(t *testing.T) {
	d := openTestDB(t)
	repo, err := d.InsertRepo("/home/user/project", "git@github.com:user/project.git", "main")
	if err != nil {
		t.Fatal(err)
	}
	intent := RunIntent{Summary: "exact persisted intent", Source: RunIntentSourceAgent, Score: 1}
	const generation = "generation-pr-text-001"
	const intentDigest = "pr-text-intent-digest"
	text := RunPRText{Title: "Add widget", Body: "Our words.\n"}
	run, err := d.InsertRunWithPRText(repo.ID, "feature", "head", "base", &intent, "nonce-pr-text", generation, intentDigest, "", false, nil, text)
	if err != nil {
		t.Fatal(err)
	}
	stored, err := d.GetRun(run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.PRTitle == nil || *stored.PRTitle != text.Title || stored.PRBody == nil || *stored.PRBody != text.Body {
		t.Fatalf("stored PR text = %v / %v", stored.PRTitle, stored.PRBody)
	}
	if !stored.PRTitleFresh || !stored.PRBodyFresh {
		t.Fatalf("stored PR text freshness = %v / %v", stored.PRTitleFresh, stored.PRBodyFresh)
	}
	plain, err := d.InsertRun(repo.ID, "other", "head", "base")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := d.GetRun(plain.ID); err != nil || got.PRTitle != nil || got.PRBody != nil || got.PRTextDigest() != "" {
		t.Fatalf("run without supplied text = %#v, %v", got, err)
	}

	for _, mismatch := range []string{"", PRTextDigest(text.Title, "Other words.\n")} {
		conflicting, claimed, err := d.ClaimLaunchReceiptWithPRText(repo.ID, "feature", "nonce-pr-text", "head", generation, intentDigest, "", false, mismatch)
		if err != nil || claimed || conflicting == nil || conflicting.ID != run.ID {
			t.Fatalf("mismatched PR text claim = %#v, claimed=%v, err=%v", conflicting, claimed, err)
		}
	}
	if still, err := d.GetRun(run.ID); err != nil || still.LaunchReceiptClaimedAt != nil {
		t.Fatalf("mismatched PR text claim consumed created disposition: %v", err)
	}
	first, claimed, err := d.ClaimLaunchReceiptWithPRText(repo.ID, "feature", "nonce-pr-text", "head", generation, intentDigest, "", false, PRTextDigest(text.Title, text.Body))
	if err != nil || !claimed || first == nil || first.ID != run.ID {
		t.Fatalf("matching PR text claim = %#v, claimed=%v, err=%v", first, claimed, err)
	}

	// Mismatched claimers already polling when the row is inserted must not
	// consume `created` for the caller whose text matches.
	const racers = 8
	mismatch := PRTextDigest(text.Title, "Other words.\n")
	start := make(chan struct{})
	errs := make(chan error, racers)
	for range racers {
		go func() {
			<-start
			for {
				got, claimed, err := d.ClaimLaunchReceiptWithPRText(repo.ID, "feature", "nonce-pr-text-race", "head", generation, intentDigest, "", false, mismatch)
				if err != nil || claimed {
					if err == nil {
						err = errors.New("mismatched racing claim consumed created")
					}
					errs <- err
					return
				}
				if got != nil {
					errs <- nil
					return
				}
			}
		}()
	}
	close(start)
	raced, err := d.InsertRunWithPRText(repo.ID, "feature", "head", "base", &intent, "nonce-pr-text-race", generation, intentDigest, "", false, nil, text)
	if err != nil {
		t.Fatal(err)
	}
	for range racers {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	if still, err := d.GetRun(raced.ID); err != nil || still.LaunchReceiptClaimedAt != nil {
		t.Fatalf("racing mismatched claim consumed created disposition: %v", err)
	}
	won, claimed, err := d.ClaimLaunchReceiptWithPRText(repo.ID, "feature", "nonce-pr-text-race", "head", generation, intentDigest, "", false, PRTextDigest(text.Title, text.Body))
	if err != nil || !claimed || won == nil || won.ID != raced.ID {
		t.Fatalf("matching claim after race = %#v, claimed=%v, err=%v", won, claimed, err)
	}
}

func TestPRTextDigestSeparatesTitleFromBody(t *testing.T) {
	if PRTextDigest("", "") != "" {
		t.Fatal("no supplied text must have no digest")
	}
	if PRTextDigest("a\n1:b", "") == PRTextDigest("a", "b") || PRTextDigest("ab", "") == PRTextDigest("a", "b") {
		t.Fatal("different title/body splits share a digest")
	}
}

func TestClaimLaunchReceiptAtomicallyReturnsCreatedOnce(t *testing.T) {
	d := openTestDB(t)
	repo, err := d.InsertRepo("/home/user/project", "git@github.com:user/project.git", "main")
	if err != nil {
		t.Fatal(err)
	}
	intent := RunIntent{Summary: "exact persisted intent", Source: RunIntentSourceAgent, Score: 1}
	const generation = "generation-race-001"
	const intentDigest = "race-intent-digest"
	run, err := d.InsertRunWithIntentAndLaunchNonce(repo.ID, "feature", "head", "base", &intent, "nonce-race", generation, intentDigest, "", false, nil)
	if err != nil {
		t.Fatal(err)
	}

	const callers = 16
	type result struct {
		runID   string
		claimed bool
		err     error
	}
	start := make(chan struct{})
	results := make(chan result, callers)
	for range callers {
		go func() {
			<-start
			claimedRun, claimed, err := d.ClaimLaunchReceipt(repo.ID, "feature", "nonce-race", "head", generation, intentDigest, "", false)
			runID := ""
			if claimedRun != nil {
				runID = claimedRun.ID
			}
			results <- result{runID: runID, claimed: claimed, err: err}
		}()
	}
	close(start)

	created := 0
	for range callers {
		got := <-results
		if got.err != nil {
			t.Fatal(got.err)
		}
		if got.runID != run.ID {
			t.Fatalf("claim run ID = %q, want %q", got.runID, run.ID)
		}
		if got.claimed {
			created++
		}
	}
	if created != 1 {
		t.Fatalf("created claims = %d, want 1", created)
	}
	stored, err := d.GetRun(run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.LaunchReceiptClaimedAt == nil {
		t.Fatal("created claim was not persisted")
	}
}

func TestRunCIReadinessStoresNoCIDeclaration(t *testing.T) {
	d := openTestDB(t)
	repo, _ := d.InsertRepo("/home/user/project", "git@github.com:user/project.git", "main")
	run, err := d.InsertRun(repo.ID, "feature", "abc123", "def456")
	if err != nil {
		t.Fatalf("insert run: %v", err)
	}

	if err := d.SetRunCIReadyWithReason(run.ID, true, true); err != nil {
		t.Fatalf("set declared no-CI readiness: %v", err)
	}
	got, err := d.GetRun(run.ID)
	if err != nil {
		t.Fatalf("get run: %v", err)
	}
	if got.CIReadyAt == nil || !got.CIReadyNoCI {
		t.Fatalf("declared no-CI readiness = at %v, no_ci %v", got.CIReadyAt, got.CIReadyNoCI)
	}

	if err := d.SetRunCIReadyWithReason(run.ID, true, false); err != nil {
		t.Fatalf("set all-green readiness: %v", err)
	}
	got, err = d.GetRun(run.ID)
	if err != nil {
		t.Fatalf("get run after all-green readiness: %v", err)
	}
	if got.CIReadyAt == nil || got.CIReadyNoCI {
		t.Fatalf("all-green readiness = at %v, no_ci %v", got.CIReadyAt, got.CIReadyNoCI)
	}

	if err := d.SetRunCIReady(run.ID, false); err != nil {
		t.Fatalf("clear readiness: %v", err)
	}
	got, err = d.GetRun(run.ID)
	if err != nil {
		t.Fatalf("get run after clear: %v", err)
	}
	if got.CIReadyAt != nil || got.CIReadyNoCI {
		t.Fatalf("cleared readiness = at %v, no_ci %v", got.CIReadyAt, got.CIReadyNoCI)
	}
}

func TestRunAwaitingAgentSetAndClear(t *testing.T) {
	d := openTestDB(t)
	repo, _ := d.InsertRepo("/home/user/project", "git@github.com:user/project.git", "main")
	run, err := d.InsertRun(repo.ID, "feature", "abc123", "def456")
	if err != nil {
		t.Fatalf("insert run: %v", err)
	}

	// A fresh run is not parked.
	if run.AwaitingAgentSince != nil {
		t.Fatalf("new run AwaitingAgentSince = %v, want nil", *run.AwaitingAgentSince)
	}

	// Entering a gate stamps the marker with a recent timestamp.
	before := now()
	if err := d.SetRunAwaitingAgent(run.ID); err != nil {
		t.Fatalf("set awaiting agent: %v", err)
	}
	got, err := d.GetRun(run.ID)
	if err != nil {
		t.Fatalf("get run: %v", err)
	}
	if got.AwaitingAgentSince == nil {
		t.Fatal("AwaitingAgentSince = nil after SetRunAwaitingAgent, want a timestamp")
	}
	if *got.AwaitingAgentSince < before {
		t.Errorf("AwaitingAgentSince = %d, want >= %d", *got.AwaitingAgentSince, before)
	}

	// Responding clears the marker.
	if err := d.ClearRunAwaitingAgent(run.ID); err != nil {
		t.Fatalf("clear awaiting agent: %v", err)
	}
	got, err = d.GetRun(run.ID)
	if err != nil {
		t.Fatalf("get run after clear: %v", err)
	}
	if got.AwaitingAgentSince != nil {
		t.Errorf("AwaitingAgentSince = %d after clear, want nil", *got.AwaitingAgentSince)
	}
}

func TestRecoverStaleRunsClearsAwaitingAgent(t *testing.T) {
	d := openTestDB(t)
	repo, _ := d.InsertRepo("/home/user/project", "git@github.com:user/project.git", "main")
	run, _ := d.InsertRun(repo.ID, "feature", "abc123", "def456")
	if err := d.UpdateRunStatus(run.ID, types.RunRunning); err != nil {
		t.Fatalf("set running: %v", err)
	}
	if err := d.SetRunAwaitingAgent(run.ID); err != nil {
		t.Fatalf("set awaiting agent: %v", err)
	}

	// Crash recovery must fail the run and drop the parked marker so a dead run
	// is never reported as still awaiting the agent.
	if _, err := d.RecoverStaleRuns("daemon restarted"); err != nil {
		t.Fatalf("recover stale runs: %v", err)
	}
	got, err := d.GetRun(run.ID)
	if err != nil {
		t.Fatalf("get run: %v", err)
	}
	if got.Status != types.RunFailed {
		t.Errorf("status = %q, want failed", got.Status)
	}
	if got.AwaitingAgentSince != nil {
		t.Errorf("AwaitingAgentSince = %d after recovery, want nil", *got.AwaitingAgentSince)
	}
}

func TestRecoverStaleRunsMarksCIMonitorInterrupted(t *testing.T) {
	d := openTestDB(t)
	repo, _ := d.InsertRepo("/home/user/project", "git@github.com:user/project.git", "main")
	run, _ := d.InsertRun(repo.ID, "feature", "abc", "def")
	if err := d.UpdateRunStatus(run.ID, types.RunRunning); err != nil {
		t.Fatalf("mark running: %v", err)
	}
	prURL := "https://github.com/user/project/pull/42"
	if err := d.UpdateRunPRURL(run.ID, prURL); err != nil {
		t.Fatalf("set pr url: %v", err)
	}
	ciStep, _ := d.InsertStepResult(run.ID, types.StepCI)
	if err := d.StartStep(ciStep.ID); err != nil {
		t.Fatalf("start ci step: %v", err)
	}
	if err := d.SetRunPushActive(run.ID, true); err != nil {
		t.Fatal(err)
	}

	count, err := d.RecoverStaleRuns("daemon crashed")
	if err != nil {
		t.Fatalf("recover stale runs: %v", err)
	}
	if count != 1 {
		t.Fatalf("recovered count = %d, want 1", count)
	}

	got, err := d.GetRun(run.ID)
	if err != nil {
		t.Fatalf("get run: %v", err)
	}
	if got.Status != types.RunCIMonitorInterrupted {
		t.Fatalf("run status = %q, want %q", got.Status, types.RunCIMonitorInterrupted)
	}
	if got.PushActive {
		t.Fatal("interrupted CI monitor still owns a push")
	}
	if got.Error == nil || *got.Error != types.RunCIMonitorInterruptedReason {
		t.Fatalf("run error = %v, want ci monitor interrupted message", got.Error)
	}
	if got.PRURL == nil || *got.PRURL != prURL {
		t.Fatalf("PR URL = %v, want %q", got.PRURL, prURL)
	}

	step, err := d.GetStepResult(ciStep.ID)
	if err != nil {
		t.Fatalf("get ci step: %v", err)
	}
	if step.Status != types.StepStatusSkipped {
		t.Fatalf("ci step status = %q, want %q", step.Status, types.StepStatusSkipped)
	}
}

func TestRecoverStaleRunsCIWithoutPRURLFallsBackToFailed(t *testing.T) {
	d := openTestDB(t)
	repo, _ := d.InsertRepo("/home/user/project", "git@github.com:user/project.git", "main")
	run, _ := d.InsertRun(repo.ID, "feature", "abc", "def")
	if err := d.UpdateRunStatus(run.ID, types.RunRunning); err != nil {
		t.Fatalf("mark running: %v", err)
	}
	ciStep, _ := d.InsertStepResult(run.ID, types.StepCI)
	if err := d.StartStep(ciStep.ID); err != nil {
		t.Fatalf("start ci step: %v", err)
	}

	count, err := d.RecoverStaleRuns("daemon crashed")
	if err != nil {
		t.Fatalf("recover stale runs: %v", err)
	}
	if count != 1 {
		t.Fatalf("recovered count = %d, want 1", count)
	}

	got, err := d.GetRun(run.ID)
	if err != nil {
		t.Fatalf("get run: %v", err)
	}
	if got.Status != types.RunFailed {
		t.Fatalf("run status = %q, want %q", got.Status, types.RunFailed)
	}
	if got.Error == nil || *got.Error != "daemon crashed" {
		t.Fatalf("run error = %v, want daemon crashed", got.Error)
	}

	step, err := d.GetStepResult(ciStep.ID)
	if err != nil {
		t.Fatalf("get ci step: %v", err)
	}
	if step.Status != types.StepStatusFailed {
		t.Fatalf("ci step status = %q, want %q", step.Status, types.StepStatusFailed)
	}
}

func TestRecoverStaleRunsMixedCIAndNonCI(t *testing.T) {
	d := openTestDB(t)
	repo, _ := d.InsertRepo("/home/user/project", "git@github.com:user/project.git", "main")

	ciRun, _ := d.InsertRun(repo.ID, "ci-feature", "abc", "def")
	if err := d.UpdateRunStatus(ciRun.ID, types.RunRunning); err != nil {
		t.Fatalf("mark ci run running: %v", err)
	}
	if err := d.UpdateRunPRURL(ciRun.ID, "https://github.com/user/project/pull/42"); err != nil {
		t.Fatalf("set pr url: %v", err)
	}
	ciStep, _ := d.InsertStepResult(ciRun.ID, types.StepCI)
	if err := d.StartStep(ciStep.ID); err != nil {
		t.Fatalf("start ci step: %v", err)
	}

	testRun, _ := d.InsertRun(repo.ID, "test-feature", "123", "456")
	if err := d.UpdateRunStatus(testRun.ID, types.RunRunning); err != nil {
		t.Fatalf("mark test run running: %v", err)
	}
	testStep, _ := d.InsertStepResult(testRun.ID, types.StepTest)
	if err := d.StartStep(testStep.ID); err != nil {
		t.Fatalf("start test step: %v", err)
	}

	count, err := d.RecoverStaleRuns("daemon crashed")
	if err != nil {
		t.Fatalf("recover stale runs: %v", err)
	}
	if count != 2 {
		t.Fatalf("recovered count = %d, want 2", count)
	}

	gotCI, _ := d.GetRun(ciRun.ID)
	if gotCI.Status != types.RunCIMonitorInterrupted {
		t.Fatalf("ci run status = %q, want %q", gotCI.Status, types.RunCIMonitorInterrupted)
	}
	gotTest, _ := d.GetRun(testRun.ID)
	if gotTest.Status != types.RunFailed {
		t.Fatalf("test run status = %q, want %q", gotTest.Status, types.RunFailed)
	}
	gotStep, _ := d.GetStepResult(testStep.ID)
	if gotStep.Status != types.StepStatusFailed {
		t.Fatalf("test step status = %q, want %q", gotStep.Status, types.StepStatusFailed)
	}
}

func TestRunGetNotFound(t *testing.T) {
	d := openTestDB(t)
	got, err := d.GetRun("nonexistent")
	if err != nil {
		t.Fatalf("get run: %v", err)
	}
	if got != nil {
		t.Fatal("expected nil for nonexistent run")
	}
}

func TestRunsByRepo(t *testing.T) {
	d := openTestDB(t)
	repo, _ := d.InsertRepo("/home/user/project", "git@github.com:user/project.git", "main")
	d.InsertRun(repo.ID, "feature-1", "aaa", "bbb")
	d.InsertRun(repo.ID, "feature-2", "ccc", "ddd")

	runs, err := d.GetRunsByRepo(repo.ID)
	if err != nil {
		t.Fatalf("get runs: %v", err)
	}
	if len(runs) != 2 {
		t.Fatalf("got %d runs, want 2", len(runs))
	}
	// newest first
	if runs[0].Branch != "feature-2" {
		t.Errorf("first run branch = %q, want feature-2", runs[0].Branch)
	}
}

func TestRunsByRepoHead(t *testing.T) {
	d := openTestDB(t)
	repo, _ := d.InsertRepo("/home/user/project", "git@github.com:user/project.git", "main")

	older, _ := d.InsertRun(repo.ID, "feature", "head-1", "base")
	d.InsertRun(repo.ID, "feature", "head-2", "base") // same branch, other head
	d.InsertRun(repo.ID, "other", "head-1", "base")   // same head, other branch
	newer, _ := d.InsertRun(repo.ID, "feature", "head-1", "base")

	runs, err := d.GetRunsByRepoHead(repo.ID, "feature", "head-1")
	if err != nil {
		t.Fatalf("get runs by repo head: %v", err)
	}
	if len(runs) != 2 {
		t.Fatalf("got %d runs for feature/head-1, want 2: %+v", len(runs), runs)
	}
	// newest first
	if runs[0].ID != newer.ID || runs[1].ID != older.ID {
		t.Errorf("runs = [%s %s], want [%s %s] (newest first)", runs[0].ID, runs[1].ID, newer.ID, older.ID)
	}

	none, err := d.GetRunsByRepoHead(repo.ID, "feature", "missing")
	if err != nil {
		t.Fatalf("get runs by repo head (missing): %v", err)
	}
	if len(none) != 0 {
		t.Errorf("got %d runs for unknown head, want 0", len(none))
	}
}

func TestActiveRun(t *testing.T) {
	d := openTestDB(t)
	repo, _ := d.InsertRepo("/home/user/project", "git@github.com:user/project.git", "main")

	// no active run initially
	active, err := d.GetActiveRun(repo.ID, "")
	if err != nil {
		t.Fatalf("get active run: %v", err)
	}
	if active != nil {
		t.Fatal("expected nil active run")
	}

	run, _ := d.InsertRun(repo.ID, "feature", "abc", "def")
	active, _ = d.GetActiveRun(repo.ID, "")
	if active == nil || active.ID != run.ID {
		t.Fatal("expected active run matching inserted run")
	}

	// after completing, no active run
	d.UpdateRunStatus(run.ID, types.RunCompleted)
	active, _ = d.GetActiveRun(repo.ID, "")
	if active != nil {
		t.Fatal("expected nil after completing run")
	}
}

func TestActiveRunStrictBranchMatch(t *testing.T) {
	d := openTestDB(t)
	repo, _ := d.InsertRepo("/home/user/branchpref", "git@github.com:user/branchpref.git", "main")

	// Create two active runs on different branches.
	runA, _ := d.InsertRun(repo.ID, "feature-a", "aaa", "000")
	runB, _ := d.InsertRun(repo.ID, "feature-b", "bbb", "000")

	// Without branch hint, newest (runB) wins.
	active, err := d.GetActiveRun(repo.ID, "")
	if err != nil {
		t.Fatalf("get active run: %v", err)
	}
	if active == nil || active.ID != runB.ID {
		t.Fatalf("expected newest run %q, got %v", runB.ID, active)
	}

	// With branch hint "feature-a", the matching run is returned.
	active, err = d.GetActiveRun(repo.ID, "feature-a")
	if err != nil {
		t.Fatalf("get active run with branch: %v", err)
	}
	if active == nil || active.ID != runA.ID {
		t.Fatalf("expected branch-matching run %q, got %q", runA.ID, active.ID)
	}

	// With branch hint "feature-b", runB is returned.
	active, err = d.GetActiveRun(repo.ID, "feature-b")
	if err != nil {
		t.Fatalf("get active run with branch: %v", err)
	}
	if active == nil || active.ID != runB.ID {
		t.Fatalf("expected branch-matching run %q, got %q", runB.ID, active.ID)
	}

	// With branch hint for a non-existent branch, return nil (strict match,
	// no fallback). This is what lets the setup wizard know a fresh run is
	// needed for the current branch.
	active, err = d.GetActiveRun(repo.ID, "feature-c")
	if err != nil {
		t.Fatalf("get active run with unknown branch: %v", err)
	}
	if active != nil {
		t.Fatalf("expected nil with no matching branch, got run %q on %q", active.ID, active.Branch)
	}
}

func TestActiveRunsAcrossRepos(t *testing.T) {
	d := openTestDB(t)
	repoA, _ := d.InsertRepo("/home/user/project-a", "git@github.com:user/project-a.git", "main")
	repoB, _ := d.InsertRepo("/home/user/project-b", "git@github.com:user/project-b.git", "main")

	pendingRun, _ := d.InsertRun(repoA.ID, "feature-a", "aaa", "000")
	runningRun, _ := d.InsertRun(repoB.ID, "feature-b", "bbb", "000")
	if err := d.UpdateRunStatus(runningRun.ID, types.RunRunning); err != nil {
		t.Fatalf("mark running: %v", err)
	}
	completedRun, _ := d.InsertRun(repoA.ID, "done", "ccc", "000")
	if err := d.UpdateRunStatus(completedRun.ID, types.RunCompleted); err != nil {
		t.Fatalf("mark completed: %v", err)
	}
	failedRun, _ := d.InsertRun(repoB.ID, "failed", "ddd", "000")
	if err := d.UpdateRunStatus(failedRun.ID, types.RunFailed); err != nil {
		t.Fatalf("mark failed: %v", err)
	}
	cancelledRun, _ := d.InsertRun(repoB.ID, "cancelled", "eee", "000")
	if err := d.UpdateRunStatus(cancelledRun.ID, types.RunCancelled); err != nil {
		t.Fatalf("mark cancelled: %v", err)
	}

	runs, err := d.GetActiveRuns()
	if err != nil {
		t.Fatalf("get active runs: %v", err)
	}
	if len(runs) != 2 {
		t.Fatalf("got %d active runs, want 2", len(runs))
	}

	got := map[string]types.RunStatus{}
	for _, run := range runs {
		got[run.ID] = run.Status
	}
	if got[pendingRun.ID] != types.RunPending {
		t.Fatalf("pending run missing from active runs: %#v", got)
	}
	if got[runningRun.ID] != types.RunRunning {
		t.Fatalf("running run missing from active runs: %#v", got)
	}
	if _, ok := got[completedRun.ID]; ok {
		t.Fatal("completed run should not be active")
	}
	if _, ok := got[failedRun.ID]; ok {
		t.Fatal("failed run should not be active")
	}
	if _, ok := got[cancelledRun.ID]; ok {
		t.Fatal("cancelled run should not be active")
	}
}

func TestUpdateRunStatus(t *testing.T) {
	d := openTestDB(t)
	repo, _ := d.InsertRepo("/home/user/project", "git@github.com:user/project.git", "main")
	run, _ := d.InsertRun(repo.ID, "feature", "abc", "def")

	if err := d.UpdateRunStatus(run.ID, types.RunRunning); err != nil {
		t.Fatalf("update status: %v", err)
	}
	got, _ := d.GetRun(run.ID)
	if got.Status != types.RunRunning {
		t.Errorf("status = %q, want %q", got.Status, types.RunRunning)
	}
}

func TestVerifiedHeadAndTerminalStatusPersistAtomically(t *testing.T) {
	d := openTestDB(t)
	repo, err := d.InsertRepo("/tmp/atomic-head", "https://github.com/test/atomic-head", "main")
	if err != nil {
		t.Fatal(err)
	}
	run, err := d.InsertRun(repo.ID, "feature", "submitted", "base")
	if err != nil {
		t.Fatal(err)
	}
	if err := d.UpdateRunStatus(run.ID, types.RunRunning); err != nil {
		t.Fatal(err)
	}
	if _, err := d.sql.Exec(`CREATE TRIGGER reject_verified_terminal
		BEFORE UPDATE OF terminal_head_verified_at ON runs
		WHEN NEW.terminal_head_verified_at IS NOT NULL
		BEGIN
			SELECT RAISE(FAIL, 'injected verified terminal failure');
		END`); err != nil {
		t.Fatal(err)
	}
	if err := d.UpdateRunErrorStatusWithVerifiedHead(run.ID, "cancelled", types.RunCancelled, "pipeline-head"); err == nil {
		t.Fatal("verified terminal update unexpectedly succeeded")
	}
	got, err := d.GetRun(run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != types.RunRunning || got.HeadSHA != "submitted" || got.TerminalHeadVerifiedAt != nil {
		t.Fatalf("failed atomic update changed run = status %s head %s verified %#v", got.Status, got.HeadSHA, got.TerminalHeadVerifiedAt)
	}
}

func TestVerifyTerminalRunHeadRewriteUsesRecordedReviewCAS(t *testing.T) {
	d := openTestDB(t)
	repo, err := d.InsertRepo("/tmp/terminal-rewrite-cas", "https://example.com/terminal-rewrite-cas", "main")
	if err != nil {
		t.Fatal(err)
	}
	run, err := d.InsertRun(repo.ID, "feature", "submitted", "base")
	if err != nil {
		t.Fatal(err)
	}
	if err := d.UpdateRunHeadSHA(run.ID, "recorded"); err != nil {
		t.Fatal(err)
	}
	if err := d.UpdateRunReviewApprovedHeadSHA(run.ID, "other"); err != nil {
		t.Fatal(err)
	}
	if err := d.UpdateRunStatus(run.ID, types.RunFailed); err != nil {
		t.Fatal(err)
	}
	if updated, err := d.VerifyTerminalRunHeadRewrite(run.ID, types.RunFailed, "recorded", "live"); err != nil || updated {
		t.Fatalf("mismatched review CAS = %t, %v", updated, err)
	}
	got, err := d.GetRun(run.ID)
	if err != nil || got.HeadSHA != "recorded" || got.TerminalHeadVerifiedAt != nil {
		t.Fatalf("failed CAS changed run = %#v, %v", got, err)
	}
	if err := d.UpdateRunReviewApprovedHeadSHA(run.ID, "recorded"); err != nil {
		t.Fatal(err)
	}
	if updated, err := d.VerifyTerminalRunHeadRewrite(run.ID, types.RunFailed, "recorded", "live"); err != nil || !updated {
		t.Fatalf("matching review CAS = %t, %v", updated, err)
	}
	got, err = d.GetRun(run.ID)
	if err != nil || got.HeadSHA != "live" || got.TerminalHeadVerifiedAt == nil {
		t.Fatalf("successful CAS did not verify live head = %#v, %v", got, err)
	}
}

func TestVerifyTerminalRunRecordedHeadIsACompareAndSwap(t *testing.T) {
	d := openTestDB(t)
	repo, err := d.InsertRepo("/tmp/terminal-recorded-cas", "https://example.com/terminal-recorded-cas", "main")
	if err != nil {
		t.Fatal(err)
	}
	run, err := d.InsertRun(repo.ID, "feature", "submitted", "base")
	if err != nil {
		t.Fatal(err)
	}
	if err := d.UpdateRunHeadSHA(run.ID, "recorded"); err != nil {
		t.Fatal(err)
	}
	if err := d.UpdateRunReviewApprovedHeadSHA(run.ID, "reviewed"); err != nil {
		t.Fatal(err)
	}
	if err := d.UpdateRunStatus(run.ID, types.RunFailed); err != nil {
		t.Fatal(err)
	}
	for name, args := range map[string][3]any{
		"status":    {types.RunCancelled, "recorded", "reviewed"},
		"head":      {types.RunFailed, "other", "reviewed"},
		"authority": {types.RunFailed, "recorded", "other"},
	} {
		if updated, err := d.VerifyTerminalRunRecordedHead(run.ID, args[0].(types.RunStatus), args[1].(string), args[2].(string)); err != nil || updated {
			t.Fatalf("%s mismatch CAS = %t, %v", name, updated, err)
		}
	}
	got, err := d.GetRun(run.ID)
	if err != nil || got.HeadSHA != "recorded" || got.TerminalHeadVerifiedAt != nil {
		t.Fatalf("failed CAS changed run = %#v, %v", got, err)
	}
	if updated, err := d.VerifyTerminalRunRecordedHead(run.ID, types.RunFailed, "recorded", "reviewed"); err != nil || !updated {
		t.Fatalf("matching CAS = %t, %v", updated, err)
	}
	got, err = d.GetRun(run.ID)
	if err != nil || got.HeadSHA != "recorded" || got.TerminalHeadVerifiedAt == nil || got.Status != types.RunFailed {
		t.Fatalf("successful CAS did not verify the recorded head in place = %#v, %v", got, err)
	}
	if updated, err := d.VerifyTerminalRunRecordedHead(run.ID, types.RunFailed, "recorded", "reviewed"); err != nil || updated {
		t.Fatalf("already-verified CAS = %t, %v", updated, err)
	}

	// A run whose custody was already returned is never re-stamped, even when
	// every other predicate matches.
	returned, err := d.InsertRun(repo.ID, "feature-returned", "submitted", "base")
	if err != nil {
		t.Fatal(err)
	}
	if err := d.UpdateRunHeadSHA(returned.ID, "recorded"); err != nil {
		t.Fatal(err)
	}
	if err := d.UpdateRunReviewApprovedHeadSHA(returned.ID, "reviewed"); err != nil {
		t.Fatal(err)
	}
	if err := d.UpdateRunStatus(returned.ID, types.RunFailed); err != nil {
		t.Fatal(err)
	}
	if err := d.SetRunCustodyReturned(returned.ID); err != nil {
		t.Fatal(err)
	}
	if updated, err := d.VerifyTerminalRunRecordedHead(returned.ID, types.RunFailed, "recorded", "reviewed"); err != nil || updated {
		t.Fatalf("custody-returned CAS = %t, %v", updated, err)
	}
	got, err = d.GetRun(returned.ID)
	if err != nil || got.TerminalHeadVerifiedAt != nil || got.CustodyReturnedAt == nil {
		t.Fatalf("custody-returned CAS changed run = %#v, %v", got, err)
	}
}

func TestRunPushBindingIsForwardOnlyAndLegacyRowsStayNullable(t *testing.T) {
	d := openTestDB(t)
	repo, _ := d.InsertRepo("/tmp/repo-sync-binding", "https://example.com/repo.git", "main")
	run, err := d.InsertRun(repo.ID, "feature", "submitted", "base")
	if err != nil {
		t.Fatal(err)
	}
	if run.SubmittedHeadSHA == nil || *run.SubmittedHeadSHA != "submitted" || run.LastPushedSHA != nil {
		t.Fatalf("new run provenance = %#v", run)
	}
	binding := PushBinding{HeadSHA: "pushed-1", TargetKind: "fork", TargetFingerprint: "digest-only", Ref: "refs/heads/feature"}
	if err := d.UpdateRunPushBinding(run.ID, binding); err != nil {
		t.Fatal(err)
	}
	if err := d.UpdateRunPushBinding(run.ID, PushBinding{HeadSHA: "pushed-2", TargetKind: "fork", TargetFingerprint: "digest-only", Ref: "refs/heads/feature"}); err != nil {
		t.Fatal(err)
	}
	got, _ := d.GetRun(run.ID)
	if got.LastPushedSHA == nil || *got.LastPushedSHA != "pushed-2" || got.PushGeneration == nil || *got.PushGeneration != 2 {
		t.Fatalf("push binding = %#v", got)
	}
	if got.PushTargetFingerprint == nil || *got.PushTargetFingerprint != "digest-only" {
		t.Fatalf("target fingerprint = %#v", got.PushTargetFingerprint)
	}
	if got.SubmittedHeadSHA == nil || *got.SubmittedHeadSHA != "submitted" {
		t.Fatalf("submitted head was mutated: %#v", got.SubmittedHeadSHA)
	}
}

func TestUpdateRunPublicationIsAtomic(t *testing.T) {
	d := openTestDB(t)
	repo, _ := d.InsertRepo("/tmp/repo-publication", "https://example.com/repo.git", "main")
	run, err := d.InsertRun(repo.ID, "feature", "submitted", "base")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.sql.Exec(`CREATE TRIGGER reject_publication_head
		BEFORE UPDATE OF head_sha ON runs
		WHEN NEW.head_sha = 'repair'
		BEGIN
			SELECT RAISE(FAIL, 'injected publication failure');
		END`); err != nil {
		t.Fatal(err)
	}
	binding := PushBinding{HeadSHA: "repair", TargetKind: "upstream", TargetFingerprint: "digest", Ref: "refs/heads/feature"}
	if err := d.UpdateRunPublication(run.ID, binding); err == nil {
		t.Fatal("publication unexpectedly succeeded")
	}
	got, err := d.GetRun(run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.HeadSHA != "submitted" || got.LastPushedSHA != nil || got.PushGeneration != nil {
		t.Fatalf("failed publication partially changed run: %#v", got)
	}
	if _, err := d.sql.Exec(`DROP TRIGGER reject_publication_head`); err != nil {
		t.Fatal(err)
	}
	if err := d.UpdateRunPublication(run.ID, binding); err != nil {
		t.Fatal(err)
	}
	got, err = d.GetRun(run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.HeadSHA != "repair" || got.LastPushedSHA == nil || *got.LastPushedSHA != "repair" || got.PushGeneration == nil || *got.PushGeneration != 1 {
		t.Fatalf("publication was not recorded together: %#v", got)
	}
}

func TestUpdateRunPRURL(t *testing.T) {
	d := openTestDB(t)
	repo, _ := d.InsertRepo("/home/user/project", "git@github.com:user/project.git", "main")
	run, _ := d.InsertRun(repo.ID, "feature", "abc", "def")

	prURL := "https://github.com/user/project/pull/1"
	if err := d.UpdateRunPRURL(run.ID, prURL); err != nil {
		t.Fatalf("update pr url: %v", err)
	}
	got, _ := d.GetRun(run.ID)
	if got.PRURL == nil || *got.PRURL != prURL {
		t.Errorf("pr url = %v, want %q", got.PRURL, prURL)
	}
}

func TestUpdateRunPRStateFinalizesActiveTerminalOutcomes(t *testing.T) {
	for _, state := range []string{"merged", "closed"} {
		t.Run(state, func(t *testing.T) {
			d := openTestDB(t)
			repo, _ := d.InsertRepo("/home/user/pr-terminal-"+state, "git@github.com:user/project.git", "main")
			run, _ := d.InsertRun(repo.ID, "feature", "abc", "def")
			if err := d.UpdateRunStatus(run.ID, types.RunRunning); err != nil {
				t.Fatal(err)
			}
			if err := d.SetRunAwaitingAgent(run.ID); err != nil {
				t.Fatal(err)
			}
			if err := d.SetRunPushActive(run.ID, true); err != nil {
				t.Fatal(err)
			}
			ci, _ := d.InsertStepResult(run.ID, types.StepCI)
			if err := d.StartStep(ci.ID); err != nil {
				t.Fatal(err)
			}

			if err := d.UpdateRunPRState(run.ID, state); err != nil {
				t.Fatal(err)
			}

			got, _ := d.GetRun(run.ID)
			if got.Status != types.RunCompleted || got.PRState == nil || *got.PRState != state {
				t.Fatalf("terminal PR run = status %s pr_state %v, want completed/%s", got.Status, got.PRState, state)
			}
			if got.AwaitingAgentSince != nil || got.PushActive {
				t.Fatalf("terminal PR run retained active markers: awaiting=%v push_active=%t", got.AwaitingAgentSince, got.PushActive)
			}
			parkedMS := got.ParkedMS
			if err := d.CompleteRunAwaitingAgent(run.ID, 1234); err != nil {
				t.Fatal(err)
			}
			got, _ = d.GetRun(run.ID)
			if got.ParkedMS != parkedMS {
				t.Fatalf("duplicate gate completion changed parked_ms from %d to %d", parkedMS, got.ParkedMS)
			}
			gotCI, _ := d.GetStepResult(ci.ID)
			if gotCI.Status != types.StepStatusCompleted {
				t.Fatalf("CI status = %s, want completed", gotCI.Status)
			}
			active, err := d.GetActiveRuns()
			if err != nil {
				t.Fatal(err)
			}
			if len(active) != 0 {
				t.Fatalf("terminal PR remains active: %+v", active)
			}
		})
	}
}

func TestUpdateRunPRStateKeepsOpenRunActive(t *testing.T) {
	d := openTestDB(t)
	repo, _ := d.InsertRepo("/home/user/pr-open", "git@github.com:user/project.git", "main")
	run, _ := d.InsertRun(repo.ID, "feature", "abc", "def")
	if err := d.UpdateRunStatus(run.ID, types.RunRunning); err != nil {
		t.Fatal(err)
	}
	if err := d.UpdateRunPRState(run.ID, "open"); err != nil {
		t.Fatal(err)
	}
	got, _ := d.GetRun(run.ID)
	if got.Status != types.RunRunning || got.PRState == nil || *got.PRState != "open" {
		t.Fatalf("open PR run = status %s pr_state %v, want running/open", got.Status, got.PRState)
	}
}

func TestUpdateRunPRStateIgnoresDuplicateAndDelayedRegressions(t *testing.T) {
	d := openTestDB(t)
	repo, _ := d.InsertRepo("/home/user/pr-notifications", "git@github.com:user/project.git", "main")
	run, _ := d.InsertRun(repo.ID, "feature", "abc", "def")
	if err := d.UpdateRunStatus(run.ID, types.RunRunning); err != nil {
		t.Fatal(err)
	}
	for _, state := range []string{"merged", "merged", "open", "closed"} {
		if err := d.UpdateRunPRState(run.ID, state); err != nil {
			t.Fatal(err)
		}
	}
	if err := d.UpdateRunPRURL(run.ID, "https://github.com/user/project/pull/1"); err != nil {
		t.Fatal(err)
	}
	got, _ := d.GetRun(run.ID)
	if got.Status != types.RunCompleted || got.PRState == nil || *got.PRState != "merged" {
		t.Fatalf("duplicate/delayed PR observations regressed run: status=%s pr_state=%v", got.Status, got.PRState)
	}
	active, _ := d.GetActiveRuns()
	if len(active) != 0 {
		t.Fatalf("duplicate/delayed PR observations reactivated run: %+v", active)
	}
}

func TestUpdateRunPRStateDoesNotRewriteAlreadyTerminalStatus(t *testing.T) {
	for _, status := range []types.RunStatus{types.RunCompleted, types.RunFailed, types.RunCancelled} {
		t.Run(string(status), func(t *testing.T) {
			d := openTestDB(t)
			repo, _ := d.InsertRepo("/home/user/pr-idempotent-"+string(status), "git@github.com:user/project.git", "main")
			run, _ := d.InsertRun(repo.ID, "feature", "abc", "def")
			if err := d.UpdateRunErrorStatus(run.ID, "original terminal outcome", status); err != nil {
				t.Fatal(err)
			}
			if err := d.UpdateRunPRState(run.ID, "closed"); err != nil {
				t.Fatal(err)
			}
			got, _ := d.GetRun(run.ID)
			if got.Status != status {
				t.Fatalf("status = %s, want preserved %s", got.Status, status)
			}
			if got.Error == nil || *got.Error != "original terminal outcome" {
				t.Fatalf("terminal error changed: %v", got.Error)
			}
		})
	}
}

func TestReconcileTerminalPRRunsFinalizesLegacyActiveRows(t *testing.T) {
	for _, state := range []string{"merged", "closed"} {
		t.Run(state, func(t *testing.T) {
			d := openTestDB(t)
			repo, _ := d.InsertRepo("/home/user/pr-recovery-"+state, "git@github.com:user/project.git", "main")
			run, _ := d.InsertRun(repo.ID, "feature", "abc", "def")
			if err := d.UpdateRunStatus(run.ID, types.RunRunning); err != nil {
				t.Fatal(err)
			}
			ci, _ := d.InsertStepResult(run.ID, types.StepCI)
			if err := d.StartStep(ci.ID); err != nil {
				t.Fatal(err)
			}
			if err := d.SetRunAwaitingAgent(run.ID); err != nil {
				t.Fatal(err)
			}
			// Simulate a row written by an older daemon after it observed a terminal
			// PR but before its separate run-status finalization write.
			if _, err := d.sql.Exec(`UPDATE runs SET pr_state = ? WHERE id = ?`, state, run.ID); err != nil {
				t.Fatal(err)
			}

			count, err := d.ReconcileTerminalPRRuns()
			if err != nil {
				t.Fatal(err)
			}
			if count != 1 {
				t.Fatalf("reconciled count = %d, want 1", count)
			}
			got, _ := d.GetRun(run.ID)
			if got.Status != types.RunCompleted || got.AwaitingAgentSince != nil {
				t.Fatalf("reconciled run = status %s awaiting %v", got.Status, got.AwaitingAgentSince)
			}
			gotCI, _ := d.GetStepResult(ci.ID)
			if gotCI.Status != types.StepStatusCompleted {
				t.Fatalf("reconciled CI status = %s, want completed", gotCI.Status)
			}
			count, err = d.ReconcileTerminalPRRuns()
			if err != nil || count != 0 {
				t.Fatalf("idempotent reconciliation = count %d err %v, want 0/nil", count, err)
			}
		})
	}
}

func TestUpdateRunReviewApprovedHeadSHAReplacesAuthority(t *testing.T) {
	d := openTestDB(t)
	repo, _ := d.InsertRepo("/home/user/project", "git@github.com:user/project.git", "main")
	run, _ := d.InsertRun(repo.ID, "feature", "mutable", "base")
	if run.ReviewApprovedHeadSHA != nil {
		t.Fatalf("new run inferred review authority: %#v", run.ReviewApprovedHeadSHA)
	}
	if err := d.UpdateRunReviewApprovedHeadSHA(run.ID, "reviewed-1"); err != nil {
		t.Fatal(err)
	}
	if err := d.UpdateRunReviewApprovedHeadSHA(run.ID, "reviewed-2"); err != nil {
		t.Fatal(err)
	}
	got, err := d.GetRun(run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.ReviewApprovedHeadSHA == nil || *got.ReviewApprovedHeadSHA != "reviewed-2" {
		t.Fatalf("review-approved head = %#v, want reviewed-2", got.ReviewApprovedHeadSHA)
	}
	if got.HeadSHA != "mutable" {
		t.Fatalf("review authority update mutated run head to %s", got.HeadSHA)
	}
}

func TestUpdateRunHeadSHA(t *testing.T) {
	d := openTestDB(t)
	repo, _ := d.InsertRepo("/home/user/project", "git@github.com:user/project.git", "main")
	run, _ := d.InsertRun(repo.ID, "feature", "abc", "def")
	if err := d.UpdateRunReviewApprovedHeadSHA(run.ID, "abc"); err != nil {
		t.Fatal(err)
	}

	if err := d.UpdateRunHeadSHA(run.ID, "xyz"); err != nil {
		t.Fatalf("update head sha: %v", err)
	}
	got, _ := d.GetRun(run.ID)
	if got.HeadSHA != "xyz" {
		t.Errorf("head sha = %q, want %q", got.HeadSHA, "xyz")
	}
	if got.ReviewApprovedHeadSHA == nil || *got.ReviewApprovedHeadSHA != "abc" {
		t.Fatalf("ordinary head update cleared review authority: %#v", got.ReviewApprovedHeadSHA)
	}
}

func TestUpdateRunHeadSHAForRevalidationClearsReviewAuthority(t *testing.T) {
	d := openTestDB(t)
	repo, _ := d.InsertRepo("/home/user/project", "git@github.com:user/project.git", "main")
	run, _ := d.InsertRun(repo.ID, "feature", "abc", "def")
	if err := d.UpdateRunReviewApprovedHeadSHA(run.ID, "abc"); err != nil {
		t.Fatal(err)
	}

	if err := d.UpdateRunHeadSHAForRevalidation(run.ID, "xyz"); err != nil {
		t.Fatal(err)
	}
	got, _ := d.GetRun(run.ID)
	if got.HeadSHA != "xyz" || got.ReviewApprovedHeadSHA != nil {
		t.Fatalf("revalidation head update = %#v, want head xyz without review authority", got)
	}
}

func TestUpdateRunError(t *testing.T) {
	d := openTestDB(t)
	repo, _ := d.InsertRepo("/home/user/project", "git@github.com:user/project.git", "main")
	run, _ := d.InsertRun(repo.ID, "feature", "abc", "def")

	if err := d.UpdateRunError(run.ID, "something broke"); err != nil {
		t.Fatalf("update error: %v", err)
	}
	got, _ := d.GetRun(run.ID)
	if got.Error == nil || *got.Error != "something broke" {
		t.Errorf("error = %v, want %q", got.Error, "something broke")
	}
	if got.Status != types.RunFailed {
		t.Errorf("status = %q, want %q", got.Status, types.RunFailed)
	}
}

func TestCascadeDeleteRepo(t *testing.T) {
	d := openTestDB(t)
	repo, _ := d.InsertRepo("/home/user/project", "git@github.com:user/project.git", "main")
	run, _ := d.InsertRun(repo.ID, "feature", "abc", "def")
	step, _ := d.InsertStepResult(run.ID, types.StepReview)

	if err := d.DeleteRepo(repo.ID); err != nil {
		t.Fatalf("delete repo: %v", err)
	}
	gotRun, _ := d.GetRun(run.ID)
	if gotRun != nil {
		t.Fatal("expected run to be cascade deleted")
	}
	gotStep, _ := d.GetStepResult(step.ID)
	if gotStep != nil {
		t.Fatal("expected step to be cascade deleted")
	}
}

func TestRecoverStaleRunsMarksRunsFailed(t *testing.T) {
	d := openTestDB(t)
	repo, _ := d.InsertRepo("/home/user/project", "git@github.com:user/project.git", "main")

	// Create runs in various statuses.
	pendingRun, _ := d.InsertRun(repo.ID, "feat-a", "aaa", "bbb")
	runningRun, _ := d.InsertRun(repo.ID, "feat-b", "ccc", "ddd")
	d.UpdateRunStatus(runningRun.ID, types.RunRunning)
	completedRun, _ := d.InsertRun(repo.ID, "feat-c", "eee", "fff")
	d.UpdateRunStatus(completedRun.ID, types.RunCompleted)

	count, err := d.RecoverStaleRuns("daemon crashed")
	if err != nil {
		t.Fatalf("recover stale runs: %v", err)
	}
	if count != 2 {
		t.Errorf("recovered count = %d, want 2", count)
	}

	// Pending and running should be failed.
	got, _ := d.GetRun(pendingRun.ID)
	if got.Status != types.RunFailed {
		t.Errorf("pending run status = %q, want %q", got.Status, types.RunFailed)
	}
	if got.Error == nil || *got.Error != "daemon crashed" {
		t.Errorf("pending run error = %v, want %q", got.Error, "daemon crashed")
	}

	got, _ = d.GetRun(runningRun.ID)
	if got.Status != types.RunFailed {
		t.Errorf("running run status = %q, want %q", got.Status, types.RunFailed)
	}

	// Completed should be untouched.
	got, _ = d.GetRun(completedRun.ID)
	if got.Status != types.RunCompleted {
		t.Errorf("completed run status = %q, want %q", got.Status, types.RunCompleted)
	}
}

func TestRecoverStaleRunsExceptPreservesOnlyValidatedRuns(t *testing.T) {
	d := openTestDB(t)
	repo, _ := d.InsertRepo("/home/user/recovery-project", "git@github.com:user/recovery-project.git", "main")
	preserved, _ := d.InsertRun(repo.ID, "feat-a", "aaa", "bbb")
	stale, _ := d.InsertRun(repo.ID, "feat-b", "ccc", "ddd")
	if err := d.UpdateRunStatus(preserved.ID, types.RunRunning); err != nil {
		t.Fatal(err)
	}
	if err := d.UpdateRunStatus(stale.ID, types.RunRunning); err != nil {
		t.Fatal(err)
	}
	preservedStep, _ := d.InsertStepResult(preserved.ID, types.StepReview)
	staleStep, _ := d.InsertStepResult(stale.ID, types.StepReview)
	if err := d.StartStep(preservedStep.ID); err != nil {
		t.Fatal(err)
	}
	if err := d.StartStep(staleStep.ID); err != nil {
		t.Fatal(err)
	}

	count, err := d.RecoverStaleRunsExcept("daemon crashed", map[string]struct{}{preserved.ID: {}})
	if err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("recovered count = %d, want 1", count)
	}
	gotPreserved, _ := d.GetRun(preserved.ID)
	gotStale, _ := d.GetRun(stale.ID)
	if gotPreserved.Status != types.RunRunning || gotStale.Status != types.RunFailed {
		t.Fatalf("run statuses = preserved %s stale %s, want running and failed", gotPreserved.Status, gotStale.Status)
	}
	gotPreservedStep, _ := d.GetStepResult(preservedStep.ID)
	gotStaleStep, _ := d.GetStepResult(staleStep.ID)
	if gotPreservedStep.Status != types.StepStatusRunning || gotStaleStep.Status != types.StepStatusFailed {
		t.Fatalf("step statuses = preserved %s stale %s, want running and failed", gotPreservedStep.Status, gotStaleStep.Status)
	}
}

// A run-specific error replaces the generic one only on the run it names, and
// never on a CI monitor that recovery records as interrupted, not failed.
func TestRecoverStaleRunsWithErrorsNamesOnlyFailedRuns(t *testing.T) {
	d := openTestDB(t)
	repo, err := d.InsertRepo("/home/user/recovery-errors", "git@github.com:user/recovery-errors.git", "main")
	if err != nil {
		t.Fatal(err)
	}
	insert := func(branch string, step types.StepName) (string, string) {
		t.Helper()
		run, err := d.InsertRun(repo.ID, branch, "aaa", "bbb")
		if err != nil {
			t.Fatal(err)
		}
		if err := d.UpdateRunStatus(run.ID, types.RunRunning); err != nil {
			t.Fatal(err)
		}
		result, err := d.InsertStepResult(run.ID, step)
		if err != nil {
			t.Fatal(err)
		}
		if err := d.StartStep(result.ID); err != nil {
			t.Fatal(err)
		}
		return run.ID, result.ID
	}
	named, namedStep := insert("feat-named", types.StepReview)
	other, otherStep := insert("feat-other", types.StepReview)
	ci, ciStep := insert("feat-ci", types.StepCI)
	if err := d.UpdateRunPRURL(ci, "https://github.com/user/recovery-errors/pull/1"); err != nil {
		t.Fatal(err)
	}

	const generic, specific = "daemon crashed", "fetch failed"
	count, err := d.RecoverStaleRunsWithErrors(generic, nil, map[string]string{named: specific, ci: specific})
	if err != nil {
		t.Fatal(err)
	}
	if count != 3 {
		t.Fatalf("recovered count = %d, want 3", count)
	}
	for _, want := range []struct {
		runID, stepID string
		status        types.RunStatus
		stepStatus    types.StepStatus
		err           string
	}{
		{named, namedStep, types.RunFailed, types.StepStatusFailed, specific},
		{other, otherStep, types.RunFailed, types.StepStatusFailed, generic},
		{ci, ciStep, types.RunCIMonitorInterrupted, types.StepStatusSkipped, types.RunCIMonitorInterruptedReason},
	} {
		run, err := d.GetRun(want.runID)
		if err != nil {
			t.Fatal(err)
		}
		step, err := d.GetStepResult(want.stepID)
		if err != nil {
			t.Fatal(err)
		}
		if run.Error == nil || step.Error == nil {
			t.Fatalf("%s: run error %v, step error %v, want both set", run.Branch, run.Error, step.Error)
		}
		if run.Status != want.status || *run.Error != want.err {
			t.Errorf("%s: run = %s %q, want %s %q", run.Branch, run.Status, *run.Error, want.status, want.err)
		}
		if step.Status != want.stepStatus || *step.Error != want.err {
			t.Errorf("%s: step = %s %q, want %s %q", run.Branch, step.Status, *step.Error, want.stepStatus, want.err)
		}
	}
}

func TestRecoverStaleRunsMarksStepsFailed(t *testing.T) {
	d := openTestDB(t)
	repo, _ := d.InsertRepo("/home/user/project2", "git@github.com:user/project2.git", "main")
	run, _ := d.InsertRun(repo.ID, "feature", "abc", "def")

	// Create steps in various statuses.
	runningStep, _ := d.InsertStepResult(run.ID, types.StepReview)
	d.StartStep(runningStep.ID)
	awaitingStep, _ := d.InsertStepResult(run.ID, types.StepTest)
	d.UpdateStepStatus(awaitingStep.ID, types.StepStatusAwaitingApproval)
	fixingStep, _ := d.InsertStepResult(run.ID, types.StepLint)
	d.UpdateStepStatus(fixingStep.ID, types.StepStatusFixing)
	completedStep, _ := d.InsertStepResult(run.ID, types.StepPush)
	d.CompleteStep(completedStep.ID, 0, 100, "/tmp/log")
	pendingStep, _ := d.InsertStepResult(run.ID, types.StepPR)

	_, err := d.RecoverStaleRuns("daemon crashed")
	if err != nil {
		t.Fatalf("recover stale runs: %v", err)
	}

	// Running, awaiting_approval, fixing should be failed.
	for _, tc := range []struct {
		id   string
		name string
		want types.StepStatus
	}{
		{runningStep.ID, "running", types.StepStatusFailed},
		{awaitingStep.ID, "awaiting", types.StepStatusFailed},
		{fixingStep.ID, "fixing", types.StepStatusFailed},
		{completedStep.ID, "completed", types.StepStatusCompleted},
		{pendingStep.ID, "pending", types.StepStatusPending},
	} {
		got, _ := d.GetStepResult(tc.id)
		if got.Status != tc.want {
			t.Errorf("step %s: status = %q, want %q", tc.name, got.Status, tc.want)
		}
	}
}

func TestRecoverStaleRunsNoStaleRuns(t *testing.T) {
	d := openTestDB(t)
	repo, _ := d.InsertRepo("/home/user/project3", "git@github.com:user/project3.git", "main")

	// Only completed runs.
	run, _ := d.InsertRun(repo.ID, "feat", "abc", "def")
	d.UpdateRunStatus(run.ID, types.RunCompleted)

	count, err := d.RecoverStaleRuns("daemon crashed")
	if err != nil {
		t.Fatalf("recover: %v", err)
	}
	if count != 0 {
		t.Errorf("recovered count = %d, want 0", count)
	}
}

func TestSetRunsCustodyReturnedIsAtomic(t *testing.T) {
	d := openTestDB(t)
	repo, _ := d.InsertRepo("/home/user/stacked-custody", "git@github.com:user/stacked-custody.git", "main")
	first, _ := d.InsertRun(repo.ID, "feat", "abc", "def")
	second, _ := d.InsertRun(repo.ID, "feat", "ghi", "def")
	_, err := d.sql.Exec(`CREATE TEMP TRIGGER fail_second_custody_stamp BEFORE UPDATE OF custody_returned_at ON runs WHEN OLD.id = '` + second.ID + `' BEGIN SELECT RAISE(ABORT, 'blocked'); END`)
	if err != nil {
		t.Fatal(err)
	}

	if err := d.SetRunsCustodyReturned([]string{first.ID, second.ID}); err == nil {
		t.Fatal("stacked custody stamp succeeded")
	}
	for _, id := range []string{first.ID, second.ID} {
		run, err := d.GetRun(id)
		if err != nil || run == nil || run.CustodyReturnedAt != nil {
			t.Fatalf("run %s custody = %#v, %v", id, run, err)
		}
	}
}

func TestSetRunCustodyReturnedStampsOnceAndSurvivesStatusUpdates(t *testing.T) {
	d := openTestDB(t)
	repo, _ := d.InsertRepo("/home/user/custody", "git@github.com:user/custody.git", "main")
	run, _ := d.InsertRun(repo.ID, "feat", "abc", "def")

	got, err := d.GetRun(run.ID)
	if err != nil || got.CustodyReturnedAt != nil {
		t.Fatalf("fresh run custody = %#v, err %v", got.CustodyReturnedAt, err)
	}

	if err := d.SetRunCustodyReturned(run.ID); err != nil {
		t.Fatalf("set custody returned: %v", err)
	}
	got, _ = d.GetRun(run.ID)
	if got.CustodyReturnedAt == nil {
		t.Fatal("custody stamp missing after set")
	}
	first := *got.CustodyReturnedAt

	// Re-stamping is idempotent: the original recovery moment is preserved.
	if err := d.SetRunCustodyReturned(run.ID); err != nil {
		t.Fatalf("re-stamp: %v", err)
	}
	if err := d.UpdateRunStatus(run.ID, types.RunCancelled); err != nil {
		t.Fatalf("status update: %v", err)
	}
	got, _ = d.GetRun(run.ID)
	if got.CustodyReturnedAt == nil || *got.CustodyReturnedAt != first {
		t.Fatalf("custody stamp changed: %#v, want %d", got.CustodyReturnedAt, first)
	}
}

// TestRunGatesArePinnedAndDefaultToNone covers the durable half of a run's
// pinned gate list: an untouched run reports no pin (the bare core pipeline,
// which is the only sequence a row written before this column existed can have
// had), and a recorded pin survives a reopen of the database.
func TestRunGatesArePinnedAndDefaultToNone(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "gates.sqlite")
	d, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	repo, _ := d.InsertRepo("/home/user/project", "git@github.com:user/project.git", "main")
	run, err := d.InsertRun(repo.ID, "feature", "abc123", "def456")
	if err != nil {
		t.Fatalf("insert run: %v", err)
	}

	pinned, err := d.GetRunGates(run.ID)
	if err != nil {
		t.Fatalf("get run gates: %v", err)
	}
	if pinned != "" {
		t.Errorf("gates on a fresh run = %q, want no pin", pinned)
	}

	payload := `[{"name":"arch-fitness","after":"review","command":"make arch"}]`
	if err := d.SetRunGates(run.ID, payload); err != nil {
		t.Fatalf("set run gates: %v", err)
	}
	if err := d.Close(); err != nil {
		t.Fatalf("close db: %v", err)
	}

	reopened, err := Open(dbPath)
	if err != nil {
		t.Fatalf("reopen db: %v", err)
	}
	t.Cleanup(func() { reopened.Close() })
	pinned, err = reopened.GetRunGates(run.ID)
	if err != nil {
		t.Fatalf("get run gates after restart: %v", err)
	}
	if pinned != payload {
		t.Errorf("gates after restart = %q, want %q", pinned, payload)
	}
}

func TestGetRunGatesForUnknownRun(t *testing.T) {
	d := openTestDB(t)
	pinned, err := d.GetRunGates("no-such-run")
	if err != nil {
		t.Fatalf("get run gates: %v", err)
	}
	if pinned != "" {
		t.Errorf("gates for unknown run = %q, want empty", pinned)
	}
}

func TestRebindRunPushedHeadAppliesOnlyToTheVerifiedBinding(t *testing.T) {
	d := openTestDB(t)
	repo, _ := d.InsertRepo("/tmp/repo-rebind", "https://example.com/repo.git", "main")
	run, err := d.InsertRun(repo.ID, "feature", "submitted", "base")
	if err != nil {
		t.Fatal(err)
	}
	if err := d.UpdateRunPublication(run.ID, PushBinding{HeadSHA: "pushed", TargetKind: "upstream", TargetFingerprint: "digest", Ref: "refs/heads/feature"}); err != nil {
		t.Fatal(err)
	}
	if err := d.UpdateRunStatus(run.ID, types.RunCompleted); err != nil {
		t.Fatal(err)
	}
	prState := "none"
	openPRState := "open"
	verified := PushRebind{
		Status: types.RunCompleted, ExpectedPushed: "pushed", ExpectedGeneration: 1, ExpectedHead: "pushed",
		PRState: &prState, UpstreamURL: "https://example.com/repo.git", TargetKind: "upstream", TargetFingerprint: "digest", Ref: "refs/heads/feature", Head: "live",
	}

	for name, mutate := range map[string]func(*PushRebind){
		"stale pushed head": func(r *PushRebind) { r.ExpectedPushed = "other" },
		"stale generation":  func(r *PushRebind) { r.ExpectedGeneration = 2 },
		"changed status":    func(r *PushRebind) { r.Status = types.RunFailed },
		"changed target":    func(r *PushRebind) { r.TargetFingerprint = "other-digest" },
		"changed kind":      func(r *PushRebind) { r.TargetKind = "fork" },
		"changed repo url":  func(r *PushRebind) { r.ForkURL = "https://example.com/fork.git" },
		"changed run head":  func(r *PushRebind) { r.ExpectedHead = "submitted" },
		"custody mismatch":  func(r *PushRebind) { r.CustodyReturned = true },
		"changed PR state":  func(r *PushRebind) { r.PRState = &openPRState },
	} {
		attempt := verified
		mutate(&attempt)
		applied, err := d.RebindRunPushedHead(run.ID, attempt)
		if err != nil || applied {
			t.Fatalf("%s: applied = %v, err = %v", name, applied, err)
		}
	}
	for _, prState := range []string{"merged", "closed"} {
		if _, err := d.sql.Exec(`UPDATE runs SET pr_state = ? WHERE id = ?`, prState, run.ID); err != nil {
			t.Fatal(err)
		}
		if applied, err := d.RebindRunPushedHead(run.ID, verified); err != nil || applied {
			t.Fatalf("retired %s PR: applied = %v, err = %v", prState, applied, err)
		}
	}
	if _, err := d.sql.Exec(`UPDATE runs SET pr_state = 'open' WHERE id = ?`, run.ID); err != nil {
		t.Fatal(err)
	}
	if applied, err := d.RebindRunPushedHead(run.ID, verified); err != nil || applied {
		t.Fatalf("PR changed from none to open: applied = %v, err = %v", applied, err)
	}
	verified.PRState = &openPRState
	got, _ := d.GetRun(run.ID)
	if got.HeadSHA != "pushed" || *got.LastPushedSHA != "pushed" || *got.PushGeneration != 1 {
		t.Fatalf("refused rebind changed run: head %s pushed %s generation %d", got.HeadSHA, *got.LastPushedSHA, *got.PushGeneration)
	}

	applied, err := d.RebindRunPushedHead(run.ID, verified)
	if err != nil || !applied {
		t.Fatalf("verified rebind: applied = %v, err = %v", applied, err)
	}
	got, _ = d.GetRun(run.ID)
	if got.HeadSHA != "live" || *got.LastPushedSHA != "live" || *got.PushGeneration != 2 {
		t.Fatalf("rebind result: head %s pushed %s generation %d", got.HeadSHA, *got.LastPushedSHA, *got.PushGeneration)
	}
}

func TestRecoverStaleRunsCompletedCI(t *testing.T) {
	for _, tc := range []struct {
		name      string
		status    types.RunStatus
		ready     bool
		completed bool
		preserved bool
		unmarked  bool
		want      types.RunStatus
	}{
		{"committed verdict", types.RunRunning, true, true, false, false, types.RunChecksPassed},
		{"pending run", types.RunPending, true, true, false, false, types.RunChecksPassed},
		{"default mode ready without release marker", types.RunRunning, true, true, false, true, types.RunFailed},
		{"no readiness", types.RunRunning, false, true, false, false, types.RunFailed},
		{"live monitor", types.RunRunning, true, false, false, false, types.RunCIMonitorInterrupted},
		{"cancelled", types.RunCancelled, true, true, false, false, types.RunCancelled},
		{"failed", types.RunFailed, true, true, false, false, types.RunFailed},
		{"preserved", types.RunRunning, true, true, true, false, types.RunRunning},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := openTestDB(t)
			repo, err := d.InsertRepo("/project", "https://github.com/test/repo", "main")
			if err != nil {
				t.Fatal(err)
			}
			run, err := d.InsertRun(repo.ID, "feature", "abc", "def")
			if err != nil {
				t.Fatal(err)
			}
			for _, err := range []error{d.UpdateRunStatus(run.ID, tc.status), d.UpdateRunPRState(run.ID, "open"), d.UpdateRunPRURL(run.ID, "https://github.com/test/repo/pull/1")} {
				if err != nil {
					t.Fatal(err)
				}
			}
			ci, err := d.InsertStepResult(run.ID, types.StepCI)
			if err != nil {
				t.Fatal(err)
			}
			if err := d.StartStep(ci.ID); err != nil {
				t.Fatal(err)
			}
			if tc.unmarked {
				if err := d.SetRunCIReady(run.ID, true); err != nil {
					t.Fatal(err)
				}
				if err := d.CompleteStepWithStatus(ci.ID, types.StepStatusCompleted, 0, 1234, "ci.log"); err != nil {
					t.Fatal(err)
				}
			} else if tc.ready {
				if err := d.CompleteCIStep(ci.ID, run.ID, false, 0, 1234, "ci.log"); err != nil {
					t.Fatal(err)
				}
			} else if tc.completed {
				if err := d.CompleteStepWithStatus(ci.ID, types.StepStatusCompleted, 0, 1234, "ci.log"); err != nil {
					t.Fatal(err)
				}
			}
			if !tc.completed {
				if err := d.StartStep(ci.ID); err != nil {
					t.Fatal(err)
				}
			}
			before, err := d.GetStepResult(ci.ID)
			if err != nil {
				t.Fatal(err)
			}
			preserved := map[string]struct{}{}
			if tc.preserved {
				preserved[run.ID] = struct{}{}
			}
			for attempt := 0; attempt < 2; attempt++ {
				if _, err := d.RecoverStaleRunsExcept("daemon crashed", preserved); err != nil {
					t.Fatal(err)
				}
				got, err := d.GetRun(run.ID)
				if err != nil {
					t.Fatal(err)
				}
				if got.Status != tc.want {
					t.Fatalf("status = %s, want %s", got.Status, tc.want)
				}
				if tc.want == types.RunChecksPassed && got.Error != nil {
					t.Fatalf("successful run error = %v", got.Error)
				}
				if tc.completed {
					after, err := d.GetStepResult(ci.ID)
					if err != nil {
						t.Fatal(err)
					}
					if after.Status != types.StepStatusCompleted || after.DurationMS == nil || *after.DurationMS != 1234 || after.CompletedAt == nil || *after.CompletedAt != *before.CompletedAt {
						t.Fatalf("recovery changed completed CI timing or status: %+v", after)
					}
				}
			}
		})
	}
}

func TestVerifyTerminalRunUnmovedSubmittedHeadIsACompareAndSwap(t *testing.T) {
	t.Parallel()
	d := openTestDB(t)
	repo, err := d.InsertRepo("/tmp/unmoved", "https://example.com/r.git", "main")
	if err != nil {
		t.Fatal(err)
	}
	run, err := d.InsertRun(repo.ID, "feature/x", "submitted", "base")
	if err != nil {
		t.Fatal(err)
	}
	if err := d.UpdateRunStatus(run.ID, types.RunFailed); err != nil {
		t.Fatal(err)
	}
	for name, args := range map[string][2]any{
		"status": {types.RunCancelled, "submitted"},
		"head":   {types.RunFailed, "other"},
	} {
		if updated, err := d.VerifyTerminalRunUnmovedSubmittedHead(run.ID, args[0].(types.RunStatus), args[1].(string)); err != nil || updated {
			t.Fatalf("%s mismatch CAS = %t, %v", name, updated, err)
		}
	}
	if err := d.UpdateRunReviewApprovedHeadSHA(run.ID, "submitted"); err != nil {
		t.Fatal(err)
	}
	if updated, err := d.VerifyTerminalRunUnmovedSubmittedHead(run.ID, types.RunFailed, "submitted"); err != nil || updated {
		t.Fatalf("run with review authority CAS = %t, %v", updated, err)
	}
}
