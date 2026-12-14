package daemon

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kunchenguid/no-mistakes/internal/db"
	"github.com/kunchenguid/no-mistakes/internal/git"
	"github.com/kunchenguid/no-mistakes/internal/ipc"
	"github.com/kunchenguid/no-mistakes/internal/paths"
	"github.com/kunchenguid/no-mistakes/internal/pipeline"
	"github.com/kunchenguid/no-mistakes/internal/types"
)

// resumeStep passes, failing or blocking only on the execution it is armed
// for. Test also writes an evidence file, so a carried Test has evidence to
// prove.
type resumeStep struct {
	name  types.StepName
	runs  atomic.Int32
	mu    sync.Mutex
	fail  bool
	park  bool
	block chan struct{}
	after func(*pipeline.StepContext) error
}

func (s *resumeStep) Name() types.StepName { return s.name }

func (s *resumeStep) Execute(sctx *pipeline.StepContext) (*pipeline.StepOutcome, error) {
	s.runs.Add(1)
	s.mu.Lock()
	fail, park, block, after := s.fail, s.park, s.block, s.after
	s.fail, s.park, s.block, s.after = false, false, nil, nil
	s.mu.Unlock()
	if park {
		return &pipeline.StepOutcome{NeedsApproval: true, Findings: `{"findings":[],"summary":"needs a decision"}`}, nil
	}
	if block != nil {
		close(block)
		<-sctx.Ctx.Done()
		return nil, sctx.Ctx.Err()
	}
	if after != nil {
		if err := after(sctx); err != nil {
			return nil, err
		}
	}
	if fail {
		return nil, errors.New("2 tests failed")
	}
	if s.name == types.StepTest {
		if err := os.MkdirAll(sctx.EvidenceDir, 0o755); err != nil {
			return nil, err
		}
		if err := os.WriteFile(filepath.Join(sctx.EvidenceDir, "result.txt"), []byte("ok"), 0o644); err != nil {
			return nil, err
		}
	}
	return &pipeline.StepOutcome{ReviewApprovedHeadSHA: sctx.Run.HeadSHA}, nil
}

func (s *resumeStep) arm(fail bool, block chan struct{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.fail, s.block = fail, block
}

// resumeFixture is a feature branch on top of main whose pipeline is Rebase,
// Review, Test, Document and Lint, with rerun_resume on unless the global
// configuration says otherwise.
type resumeFixture struct {
	p          *paths.Paths
	d          *db.DB
	repo       *db.Repo
	main       string
	head       string
	steps      map[types.StepName]*resumeStep
	client     *ipc.Client
	prBase     string
	baseRemote string
	rerunBase  string
}

var resumeSteps = []types.StepName{types.StepRebase, types.StepReview, types.StepTest, types.StepDocument, types.StepLint}

func newResumeFixture(t *testing.T, globalYAML string) *resumeFixture {
	t.Helper()
	f := &resumeFixture{steps: map[types.StepName]*resumeStep{}}
	var pipelineSteps []pipeline.Step
	for _, name := range resumeSteps {
		step := &resumeStep{name: name}
		f.steps[name] = step
		pipelineSteps = append(pipelineSteps, step)
	}
	f.p, f.d = startTestDaemonWithSteps(t, func() []pipeline.Step { return pipelineSteps })
	f.repo, f.main = setupTestGitRepo(t, f.p, f.d, "resume-repo")
	global, err := os.ReadFile(f.p.ConfigFile())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.p.ConfigFile(), append(global, []byte(globalYAML)...), 0o644); err != nil {
		t.Fatal(err)
	}
	gitCmd(t, f.repo.WorkingPath, "checkout", "-b", "feature")
	f.head = f.commit(t, "feature.txt")
	client, err := ipc.Dial(f.p.Socket())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close() })
	f.client = client
	return f
}

// commit commits a new file on the checked-out branch and pushes it to the
// gate without starting a run.
func (f *resumeFixture) commit(t *testing.T, name string) string {
	t.Helper()
	if err := os.WriteFile(filepath.Join(f.repo.WorkingPath, name), []byte(name), 0o644); err != nil {
		t.Fatal(err)
	}
	gitCmd(t, f.repo.WorkingPath, "add", name)
	gitCmd(t, f.repo.WorkingPath, "commit", "-m", name)
	branch := gitOutput(t, f.repo.WorkingPath, "rev-parse", "--abbrev-ref", "HEAD")
	gitCmd(t, f.repo.WorkingPath, "push", "gate", "HEAD:refs/heads/"+branch)
	return gitOutput(t, f.repo.WorkingPath, "rev-parse", "HEAD")
}

func (f *resumeFixture) push(t *testing.T) string {
	t.Helper()
	var result ipc.PushReceivedResult
	if err := f.client.Call(ipc.MethodPushReceived, &ipc.PushReceivedParams{Gate: f.p.RepoDir(f.repo.ID), Ref: "refs/heads/feature", Old: f.main, New: f.head, PRBaseBranch: f.prBase}, &result); err != nil {
		t.Fatal(err)
	}
	return result.RunID
}

func (f *resumeFixture) rerun(t *testing.T) *db.Run {
	t.Helper()
	var result ipc.RerunResult
	if err := f.client.Call(ipc.MethodRerun, &ipc.RerunParams{RepoID: f.repo.ID, Branch: "feature", BaseRemote: f.baseRemote, PRBaseBranch: f.rerunBase}, &result); err != nil {
		t.Fatalf("rerun: %v", err)
	}
	return waitForRunTerminalState(t, f.d, result.RunID)
}

// failAt runs the pipeline once with step failing on a change-level error.
func (f *resumeFixture) failAt(t *testing.T, step types.StepName) *db.Run {
	t.Helper()
	f.steps[step].arm(true, nil)
	run := waitForRunTerminalState(t, f.d, f.push(t))
	if run.Status != types.RunFailed {
		t.Fatalf("first run = %s, want failed in %s", run.Status, step)
	}
	return run
}

func (f *resumeFixture) counts() map[types.StepName]int32 {
	counts := map[types.StepName]int32{}
	for name, step := range f.steps {
		counts[name] = step.runs.Load()
	}
	return counts
}

// assertResumed requires rerun to have carried every step before from and
// executed from and every later step exactly once more.
func (f *resumeFixture) assertResumed(t *testing.T, source, rerun *db.Run, from types.StepName, before map[types.StepName]int32) {
	t.Helper()
	if rerun.Status != types.RunCompleted {
		t.Fatalf("rerun = %s (%v), want completed", rerun.Status, rerun.Error)
	}
	rows, err := f.d.GetStepsByRun(rerun.ID)
	if err != nil {
		t.Fatal(err)
	}
	after := f.counts()
	for _, row := range rows {
		carried := row.StepName.Order() < from.Order()
		if carried != (row.CarriedFrom != nil) {
			t.Errorf("step %s carried_from = %v, want carried %v", row.StepName, row.CarriedFrom, carried)
		}
		want := before[row.StepName] + 1
		if carried {
			want = before[row.StepName]
		}
		if after[row.StepName] != want {
			t.Errorf("step %s executed %d times in all, want %d", row.StepName, after[row.StepName], want)
		}
	}
	link, err := f.d.GetRunRetry(rerun.ID)
	if err != nil || link == nil || link.SourceRunID != source.ID || link.StepName != from {
		t.Fatalf("resume link = %+v (err %v), want %s of run %s", link, err, from, source.ID)
	}
}

// assertFullValidation requires rerun to have executed every step again.
func (f *resumeFixture) assertFullValidation(t *testing.T, rerun *db.Run, before map[types.StepName]int32) {
	t.Helper()
	if rerun.Status != types.RunCompleted {
		t.Fatalf("rerun = %s (%v), want completed", rerun.Status, rerun.Error)
	}
	after := f.counts()
	for _, name := range resumeSteps {
		if after[name] != before[name]+1 {
			t.Errorf("step %s executed %d times in all, want %d: a full validation runs it again", name, after[name], before[name]+1)
		}
	}
	if link, err := f.d.GetRunRetry(rerun.ID); err != nil || link != nil {
		t.Fatalf("rerun link = %+v (err %v), want none", link, err)
	}
}

const rerunResumeOn = "rerun_resume: true\n"

func TestRerunResumesFromTheFailedStepWhateverItsCause(t *testing.T) {
	for _, step := range []types.StepName{types.StepTest, types.StepDocument, types.StepLint} {
		t.Run(string(step), func(t *testing.T) {
			f := newResumeFixture(t, rerunResumeOn)
			source := f.failAt(t, step)
			before := f.counts()
			f.assertResumed(t, source, f.rerun(t), step, before)
		})
	}
}

func TestRerunResumesWithEvalProvenanceCaptureOff(t *testing.T) {
	f := newResumeFixture(t, rerunResumeOn+"eval:\n  capture_provenance: false\n")
	source := f.failAt(t, types.StepLint)
	before := f.counts()
	f.assertResumed(t, source, f.rerun(t), types.StepLint, before)
}

func TestRerunResumesAReviewThatFailedAfterItRecordedARound(t *testing.T) {
	f := newResumeFixture(t, rerunResumeOn)
	source := f.failAt(t, types.StepTest)
	rows, err := f.d.GetStepsByRun(source.ID)
	if err != nil {
		t.Fatal(err)
	}
	// Review recorded its round and then failed, so Test never ran.
	if err := f.d.ResetStepsFrom(source.ID, types.StepTest.Order()); err != nil {
		t.Fatal(err)
	}
	if err := f.d.FailStep(rows[1].ID, "review findings could not be parsed", 1); err != nil {
		t.Fatal(err)
	}
	before := f.counts()
	f.assertResumed(t, source, f.rerun(t), types.StepReview, before)
}

func TestRerunResumesTheRunItSupersedes(t *testing.T) {
	f := newResumeFixture(t, rerunResumeOn)
	blocked := make(chan struct{})
	f.steps[types.StepTest].arm(false, blocked)
	sourceID := f.push(t)
	<-blocked
	before := f.counts()
	rerun := f.rerun(t)
	source, err := f.d.GetRun(sourceID)
	if err != nil {
		t.Fatal(err)
	}
	if source.Status != types.RunCancelled || source.Error == nil || *source.Error != types.RunCancelReasonSuperseded {
		t.Fatalf("source = %s (%v), want superseded", source.Status, source.Error)
	}
	f.assertResumed(t, source, rerun, types.StepTest, before)
}

func TestRerunResumesARunItSupersedesAtAGate(t *testing.T) {
	f := newResumeFixture(t, rerunResumeOn)
	f.steps[types.StepTest].mu.Lock()
	f.steps[types.StepTest].park = true
	f.steps[types.StepTest].mu.Unlock()
	sourceID := f.push(t)
	waitForParked(t, f.d, sourceID)
	before := f.counts()
	rerun := f.rerun(t)
	source, err := f.d.GetRun(sourceID)
	if err != nil {
		t.Fatal(err)
	}
	if source.Status != types.RunCancelled {
		t.Fatalf("source = %s, want superseded", source.Status)
	}
	f.assertResumed(t, source, rerun, types.StepTest, before)
}

func TestRerunResumeStampFence(t *testing.T) {
	for _, tc := range []struct {
		name    string
		prepare func(t *testing.T, f *resumeFixture)
		change  func(t *testing.T, f *resumeFixture, source *db.Run)
		failed  types.StepName
		resumes bool
	}{
		{name: "all equal", resumes: true},
		{name: "head", change: func(t *testing.T, f *resumeFixture, _ *db.Run) {
			f.head = f.commit(t, "later.txt")
		}},
		{name: "housekeeping head", prepare: armHousekeepingCommit},
		{name: "failed housekeeping head", prepare: armHousekeepingCommit, failed: types.StepDocument},
		{name: "base ref", change: func(t *testing.T, f *resumeFixture, _ *db.Run) { f.rerunBase = "main" }},
		{name: "release base", change: func(t *testing.T, f *resumeFixture, _ *db.Run) {
			gitCmd(t, f.repo.WorkingPath, "checkout", "release")
			f.commit(t, "upstream.txt")
			if got := gitOutput(t, f.p.RepoDir(f.repo.ID), "rev-parse", "refs/heads/main"); got != f.main {
				t.Fatal("main moved")
			}
		}},
		{name: "destination", change: func(t *testing.T, f *resumeFixture, _ *db.Run) {
			custom := filepath.Join(t.TempDir(), "custom.git")
			gitCmd(t, "", "clone", "--bare", f.p.RepoDir(f.repo.ID), custom)
			gitCmd(t, custom, "symbolic-ref", "HEAD", "refs/heads/main")
			gitCmd(t, f.repo.WorkingPath, "remote", "add", "custom", custom)
			f.baseRemote = "custom"
		}},
		{name: "destination and base", change: func(t *testing.T, f *resumeFixture, _ *db.Run) {
			custom := filepath.Join(t.TempDir(), "custom.git")
			gitCmd(t, "", "clone", "--bare", f.p.RepoDir(f.repo.ID), custom)
			gitCmd(t, custom, "symbolic-ref", "HEAD", "refs/heads/main")
			gitCmd(t, custom, "update-ref", "refs/heads/release", f.head)
			gitCmd(t, f.repo.WorkingPath, "remote", "add", "custom", custom)
			f.baseRemote = "custom"
		}},
		{name: "config", change: func(t *testing.T, f *resumeFixture, _ *db.Run) {
			global, err := os.ReadFile(f.p.ConfigFile())
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(f.p.ConfigFile(), append(global, []byte("agent_timeout: 31m\n")...), 0o644); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "trusted config", change: func(t *testing.T, f *resumeFixture, _ *db.Run) {
			gitCmd(t, f.repo.WorkingPath, "checkout", "main")
			f.commit(t, "trusted-only.txt")
		}},
		{name: "evidence", change: func(t *testing.T, f *resumeFixture, source *db.Run) {
			if err := os.WriteFile(filepath.Join(source.EvidencePath(), "late.txt"), []byte("late"), 0o644); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "missing stamp", change: func(t *testing.T, f *resumeFixture, source *db.Run) {
			rows, err := f.d.GetStepsByRun(source.ID)
			if err != nil {
				t.Fatal(err)
			}
			if err := f.d.SetStepValidationStamp(rows[2].ID, nil); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newResumeFixture(t, rerunResumeOn)
			f.prBase = "release"
			gitCmd(t, f.repo.WorkingPath, "branch", "release", f.main)
			gitCmd(t, f.repo.WorkingPath, "push", "gate", "release")
			if tc.prepare != nil {
				tc.prepare(t, f)
			}
			failed := tc.failed
			if failed == "" {
				failed = types.StepLint
			}
			source := f.failAt(t, failed)
			rows, err := f.d.GetStepsByRun(source.ID)
			if err != nil {
				t.Fatal(err)
			}
			var tested db.ValidationStamp
			if rows[2].ValidationStamp == nil || json.Unmarshal([]byte(*rows[2].ValidationStamp), &tested) != nil || tested.HeadSHA != f.head || tested.BaseRef != "release" || tested.BaseSHA != f.main || tested.EvidenceDigest == "" {
				t.Fatalf("Test did not stamp its actual input and evidence: %+v", tested)
			}
			if tc.change != nil {
				tc.change(t, f, source)
			}
			before := f.counts()
			if tc.resumes {
				f.assertResumed(t, source, f.rerun(t), failed, before)
			} else {
				f.assertFullValidation(t, f.rerun(t), before)
			}
		})
	}
}

func armHousekeepingCommit(t *testing.T, f *resumeFixture) {
	t.Helper()
	step := f.steps[types.StepDocument]
	step.mu.Lock()
	step.after = func(sctx *pipeline.StepContext) error {
		if err := os.WriteFile(filepath.Join(sctx.WorkDir, "housekeeping.txt"), []byte("housekeeping"), 0o644); err != nil {
			return err
		}
		if err := git.CommitAll(sctx.Ctx, sctx.WorkDir, "housekeeping"); err != nil {
			return err
		}
		head, err := git.HeadSHA(sctx.Ctx, sctx.WorkDir)
		if err != nil {
			return err
		}
		if err := sctx.DB.UpdateRunHeadSHA(sctx.Run.ID, head); err != nil {
			return err
		}
		sctx.Run.HeadSHA = head
		return nil
	}
	step.mu.Unlock()
}

func TestRerunFallsBackWhenCarriedConversationWasRemoved(t *testing.T) {
	f := newResumeFixture(t, rerunResumeOn)
	source := f.failAt(t, types.StepTest)
	rows, err := f.d.GetStepsByRun(source.ID)
	if err != nil {
		t.Fatal(err)
	}
	findings := reviewQuestionFindings
	if _, err := f.d.InsertReviewStepRound(rows[1].ID, 2, "initial", &findings, nil, source.HeadSHA, 1); err != nil {
		t.Fatal(err)
	}
	before := f.counts()
	f.assertFullValidation(t, f.rerun(t), before)
}

func TestRerunWithoutRerunResumeValidatesFromTheStart(t *testing.T) {
	f := newResumeFixture(t, "rerun_resume: false\n")
	f.failAt(t, types.StepTest)
	before := f.counts()
	f.assertFullValidation(t, f.rerun(t), before)
}

func TestTestRecordsNoEvidenceDigestWithoutRerunResume(t *testing.T) {
	f := newResumeFixture(t, "rerun_resume: false\n")
	source := f.failAt(t, types.StepLint)
	rows, err := f.d.GetStepsByRun(source.ID)
	if err != nil {
		t.Fatal(err)
	}
	if rows[2].ValidationStamp != nil {
		t.Fatalf("test evidence digest = %q, want none recorded without rerun_resume", *rows[2].ValidationStamp)
	}
	f = newResumeFixture(t, rerunResumeOn)
	source = f.failAt(t, types.StepLint)
	if rows, err = f.d.GetStepsByRun(source.ID); err != nil || rows[2].ValidationStamp == nil {
		t.Fatalf("test row = %+v (err %v), want an evidence digest under rerun_resume", rows[2], err)
	}
}

func TestProveResumeLaunchRequiresTheRunsOwnLaunch(t *testing.T) {
	intent := "keep it"
	source := &db.Run{Intent: &intent}
	same := resumeRequest{intent: intent}
	if err := proveResumeLaunch(source, same); err != nil {
		t.Fatalf("same launch refused: %v", err)
	}
	adopt := same
	adopt.intent = ""
	if err := proveResumeLaunch(source, adopt); err != nil {
		t.Fatalf("a launch adopting the run's intent refused: %v", err)
	}
	for name, change := range map[string]func(*resumeRequest){
		"intent": func(r *resumeRequest) { r.intent = "something else" },
		"skip":   func(r *resumeRequest) { r.skipSteps = []types.StepName{types.StepTest} },
	} {
		req := same
		change(&req)
		if err := proveResumeLaunch(source, req); err == nil {
			t.Errorf("%s change: resume proven, want refused", name)
		}
	}
}
