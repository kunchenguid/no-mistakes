package daemon

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kunchenguid/no-mistakes/internal/custody"
	"github.com/kunchenguid/no-mistakes/internal/db"
	"github.com/kunchenguid/no-mistakes/internal/pipeline"
	"github.com/kunchenguid/no-mistakes/internal/types"
)

// parkedTTLRun is a recovered run parked at an ask-user gate on a live
// executor, whose worktree holds one pipeline commit the gate branch lacks.
type parkedTTLRun struct {
	m       *RunManager
	d       *db.DB
	run     *db.Run
	gateDir string
	workDir string
	fixed   string
}

func newParkedTTLRun(t *testing.T) parkedTTLRun {
	t.Helper()
	p, d := newParkedRunEnv(t)
	m := NewRunManager(d, p, func() []pipeline.Step {
		return []pipeline.Step{&mockApprovalStep{name: types.StepDocument}, &mockPassStep{name: types.StepLint}}
	})
	t.Cleanup(m.Shutdown)
	repo, submitted := setupTestGitRepo(t, p, d, "awaiting-ttl")
	run := insertParkedQueueTestRun(t, p, d, repo, "feature/idle", submitted)
	gateDir := p.RepoDir(repo.ID)
	gitCmd(t, gateDir, "update-ref", "refs/heads/"+run.Branch, submitted)
	workDir := p.WorktreeDir(repo.ID, run.ID)
	if err := os.WriteFile(filepath.Join(workDir, "pipeline-fix.txt"), []byte("unpublished pipeline fix\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitCmd(t, workDir, "add", "pipeline-fix.txt")
	gitCmd(t, workDir, "-c", "user.email=test@test.com", "-c", "user.name=Test", "commit", "-m", "unpublished pipeline fix")
	fixed := gitOutput(t, workDir, "rev-parse", "HEAD")
	if err := d.UpdateRunHeadSHA(run.ID, fixed); err != nil {
		t.Fatal(err)
	}
	plans, _ := m.recoverableParkedRuns(context.Background())
	m.resumeRecoveredRuns(plans)
	waitForExecutorParked(t, m, run.ID)
	return parkedTTLRun{m: m, d: d, run: run, gateDir: gateDir, workDir: workDir, fixed: fixed}
}

func waitForExecutorParked(t *testing.T, m *RunManager, runID string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		m.mu.Lock()
		exec := m.executors[runID]
		m.mu.Unlock()
		if exec != nil && exec.AwaitingApproval() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("run %s never parked at its gate", runID)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (r parkedTTLRun) awaitingSince(t *testing.T) time.Time {
	t.Helper()
	run, err := r.d.GetRun(r.run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if run.Status != types.RunRunning || run.AwaitingAgentSince == nil {
		t.Fatalf("run = %s awaiting %v, want running and parked", run.Status, run.AwaitingAgentSince)
	}
	return time.Unix(*run.AwaitingAgentSince, 0)
}

func (r parkedTTLRun) assertStillParked(t *testing.T) {
	t.Helper()
	r.awaitingSince(t)
	if _, err := os.Stat(r.workDir); err != nil {
		t.Fatalf("parked run's worktree is gone: %v", err)
	}
}

func TestAwaitingAgentTTL_PastLimitCancelsKeepingTheHead(t *testing.T) {
	r := newParkedTTLRun(t)
	since := r.awaitingSince(t)

	r.m.cancelExpiredAwaitingAgentRuns(time.Hour, since.Add(time.Hour+time.Second))

	terminal := waitForRunTerminalStatus(t, r.d, r.run.ID)
	if terminal.Status != types.RunCancelled || terminal.Error == nil || *terminal.Error != types.RunCancelReasonAwaitingAgentTimeout {
		t.Fatalf("run = %s %v, want cancelled with %q", terminal.Status, terminal.Error, types.RunCancelReasonAwaitingAgentTimeout)
	}
	if anchored := gitOutput(t, r.gateDir, "rev-parse", custody.RecoveryRef(r.run.ID)); anchored != r.fixed {
		t.Fatalf("recovery ref = %s, want the unpublished head %s", anchored, r.fixed)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := os.Stat(r.workDir); os.IsNotExist(err) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("cancelled run's worktree was not removed")
		}
		time.Sleep(20 * time.Millisecond)
	}
	// The head stays reachable once the worktree is gone.
	gitCmd(t, r.gateDir, "cat-file", "-e", r.fixed+"^{commit}")
}

func TestAwaitingAgentTTL_UncommittedChangesKeepTheRunAndReportIt(t *testing.T) {
	r := newParkedTTLRun(t)
	since := r.awaitingSince(t)
	if err := os.WriteFile(filepath.Join(r.workDir, "in-progress.txt"), []byte("not committed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	oldLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelWarn})))
	defer slog.SetDefault(oldLogger)

	past := since.Add(time.Hour + time.Second)
	r.m.cancelExpiredAwaitingAgentRuns(time.Hour, past)
	r.m.cancelExpiredAwaitingAgentRuns(time.Hour, past.Add(time.Minute))

	r.assertStillParked(t)
	if _, err := os.Stat(filepath.Join(r.workDir, "in-progress.txt")); err != nil {
		t.Fatalf("uncommitted file is gone: %v", err)
	}
	out := logs.String()
	if got := strings.Count(out, "kept running"); got != 1 {
		t.Fatalf("kept-run reports = %d, want exactly one per park; logs:\n%s", got, out)
	}
	if !strings.Contains(out, r.run.ID) || !strings.Contains(out, "uncommitted changes") {
		t.Fatalf("report does not name the run and its uncommitted changes:\n%s", out)
	}
}

func TestAwaitingAgentTTL_AbsentOrNotYetReachedChangesNothing(t *testing.T) {
	r := newParkedTTLRun(t)
	since := r.awaitingSince(t)

	r.m.cancelExpiredAwaitingAgentRuns(0, since.Add(365*24*time.Hour))
	r.m.cancelExpiredAwaitingAgentRuns(time.Hour, since.Add(time.Hour))

	r.assertStillParked(t)
}

func TestAwaitingAgentTTL_RespondResetsTheTimer(t *testing.T) {
	r := newParkedTTLRun(t)
	first := r.awaitingSince(t)
	// awaiting_agent_since has one-second resolution; make the next park's
	// stamp strictly later than the first.
	time.Sleep(time.Until(first.Add(1100 * time.Millisecond)))
	if err := r.m.HandleRespond(r.run.ID, types.StepDocument, types.ActionFix, []string{"approval"}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	var second time.Time
	for {
		run, err := r.d.GetRun(r.run.ID)
		if err != nil {
			t.Fatal(err)
		}
		if run.AwaitingAgentSince != nil && *run.AwaitingAgentSince > first.Unix() {
			second = time.Unix(*run.AwaitingAgentSince, 0)
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("run did not park again after the respond")
		}
		time.Sleep(20 * time.Millisecond)
	}
	waitForExecutorParked(t, r.m, r.run.ID)

	// Past the limit measured from the first park, within it from the second.
	r.m.cancelExpiredAwaitingAgentRuns(time.Second, second.Add(500*time.Millisecond))
	r.assertStillParked(t)

	r.m.cancelExpiredAwaitingAgentRuns(time.Second, second.Add(2*time.Second))
	if terminal := waitForRunTerminalStatus(t, r.d, r.run.ID); terminal.Error == nil || *terminal.Error != types.RunCancelReasonAwaitingAgentTimeout {
		t.Fatalf("run error = %v, want %q once the new park expires", terminal.Error, types.RunCancelReasonAwaitingAgentTimeout)
	}
}

// A repository that hides untracked files from `git status` must not make a
// worktree holding only new files look clean: cancelling force-removes it.
func TestAwaitingAgentTTL_HiddenUntrackedFilesStillKeepTheRun(t *testing.T) {
	r := newParkedTTLRun(t)
	since := r.awaitingSince(t)
	gitCmd(t, r.workDir, "config", "status.showUntrackedFiles", "no")
	if err := os.WriteFile(filepath.Join(r.workDir, "new-file.txt"), []byte("not committed\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	r.m.cancelExpiredAwaitingAgentRuns(time.Hour, since.Add(time.Hour+time.Second))

	r.assertStillParked(t)
	if _, err := os.Stat(filepath.Join(r.workDir, "new-file.txt")); err != nil {
		t.Fatalf("untracked file is gone: %v", err)
	}
}
