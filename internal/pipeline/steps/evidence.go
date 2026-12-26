package steps

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/kunchenguid/no-mistakes/internal/pipeline"
)

// testEvidenceDir is where the test step writes a run's evidence artifacts.
//
// Evidence is always collected OUTSIDE the worktree, keyed by run ID, so a
// pipeline run can never commit artifacts into the branch it is validating.
// Publishing them (opt-in, see config.Evidence) copies the directory onto the
// repository's orphan evidence branch instead, which is what keeps screenshots
// and logs out of the default branch's history while still linking them from
// the PR.
//
// The path itself is resolved once by the executor (see
// pipeline.StepContext.EvidenceDir) and read from the step context here. Steps
// must never rebuild it from os.TempDir(): on Linux the daemon's TMPDIR is
// unset, so that resolved to the shared /tmp - a fixed name nobody reaped, on
// a filesystem current Ubuntu backs with RAM.
func testEvidenceDir(sctx *pipeline.StepContext) string {
	if sctx == nil {
		return ""
	}
	return sctx.EvidenceDir
}

// ensureTestScratchDir creates and returns the run's scratch directory (see
// pipeline.StepContext.ScratchDir), which every Test prompt that asks for a
// disposable setup names. It runs before each turn because an earlier turn may
// have torn the directory down. The directory can hold an isolated home, so it
// is private to the operator.
func ensureTestScratchDir(sctx *pipeline.StepContext) (string, error) {
	if sctx.ScratchDir == "" {
		return "", errors.New("test scratch dir is not configured for this run")
	}
	if err := os.MkdirAll(sctx.ScratchDir, 0o700); err != nil {
		return "", fmt.Errorf("create test scratch dir: %w", err)
	}
	return sctx.ScratchDir, nil
}

// evidenceBranchSlug turns a branch name into readable, filesystem-safe path
// segments used as the run's directory on the evidence branch. Branch
// separators are preserved as nested directories; unsafe characters are
// replaced with dashes and traversal segments are dropped.
func evidenceBranchSlug(branch string) []string {
	var segments []string
	for _, raw := range strings.Split(branch, "/") {
		seg := sanitizeEvidenceSegment(raw)
		if seg == "" || seg == "." || seg == ".." {
			continue
		}
		segments = append(segments, seg)
	}
	return segments
}

// sanitizeEvidenceSegment keeps alphanumerics, dash, underscore, and dot,
// replacing every other rune with a dash, then collapses dash runs and trims
// leading/trailing dashes.
func sanitizeEvidenceSegment(s string) string {
	s = strings.TrimSpace(s)
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			b.WriteRune(r)
		default:
			b.WriteRune('-')
		}
	}
	out := b.String()
	for strings.Contains(out, "--") {
		out = strings.ReplaceAll(out, "--", "-")
	}
	return strings.Trim(out, "-")
}
