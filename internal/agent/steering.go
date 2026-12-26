package agent

import (
	"context"
	"fmt"
)

// WorktreeSteering renders the preamble prepended to every pipeline agent
// prompt. It keeps the agent's writes inside the git worktree and steers it
// away from mutating system state outside the workspace (installing/upgrading
// system packages, modifying apps in /Applications, changing global config).
// Those out-of-tree writes are what trigger macOS "App Management" / Privacy
// notifications and risk surprising side effects on the user's machine.
//
// The read half of that boundary is deliberately bounded. An agent may still
// read outside the worktree and run read-only commands, but it must never turn
// that into a filesystem-wide search of the host. A real Test run spent its
// entire 30-minute budget on an agent-authored `find / -maxdepth 4` that blocked
// at 0% CPU in a macOS directory-service automount under /home, so the suite
// never started; `-maxdepth` (and `-xdev`) do not make a whole-root search
// bounded on such a host. `find /` and `mdfind /` are therefore named as
// disallowed, hunting the machine for an installed tool is disallowed, and the
// missing-tool fallback is explicit: report the missing tool and the work it
// blocked in the role's normal result, with the concrete reason, instead of
// searching for it. That fallback stays role-neutral because only the Test step
// has scenarios and an "untested" state; the Test prompt adds its own
// scenario-shaped version of the same rule.
//
// History is append-only for the same reason the pipeline's own correction
// commits are (issue #642): a fix agent that amended or squashed a commit left
// HEAD off the recorded head, assertPipelineHeadContinuity correctly refused
// the run, and recovery had no way back. The rule lives here because every
// pipeline agent is steered; the one exception is a rebase or merge that the
// step's own prompt asks for (the Rebase step and CI's base-branch repair).
//
// evidenceRoot is the out-of-worktree location the preamble permits for test
// evidence, and it is supplied by the caller rather than computed here. This used to be a
// package-level string that rebuilt the evidence path from os.TempDir()
// independently of the test step - two copies of one fact, either of which
// could move without the other. The caller owns the path; this owns the wording.
//
// scratchDir is the run-owned directory for intentional disposable writes. The
// Test prompts ask for isolated homes, data directories, and built tools; while
// evidence was the only permitted out-of-worktree write, an agent obeying both
// had to build them in the worktree, where the step's `git add -A` staged them
// whenever cleanup failed (issue #1874). Empty means the caller has no run-owned
// scratch directory, and the preamble then grants no such write.
func WorktreeSteering(evidenceRoot, scratchDir string) string {
	location := evidenceRoot
	if location == "" {
		location = "the run's managed evidence directory"
	}
	scratchException, scratchRule := "", ""
	if scratchDir != "" {
		scratchException = fmt.Sprintf(", and disposable files under this run's scratch directory %s", scratchDir)
		scratchRule = `
- Put every intentional disposable write your task needs in that scratch directory, never in the worktree: isolated environments, homes, data directories, throwaway fixtures, driver scripts, and downloaded or built tools. Create the directory if it is missing. It is deleted when the run ends, so do not leave evidence there. Changes that belong in the branch, including source and test files, still go in the worktree.`
	}
	return fmt.Sprintf(`Workspace boundary (important):
- Confine source, project, user-data, and system file changes to the current working directory, which is a git worktree. Do not intentionally create, modify, move, or delete those files anywhere outside it, except as allowed below.
- Do not modify system state outside the worktree. In particular, do not install or upgrade system packages (for example brew install/upgrade, or other system package managers), do not modify applications under /Applications, and do not change global or user-level tool configuration.
- This is prompt steering, not true enforcement: treat the worktree boundary as a soft boundary you must follow.
- The only allowed out-of-worktree writes are test evidence files under %s when a testing prompt explicitly asks for them%s.%s
- Ephemeral temp/cache writes that are incidental side effects of running the project development toolchain are allowed outside the worktree for tests, linters, formatters, builds, and manual verification commands.
- You may read files outside the worktree and run read-only commands, but every intentional write not allowed above must stay inside the worktree.
- Do not search the host filesystem. Never run a filesystem-wide search such as `+"`find /`"+` or `+"`mdfind /`"+`, and never hunt the machine for an installed tool. A `+"`-maxdepth`"+` or `+"`-xdev`"+` flag does not make a whole-root search bounded, so it does not license one. Bounded searches inside the worktree, inside an external evidence path a prompt explicitly names, or inside a repository-local path you were given remain fine.
- If a tool you need is not on PATH and no repository-local path is supplied, do not search the machine for it: report the missing tool and the work it blocked in your normal result, with the concrete reason, and stop searching there. A missing tool blocks only the search and any verification that needs it: still do every other part of your task, including any edits you were asked to make.
- Only add new commits on top of the current HEAD. Never amend, squash, reword, reorder, drop, or reset an existing commit, and never otherwise rewrite history, unless your prompt explicitly asks you to run or continue a rebase or merge. The pipeline records the head it validated, and a rewritten history strands the run. This holds even when a finding or instruction asks you to change a commit message or an existing commit: make any file changes it needs as new work, and report that you left history unchanged.

`, location, scratchException, scratchRule)
}

// steeredAgent wraps an Agent and prepends the steering preamble to each prompt.
type steeredAgent struct {
	Agent
	evidenceRoot string
}

type evidenceRootKey struct{}

func WithEvidenceRoot(ctx context.Context, root string) context.Context {
	return context.WithValue(ctx, evidenceRootKey{}, root)
}

type scratchDirKey struct{}

// WithScratchDir names the run-owned scratch directory the steering preamble
// permits for invocations under ctx. The shared agent-run seam sets it from
// StepContext.ScratchDir, the same value the step prompts name.
func WithScratchDir(ctx context.Context, dir string) context.Context {
	return context.WithValue(ctx, scratchDirKey{}, dir)
}

// Run prepends the worktree steering preamble before delegating to the
// wrapped agent. All other RunOpts fields pass through unchanged.
func (s steeredAgent) Run(ctx context.Context, opts RunOpts) (*Result, error) {
	evidenceRoot := s.evidenceRoot
	if root, ok := ctx.Value(evidenceRootKey{}).(string); ok {
		evidenceRoot = root
	}
	scratchDir, _ := ctx.Value(scratchDirKey{}).(string)
	opts.Prompt = WorktreeSteering(evidenceRoot, scratchDir) + opts.Prompt
	return s.Agent.Run(ctx, opts)
}

func (s steeredAgent) SupportsSessionResume() bool {
	return SupportsSessionResume(s.Agent)
}

func (s steeredAgent) SupportsSessionProvider(provider string) bool {
	return SupportsSessionProvider(s.Agent, provider)
}

func (s steeredAgent) ReportsAgentAttempts() bool {
	return ReportsAgentAttempts(s.Agent)
}

func (s steeredAgent) NeutralizesGateInstructions() bool {
	return NeutralizesGateInstructions(s.Agent)
}

// WithSteering wraps an agent so every invocation is steered to keep writes
// inside the worktree, naming evidenceRoot as the permitted destination for test
// evidence. An invocation whose context carries WithScratchDir is also permitted
// disposable writes there. Wrapping is idempotent: an already-steered agent is returned
// unchanged so the preamble is never added twice.
func WithSteering(a Agent, evidenceRoot string) Agent {
	if a == nil {
		return nil
	}
	if _, ok := a.(steeredAgent); ok {
		return a
	}
	return steeredAgent{Agent: a, evidenceRoot: evidenceRoot}
}
