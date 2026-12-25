package steps

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/kunchenguid/no-mistakes/internal/config"
	"github.com/kunchenguid/no-mistakes/internal/pipeline"
	"github.com/kunchenguid/no-mistakes/internal/shellenv"
	"github.com/kunchenguid/no-mistakes/internal/shellenv/memscopetest"
)

const lintOOMScopeMiB = 256
const lintOOMAllocator = "exec python3 -c 'bytearray(1024*1024*1024)'"

func TestLintStep_OOMAttribution(t *testing.T) {
	if os.Getenv("NM_LINT_OOM_INNER") != "1" {
		if _, err := exec.LookPath("python3"); err != nil {
			t.Skip(err)
		}
		memscopetest.RequireDelegatedMemoryLimit(t, lintOOMScopeMiB)
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, "systemd-run", "--user", "--scope", "--quiet",
			"-p", "MemoryMax="+strconv.Itoa(lintOOMScopeMiB)+"M",
			"-p", "MemorySwapMax=0",
			"-p", "OOMPolicy=continue",
			"--", os.Args[0], "-test.run", "^"+t.Name()+"$", "-test.v")
		cmd.Env = append(os.Environ(), "NM_LINT_OOM_INNER=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("scoped run: %v\n%s", err, out)
		}
		return
	}

	for _, check := range []struct {
		name  string
		local bool
	}{
		{"configured command", false},
		{"local check", true},
	} {
		t.Run(check.name+"/killed by OOM", func(t *testing.T) {
			sctx := newLintOOMContext(t, lintOOMAllocator, check.local)
			ctx, cancel := context.WithTimeout(sctx.Ctx, 15*time.Second)
			defer cancel()
			sctx.Ctx = ctx
			outcome, err := (&LintStep{}).Execute(sctx)
			if outcome != nil || !errors.Is(err, shellenv.ErrOutOfMemory) || !strings.Contains(err.Error(), "killed by SIGKILL") {
				t.Fatalf("Lint returned (%+v, %v), want a SIGKILL error with the OOM diagnosis", outcome, err)
			}
		})
		t.Run(check.name+"/cancellation after unrelated OOM kill", func(t *testing.T) {
			const command = "trap 'exit 137' TERM; echo $$ > lint-started; sleep 30 & wait"
			sctx := newLintOOMContext(t, command, check.local)
			deadline, stop := context.WithTimeout(sctx.Ctx, 15*time.Second)
			defer stop()
			ctx, cancel := context.WithCancel(deadline)
			sctx.Ctx = ctx
			var outcome *pipeline.StepOutcome
			var lintErr error
			done := make(chan struct{})
			go func() {
				defer close(done)
				outcome, lintErr = (&LintStep{}).Execute(sctx)
			}()
			defer func() {
				cancel()
				<-done
			}()

			waitForIntFile(t, filepath.Join(sctx.WorkDir, "lint-started"), 5*time.Second)
			before, ok := shellenv.OOMKillBaseline()
			if !ok {
				t.Fatal("could not read the scope's OOM kill counter")
			}
			allocator := exec.CommandContext(deadline, "sh", "-c", shellenv.OwnOOMScoreScript(lintOOMAllocator))
			if err := allocator.Run(); err == nil || allocator.ProcessState == nil || allocator.ProcessState.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
				t.Fatalf("separate allocator returned %v, want SIGKILL", err)
			}
			after, ok := shellenv.OOMKillBaseline()
			if !ok || after <= before {
				t.Fatalf("scope OOM kill counter = %d (readable: %t), want an increase from %d", after, ok, before)
			}
			cancel()
			<-done
			if lintErr != nil || outcome == nil || outcome.ExitCode != 137 {
				t.Fatalf("Lint returned (%+v, %v), want cancellation exit 137", outcome, lintErr)
			}
		})
	}
}

func newLintOOMContext(t *testing.T, command string, local bool) *pipeline.StepContext {
	t.Helper()
	dir, base, head := setupGitRepo(t)
	sctx := newTestContextWithDBRecords(t, noAgentCalls(t), dir, base, head, config.Commands{Lint: command})
	if local {
		sctx.Config.Commands.Lint = "exit 0"
		sctx.Config.CommandOverrides = map[string]config.CommandOverride{"lint": {Additional: []string{command}}}
	}
	return sctx
}
