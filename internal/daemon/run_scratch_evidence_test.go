package daemon

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kunchenguid/no-mistakes/internal/config"
	"github.com/kunchenguid/no-mistakes/internal/types"
)

func mustExist(t *testing.T, path, why string) {
	t.Helper()
	if _, err := os.Stat(path); err != nil {
		t.Errorf("%s: %v", why, err)
	}
}

func mustNotExist(t *testing.T, path, why string) {
	t.Helper()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("%s (stat err = %v)", why, err)
	}
}

func TestPinRunEvidenceDirNeverUsesRunScratch(t *testing.T) {
	f := newEvidenceFixture(t)
	nested := filepath.Join(f.p.ScratchDir(), "evidence")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(f.p.ScratchDir(), alias); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	for _, root := range []string{f.p.ScratchDir(), nested, alias} {
		for name, global := range map[string]*config.GlobalConfig{
			"evidence_dir": {EvidenceDir: root},
			"local_root":   {Test: config.TestRaw{Evidence: config.EvidenceRaw{LocalRoot: &root}}},
		} {
			run, err := f.db.InsertRun(f.repo.ID, "new", "head", "base")
			if err != nil {
				t.Fatal(err)
			}
			if err := (&RunManager{db: f.db, paths: f.p}).pinRunEvidenceDir(run, global); err != nil {
				t.Fatal(err)
			}
			if want := filepath.Join(f.p.EvidenceDir(), run.ID); run.EvidencePath() != want {
				t.Errorf("%s %q pinned evidence at %q, want the default %q", name, root, run.EvidencePath(), want)
			}
		}
	}
}

// Earlier versions accepted evidence placement under <NM_HOME>/scratch, so an
// upgraded daemon can find recorded evidence that is, contains, or lies inside
// a directory it would otherwise delete as scratch.
func TestScratchCleanupKeepsRecordedEvidenceUntilRetentionExpiresIt(t *testing.T) {
	for _, tc := range []struct {
		name string
		// place returns where the run recorded its evidence.
		place func(scratch, runID string) (evidence string)
	}{
		{"is", func(scratch, _ string) string { return scratch }},
		{"inside", func(scratch, runID string) string { return filepath.Join(scratch, "evidence", runID) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newEvidenceFixture(t)
			f.root = f.p.ScratchDir()
			owner := f.seed("owner", types.RunCompleted, 0, nil)
			scratch := f.p.RunScratchDir(owner)
			evidence := tc.place(scratch, owner)
			if err := os.MkdirAll(evidence, 0o755); err != nil {
				t.Fatal(err)
			}
			artifact := filepath.Join(evidence, "result.txt")
			if err := os.WriteFile(artifact, []byte("evidence"), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := f.db.SetRunEvidenceDir(owner, evidence); err != nil {
				t.Fatal(err)
			}

			(&RunManager{db: f.db, paths: f.p}).cleanupRunScratch(f.repo.ID, owner)
			mustExist(t, artifact, "end-of-run cleanup deleted recorded evidence")
			cleanupOrphanRunScratch(f.db, f.p)
			mustExist(t, artifact, "startup cleanup deleted recorded evidence")

			roots := evidenceRootsFor(f.p, config.DefaultGlobalConfig(), f.db)
			later := time.Now().Add(48 * time.Hour)
			reapEvidence(f.db, roots[0], evidenceReapPolicy{Retention: 24 * time.Hour}, later, roots[1:]...)
			mustNotExist(t, evidence, "retention did not expire the evidence")
			cleanupOrphanRunScratch(f.db, f.p)
			mustNotExist(t, scratch, "expired evidence still protects the scratch directory")
		})
	}

	t.Run("contains", func(t *testing.T) {
		f := newEvidenceFixture(t)
		f.root = f.p.ScratchDir()
		owner := f.seed("owner", types.RunCompleted, 0, nil)
		other := f.seed("other", types.RunCompleted, 0, map[string]string{"result.txt": "evidence"})
		if err := f.db.SetRunEvidenceDir(owner, f.p.ScratchDir()); err != nil {
			t.Fatal(err)
		}
		(&RunManager{db: f.db, paths: f.p}).cleanupRunScratch(f.repo.ID, other)
		cleanupOrphanRunScratch(f.db, f.p)
		mustExist(t, filepath.Join(f.p.RunScratchDir(other), "result.txt"), "cleanup deleted part of another run's recorded evidence")
	})
}

// evidence_dir could name a directory below the scratch root, whose name is no
// run's, so startup cleanup sees it as an unknown run's leftover.
func TestScratchCleanupKeepsAnEvidenceParentUnderTheScratchRoot(t *testing.T) {
	f := newEvidenceFixture(t)
	f.root = filepath.Join(f.p.ScratchDir(), "evidence")
	runID := f.seed("owner", types.RunCompleted, 0, map[string]string{"result.txt": "evidence"})
	if err := f.db.SetRunEvidenceDir(runID, filepath.Join(f.root, runID)); err != nil {
		t.Fatal(err)
	}
	cleanupOrphanRunScratch(f.db, f.p)
	mustExist(t, filepath.Join(f.root, runID, "result.txt"), "startup cleanup deleted recorded evidence")
}

func TestScratchCleanupKeepsUnrecordedEvidenceUnderTheConfiguredRoot(t *testing.T) {
	f := newEvidenceFixture(t)
	f.root = f.p.ScratchDir()
	legacy := f.seed("legacy", types.RunCompleted, 0, map[string]string{"result.txt": "evidence"})
	recorded := f.seed("recorded", types.RunCompleted, 0, map[string]string{"config": "x"})
	if err := f.db.SetRunEvidenceDir(recorded, filepath.Join(f.p.EvidenceDir(), recorded)); err != nil {
		t.Fatal(err)
	}
	global := "test:\n  evidence:\n    local_root: '" + f.p.ScratchDir() + "'\n"
	if err := os.WriteFile(f.p.ConfigFile(), []byte(global), 0o644); err != nil {
		t.Fatal(err)
	}
	m := &RunManager{db: f.db, paths: f.p}

	m.cleanupRunScratch(f.repo.ID, legacy)
	mustExist(t, filepath.Join(f.p.RunScratchDir(legacy), "result.txt"), "end-of-run cleanup deleted unrecorded evidence")
	cleanupOrphanRunScratch(f.db, f.p)
	mustExist(t, filepath.Join(f.p.RunScratchDir(legacy), "result.txt"), "startup cleanup deleted unrecorded evidence")
	mustNotExist(t, f.p.RunScratchDir(recorded), "scratch of a run with evidence elsewhere survived")

	if err := os.WriteFile(f.p.ConfigFile(), []byte("test: ["), 0o644); err != nil {
		t.Fatal(err)
	}
	m.cleanupRunScratch(f.repo.ID, legacy)
	mustExist(t, filepath.Join(f.p.RunScratchDir(legacy), "result.txt"), "an unreadable config did not keep the files")
}

func TestScratchCleanupKeepsFilesWhenEvidenceRecordsAreUnreadable(t *testing.T) {
	f := newEvidenceFixture(t)
	f.root = f.p.ScratchDir()
	runID := f.seed("owner", types.RunCompleted, 0, map[string]string{"result.txt": "evidence"})
	raw, err := sql.Open("sqlite", f.p.DB())
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	if _, err := raw.Exec(`ALTER TABLE runs RENAME COLUMN evidence_dir TO evidence_dir_unreadable`); err != nil {
		t.Fatal(err)
	}
	(&RunManager{db: f.db, paths: f.p}).cleanupRunScratch(f.repo.ID, runID)
	cleanupOrphanRunScratch(f.db, f.p)
	mustExist(t, filepath.Join(f.p.RunScratchDir(runID), "result.txt"), "unreadable evidence records did not keep the files")
}
