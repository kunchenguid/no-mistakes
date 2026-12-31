package cli

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kunchenguid/no-mistakes/internal/db"
	"github.com/kunchenguid/no-mistakes/internal/gate"
	"github.com/kunchenguid/no-mistakes/internal/ipc"
	"github.com/kunchenguid/no-mistakes/internal/wizard"
)

// Issue #1982: the no-mistakes remote can name another worktree's gate, for
// example after `git worktree move` or in a bare repository wired by an older
// version. Every push the CLI makes itself must go to the gate registered for
// the current checkout.

// foreignGateFixture is a registered checkout with one commit its gate does
// not have, whose no-mistakes remote names the gate of another repository.
func foreignGateFixture(t *testing.T) (env *axiEnv, launched *[]string, head, ownGate, otherGate string) {
	t.Helper()
	launched = olderDaemonFixture(t, func() (interface{}, error) {
		return &ipc.ProbeOmitIntentResult{OK: true}, nil
	}, serveTranscriptHomesProbe)
	env, err := openAxiRunEnv()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(env.close)
	local := env.repo.WorkingPath
	ownGate, otherGate = env.p.RepoDir(env.repo.ID), env.p.RepoDir("sibling")
	for _, dir := range []string{ownGate, otherGate} {
		cliGit(t, local, "clone", "--bare", local, dir)
		cliGit(t, dir, "config", "receive.advertisePushOptions", "true")
	}
	cliGit(t, local, "remote", "add", gate.RemoteName, otherGate)
	cliGit(t, local, "commit", "--allow-empty", "-m", "new submission")
	return env, launched, cliGit(t, local, "rev-parse", "HEAD"), ownGate, otherGate
}

// wizardPush pushes branch the way the setup wizard does.
func wizardPush(t *testing.T, env *axiEnv, branch string) error {
	t.Helper()
	previous := wizardRun
	wizardRun = func(cfg wizard.Config) (wizard.Result, error) {
		return wizard.Result{}, cfg.Push(cfg.Context, branch)
	}
	t.Cleanup(func() { wizardRun = previous })
	state, err := detectRepoState(context.Background(), env.repo)
	if err != nil {
		t.Fatal(err)
	}
	_, err = runWizard(context.Background(), env.p, state, nil)
	return err
}

var gatePushLaunches = []string{"ordinary", "proof", "wizard"}

// launchGatePush pushes the fixture's branch through one of the CLI's paths.
func launchGatePush(t *testing.T, env *axiEnv, launch, head string) (err error) {
	t.Helper()
	switch launch {
	case "ordinary":
		_, err = triggerRun(context.Background(), env, "feature/omit", nil, "goal", "", false, "", nil)
	case "proof":
		_, err = triggerProofRun(context.Background(), env, "feature/omit", head, nil, "goal", "", false, "nonce", "generation", "", nil, db.RunPRText{})
	case "wizard":
		err = wizardPush(t, env, "feature/omit")
	}
	return err
}

// init in one worktree of a bare repository removes the shared remote an older
// version wrote, so a sibling that was not re-initialized yet has none.
func TestMissingGateRemoteIsRefusedWithGuidance(t *testing.T) {
	for _, launch := range gatePushLaunches {
		t.Run(launch, func(t *testing.T) {
			env, launched, head, ownGate, _ := foreignGateFixture(t)
			cliGit(t, env.repo.WorkingPath, "remote", "remove", gate.RemoteName)
			before := cliGit(t, ownGate, "show-ref")

			err := launchGatePush(t, env, launch, head)
			if err == nil || !strings.Contains(err.Error(), "no-mistakes init") {
				t.Errorf("push without a gate remote must be refused with the command that adds it, got: %v", err)
			}
			if after := cliGit(t, ownGate, "show-ref"); after != before {
				t.Errorf("refused push changed the gate: before %s, after %s", before, after)
			}
			if len(*launched) != 0 {
				t.Errorf("refused push still asked the daemon to launch: %v", *launched)
			}
		})
	}
}

func TestGateRemoteOfAnotherRepoIsRefusedBeforePush(t *testing.T) {
	for _, launch := range gatePushLaunches {
		t.Run(launch, func(t *testing.T) {
			env, launched, head, ownGate, otherGate := foreignGateFixture(t)
			ownBefore, otherBefore := cliGit(t, ownGate, "show-ref"), cliGit(t, otherGate, "show-ref")

			err := launchGatePush(t, env, launch, head)

			if err == nil {
				t.Error("push through another repository's gate must be refused")
			} else {
				for _, want := range []string{otherGate, "no-mistakes init"} {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("refusal must name %q, got: %v", want, err)
					}
				}
			}
			if after := cliGit(t, otherGate, "show-ref"); after != otherBefore {
				t.Errorf("push landed in the other gate: before %s, after %s", otherBefore, after)
			}
			if after := cliGit(t, ownGate, "show-ref"); after != ownBefore {
				t.Errorf("refused push changed the own gate: before %s, after %s", ownBefore, after)
			}
			if len(*launched) != 0 {
				t.Errorf("refused push still asked the daemon to launch: %v", *launched)
			}
		})
	}
}

// Two homes sharing one .git reach their own gates through url.insteadOf, so
// the check must judge the URL Git resolves, not the configured one.
func TestGateRemoteMappedOntoOwnGateIsAccepted(t *testing.T) {
	env, _, head, ownGate, otherGate := foreignGateFixture(t)
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(t.TempDir(), "gitconfig"))
	cliGit(t, env.repo.WorkingPath, "config", "--global", "url."+ownGate+".insteadOf", otherGate)

	if err := wizardPush(t, env, "feature/omit"); err != nil {
		t.Fatalf("push through the mapped remote: %v", err)
	}
	if got := cliGit(t, ownGate, "rev-parse", "refs/heads/feature/omit"); got != head {
		t.Fatalf("own gate has %s, want %s", got, head)
	}
}
