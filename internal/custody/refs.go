package custody

import (
	"context"
	"fmt"
	"strings"

	"github.com/kunchenguid/no-mistakes/internal/db"
	"github.com/kunchenguid/no-mistakes/internal/git"
)

// RecoveryRef keeps a terminal run's unpublished pipeline head reachable in
// the local gate until custody is explicitly returned.
func RecoveryRef(runID string) string {
	return "refs/no-mistakes/recover/" + runID
}

// PreserveRecoveryHead creates a run-specific recovery anchor without ever
// replacing existing evidence. A matching commit is idempotent; a conflicting
// or non-commit ref fails closed so reconciliation can inspect the original
// object.
func PreserveRecoveryHead(ctx context.Context, dir, runID, head string) error {
	return PreserveRecoveryAnchor(ctx, dir, RecoveryRef(runID), head)
}

func PreserveRecoveryAnchor(ctx context.Context, dir, ref, head string) error {
	if symbolic, err := git.Run(ctx, dir, "symbolic-ref", "-q", ref); err == nil {
		return fmt.Errorf("recovery anchor %s is symbolic to %s instead of the verified commit %s", ref, symbolic, head)
	}
	if _, err := git.Run(ctx, dir, "update-ref", "--no-deref", ref, head, strings.Repeat("0", len(head))); err == nil {
		return nil
	}
	if symbolic, err := git.Run(ctx, dir, "symbolic-ref", "-q", ref); err == nil {
		return fmt.Errorf("recovery anchor %s is symbolic to %s instead of the verified commit %s", ref, symbolic, head)
	}
	existing, err := git.Run(ctx, dir, "rev-parse", "--verify", ref+"^{commit}")
	if err != nil {
		return fmt.Errorf("recovery anchor %s exists but is not the verified commit %s: %w", ref, head, err)
	}
	if existing != strings.TrimSpace(head) {
		return fmt.Errorf("recovery anchor %s conflicts: existing commit %s, verified commit %s", ref, existing, head)
	}
	return nil
}

// AdvanceRecoveryHead is PreserveRecoveryHead for a run that can already have an
// anchor from an interrupted parked-PR cancellation (db.Run.PushedToPR, issue
// #1914). For any other run an existing anchor is foreign evidence. It moves the anchor in one compare-and-swap
// and only to a commit that contains the anchored one, so a failure at any point
// leaves the old anchor in place.
func AdvanceRecoveryHead(ctx context.Context, dir, runID, head string) error {
	preserveErr := PreserveRecoveryHead(ctx, dir, runID, head)
	if preserveErr == nil {
		return nil
	}
	ref := RecoveryRef(runID)
	anchored, exists, err := git.DirectRefTarget(ctx, dir, ref)
	if err != nil || !exists {
		return preserveErr
	}
	if _, err := git.Run(ctx, dir, "merge-base", "--is-ancestor", anchored, head); err != nil {
		return preserveErr
	}
	_, err = git.Run(ctx, dir, "update-ref", "--no-deref", ref, head, anchored)
	return err
}

// PreserveTerminalHead anchors the head of an ending run.
func PreserveTerminalHead(ctx context.Context, dir string, run *db.Run, head string) error {
	if run.PushedToPR() {
		return AdvanceRecoveryHead(ctx, dir, run.ID, head)
	}
	return PreserveRecoveryHead(ctx, dir, run.ID, head)
}

// RecoveryLocalRef keeps the operator's pre-recovery head reachable when a
// guarded recovery adopts an equivalent rewritten pipeline head.
func RecoveryLocalRef(runID string) string {
	return "refs/no-mistakes/recover-local/" + runID
}

// RecoveryGateRef keeps an independently moved gate head reachable before a
// keep-local recovery changes the gate branch.
func RecoveryGateRef(runID string) string {
	return "refs/no-mistakes/recover-gate/" + runID
}
