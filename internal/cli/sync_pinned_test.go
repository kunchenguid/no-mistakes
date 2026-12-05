package cli

import (
	"bytes"
	"strings"
	"testing"

	"github.com/kunchenguid/no-mistakes/internal/branchsync"
	"github.com/spf13/cobra"
)

func TestHumanSyncSummaryPinnedHeadKeepLocalDoesNotClaimAnArchive(t *testing.T) {
	t.Parallel()

	got := humanSyncSummary(branchsync.State{
		State:    branchsync.StatePipelineOwned,
		Safety:   "blocked_pipeline_owned_recoverable",
		Recovery: &branchsync.RecoveryEvidence{Source: "pinned_head", KeepLocal: true, Proof: "verified"},
	})
	if strings.Contains(got, "archive") {
		t.Fatalf("pinned-head summary mentions an archive: %q", got)
	}
	if !strings.Contains(got, "are not on the branch") || !strings.Contains(got, "--recover --keep-local") {
		t.Fatalf("pinned-head summary = %q", got)
	}
}

func TestHumanSyncSummaryPresentsRecoveryChoicesWhenPresent(t *testing.T) {
	t.Parallel()

	got := humanSyncSummary(branchsync.State{
		State:    branchsync.StatePipelineOwned,
		Safety:   "blocked_pipeline_owned_recoverable",
		Recovery: &branchsync.RecoveryEvidence{Source: "pinned_head", KeepLocal: true, Proof: "verified"},
		RecoveryChoices: []branchsync.NextAction{
			{Code: "recover_keep_local", Command: "no-mistakes axi sync --recover --keep-local"},
			{Code: "recover_take_preserved", Command: "no-mistakes axi sync --recover --take-preserved"},
		},
	})
	for _, want := range []string{"--recover --keep-local", "--recover --take-preserved"} {
		if !strings.Contains(got, want) {
			t.Fatalf("summary with recovery choices missing %q: %q", want, got)
		}
	}
}

func TestEmitBranchOwnershipErrorPresentsRecoveryChoices(t *testing.T) {
	t.Parallel()

	var out bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetOut(&out)
	err := emitBranchOwnershipError(cmd, &branchOwnershipError{
		state: branchsync.State{
			State:      branchsync.StatePipelineOwned,
			Safety:     "blocked_pipeline_owned_recoverable",
			NextAction: &branchsync.NextAction{Code: "recover_custody", Command: "no-mistakes axi sync --recover --keep-local"},
			RecoveryChoices: []branchsync.NextAction{
				{Code: "recover_keep_local", Command: "no-mistakes axi sync --recover --keep-local"},
				{Code: "recover_take_preserved", Command: "no-mistakes axi sync --recover --take-preserved"},
			},
			Error: "pinned divergence",
		},
	})
	if err == nil {
		t.Fatal("emitBranchOwnershipError returned nil error")
	}
	got := out.String()
	for _, want := range []string{
		"Choose one recovery option; no option is selected automatically:",
		"no-mistakes axi sync --recover --keep-local",
		"no-mistakes axi sync --recover --take-preserved",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("ownership error output missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "Run `no-mistakes axi sync --recover --keep-local`") {
		t.Fatalf("ownership error output directed exclusively to keep-local despite choices:\n%s", got)
	}
}
