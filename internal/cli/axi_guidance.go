package cli

// staleMonitorGuidance is the canonical, point-of-use guidance an agent reads
// when `axi run` returns `checks-passed`: what to do if that PR later falls
// behind the default branch or hits a merge conflict (commonly because another
// PR merged first). The live CI monitor keeps running after checks pass and
// auto-rebases onto the base, resolves the conflict, revalidates from Review,
// and re-pushes itself, so the agent runs no command and never hand-rebases. `no-mistakes
// rerun` is only the recovery for a monitor that is no longer running, and a
// known clean caller head must match the head rerun already selects.
//
// The skill body (internal/skill/skill.go) owns the full driving guidance; the
// agents guide (docs/.../guides/agents.md) keeps the monitor invariant and links
// to the CLI reference for restart conditions.
// TestStaleMonitorGuidance_SyncedAcrossSurfaces guards that contract.
const staleMonitorGuidance = "If this PR later falls behind the default branch or hits a merge conflict, the CI monitor rebases onto the base, resolves it, revalidates from Review because rebasing cannot prove continuity with the reviewed head, and re-pushes it through Push automatically - run no command and never hand-rebase. Only when that monitor is no longer running (PR closed, run handed off, run aborted, idle-timeout, or auto-fix exhausted) use `no-mistakes rerun` to validate the selected gate or preserved head; it refuses a known clean caller HEAD mismatch. If heads differ, inspect `no-mistakes axi status` and follow its exact `branch_sync.next_action.command` for custody or synchronization, then submit intended local commits with a fresh `no-mistakes axi run` once custody permits."

// releasedChecksPassedGuidance is the canonical, point-of-use guidance an agent
// reads when `axi run` returns the terminal `checks-passed` outcome: the run
// reached its validation verdict and released the branch, so no monitor is left
// watching the PR and the merge is entirely the user's decision. Only the
// opt-in `ci.release_after_checks_pass` produces this shape; the default
// behaviour keeps monitoring and carries staleMonitorGuidance instead.
const releasedChecksPassedGuidance = "This run is finished: it validated the head and released the branch, so nothing is left watching the PR and the merge decision is the user's. If the PR later falls behind the default branch or conflicts before it is merged, this run will not rebase or re-push it - update the branch and start a fresh `no-mistakes axi run` on the updated head instead. This shape only exists when the operator enabled `ci.release_after_checks_pass`; without it the run keeps watching a green PR until it is merged."

// preserveGateFixCommitsGuidance is the canonical, point-of-use guidance an
// agent reads when it needs to make another fix after a gate round already
// produced fix commits: keep those commits on the same branch and start a fresh
// validation run, instead of aborting, resetting, or switching branches in a way
// that drops prior pipeline work. This same guidance is mirrored in the skill
// body and the published agents guide, with CLI-reference coverage in
// docs/.../reference/cli.md.
const preserveGateFixCommitsGuidance = "Commit post-pipeline follow-up work on top of the existing branch so every pipeline fix commit remains present. Never abort-and-restart, reset, or replace the branch in a way that drops prior gate-fix commits."

// branchSyncAgentGuidance is emitted only when a relevant branch_sync object
// is present. Keeping it conditional avoids flooding ordinary runs whose local
// and pipeline heads never differed.
const branchSyncAgentGuidance = "Before a post-pipeline local commit or fresh run, follow the exact structured `branch_sync.next_action.command`. A `sync` action may be a strict fast-forward or a content-equivalent diverged advance that anchors the pre-sync head before moving the branch with reset semantics. A `recover_custody` action may be ordinary `no-mistakes axi sync --recover` when unpublished pipeline commits are preserved in the local gate, or exact `no-mistakes axi sync --recover --keep-local` when a bound archive preserves a divergent later head while custody returns at the reported required head, or when that preserved head is unavailable and you are explicitly discarding the missing commits; never substitute one recovery command for the other. A `fast_forward_to_recorded_head` action is the exact Git fast-forward of your clean branch to a failed run's unverified recorded head from the local gate; run it, then inspect again for the `recover_custody` action it unlocks. A `recover_remote_rewritten` action is exact `no-mistakes axi sync --recover` after a terminal run whose push target was force-rewritten outside the pipeline: it anchors the superseded pipeline head and rebinds only the recorded push binding to the re-verified live head, and refuses anything it cannot verify. An `adopt_published` action is exact `no-mistakes axi sync --adopt-published`: it verifies the configured push target already has the exact rebased local head, then updates only the stale gate lane. An `adopt_pushed_head` action is exact `no-mistakes axi sync --adopt-pushed-head`: it moves a clean branch that is still at a terminal run's submitted head onto the published head after a fresh live read equals that head, and it anchors the pre-move head first. Ordinary `axi sync` does not run it. A `user_owned` state means cancellation released the branch before changing the submitted head: the exact branch and head are yours, immediately usable, and no sync action is needed. Process blocked or pipeline-owned states instead of improvising reset, stash, merge, rebase, force, or branch replacement."
