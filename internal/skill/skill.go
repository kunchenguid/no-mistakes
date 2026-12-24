// Package skill holds the canonical content of the no-mistakes agent skill.
//
// It is the single source of truth for the skill's identity (name and
// trigger description), SKILL.md body, and on-demand references. The genskill
// tool renders Files() under skills/no-mistakes (verified fresh in CI),
// and the init command installs the same set into the user-level
// agent skill directories under the user's home.
// The CLI's axi home view reuses Description so the two never drift.
package skill

import (
	"strings"

	"github.com/kunchenguid/no-mistakes/internal/gateguidance"
	"github.com/kunchenguid/no-mistakes/internal/testguidance"
)

// Name is the skill directory name and frontmatter name. It must match the
// installed directory so the agent exposes it as the /no-mistakes command.
const Name = "no-mistakes"

// Description is the trigger-shaped frontmatter description: what the skill
// does and when to use it. It is the single most important field for the
// agent's decision to load the skill, so it leads with outcomes and keywords.
const Description = "Validate your code changes through the no-mistakes pipeline - automated code review, tests, lint, docs, push, PR, and CI - before they reach the configured push target. Use when the user asks to run no-mistakes, gate or ship or validate their changes, push safely, asks you to do a task and then validate it, or invokes /no-mistakes."

// Markdown returns the complete SKILL.md document (YAML frontmatter plus body).
// The output is deterministic so it can be regenerated and diff-checked. It is
// the single rendering: the canonical public skill (surfaced by discovery
// tools, e.g. `npx skills add kunchenguid/no-mistakes`) and the copy init
// installs at user level are identical. Older versions vendored a variant with
// `metadata.internal: true` into each target repo to keep the vendored copy
// out of repo skill listings; the user-level install is a genuine user
// installation that should stay discoverable, so no internal marker exists
// anymore.
func Markdown() string {
	var b strings.Builder
	b.WriteString("---\n")
	b.WriteString("name: " + Name + "\n")
	b.WriteString("description: " + Description + "\n")
	b.WriteString("user-invocable: true\n")
	b.WriteString("---\n")
	b.WriteString(body)
	return b.String()
}

// File is one generated document, with a slash-separated path relative to the
// no-mistakes skill directory.
type File struct {
	Path    string
	Content string
}

// Files returns the complete, deterministic skill set for both genskill and init.
func Files() []File {
	return []File{
		{Path: "SKILL.md", Content: Markdown()},
		{Path: "references/getting-started.md", Content: gettingStarted},
		{Path: "references/gates.md", Content: gates + escalation},
		{Path: "references/recovery.md", Content: recovery},
		{Path: "references/commands.md", Content: commands},
	}
}

// body is the Markdown instructions an agent reads when the skill activates.
// Keep the operating loop and safety rules here, with detailed procedures in
// linked references. Do not embed live state here - the skill is static.
const body = `
# no-mistakes

` + "`no-mistakes`" + ` is a local gate that validates your code changes through a pipeline
(intent, rebase, review, test, document, lint, push, PR, CI) before they reach
the configured push target. You drive it through the ` + "`no-mistakes axi`" + ` command family, which prints
machine-readable [TOON](https://toonformat.dev) to stdout and progress to stderr.

` + gateguidance.SkillBoundary + `

When the user invokes ` + "`/no-mistakes`" + `, report the outcome at the end. If the user
asks for something specific, translate that request into the matching ` + "`axi run`" + `
flags yourself - for example, "skip the lint step" becomes ` + "`--skip=lint`" + `. Run
` + "`no-mistakes axi run --help`" + ` to see the available flags.

## Before you start

Use a committed feature branch in an initialized repository. For task-first
invocations, implement and commit the user's task before validating it. Read
[getting started](references/getting-started.md) for scope, test-quality,
preconditions, agent availability, and the required explicit intent.

The daemon is shared with other runs. Never stop, restart, or update it to
unstick your run. Inspect with ` + "`no-mistakes daemon status`" + ` and
` + "`no-mistakes axi status`" + `, and report a daemon failure to the operator.
If any AXI help or error tells you to stop, restart, or update the daemon,
stop driving the run and relay the instruction to the operator.

## Validate and decide

1. Run ` + "`no-mistakes axi`" + ` to inspect the current branch. Leave other
   branches' runs alone. Reattach a matching in-flight run with
   ` + "`no-mistakes axi run`" + `; respond to its parked gate instead of starting over.
2. Start new validation with
   ` + "`no-mistakes axi run --intent '<what the user set out to accomplish>'`" + `.
   Calls can take several minutes and default to ` + "`--wait 8m`" + `.
   Keep the blocking call open, or background that same call if your harness
   requires it, and collect its return. Do not poll progress with separate
   status calls or sleep loops. A wait expiring is not a failed run or proof
   the daemon died. Reattach with ` + "`no-mistakes axi run`" + `.
3. Read every return. A ` + "`gate:`" + ` waits for your response and never advances
   on its own. Read [gate procedures](references/gates.md) before responding,
   including finding selection, review questions, exceptions, and outcomes.
   For eligible mechanical findings use
   ` + "`no-mistakes axi respond --action fix --findings <ids>`" + `.
   Use the returned ` + "`help`" + ` and live command help for version-matched flags.
4. Continue until an ` + "`outcome:`" + `. Normal decision gates are exit 0 stops.
   ` + "`checks-passed`" + ` means CI readiness, not merge. Stop driving and report
   the PR and any fixes, exceptions, or missing evidence. Do not wait for merge.
   A generic empty check list does not prove readiness.
5. Before a post-pipeline local commit or fresh run, read ` + "`branch_sync`" + `.
   Follow its exact next action and read [recovery](references/recovery.md)
   before sync, retry, rerun, custody recovery, or updating a stale PR.
   Commit follow-up work on top so every pipeline fix commit remains present.

While a run is active, the pipeline owns code changes. Decide and respond at
gates. Never hand-edit fixes, abort-and-restart, reset, or replace the branch
to get around a finding or drop pipeline fixes.

## Escalate ask-user findings

` + "`auto-fix`" + ` and ` + "`no-op`" + ` findings can be decided on your own judgment.
For ` + "`ask-user`" + `, stop and relay every finding's id, file, and full
description verbatim to the user. Do not approve, fix, or skip it yourself.
Translate their decision into the response, passing their guidance through
` + "`--instructions`" + ` when fixing.

Only explicit consent to drive the whole run unattended authorizes
` + "`--yes`" + ` to resolve ordinary ask-user findings automatically. Even then,
protected-path refusals, open review questions, unreadable question history,
and unvalidated Test work require an operator. Read the
[escalation exceptions](references/gates.md#escalate-ask-user-findings)
before acting. Review questions need ` + "`axi answer`" + `, never a verdict.

## On-demand references

- [Getting started](references/getting-started.md): invocation modes, task
  scope, test quality, prerequisites, intent input.
- [Gate procedures](references/gates.md): finding actions, complete coverage,
  review answers, Test exceptions, unattended consent, outcome reporting.
- [Recovery](references/recovery.md): failed runs, retries, branch custody,
  synchronization, preserved fixes, and stale CI monitors.
- [Commands and output](references/commands.md): inspection commands,
  run scoping, TOON fields, liveness, exit codes, and a gate example.
Read the applicable reference when that situation occurs. Paths are relative
to this skill directory, including after installation by init.
`

const gettingStarted = `
## Two ways to invoke

` + "`/no-mistakes`" + ` works in two modes, depending on whether the user hands you a
task along with the command:

- **Validate-only** - bare ` + "`/no-mistakes`" + ` (optionally with flag-style requests
  like "skip the lint step"). The user's code changes are already committed;
  validate them and report the outcome.
- **Task-first** - ` + "`/no-mistakes <task>`" + `, e.g.
  ` + "`/no-mistakes add a --json flag to the status command`" + `. First carry out the
  task yourself, then validate the result through the pipeline:
  1. **Check scope.** Inspect ` + "`git status`" + ` before you change or commit anything.
     Preserve unrelated pre-existing uncommitted changes, and when you commit,
     commit only the changes that belong to the user's task.
  2. **Do the work.** Make the changes the task describes, then **commit them on
     a feature branch**. If the user is on the repository's default branch,
     create a feature branch first - the gate validates committed history on a
     non-default branch, so the work must land there before you run.
  3. **Then validate**, passing the user's task as explicit intent. The task
     text is exactly what the user set out to accomplish, in their own words, so
     it *is* the intent - preserve requirements stated directly by the user,
     including constraints, exclusions, acceptance criteria, and later decisions;
     do not condense them into a diff summary or drop them while adding
     implementation context. Enrich it with the decisions and tradeoffs you
     made while doing the work (see
     [Intent is required](#intent-is-required)).

` + testguidance.Rule + `

Once the work is committed on a feature branch, both modes use the same
preconditions and intent rules below and the same
[validate-and-decide loop](gates.md#validate-and-decide).

## Before you start

- The work you want validated must be **committed** on a branch. The gate
  validates committed history, not your uncommitted working tree.
- You must be on a **feature branch**, not the repository's default branch.
- The repository must already be initialized with ` + "`no-mistakes init`" + `.
- The daemon must have a runnable configured pipeline agent: a supported native
  agent binary, the ` + "`agent: cursor`" + ` or ` + "`agent: devin`" + ` ACP alias, or an explicit
  ` + "`acp:<target>`" + ` through ` + "`acpx`" + `. You are the AXI driver, not an
  implicit pipeline-agent backend. If none is available, the run fails
  before its first step; ` + "`no-mistakes doctor`" + ` reports the configuration problem.

If any of these is not met, ` + "`axi run`" + ` returns an ` + "`error:`" + ` with the exact command
to fix it - read it and act on it (commit your work, or create a branch). If the
repository is not initialized, run ` + "`no-mistakes init`" + ` first; if the ` + "`no-mistakes`" + `
command itself is missing or misbehaving, ` + "`no-mistakes doctor`" + ` reports what is
wrong.
Before starting, run ` + "`no-mistakes axi`" + ` (home view).
If it shows an active run on your current branch, inspect it with ` + "`no-mistakes axi status`" + `.
If it is parked at a gate, drive it with ` + "`no-mistakes axi respond`" + `.
Reattach an in-flight run by re-running ` + "`no-mistakes axi run`" + ` when it still matches your current ` + "`HEAD`" + ` - either as the submitted head or as the current pipeline head.
Only ` + "`no-mistakes axi abort`" + ` it when you mean to discard that run before starting over; aborting is a between-runs action, never a way to take over or bypass a gate while a run is still going (see [Validate and decide](gates.md#validate-and-decide)).
If it shows an active run on another branch, leave that run alone and start validation for your current branch with ` + "`no-mistakes axi run --intent \"...\"`" + `.

## Intent is required

When you start a new run you must supply explicit intent through exactly one of
` + "`--intent TEXT`" + `, ` + "`--intent-file PATH`" + `, or ` + "`--intent -`" + ` (stdin until EOF):
**what the user set out to
accomplish** - the goal or request behind this work, in their terms. This is not
a description of the diff or the files you changed; it is the objective the
change is meant to achieve. You know it from the conversation, so pass it
directly - no-mistakes uses the supplied intent instead of inferring it from local
agent transcripts. Empty or whitespace-only input is rejected, never inferred.
For input handling, whitespace preservation, and reattachment semantics, see the
[CLI intent input reference](https://kunchenguid.github.io/no-mistakes/reference/cli/#intent-input).

Err on the side of completeness, not brevity. The review step uses explicit intent
to tell a deliberate decision apart from a mistake, so a thin one-line summary
makes it flag things the user already chose. Capture the nuance: the user's
goal, the specific decisions and tradeoffs they made along the way, any
constraints or approaches they ruled in or out, and anything they explicitly
asked for that might otherwise look surprising in the diff. A few sentences to a
short paragraph is normal - write down what you learned from the conversation
that a reviewer reading only the diff would not know.

`

const gates = `
## Validate and decide

Run the pipeline and decide on its findings as they come up:

1. Start the run. It blocks until the first decision point or the end:
   ` + "```sh" + `
   no-mistakes axi run --intent "<what the user set out to accomplish>"
   ` + "```" + `
   ` + "`axi run`" + ` and every ` + "`axi respond`" + ` block synchronously - the review, test,
   and CI steps can each take **several minutes**, so a single call may not
   return for a while. That is normal; do not cancel or re-issue the command
   because it seems slow. Both commands default to ` + "`--wait 8m`" + ` so a harness
   with a 10-minute tool cap gets a structured return instead of an unbounded
   hang. If the command returns because that wait elapsed, it is not a failed
   run and does not mean the daemon is dead: re-run ` + "`no-mistakes axi run`" + ` to reattach,
   also after an ` + "`axi respond`" + ` whose wait elapsed.
   Keep the blocking ` + "`no-mistakes axi run`" + ` / ` + "`no-mistakes axi respond`" + ` call
   open, or background that same call if your harness needs to, and collect its
   return. When backgrounding, pass a long ` + "`--wait`" + `, for example ` + "`--wait 6h`" + `:
   a backgrounded task notifies its harness when it exits, so a short hold
   causes repeated wake-ups. Do not poll progress with separate ` + "`no-mistakes axi status`" + ` calls
   or sleep loops. Use ` + "`axi status`" + ` to inspect a run after a wait expiry,
   a refusal, or during recovery, not as a progress-polling loop.
   A slow live daemon is retried after a health probe rather than treated as
   I/O failure. A long-running call is working, not stalled, but the run
   **never advances past a gate on its own**. Read every
   return; on a ` + "`gate:`" + `, respond; loop until an ` + "`outcome:`" + `. Never idle-wait
   for the run to move forward by itself.
   When that status output includes ` + "`awaiting_agent: parked <duration>`" + ` under the run,
   the run is parked at an approval or fix-review gate and waiting for you to
   send ` + "`axi respond`" + `. The field is observability only: it does not change
   gate resolution, auto-resume the run, or make ` + "`--yes`" + ` the default.
   While a step is actively ` + "`running`" + ` or ` + "`fixing`" + `, ` + "`axi status`" + ` may include
   ` + "`active_steps`" + ` with step-scoped ` + "`active_for`" + `, current-round ` + "`round_active_for`" + `,
   ` + "`last_activity`" + `, a native ` + "`agent_pid`" + ` when a subprocess agent is running, and the current round such as ` + "`round 1`" + `,
   ` + "`auto-fix 1/3`" + `, or ` + "`fix 2`" + `. If ` + "`last_activity`" + ` is prefixed with
   ` + "`quiet`" + `, no step log or native-agent lifecycle activity has arrived for
   longer than ` + "`step_quiet_warning`" + `. Treat that as a liveness clue, not as
   permission to cancel, rerun, or edit the worktree yourself.
2. If the output contains a ` + "`gate:`" + ` object, the pipeline is waiting on you.
   Read its ` + "`findings`" + ` table. Each finding has an ` + "`id`" + `, ` + "`severity`" + `,
   ` + "`file`" + `, ` + "`description`" + `, and an ` + "`action`" + ` that tells you how the
   pipeline classified it:
   - ` + "`auto-fix`" + ` - mechanical and low-risk; you can authorize the fix on
     your own judgment by responding with ` + "`--action fix`" + `.
   - ` + "`no-op`" + ` - informational only; nothing to do.
   - ` + "`ask-user`" + ` - the finding challenges the user's deliberate intent or
     touches product behavior. This is a call only the user can make - see
     [Escalate ` + "`ask-user`" + ` findings](#escalate-ask-user-findings) below.

   **Review auto-fix is disabled by default** (` + "`auto_fix.review: 0`" + `; a repo
   or global ` + "`auto_fix.review > 0`" + ` override re-enables it), so blocking and
   ask-user review findings park for your decision rather than being silently
   self-fixed. (Other steps such as test and lint may auto-fix within the
   pipeline and re-run before they ever gate.)

   Choose one response:
   ` + "```sh" + `
   # accept the step as-is and continue
   no-mistakes axi respond --action approve

   # have the pipeline fix specific findings, then continue
   no-mistakes axi respond --action fix --findings <id1,id2> --instructions "<optional guidance>"

   # fix some findings and explicitly decline the rest
   no-mistakes axi respond --action fix --findings <id1,id2> --ignore <id3>

   # skip this step
   no-mistakes axi respond --action skip

   # continue static review when coverage is incomplete and findings are empty
   no-mistakes axi respond --step review --action complete-coverage

   # reject this gate (only when the user has decided it must fail)
   no-mistakes axi respond --action abort --reason "<why the gate is rejected>"
   ` + "```" + `
   ` + "`complete-coverage`" + ` runs a fresh reviewer over only the missing paths.
   It reuses stored coverage only for the same run, step, round, head, base, and trusted scope.
   Missing or invalid provenance keeps Review gated. Source changes during the turn also keep it gated.
   It never approves incomplete coverage, runs a code fixer, or answers a question.
   It refuses outstanding findings, finding overrides, and ` + "`--yes`" + `.
   With ` + "`--action fix`" + `, declines are explicit: every finding the gate shows
   must be listed in ` + "`--findings`" + ` or ` + "`--ignore`" + `, and a response that
   leaves one out is refused with the missing ids named while the gate stays
   parked. A finding an earlier round of this step already decided may be
   omitted to keep that decision - omitting it does **not** decline it - and a
   finding that round chose to fix cannot be declined by a later response at
   all: reverting an applied fix is out of scope for a gate response, so list
   it in ` + "`--findings`" + ` to fix it again or leave it out to keep it. Every
   successful ` + "`fix`" + ` response echoes what it recorded in a ` + "`recorded:`" + ` object
   (` + "`fixed`" + `, ` + "`ignored`" + `, ` + "`kept`" + `), so read it to confirm the decision
   you actually made.
   While a run is active, never fix findings by editing the code yourself -
   the pipeline owns both the findings and the fixes. Your job at a gate is to
   decide and respond; ` + "`--action fix`" + ` has the pipeline apply the fix and
   re-review the result. For the same reason, while a run is active do **not**
   ` + "`abort`" + ` or ` + "`rerun`" + ` to go fix a finding yourself - even a real bug in
   your own code - because that discards the pipeline's in-flight work and
   forces a full re-validation. ` + "`abort`" + ` and ` + "`rerun`" + ` are for *between*
   runs (after a ` + "`failed`" + ` or ` + "`cancelled`" + ` outcome), never to circumvent a
   gate.

    Each ` + "`respond`" + ` blocks until the next ` + "`gate:`" + `, ` + "`checks-passed`" + ` decision point, or final outcome, subject to the same default ` + "`--wait 8m`" + ` hold.

    A review gate whose findings are ` + "`question-<id>`" + ` rows is waiting on answers to its reviewer's questions, not on a verdict: answer each with ` + "`no-mistakes axi answer --question <id> --answer \"<one of its options>\"`" + ` instead of approving or fixing. The answer that closes the last open question blocks exactly like ` + "`respond`" + ` and returns the next ` + "`gate:`" + ` or outcome; any other answer returns at once.

    Extra flags on ` + "`respond`" + `:
    - ` + "`--wait`" + ` bounds the hold (default 8m).
    - ` + "`--reason \"the operator's explanation\"`" + ` records an explicitly authorized Test exception with ` + "`--step test --action approve`" + `.
      This does not grant approval authority; escalate ask-user findings as before.
      Without a reason, Test approval remains effective; an approval past a failing command, ` + "`no-go`" + `, or ` + "`inconclusive`" + ` verdict is reported as an exception with no operator reason supplied.
    - ` + "`--action abort --reason \"<why>\"`" + ` records the user's decision that the parked gate fails. The reason is required.
      The round is recorded as declined, no fix round starts, nothing is approved, pushed or merged, and the run ends ` + "`failed`" + ` with the reason in the step and run errors. Saved commits, findings and evidence stay available, but the run's worktree is removed, so uncommitted edits in it are lost.
      Follow the output's ` + "`branch_sync.next_action`" + ` to get the branch back. It is the user's call, never yours: do not send it to get past a finding, and it is not ` + "`axi abort`" + `, which cancels the run instead.
    - Prefer ` + "`--instructions-file PATH`" + ` and ` + "`--add-finding-file PATH`" + ` for text containing backticks, quotes, or newlines. Write the exact text to a file and pass its path, without shell substitution. Alternatively ` + "`--instructions -`" + ` or ` + "`--add-finding -`" + ` reads stdin until EOF, cancellation, or ` + "`--wait`" + ` expiry (only one stdin input per response). Each file flag is exclusive with its inline flag; empty or whitespace-only file/stdin input is rejected.
    - ` + "`--add-finding '<json>'`" + ` (with ` + "`--action fix`" + `) folds a finding you
      spotted yourself - one the pipeline did not surface - into the fix round,
      as a JSON finding object. Use it for a problem you noticed that is not in
      the gate's own ` + "`findings`" + ` table.
    - ` + "`--ignore <id1,id2>`" + ` (with ` + "`--action fix`" + `) declines the named findings.
      Every finding in the gate's ` + "`findings`" + ` table must appear in
      ` + "`--findings`" + ` or ` + "`--ignore`" + `; anything left out is refused, naming the
      ids, so an omission can never be recorded as a decline. A finding an
      earlier round of this step already chose to fix cannot be listed here:
      reverting an applied fix is out of scope for a gate response.
    - ` + "`--step <name>`" + ` responds to a specific step instead of the one currently
      awaiting approval. You rarely need this; omit it to answer the active gate.
3. Repeat step 2 until the output has an ` + "`outcome:`" + ` instead of a ` + "`gate:`" + `. The
   outcomes are:
   - ` + "`checks-passed`" + ` - the change is validated and CI is green (or the
     trusted default-branch config declares ` + "`no_ci: true`" + ` and no checks are
     registered - the help line names that declaration when it applies), but
     the PR is not merged yet. **You are done driving the pipeline.** Do not
     wait for the merge: tell the user the PR is ready and ask them to review
     and merge it (the PR link is in the ` + "`help`" + ` line). A generic empty forge
     check list without that declaration is not ready. no-mistakes keeps
     monitoring the PR in the background while the monitor is active; use
     ` + "`no-mistakes axi handoff`" + ` to end green monitoring after handing
     the open PR to human reviewers, or let the configured idle timeout elapse.
     Under the opt-in ` + "`ci.release_after_checks_pass`" + ` the run instead finishes at
     the verdict: ` + "`run.status`" + ` is ` + "`checks_passed`" + `, the run released its worktree,
     and nothing is left watching the PR.
     An update it needs later is a fresh ` + "`no-mistakes axi run`" + ` on the updated head;
     this run will not rebase or re-push it.
   - ` + "`passed`" + ` - the pipeline completed under the requested steps, including any
     explicit per-run skips. This alone is not evidence that a PR was merged.
   - ` + "`passed-with-override`" + ` - the pipeline completed with an explicitly approved Test exception or CI failure.
     Report the exception, not a clean pass.
     Test evidence is in ` + "`run.test_override_reason`" + `, including when CI readiness returns ` + "`checks-passed`" + `; do not omit it from the summary.
   - ` + "`passed-with-skips`" + ` - publication or CI verification automatically skipped.
     Report the missing evidence and its cause from ` + "`run.automatic_skips`" + `,
     bound to the full ` + "`run.head_sha`" + `. This is neither CI readiness nor a
     failing code verdict. Explicit per-run skips retain their existing behavior.
   - ` + "`failed`" + ` or ` + "`cancelled`" + ` - they did not; read the output and address it.
     Follow the [custody guidance](recovery.md) before fixing whatever the output
     points at (a failing test, a lint error, a finding you skipped). Commit the
     fix on the same feature branch, then submit it with
     ` + "`no-mistakes axi run --intent \"...\"`" + `. A fresh run or ` + "`rerun`" + ` is a
     *between-runs* action, correct only after a terminal outcome like this -
     never mid-run to circumvent a gate. Do not leave the user at a ` + "`failed`" + `
     outcome without either retrying or explaining what blocks it.

On a successful outcome (` + "`checks-passed`" + `, ` + "`passed`" + `, or ` + "`handed-off`" + `), close the loop with the
user: summarize what happened during the pipeline in a concise, easily readable
format - what was validated and what was found. If the output includes a
` + "`fixes`" + ` table, the pipeline fixed findings your original change missed:
acknowledge those misses and explicitly list each fix so the user can easily
review them.

`

const recovery = `
# Recovery

` + "`no-mistakes rerun`" + ` keeps its existing head selection: the gate head, or the
latest terminal run's verified unpublished preserved head while custody remains
outstanding. If a known clean caller ` + "`HEAD`" + ` differs from that selected head,
it refuses before starting or superseding any run and reports both full SHAs.
It never substitutes the caller head or moves either branch to make them match.
On refusal, inspect ` + "`no-mistakes axi status`" + ` and follow the custody guidance
below. Dirty callers and callers without clean-head evidence retain existing
selection behavior.

When a ` + "`failed`" + ` outcome came from the agent invocation itself - a provider
processing error, a usage or quota limit, a transport failure, or the agent
process exiting - in Test or an earlier step, and the run never pushed,
` + "`no-mistakes axi retry --run <id>`" + ` continues that run instead of repeating it:
a new run starts at the preserved head, carries the steps before the failed
one, and restarts the failed step from the beginning, so a failed Review
reviews the resulting head in full before Test. First adopt the preserved head
with the reported ` + "`no-mistakes axi sync --recover`" + ` so your clean ` + "`HEAD`" + ` is
exactly that head. Retry refuses, changing nothing, and names the failed proof
whenever continuing is not provably safe - a failure about the change itself,
a moved or dirty branch, another run, or changed configuration (repository
settings, the agent, or its model since the carried Review ran); then use
` + "`rerun`" + ` or address the failure. Like ` + "`respond`" + `, it blocks until the next
` + "`gate:`" + ` or outcome. A run that pushed and then failed in PR or CI, for
example on a transient forge API error, can be retried the same way: the new
run carries every step through Push, never pushes, and runs only PR and CI. It
refuses unless the remote branch still has exactly the run's pushed head.

Before any post-pipeline local commit or fresh run, read the structured ` + "`branch_sync`" + ` object returned by AXI home, status, or a drive result.
Only when its ` + "`next_action.code`" + ` is ` + "`sync`" + `, run ` + "`no-mistakes axi sync`" + ` first.
That guarded sync may be a strict fast-forward or a content-equivalent diverged advance that anchors the pre-sync head before moving the branch with reset semantics; genuine divergence stays blocked and names ` + "`git checkout --detach <pushed-sha>`" + `, which moves no branch ref.
If it reports ` + "`next_action.code`" + ` is ` + "`continue_active_run`" + `, the pipeline still owns the branch: run the reported command, keep driving the active run, and do not make local follow-up commits.
When ` + "`next_action.code`" + ` is ` + "`recover_custody`" + `, run its exact ` + "`next_action.command`" + ` rather than reconstructing one. That is ` + "`no-mistakes axi sync --recover`" + ` to take a still-available preserved pipeline head, or ` + "`no-mistakes axi sync --recover --keep-local`" + ` in these keep-local cases: when an accessible gate confirms the verified preserved head is missing and you are explicitly discarding those unpublished commits; when that verified head is already pinned at ` + "`refs/no-mistakes/recover/<run>`" + ` in the gate, containment does not prove it carries your local work, and the command keeps your branch while those pipeline commits stay at that ref and are not on the branch; when ` + "`recovery.source`" + ` is ` + "`available_head`" + `, the verified terminal head exists in the gate without a recovery pin, and explicit recovery first pins those commits while keeping your current local head and leaving the unpublished pipeline commits off the branch; or when a bound archive proves divergent later work remains preserved while recovery keeps the branch at the exact reported required head and never selects, merges, or replays the archive. The unpinned ` + "`available_head`" + ` offer requires a clean branch at an exact submitted, reviewed, or successfully pushed head, compatible recovery refs, and a gate branch at either that local head or the preserved head. Inspection creates no pin and returns no custody; only explicit recovery does so. Do not substitute plain ` + "`--recover`" + ` or ` + "`rerun`" + ` for a reported keep-local action. An unverified terminal head is not offered that recovery. When ` + "`next_action.code`" + ` is ` + "`fast_forward_to_recorded_head`" + `, run its exact Git fast-forward to the recorded head, then inspect again for the ` + "`recover_custody`" + ` action it unlocks. ` + "`no-mistakes rerun`" + ` can resume validating a still-available ordinary preserved head instead, subject to the clean-head check above.
Ordinary recovery takes that head by fast-forward, or by adopting a diverged preserved head proven to carry every local change - the ordinary result of the pipeline rebasing your commits onto a newer base - after anchoring your pre-recovery head under ` + "`refs/no-mistakes/recover-local/<run>`" + `.
The ordinary containment proof is deliberately narrow, so a rebase whose fix rounds also rewrote your own lines refuses instead of being adopted: when nothing can tell a deliberate pipeline fix from a dropped change, the decision is yours.
When a run failed in a step after Test without touching the code (a Document or Lint fetch error) and its recorded head was never verified, recovery still returns custody at that head once your clean checkout sits exactly on it and the gate proves the head is the reviewed result plus the pipeline's own later commits on top of the live gate branch; recovery never moves a behind worktree onto an unverified head, so check that exact head out first.
When ` + "`next_action.code`" + ` is ` + "`recover_remote_rewritten`" + `, the configured push target was force-rewritten outside the pipeline after a terminal run: run exact ` + "`no-mistakes axi sync --recover`" + `. It re-verifies the live target, anchors the superseded pipeline head under ` + "`refs/no-mistakes/recover-rewritten/<run>/<generation>`" + `, and rebinds only the recorded push binding to the verified live head; it never moves your branch, the gate, or the remote. It refuses ` + "`--keep-local`" + `, a live head or target that changes during recovery, a head it cannot anchor, and a merged or closed PR. Afterwards follow the ordinary ` + "`next_action`" + ` it reports.
When ` + "`next_action.code`" + ` is ` + "`adopt_published`" + `, a custody-returned branch was rebased after its gate lane stopped moving: run ` + "`no-mistakes axi sync --adopt-published`" + `. It verifies the configured push target already has the exact rebased local head, preserves the old lane head, and updates only that stale gate lane. If the target differs or changes during verification, it refuses without replacing the lane. A custody-returned branch reporting ` + "`safety: gate_lane_run_reconciles`" + ` has a gate lane at a head its run did not record: start the reported fresh run, which archives and replaces that lane or refuses without losing work; if it refuses, run the inspection command from ` + "`branch_sync.note`" + ` and involve the user. One reporting ` + "`safety: blocked_gate_lane_not_adoptable`" + ` cannot be adopted: run its inspection command and involve the user instead of retrying adoption.
A ` + "`branch_sync.state`" + ` of ` + "`user_owned`" + ` means the run went terminal before changing the submitted head and cancellation released the branch: the exact branch and head are yours and immediately usable for whichever delivery path is authorized - no sync action is needed, and a repeated ` + "`--recover`" + ` there is a harmless no-op.
A dirty worktree, or divergence that cannot be proven contained, makes the recovery refuse with explicit choices; ` + "`--keep-local`" + ` keeps your current head while the preserved commits stay anchored under ` + "`refs/no-mistakes/recover/<run>`" + `. The same flag is the recovery when an accessible gate confirms that the verified preserved head is missing and recovery refs are compatible: it returns custody at the current local head without requiring that object.
If synchronization is blocked, process that structured state instead of improvising reset, stash, merge, rebase, force, or branch replacement.
After synchronization, commit the follow-up on top and re-run ` + "`no-mistakes axi run --intent \"...\"`" + ` with the original user intent.
This preserves every prior gate-fix commit regardless of its configured subject.

The CI step deliberately keeps watching the PR after checks pass, so
` + "`axi run`" + ` returns ` + "`checks-passed`" + ` the moment checks are green (or a trusted
` + "`no_ci: true`" + ` declaration covers a zero-check repository) rather than
blocking on the human merge. Never poll or re-run waiting for the merge yourself.
That monitor is live by default; only the opt-in
` + "`ci.release_after_checks_pass`" + ` finishes the run at the verdict instead.
Never treat "no CI checks reported" alone as green.

Because that monitor stays live by default, a PR that falls behind the default branch or
hits a merge conflict after checks pass - commonly because another PR merged
first - needs **no command from you**: never hand-rebase. When the CI monitor
sees an actual conflict it **rebases onto the base, resolves it, revalidates from Review
because rebasing cannot prove continuity with the reviewed head, and re-pushes
the branch through Push**. On GitHub, a clean PR whose base requires branches
to be up to date (` + "`mergeStateStatus: BEHIND`" + `) still reports ` + "`checks-passed`" + ` and
waits for a human to bring it up to date; only when the repository opts
into ` + "`ci.rebase_behind`" + ` does the monitor give it the same rebase, once its
checks are green and the base has held still for one poll. A PR that is merely behind a base without that rule needs nothing, since
the platform merges it. The one exception is when that monitor is
no longer running - the PR was closed, the run was aborted, superseded, or
explicitly handed off, it idle-timed-out, or its auto-fix attempts were
exhausted - in which case recover with ` + "`no-mistakes rerun`" + `, subject to the
clean-head check above. An accepted
rerun cancels the stale monitor and re-runs the full pipeline including a
deterministic rebase step. Do **not** reach for
` + "`no-mistakes axi run`" + ` to refresh a still-active PR: with the default
monitor, after ` + "`checks-passed`" + ` it
reattaches to the running monitor (HEAD unchanged) and returns its output
without rebasing.

`

const escalation = `
## Escalate ` + "`ask-user`" + ` findings

A gate whose findings are all ` + "`auto-fix`" + ` or ` + "`no-op`" + ` is safe to drive on your
own judgment: respond with ` + "`--action fix`" + ` or ` + "`--action approve`" + ` as
appropriate. But a finding marked
` + "`ask-user`" + ` is a decision that belongs to the user, not you - the pipeline
flagged it because it challenges their deliberate intent or changes product
behavior. Do not approve, fix, or skip it on your own. Instead, stop and bring
it to the user before you respond:

- Relay each ` + "`ask-user`" + ` finding to them as the pipeline wrote it - its
  ` + "`id`" + `, ` + "`file`" + `, and full ` + "`description`" + ` verbatim. Do not paraphrase,
  summarize away the detail, or pre-judge the answer.
- Ask how they want to proceed, then translate their decision into the matching
  ` + "`respond`" + ` call: ` + "`--action fix`" + ` (pass their guidance through
  ` + "`--instructions`" + `), ` + "`--action approve`" + `, or ` + "`--action skip`" + `.

The exception is ` + "`--yes`" + ` (below): it is the user's standing consent to
drive eligible gates unattended, so under ` + "`--yes`" + ` you resolve ordinary
` + "`ask-user`" + ` findings automatically instead of stopping to ask.

If you have clear consent to drive the run automatically, pass ` + "`--yes`" + ` to ` + "`axi run`" + `
or ` + "`axi respond`" + `. For eligible gates, it treats actionable findings - ` + "`auto-fix`" + ` and
` + "`ask-user`" + ` alike - as consent to fix it, selects every current finding for one
fix round, accepts the resulting fix review, and approves gates with only
` + "`no-op`" + ` findings. Only use it when the user has asked you to drive the whole
run without checking back.

A ` + "`protected-path-refusal`" + ` gate still requires an explicit operator response
under ` + "`--yes`" + `. Relay its path and rule; do not automatically fix, approve,
or skip it. Approval is rejected. Have the operator inspect and resolve the
reported edit, then send ` + "`--action fix`" + ` to retry the unfinished step.
The [protected-path reference](https://kunchenguid.github.io/no-mistakes/reference/repo-config/#protected_paths)
owns the staging guard's scope and limitations.

A gate holding open ` + "`question-<id>`" + ` findings is not eligible either: a question
is settled by ` + "`axi answer`" + `, never by a verdict, so ` + "`--yes`" + ` stands aside
there - as it does when the question history cannot be read end to end, which
also parks for a human.

A ` + "`test-agent-unvalidated-work`" + ` finding means a timed-out Test agent left
commits or changes no Test turn validated. Approval is rejected, so ` + "`--yes`" + `
stops at that gate without responding. Relay what the finding names and do
not skip Test, which would publish that work. Ask the operator to choose:
` + "`--action fix`" + ` spends another agent budget to validate the work, or
` + "`no-mistakes axi abort`" + ` stops and cancels a discarded run; its behavior is unchanged.

At a green open-PR CI monitor, ` + "`no-mistakes axi handoff`" + ` ends monitoring when the PR is handed to human reviewers. It requires authoritative ` + "`checks-passed`" + ` readiness and records terminal ` + "`handed_off`" + `, without merging or closing the PR. Before green, resolve the checks or gates with ` + "`axi run`" + ` instead.

`

const commands = `
## Inspecting state

` + "```sh" + `
no-mistakes axi               # home view: current branch, active runs, next steps
no-mistakes axi status        # full detail plus cached branch_sync when relevant
no-mistakes axi sync --check  # freshly verify an offered synchronization plan
no-mistakes axi sync          # apply only an offered guarded synchronization
no-mistakes axi sync --recover  # return custody after a terminal run left unpublished pipeline commits
no-mistakes axi sync --adopt-published  # adopt an exactly published rebased head into its stale gate lane
no-mistakes axi logs --step <name> --full   # one step's recorded findings, complete summary, and full log
no-mistakes axi handoff       # end green CI monitoring for human review (handed_off, PR stays open)
no-mistakes axi abort         # cancel the current-branch active run
no-mistakes axi abort --run <id>   # cancel a specific run by id (works outside its worktree)
no-mistakes axi respond --run <id> --action approve   # answer a specific run's parked gate by id (works outside its worktree)
` + "```" + `

## Reading the output

- Output is TOON: ` + "`key: value`" + ` pairs, ` + "`name[N]{cols}:`" + ` tables, and ` + "`help[N]:`" + ` hints.
- ` + "`axi status`" + ` is scoped to your current branch when ` + "`--run`" + ` is omitted: with a known current branch, an implicitly resolved ` + "`run:`" + ` is this branch's. A run under ` + "`other_branch_run:`" + ` is one you named with ` + "`--run <id>`" + ` that belongs to another branch - never read its status or outcome as your own work. An explicit ` + "`--run <id>`" + ` rendered under ` + "`run:`" + ` while the current branch is unknown (detached ` + "`HEAD`" + ` or a branch-lookup failure) encodes no branch relationship. In a successful status response, no run object at all means this branch has no run yet, whatever the recent-runs table lists; an ` + "`error:`" + ` response proves nothing about run ownership, so act on the error instead of concluding the branch is idle.
- A non-terminal run object may include ` + "`awaiting_agent: parked <duration>`" + ` immediately after ` + "`status`" + `; that means the run is parked at a gate. Only an implicitly resolved current-branch gate offers bare ` + "`axi respond`" + `; an explicit ` + "`--run <id>`" + ` status is inspection-only even when its branch matches, because the branch may have a newer active run, and names ` + "`axi respond --run <id>`" + ` as its response command. Follow the response's ` + "`help`" + `.
- A run object with a ` + "`running`" + ` or ` + "`fixing`" + ` step may include an ` + "`active_steps`" + ` table. ` + "`active_for`" + ` is the enclosing step duration; ` + "`round_active_for`" + ` is the displayed execution or fix round duration and resets for a fix round. Older runs without round timing leave ` + "`round_active_for`" + ` empty.
- The ` + "`help`" + ` list at the bottom of most responses tells you the next commands to run.
- With ` + "`--branch <name>`" + `, ` + "`axi status`" + ` drops that current-branch scope and reads the exact named branch's newest-run publication snapshot and complete run inventory, read-only.
- Errors are printed as ` + "`error: ...`" + ` on stdout with a ` + "`help`" + ` list. Follow the [shared daemon rule](../SKILL.md#before-you-start) when AXI suggests a daemon change.
- Exit codes: ` + "`0`" + ` success, no-op, or normal decision gates, ` + "`1`" + ` failed or cancelled final outcomes, ` + "`2`" + ` bad usage.

A ` + "`gate:`" + ` waiting on you looks roughly like this - a ` + "`gate:`" + ` line naming the step, optional step-specific fields such as ` + "`note`" + `, a ` + "`findings[N]{...}:`" + ` table with one row per finding, and a ` + "`help[N]:`" + ` list of next commands:

` + "```" + `
gate: review
note: Review auto-fix is disabled by default (auto_fix.review: 0; a repo or global auto_fix.review > 0 override re-enables it), so blocking and ask-user review findings park for your decision rather than being silently self-fixed.
findings[2]{id,severity,file,line,action,description}:
  r1,warning,internal/pipeline/executor.go,,auto-fix,Error from os.Remove is ignored
  r2,error,cmd/no-mistakes/main.go,,ask-user,New --force flag bypasses the confirm prompt
help[6]:
  Run ` + "`no-mistakes axi respond --action approve`" + ` to accept this step and continue
  Run ` + "`no-mistakes axi respond --action fix --findings <ids> [--ignore <ids>]`" + ` to have the pipeline fix the selected findings (do not edit files yourself); list every finding below in ` + "`--findings`" + ` or ` + "`--ignore`" + `, unless an earlier round of this step already decided it, and a finding that round chose to fix cannot be declined by a later response
  Run ` + "`no-mistakes axi respond --action skip`" + ` to skip this step
  Run ` + "`no-mistakes axi logs --step review --full`" + ` to read the complete step summary and log
  A long-running call is working, not stalled - background it if your harness needs to, but the run never advances past a gate on its own. Read every return; on a ` + "`gate:`" + `, respond; loop until an ` + "`outcome:`" + `.
  Commit post-pipeline follow-up work on top of the existing branch so every pipeline fix commit remains present. Never abort-and-restart, reset, or replace the branch in a way that drops prior gate-fix commits.
` + "```" + `

Read the ` + "`action`" + ` column per row: decide ` + "`r1`" + ` (auto-fix) on your own
judgment - ` + "`respond --action fix --findings r1`" + ` hands it to the pipeline to
fix - but stop and escalate ` + "`r2`" + ` (ask-user) to the user before responding. A
final state
instead shows ` + "`outcome: <checks-passed|passed|passed-with-override|passed-with-skips|handed-off|failed|cancelled>`" + ` with no
` + "`findings`" + ` table. Field names and exact columns can vary by step and version,
so read the actual ` + "`findings`" + ` header rather than assuming this layout.
`
