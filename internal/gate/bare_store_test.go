package gate

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kunchenguid/no-mistakes/internal/db"
	gitpkg "github.com/kunchenguid/no-mistakes/internal/git"
	"github.com/kunchenguid/no-mistakes/internal/paths"
)

// Issue #1982: the linked worktrees of a bare repository each get their own
// gate, but they all read the bare repository's one shared config file. init
// must wire only the worktree it runs in, and must never hand one worktree's
// gate and run history to another.

// bareStore is a bare clone whose checkouts are all linked worktrees, gated by
// one no-mistakes home.
type bareStore struct {
	dir string
	p   *paths.Paths
	d   *db.DB
}

func newBareStore(t *testing.T) *bareStore {
	t.Helper()
	s := &bareStore{dir: filepath.Join(resolveSymlinks(t, t.TempDir()), "store"), p: paths.WithRoot(t.TempDir())}
	s.git(t, "", "clone", "-q", "--bare", setupTestRepo(t), s.dir)
	if err := s.p.EnsureDirs(); err != nil {
		t.Fatalf("ensure dirs: %v", err)
	}
	s.d = openTestDB(t, s.p)
	return s
}

func (s *bareStore) git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := gitpkg.Run(context.Background(), dir, args...)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// path is where the worktree called name lives, next to the store.
func (s *bareStore) path(name string) string {
	return filepath.Join(filepath.Dir(s.dir), filepath.FromSlash(name))
}

// add creates a worktree by running `git worktree add` in from, which matters
// because Git copies from's own per-worktree config into the new worktree.
func (s *bareStore) add(t *testing.T, from, name string) string {
	t.Helper()
	s.git(t, from, "worktree", "add", "-q", "--detach", s.path(name))
	return s.path(name)
}

func (s *bareStore) remove(t *testing.T, repo *db.Repo) {
	t.Helper()
	s.git(t, s.dir, "worktree", "remove", "--force", repo.WorkingPath)
}

// initFresh runs init in dir, which must create a new gate for it.
func (s *bareStore) initFresh(t *testing.T, dir string) *db.Repo {
	t.Helper()
	repo, created, err := Init(context.Background(), s.d, s.p, dir)
	if err != nil {
		t.Fatalf("init in %s: %v", dir, err)
	}
	if !created || repo.WorkingPath != dir {
		t.Fatalf("init in %s: created %v, gate %s at %q, want a gate of its own", dir, created, repo.ID, repo.WorkingPath)
	}
	return repo
}

// initAgain runs init in dir, which must keep using gate id.
func (s *bareStore) initAgain(t *testing.T, dir, id string) *db.Repo {
	t.Helper()
	repo, created, err := Init(context.Background(), s.d, s.p, dir)
	if err != nil {
		t.Fatalf("init in %s: %v", dir, err)
	}
	if created || repo.ID != id || repo.WorkingPath != dir {
		t.Fatalf("init in %s: created %v, gate %s at %q, want existing gate %s", dir, created, repo.ID, repo.WorkingPath, id)
	}
	return repo
}

func (s *bareStore) addRun(t *testing.T, repo *db.Repo) {
	t.Helper()
	if _, err := s.d.InsertRun(repo.ID, "feature", "headsha", "basesha"); err != nil {
		t.Fatalf("insert run: %v", err)
	}
}

// assertWired checks that each worktree works and pushes to its own gate only.
func (s *bareStore) assertWired(t *testing.T, repos ...*db.Repo) {
	t.Helper()
	ctx := context.Background()
	for _, repo := range repos {
		// Every URL listed here receives a `git push no-mistakes`.
		urls, err := gitpkg.Run(ctx, repo.WorkingPath, "remote", "get-url", "--push", "--all", RemoteName)
		if want := s.p.RepoDir(repo.ID); err != nil || urls != want {
			t.Errorf("%s pushes to %q (err %v), want only its own gate %q", repo.WorkingPath, urls, err, want)
		}
		s.assertUsable(t, repo.WorkingPath)
	}
}

// assertUsable catches a core.bare=true that leaks out of the store, which
// makes every worktree fail with "must be run in a work tree".
func (s *bareStore) assertUsable(t *testing.T, dir string) {
	t.Helper()
	if _, err := gitpkg.Run(context.Background(), dir, "status", "--short"); err != nil {
		t.Errorf("worktree is unusable after init: %v", err)
	}
}

// assertUntouched checks that repo's record and its one run are as they were.
func (s *bareStore) assertUntouched(t *testing.T, repo *db.Repo) {
	t.Helper()
	if got, err := s.d.GetRepo(repo.ID); err != nil || got == nil || got.WorkingPath != repo.WorkingPath {
		t.Errorf("record of gate %s = %+v (err %v), want it left at %q", repo.ID, got, err, repo.WorkingPath)
	}
	if runs, err := s.d.GetRunsByRepo(repo.ID); err != nil || len(runs) != 1 {
		t.Errorf("gate %s has %d runs (err %v), want its 1", repo.ID, len(runs), err)
	}
}

func TestInitInBareStoreWiresOnlyItsOwnWorktree(t *testing.T) {
	s := newBareStore(t)
	idle := s.add(t, s.dir, "idle") // never runs init
	a := s.initFresh(t, s.add(t, s.dir, "a"))
	b := s.initFresh(t, s.add(t, s.dir, "b"))
	s.assertWired(t, a, b)

	s.initAgain(t, a.WorkingPath, a.ID)
	s.initAgain(t, b.WorkingPath, b.ID)
	s.assertWired(t, a, b)

	s.assertUsable(t, idle)
	if got := s.git(t, s.dir, "rev-parse", "--is-bare-repository"); got != "true" {
		t.Errorf("store is-bare = %q after init, want true", got)
	}
}

func TestInitInBareStoreKeepsARemovedSiblingsHistory(t *testing.T) {
	s := newBareStore(t)
	b := s.initFresh(t, s.add(t, s.dir, "b"))
	s.addRun(t, b)
	s.remove(t, b)

	c := s.initFresh(t, s.add(t, s.dir, "c"))
	s.assertWired(t, c)
	s.assertUntouched(t, b)
}

// `git worktree add` run inside a worktree copies that worktree's own config,
// gate remote included. An inherited remote must not pass for a moved worktree.
func TestInitInBareStoreIgnoresARemoteInheritedFromAnotherWorktree(t *testing.T) {
	t.Run("source is live", func(t *testing.T) {
		s := newBareStore(t)
		a := s.initFresh(t, s.add(t, s.dir, "a"))
		s.addRun(t, a)

		c := s.initFresh(t, s.add(t, a.WorkingPath, "c"))
		s.assertWired(t, a, c)
		s.assertUntouched(t, a)
	})

	t.Run("source is removed", func(t *testing.T) {
		s := newBareStore(t)
		a := s.initFresh(t, s.add(t, s.dir, "a"))
		s.addRun(t, a)
		dir := s.add(t, a.WorkingPath, "c")
		s.remove(t, a)

		s.assertWired(t, s.initFresh(t, dir))
		s.assertUntouched(t, a)
	})

	// Git names a worktree's git dir after its folder and reuses the name once
	// it is free, so the git dir's path does not identify a worktree either.
	t.Run("source is removed and its git dir name reused", func(t *testing.T) {
		s := newBareStore(t)
		a := s.initFresh(t, s.add(t, s.dir, "a"))
		s.addRun(t, a)
		oldGitDir := s.git(t, a.WorkingPath, "rev-parse", "--absolute-git-dir")
		between := s.add(t, a.WorkingPath, "between")
		s.remove(t, a)
		dir := s.add(t, between, "elsewhere/a")
		if got := s.git(t, dir, "rev-parse", "--absolute-git-dir"); got != oldGitDir {
			t.Fatalf("fixture: git dir = %q, want the reused %q", got, oldGitDir)
		}

		s.assertWired(t, s.initFresh(t, dir))
		s.assertUntouched(t, a)
	})
}

// A worktree moved with `git worktree move` is still the same worktree: it
// keeps its gate and history, even when a new worktree has taken its old path.
func TestInitInBareStoreFollowsAMovedWorktree(t *testing.T) {
	setup := func(t *testing.T) (s *bareStore, a, b *db.Repo, moved string) {
		s = newBareStore(t)
		a = s.initFresh(t, s.add(t, s.dir, "a"))
		s.addRun(t, a)
		b = s.initFresh(t, s.add(t, s.dir, "b"))
		moved = s.path("c")
		s.git(t, s.dir, "worktree", "move", a.WorkingPath, moved)
		return s, a, b, moved
	}

	t.Run("old path is gone", func(t *testing.T) {
		s, a, b, moved := setup(t)
		c := s.initAgain(t, moved, a.ID)
		s.assertWired(t, b, c)
		s.assertUntouched(t, c)
	})

	t.Run("old path is recycled", func(t *testing.T) {
		s, a, b, moved := setup(t)
		recycled := s.add(t, s.dir, "a")
		c := s.initAgain(t, moved, a.ID)
		// The gate id is derived from the path, so this init would derive the
		// id that c's gate still uses.
		fresh := s.initFresh(t, recycled)
		s.assertWired(t, b, c, fresh)
		s.assertUntouched(t, c)
		if !fileExists(s.p.RepoDir(c.ID)) {
			t.Errorf("init at the recycled path deleted the moved worktree's gate")
		}
	})

	// The record still names the old path, so init there would take over the
	// moved worktree's gate and history.
	t.Run("init at the recycled path first", func(t *testing.T) {
		s, a, _, moved := setup(t)
		recycled := s.add(t, s.dir, "a")
		_, _, err := Init(context.Background(), s.d, s.p, recycled)
		if err == nil {
			t.Fatal("init took over the gate of the worktree that moved away; it must refuse")
		}
		for _, want := range []string{moved, "no-mistakes init"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("refusal must name %q, got: %v", want, err)
			}
		}
		s.assertUntouched(t, a)
	})
}

// refused runs init or eject in dir, which must fail with an error naming every
// want, and must not suggest the eject that would drop a live gate's history.
func (s *bareStore) refused(t *testing.T, command, dir string, wants ...string) {
	t.Helper()
	var err error
	if command == "eject" {
		_, err = Eject(context.Background(), s.d, s.p, dir)
	} else {
		_, _, err = Init(context.Background(), s.d, s.p, dir)
	}
	if err == nil {
		t.Fatalf("%s in %s succeeded, want a refusal", command, dir)
	}
	for _, want := range wants {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("%s refusal in %s must name %q, got: %v", command, dir, want, err)
		}
	}
	if strings.Contains(err.Error(), "no-mistakes eject") {
		t.Errorf("%s refusal in %s suggests dropping a live worktree's gate: %v", command, dir, err)
	}
}

// Worktrees can move onto each other's registered paths. Following what the
// refusals say must end with every worktree on its own gate and history.
func TestInitInBareStoreMovedOntoARegisteredPath(t *testing.T) {
	setup := func(t *testing.T) (s *bareStore, a, b *db.Repo) {
		s = newBareStore(t)
		a = s.initFresh(t, s.add(t, s.dir, "a"))
		s.addRun(t, a)
		b = s.initFresh(t, s.add(t, s.dir, "b"))
		s.addRun(t, b)
		return s, a, b
	}
	move := func(t *testing.T, s *bareStore, from, to string) {
		t.Helper()
		s.git(t, s.dir, "worktree", "move", from, to)
	}

	t.Run("chain", func(t *testing.T) {
		s, a, b := setup(t)
		c := s.path("c")
		move(t, s, b.WorkingPath, c)
		move(t, s, a.WorkingPath, b.WorkingPath)

		s.refused(t, "init", b.WorkingPath, "Run `no-mistakes init` in "+c)
		s.refused(t, "eject", b.WorkingPath, "Run `no-mistakes init` in "+c)
		movedB := s.initAgain(t, c, b.ID)
		movedA := s.initAgain(t, b.WorkingPath, a.ID)
		s.assertWired(t, movedA, movedB)
		s.assertUntouched(t, movedA)
		s.assertUntouched(t, movedB)
	})

	t.Run("swap", func(t *testing.T) {
		s, a, b := setup(t)
		tmp := s.path("tmp")
		move(t, s, a.WorkingPath, tmp)
		move(t, s, b.WorkingPath, a.WorkingPath)
		move(t, s, tmp, b.WorkingPath)

		for _, command := range []string{"init", "eject"} {
			s.refused(t, command, a.WorkingPath, "git worktree move", "unused path", b.WorkingPath)
			s.refused(t, command, b.WorkingPath, "git worktree move", "unused path", a.WorkingPath)
		}
		move(t, s, b.WorkingPath, tmp)
		movedA := s.initAgain(t, tmp, a.ID)
		movedB := s.initAgain(t, a.WorkingPath, b.ID)
		s.assertWired(t, movedA, movedB)
		s.assertUntouched(t, movedA)
		s.assertUntouched(t, movedB)
	})

	t.Run("registered worktree is removed", func(t *testing.T) {
		s, a, b := setup(t)
		s.remove(t, b)
		move(t, s, a.WorkingPath, b.WorkingPath)

		_, _, err := Init(context.Background(), s.d, s.p, b.WorkingPath)
		if err == nil || !strings.Contains(err.Error(), "no-mistakes eject") {
			t.Fatalf("init error = %v, want it to suggest eject", err)
		}
		if _, err := Eject(context.Background(), s.d, s.p, b.WorkingPath); err != nil {
			t.Fatalf("eject: %v", err)
		}
		movedA := s.initAgain(t, b.WorkingPath, a.ID)
		s.assertWired(t, movedA)
		s.assertUntouched(t, movedA)
	})
}

// A store and its worktrees that link to each other by relative paths can be
// copied as a whole, ownership records included.
func TestInitInACopiedBareStoreLeavesTheOriginalItsGate(t *testing.T) {
	t.Run("original in place", func(t *testing.T) { testInitInACopiedBareStore(t, false) })
	t.Run("original moved", func(t *testing.T) { testInitInACopiedBareStore(t, true) })
}

func testInitInACopiedBareStore(t *testing.T, move bool) {
	s := newBareStore(t)
	dir := s.add(t, s.dir, "a")
	// What `git worktree add --relative-paths` writes, which needs Git 2.48.
	for file, link := range map[string]string{
		filepath.Join(dir, ".git"):                       "gitdir: ../store/worktrees/a\n",
		filepath.Join(s.dir, "worktrees", "a", "gitdir"): "../../../a/.git\n",
	} {
		if err := os.WriteFile(file, []byte(link), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	a := s.initFresh(t, dir)
	s.addRun(t, a)

	root := filepath.Join(resolveSymlinks(t, t.TempDir()), "copy")
	if err := os.CopyFS(root, os.DirFS(filepath.Dir(s.dir))); err != nil {
		t.Fatalf("copy store: %v", err)
	}
	original := a.WorkingPath
	if move {
		original = s.path("moved")
		s.git(t, s.dir, "worktree", "move", a.WorkingPath, original)
	}
	copied := s.initFresh(t, filepath.Join(root, "a"))
	s.assertUntouched(t, a)
	s.assertWired(t, s.initAgain(t, original, a.ID), copied)
	s.initAgain(t, copied.WorkingPath, copied.ID)
}

// Older versions left the last worktree's gate URL in the store's shared
// config, where it would be a second push URL of every worktree.
func TestInitInBareStoreMigratesASharedRemote(t *testing.T) {
	setup := func(t *testing.T) (*bareStore, *db.Repo) {
		s := newBareStore(t)
		dir := s.add(t, s.dir, "b")
		b, err := s.d.InsertRepoWithID("legacy-b", dir, s.git(t, dir, "remote", "get-url", "origin"), "main")
		if err != nil {
			t.Fatalf("insert repo: %v", err)
		}
		s.addRun(t, b)
		s.git(t, s.dir, "remote", "add", RemoteName, s.p.RepoDir(b.ID))
		return s, b
	}

	t.Run("owner is live", func(t *testing.T) {
		s, b := setup(t)
		a := s.initFresh(t, s.add(t, s.dir, "a"))
		s.assertWired(t, a, b)
		s.initAgain(t, b.WorkingPath, b.ID)
		s.assertWired(t, a, b)
		s.assertUntouched(t, b)
	})

	t.Run("owner is removed", func(t *testing.T) {
		s, b := setup(t)
		s.remove(t, b)
		s.assertWired(t, s.initFresh(t, s.add(t, s.dir, "c")))
		s.assertUntouched(t, b)
	})

	// Nothing tells a worktree that moved before its first init with this
	// version from a new one, so init must not guess.
	t.Run("owner moved before the upgrade", func(t *testing.T) {
		s, b := setup(t)
		moved := s.path("moved")
		s.git(t, s.dir, "worktree", "move", b.WorkingPath, moved)
		s.assertWired(t, s.initFresh(t, moved))
		s.assertUntouched(t, b)
	})
}

// Two no-mistakes homes can gate one worktree: the second reaches its own gate
// through a url.insteadOf rewrite of the first home's remote (issue #1555).
func TestInitInBareStoreSupportsTwoHomesInOneWorktree(t *testing.T) {
	s := newBareStore(t)
	ctx := context.Background()
	dir := s.add(t, s.dir, "a")
	a, b := newSharedHome(t, dir, ""), newSharedHome(t, dir, "")
	homes := []*sharedHome{a, b}
	b.mapGate(t, "url."+gateBareDir(t, b)+".insteadOf", gateBareDir(t, a))

	repos := make([]*db.Repo, len(homes))
	assertPushes := func(i int) {
		t.Helper()
		homes[i].act(t)
		urls, err := gitpkg.Run(ctx, homes[i].dir, "remote", "get-url", "--push", "--all", RemoteName)
		if want := homes[i].p.RepoDir(repos[i].ID); err != nil || urls != want {
			t.Errorf("home %d pushes to %q (err %v), want only its own gate %q", i, urls, err, want)
		}
	}
	// initMoved runs init in home i after a move to dir, which must keep its
	// gate and run history.
	initMoved := func(i int, dir string) {
		t.Helper()
		h := homes[i]
		h.dir = dir
		repo, created, err := h.init(t)
		if err != nil || created || repo.ID != repos[i].ID || repo.WorkingPath != dir {
			t.Fatalf("home %d init after the move: %+v, created %v, err %v, want gate %s kept", i, repo, created, err, repos[i].ID)
		}
		if runs, err := h.d.GetRunsByRepo(repo.ID); err != nil || len(runs) != 1 {
			t.Errorf("home %d has %d runs after the move (err %v), want 1", i, len(runs), err)
		}
	}

	for i, h := range homes {
		repo, created, err := h.init(t)
		if err != nil || !created {
			t.Fatalf("home %d init: created %v, err %v", i, created, err)
		}
		if _, err := h.d.InsertRun(repo.ID, "feature", "headsha", "basesha"); err != nil {
			t.Fatalf("insert run: %v", err)
		}
		repos[i] = repo
	}
	assertPushes(0)
	assertPushes(1)

	moved := s.path("moved")
	s.git(t, s.dir, "worktree", "move", dir, moved)
	initMoved(0, moved)
	initMoved(1, moved)
	assertPushes(0)
	assertPushes(1)

	b.act(t)
	if _, err := Eject(ctx, b.d, b.p, moved); err != nil {
		t.Fatalf("home B eject: %v", err)
	}
	assertPushes(0)
	// Only home A's own ownership record lets it follow one more move.
	again := s.path("again")
	s.git(t, s.dir, "worktree", "move", moved, again)
	initMoved(0, again)
	assertPushes(0)
}

func TestEjectInBareStoreLeavesSiblingsWired(t *testing.T) {
	s := newBareStore(t)
	a := s.initFresh(t, s.add(t, s.dir, "a"))
	b := s.initFresh(t, s.add(t, s.dir, "b"))

	if _, err := Eject(context.Background(), s.d, s.p, a.WorkingPath); err != nil {
		t.Fatalf("eject a: %v", err)
	}
	s.assertWired(t, b)
	if urls, err := gitpkg.GetConfiguredRemoteURLs(context.Background(), a.WorkingPath, RemoteName); err == nil {
		t.Errorf("ejected worktree still has gate remote %q", urls)
	}
}

// checkoutsFromElsewhere put a checkout from outside the store at dir.
var checkoutsFromElsewhere = map[string]func(t *testing.T, s *bareStore, dir string){
	"worktree of another bare store": func(t *testing.T, s *bareStore, dir string) {
		other := s.path("other")
		s.git(t, "", "clone", "-q", "--bare", setupTestRepo(t), other)
		s.git(t, other, "worktree", "add", "-q", "--detach", dir)
	},
	"plain clone": func(t *testing.T, s *bareStore, dir string) {
		s.git(t, "", "clone", "-q", setupTestRepo(t), dir)
	},
}

// A moved worktree's gate stays its own when a checkout from outside its store
// takes the old path, whatever kind of checkout that is.
func TestCheckoutFromElsewhereAtAMovedWorktreesPathLeavesItsGate(t *testing.T) {
	for name, occupy := range checkoutsFromElsewhere {
		t.Run(name, func(t *testing.T) {
			s := newBareStore(t)
			a := s.initFresh(t, s.add(t, s.dir, "a"))
			s.addRun(t, a)
			moved := s.path("c")
			s.git(t, s.dir, "worktree", "move", a.WorkingPath, moved)
			occupy(t, s, a.WorkingPath)

			if err := CheckRecordedCheckout(context.Background(), a, s.p.RepoDir(a.ID)); err == nil {
				t.Error("a push to the moved worktree's gate was admitted for the checkout at its old path")
			}
			s.refused(t, "init", a.WorkingPath, "Run `no-mistakes init` in "+moved)
			s.refused(t, "eject", a.WorkingPath, "Run `no-mistakes init` in "+moved)
			s.assertUntouched(t, a)

			c := s.initAgain(t, moved, a.ID)
			fresh := s.initFresh(t, a.WorkingPath)
			s.assertWired(t, c, fresh)
			s.assertUntouched(t, c)
		})
	}
}

// A worktree folder deleted by hand leaves its Git directory, owner file
// included, in the store. That must not block a checkout that takes its path.
func TestCheckoutFromElsewhereAtADeletedWorktreesPathIsNotRefused(t *testing.T) {
	for name, occupy := range checkoutsFromElsewhere {
		t.Run(name, func(t *testing.T) {
			s := newBareStore(t)
			a := s.initFresh(t, s.add(t, s.dir, "a"))
			if err := os.RemoveAll(a.WorkingPath); err != nil {
				t.Fatal(err)
			}
			occupy(t, s, a.WorkingPath)

			if err := CheckRecordedCheckout(context.Background(), a, s.p.RepoDir(a.ID)); err != nil {
				t.Errorf("push refused: %v", err)
			}
			s.assertWired(t, s.initAgain(t, a.WorkingPath, a.ID))
			if _, err := Eject(context.Background(), s.d, s.p, a.WorkingPath); err != nil {
				t.Errorf("eject: %v", err)
			}
		})
		t.Run(name+", eject only", func(t *testing.T) {
			s := newBareStore(t)
			a := s.initFresh(t, s.add(t, s.dir, "a"))
			if err := os.RemoveAll(a.WorkingPath); err != nil {
				t.Fatal(err)
			}
			occupy(t, s, a.WorkingPath)

			if _, err := Eject(context.Background(), s.d, s.p, a.WorkingPath); err != nil {
				t.Errorf("eject: %v", err)
			}
		})
	}
}

// An explicit push URL wins over the remote's URL, and Git hands it on to other
// worktrees: `git worktree add` copies it, and the shared config applies to all.
func TestInitInBareStoreReplacesAnInheritedPushURL(t *testing.T) {
	t.Run("copied from another worktree", func(t *testing.T) {
		s := newBareStore(t)
		a := s.initFresh(t, s.add(t, s.dir, "a"))
		s.git(t, a.WorkingPath, "config", "--worktree", "remote."+RemoteName+".pushurl", s.p.RepoDir(a.ID))
		b := s.initFresh(t, s.add(t, a.WorkingPath, "b"))
		s.assertWired(t, a, b)
	})

	t.Run("in the shared config", func(t *testing.T) {
		s := newBareStore(t)
		a := s.initFresh(t, s.add(t, s.dir, "a"))
		s.git(t, a.WorkingPath, "config", "remote."+RemoteName+".pushurl", s.p.RepoDir(a.ID))
		b := s.initFresh(t, s.add(t, s.dir, "b"))
		s.assertWired(t, a, b)
	})
}

func TestCheckPushTargetAcceptsAFileURLOfTheGateOnly(t *testing.T) {
	s := newBareStore(t)
	ctx := context.Background()
	a := s.initFresh(t, s.add(t, s.dir, "a"))
	b := s.initFresh(t, s.add(t, s.dir, "b"))
	gateDir := s.p.RepoDir(a.ID)
	fileURL := func(path string) string {
		return "file:///" + strings.TrimPrefix(filepath.ToSlash(path), "/")
	}
	encoded := strings.Replace(fileURL(gateDir), "/repos/", "/%72epos/", 1)

	for _, tc := range []struct {
		url    string
		accept bool
	}{
		{fileURL(gateDir), true},
		{encoded, true}, // Git percent-decodes file URLs
		{fileURL(s.p.RepoDir(b.ID)), false},
		{strings.Replace(fileURL(gateDir), "file:///", "file://host/", 1), false},
		{strings.Replace(fileURL(gateDir), "file:///", "ssh://host/", 1), false},
	} {
		s.git(t, a.WorkingPath, "config", "--worktree", "remote."+RemoteName+".pushurl", tc.url)
		if tc.accept {
			// Git itself is the oracle for where the URL leads.
			s.git(t, a.WorkingPath, "push", "--dry-run", RemoteName, "HEAD:refs/heads/probe")
		}
		if err := CheckPushTarget(ctx, a.WorkingPath, gateDir); (err == nil) != tc.accept {
			t.Errorf("push URL %s: err %v, want accepted %v", tc.url, err, tc.accept)
		}
	}
}
