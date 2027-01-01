package git

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// newBloblessPartialCloneFixture creates a blob:none partial clone whose
// history contains files that were removed after their introduction. Their
// blobs are reachable from HEAD through history but absent from the partial
// clone: exactly the shape that used to break an initial gate push.
func newBloblessPartialCloneFixture(t *testing.T) (partial string, oldBlobs []string, origin string) {
	t.Helper()
	root := t.TempDir()
	origin = filepath.Join(root, "origin.git")
	work := filepath.Join(root, "work")
	run(t, root, "git", "init", "--bare", origin)
	run(t, root, "git", "init", "-b", "main", work)
	run(t, work, "git", "config", "user.name", "Test")
	run(t, work, "git", "config", "user.email", "test@example.com")
	writeFile(t, filepath.Join(work, "old-one.txt"), "first historical blob\n")
	writeFile(t, filepath.Join(work, "old-two.txt"), "second historical blob\n")
	run(t, work, "git", "add", ".")
	run(t, work, "git", "commit", "-m", "add historical files")
	oldBlobs = []string{
		run(t, work, "git", "rev-parse", "HEAD:old-one.txt"),
		run(t, work, "git", "rev-parse", "HEAD:old-two.txt"),
	}
	run(t, work, "git", "rm", "old-one.txt", "old-two.txt")
	writeFile(t, filepath.Join(work, "current.txt"), "current blob\n")
	run(t, work, "git", "add", "current.txt")
	run(t, work, "git", "commit", "-m", "remove historical files")
	run(t, work, "git", "remote", "add", "origin", origin)
	run(t, work, "git", "push", "origin", "main")
	run(t, origin, "git", "config", "uploadpack.allowFilter", "true")
	run(t, origin, "git", "config", "uploadpack.allowAnySHA1InWant", "true")

	partial = filepath.Join(root, "partial")
	run(t, root, "git", "clone", "--no-local", "--filter=blob:none", "--no-checkout", origin, partial)
	run(t, partial, "git", "checkout", "main")
	missing, err := missingObjects(context.Background(), partial, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	for _, blob := range oldBlobs {
		if !containsString(missing, blob) {
			t.Fatalf("partial clone is not missing historical blob %s: %v", blob, missing)
		}
	}
	return partial, oldBlobs, origin
}

func containsString(items []string, want string) bool {
	for _, item := range items {
		if item == want {
			return true
		}
	}
	return false
}

func TestPrefetchMissingObjectsFetchesPartialCloneBatch(t *testing.T) {
	partial, oldBlobs, _ := newBloblessPartialCloneFixture(t)
	ctx := context.Background()

	if err := PrefetchMissingObjects(ctx, partial, "HEAD"); err != nil {
		t.Fatalf("PrefetchMissingObjects: %v", err)
	}
	missing, err := missingObjects(ctx, partial, "HEAD")
	if err != nil || len(missing) != 0 {
		t.Fatalf("missing objects after prefetch = %v, %v", missing, err)
	}
	for _, blob := range oldBlobs {
		if _, err := RunWithEnv(ctx, partial, []string{"GIT_NO_LAZY_FETCH=1"}, "cat-file", "-e", blob); err != nil {
			t.Fatalf("historical blob %s was not fetched locally: %v", blob, err)
		}
	}
}

func TestPrefetchMissingObjectsForcesLazyFetchWithAmbientDisable(t *testing.T) {
	partial, oldBlobs, _ := newBloblessPartialCloneFixture(t)
	t.Setenv("GIT_NO_LAZY_FETCH", "1")
	ctx := context.Background()

	if err := PrefetchMissingObjects(ctx, partial, "HEAD"); err != nil {
		t.Fatalf("PrefetchMissingObjects with ambient GIT_NO_LAZY_FETCH=1: %v", err)
	}
	for _, blob := range oldBlobs {
		if _, err := RunWithEnv(ctx, partial, []string{"GIT_NO_LAZY_FETCH=1"}, "cat-file", "-e", blob); err != nil {
			t.Fatalf("historical blob %s was not fetched locally: %v", blob, err)
		}
	}
}

func TestHasPartialCloneConfigDistinguishesFullAndPromisorRepositories(t *testing.T) {
	partial, _, origin := newBloblessPartialCloneFixture(t)
	root := filepath.Dir(partial)
	full := filepath.Join(root, "full")
	run(t, root, "git", "clone", "--no-local", origin, full)
	promisorOnly := filepath.Join(root, "promisor-only")
	run(t, root, "git", "clone", "--no-local", origin, promisorOnly)
	run(t, promisorOnly, "git", "config", "remote.origin.promisor", "yes")

	ctx := context.Background()
	for _, tc := range []struct {
		name string
		dir  string
		want bool
	}{
		{name: "full clone", dir: full, want: false},
		{name: "blob:none clone", dir: partial, want: true},
		{name: "promisor remote only", dir: promisorOnly, want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := hasPartialCloneConfig(ctx, tc.dir)
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Fatalf("hasPartialCloneConfig(%s) = %v, want %v", tc.dir, got, tc.want)
			}
		})
	}

	run(t, promisorOnly, "git", "config", "remote.origin.promisor", "false")
	if got, err := hasPartialCloneConfig(ctx, promisorOnly); err != nil || got {
		t.Fatalf("hasPartialCloneConfig after disabling promisor = %v, %v; want false", got, err)
	}

	emptyExtension := filepath.Join(root, "empty-extension")
	run(t, root, "git", "clone", "--no-local", origin, emptyExtension)
	run(t, emptyExtension, "git", "config", "extensions.worktreeConfig", "true")
	run(t, emptyExtension, "git", "config", "--worktree", "extensions.partialClone", "")
	if got, err := hasPartialCloneConfig(ctx, emptyExtension); err != nil || got {
		t.Fatalf("hasPartialCloneConfig with empty extensions.partialClone = %v, %v; want false", got, err)
	}

	run(t, promisorOnly, "git", "config", "remote.origin.promisor", "not-a-bool")
	if got, err := hasPartialCloneConfig(ctx, promisorOnly); err == nil {
		t.Fatalf("hasPartialCloneConfig with invalid promisor boolean = %v, nil; want error", got)
	}

	run(t, promisorOnly, "git", "config", "remote.origin.promisor", "true")
	run(t, promisorOnly, "git", "config", "remote.zzz.promisor", "not-a-bool")
	if got, err := hasPartialCloneConfig(ctx, promisorOnly); err == nil {
		t.Fatalf("hasPartialCloneConfig with an enabled promisor and an invalid later promisor = %v, nil; want error", got)
	}
}

func TestPrefetchMissingObjectsBloblessInvalidPromisorIsOrdinaryError(t *testing.T) {
	partial, _, _ := newBloblessPartialCloneFixture(t)
	run(t, partial, "git", "config", "extensions.partialClone", "origin")
	run(t, partial, "git", "config", "remote.origin.promisor", "not-a-bool")
	run(t, partial, "git", "remote", "set-url", "origin", filepath.Join(t.TempDir(), "unreachable.git"))
	ctx := context.Background()

	if got, err := hasPartialCloneConfig(ctx, partial); err == nil {
		t.Fatalf("hasPartialCloneConfig with blob:none and invalid promisor = %v, nil; want error", got)
	}

	err := PrefetchMissingObjects(ctx, partial, "HEAD")
	if err == nil {
		t.Fatal("PrefetchMissingObjects succeeded with an invalid promisor boolean")
	}
	var missingErr *MissingObjectsError
	if errors.As(err, &missingErr) {
		t.Fatalf("invalid promisor config was misclassified as missing objects: %v", err)
	}
	if strings.Contains(err.Error(), PartialCloneRecoveryCommand) {
		t.Fatalf("invalid promisor config exposed missing-object recovery guidance: %v", err)
	}
}

func TestPrefetchMissingObjectsReportsMissingPromisorBatch(t *testing.T) {
	partial, oldBlobs, origin := newBloblessPartialCloneFixture(t)
	ctx := context.Background()
	run(t, partial, "git", "remote", "set-url", "origin", filepath.Join(t.TempDir(), "unreachable.git"))

	err := PrefetchMissingObjects(ctx, partial, "HEAD")
	if err == nil {
		t.Fatal("PrefetchMissingObjects succeeded with an unreachable promisor")
	}
	var missingErr *MissingObjectsError
	if !errors.As(err, &missingErr) {
		t.Fatalf("error type = %T, want *MissingObjectsError: %v", err, err)
	}
	for _, blob := range oldBlobs {
		if !containsString(missingErr.ObjectIDs, blob) {
			t.Fatalf("MissingObjectsError.ObjectIDs = %v, want %s", missingErr.ObjectIDs, blob)
		}
	}
	for _, want := range []string{"partial clone is missing", "promisor remote", PartialCloneRecoveryCommand} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error = %q, want it to contain %q", err, want)
		}
	}
	missing, missingListErr := missingObjects(ctx, partial, "HEAD")
	if missingListErr != nil {
		t.Fatal(missingListErr)
	}
	for _, blob := range oldBlobs {
		if !containsString(missing, blob) {
			t.Fatalf("failed prefetch unexpectedly fetched %s", blob)
		}
	}

	run(t, partial, "git", "remote", "set-url", "origin", origin)
	if err := PrefetchMissingObjects(ctx, partial, "HEAD"); err != nil {
		t.Fatalf("retry after restoring the promisor: %v", err)
	}
}

// unsetLocalConfig removes key from the repository local config, tolerating an
// already-absent key like git config --unset-all does.
func unsetLocalConfig(t *testing.T, repo, key string) {
	t.Helper()
	cmd := exec.Command("git", "config", "--local", "--unset-all", key)
	cmd.Dir = repo
	out, err := cmd.CombinedOutput()
	if err == nil {
		return
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && exitErr.ExitCode() == 5 {
		return
	}
	t.Fatalf("git config --local --unset-all %s failed: %v\n%s", key, err, out)
}

// movePartialCloneConfigToInclude moves the partial-clone and promisor settings
// out of the repository local config into an included config file.
func movePartialCloneConfigToInclude(t *testing.T, repo string) {
	t.Helper()
	writeFile(t, filepath.Join(repo, ".git", "partial-clone.inc"), "[extensions]\n\tpartialClone = origin\n[remote \"origin\"]\n\tpromisor = true\n")
	run(t, repo, "git", "config", "--local", "include.path", "partial-clone.inc")
	unsetLocalConfig(t, repo, "extensions.partialClone")
	unsetLocalConfig(t, repo, "remote.origin.promisor")
}

// movePartialCloneConfigToWorktree moves the partial-clone and promisor settings
// out of the repository local config into the active worktree config file.
func movePartialCloneConfigToWorktree(t *testing.T, repo string) {
	t.Helper()
	run(t, repo, "git", "config", "--local", "extensions.worktreeConfig", "true")
	run(t, repo, "git", "config", "--worktree", "extensions.partialClone", "origin")
	run(t, repo, "git", "config", "--worktree", "remote.origin.promisor", "true")
	unsetLocalConfig(t, repo, "extensions.partialClone")
	unsetLocalConfig(t, repo, "remote.origin.promisor")
}

func TestPrefetchMissingObjectsUsesEffectivePartialCloneConfig(t *testing.T) {
	for _, tc := range []struct {
		name     string
		relocate func(t *testing.T, repo string)
	}{
		{name: "included config file", relocate: movePartialCloneConfigToInclude},
		{name: "worktree config", relocate: movePartialCloneConfigToWorktree},
	} {
		t.Run(tc.name, func(t *testing.T) {
			partial, oldBlobs, origin := newBloblessPartialCloneFixture(t)
			tc.relocate(t, partial)
			ctx := context.Background()
			run(t, partial, "git", "remote", "set-url", "origin", filepath.Join(t.TempDir(), "unreachable.git"))

			err := PrefetchMissingObjects(ctx, partial, "HEAD")
			if err == nil {
				t.Fatal("PrefetchMissingObjects succeeded with an unreachable promisor")
			}
			var missingErr *MissingObjectsError
			if !errors.As(err, &missingErr) {
				t.Fatalf("error type = %T, want *MissingObjectsError: %v", err, err)
			}
			for _, blob := range oldBlobs {
				if !containsString(missingErr.ObjectIDs, blob) {
					t.Fatalf("MissingObjectsError.ObjectIDs = %v, want %s", missingErr.ObjectIDs, blob)
				}
			}

			run(t, partial, "git", "remote", "set-url", "origin", origin)
			if err := PrefetchMissingObjects(ctx, partial, "HEAD"); err != nil {
				t.Fatalf("retry after restoring the promisor: %v", err)
			}
			for _, blob := range oldBlobs {
				if _, err := RunWithEnv(ctx, partial, []string{"GIT_NO_LAZY_FETCH=1"}, "cat-file", "-e", blob); err != nil {
					t.Fatalf("historical blob %s was not fetched locally: %v", blob, err)
				}
			}
		})
	}
}

// TestPrefetchMissingObjectsCanceledCatFileIsNotMissingObjectsError runs a
// real partial clone and cancels the context after the missing-object scan, so
// the real cat-file prefetch fails for a non-missing reason. The failure must
// not be reported as MissingObjectsError.
func TestPrefetchMissingObjectsCanceledCatFileIsNotMissingObjectsError(t *testing.T) {
	partial, oldBlobs, _ := newBloblessPartialCloneFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	listCalls := 0
	list := func(ctx context.Context, dir, revision string) ([]string, error) {
		listCalls++
		missing, err := missingObjects(ctx, dir, revision)
		if listCalls == 1 {
			cancel()
		}
		return missing, err
	}

	err := prefetchMissingObjects(ctx, partial, "HEAD", list, fetchMissingObjects)
	if err == nil {
		t.Fatal("prefetch with a canceled cat-file succeeded")
	}
	var missingErr *MissingObjectsError
	if errors.As(err, &missingErr) {
		t.Fatalf("canceled cat-file was misclassified as missing objects: %v", err)
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled in chain", err)
	}
	if listCalls != 1 {
		t.Fatalf("verification scan ran after canceled fetch: list calls = %d, want 1", listCalls)
	}
	missing, scanErr := missingObjects(context.Background(), partial, "HEAD")
	if scanErr != nil {
		t.Fatal(scanErr)
	}
	for _, blob := range oldBlobs {
		if !containsString(missing, blob) {
			t.Fatalf("canceled prefetch unexpectedly fetched %s", blob)
		}
	}
}

// TestPrefetchMissingObjectsVerificationFailureIsNotMissingObjectsError
// fetches real missing blobs, then cancels the context before the verification
// scan. The failed verification must preserve its own error and must not reuse
// the first scan's stale missing list in a MissingObjectsError.
func TestPrefetchMissingObjectsVerificationFailureIsNotMissingObjectsError(t *testing.T) {
	partial, oldBlobs, _ := newBloblessPartialCloneFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	fetch := func(ctx context.Context, dir, revision string, missing []string) error {
		if err := fetchMissingObjects(ctx, dir, revision, missing); err != nil {
			return err
		}
		cancel()
		return nil
	}

	err := prefetchMissingObjects(ctx, partial, "HEAD", missingObjects, fetch)
	if err == nil {
		t.Fatal("prefetch with a failed verification scan succeeded")
	}
	var missingErr *MissingObjectsError
	if errors.As(err, &missingErr) {
		t.Fatalf("verification failure was misclassified as missing objects: %v", err)
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled in chain", err)
	}
	for _, want := range []string{"verify missing objects", "HEAD"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error = %q, want it to contain %q", err, want)
		}
	}
	if strings.Contains(err.Error(), "partial clone is missing") || strings.Contains(err.Error(), PartialCloneRecoveryCommand) {
		t.Fatalf("verification failure exposed missing-object guidance: %v", err)
	}
	for _, blob := range oldBlobs {
		if strings.Contains(err.Error(), blob) {
			t.Fatalf("verification failure reused stale missing list: %v", err)
		}
		if _, catErr := RunWithEnv(context.Background(), partial, []string{"GIT_NO_LAZY_FETCH=1"}, "cat-file", "-e", blob); catErr != nil {
			t.Fatalf("fetch before verification failure did not retrieve %s: %v", blob, catErr)
		}
	}
}

func TestMissingObjectCollectorReleasesCompletedPendingBuffer(t *testing.T) {
	collector := &missingObjectCollector{seen: make(map[string]struct{})}
	first := "1111111111111111111111111111111111111111"
	second := "2222222222222222222222222222222222222222"

	if _, err := collector.Write([]byte("?" + first[:20])); err != nil {
		t.Fatal(err)
	}
	chunk := first[20:] + "\r\nplain " + second + "\n?" + second + " path\n"
	if _, err := collector.Write([]byte(chunk)); err != nil {
		t.Fatal(err)
	}
	if collector.pending != nil {
		t.Fatalf("collector retained pending buffer after complete lines: %q", collector.pending)
	}
	if len(collector.missing) != 2 || collector.missing[0] != first || collector.missing[1] != second {
		t.Fatalf("missing = %v, want [%s %s]", collector.missing, first, second)
	}

	if _, err := collector.Write([]byte("?" + first + " trailing")); err != nil {
		t.Fatal(err)
	}
	if collector.pending == nil {
		t.Fatal("collector dropped an incomplete line before flush")
	}
	collector.flush()
	if collector.pending != nil {
		t.Fatalf("flush retained pending buffer: %q", collector.pending)
	}
	if len(collector.missing) != 2 {
		t.Fatalf("duplicate OID was appended: %v", collector.missing)
	}
}
