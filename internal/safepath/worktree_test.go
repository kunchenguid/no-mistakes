package safepath

import (
	"path/filepath"
	"strings"
	"testing"
)

// A JSON string escape right after a repo-level worktrees path is the escape,
// not a separator plus a run id, so the next word survives.
func TestRedactRunPaths_KeepsJSONEscapeAfterRepoLevelPath(t *testing.T) {
	nmHome := t.TempDir()
	worktrees := filepath.Join(nmHome, "worktrees")
	for _, esc := range []string{`\n`, `\r`, `\t`} {
		// A slash-spelled root: a backslash after it can only start an escape.
		text := filepath.ToSlash(filepath.Join(worktrees, "ab12")) + esc + "next"
		if got, want := RedactRunPaths(text, "", nmHome), WorktreesPlaceholder+esc+"next"; got != want {
			t.Errorf("RedactRunPaths(%q) = %q, want %q", text, got, want)
		}
	}
}

// In text that spells the root with single backslashes (native Windows
// output), a backslash before a run id that starts with n, r or t is still a
// separator.
func TestRedactRunPaths_SingleBackslashRootKeepsBackslashSeparators(t *testing.T) {
	nmHome := t.TempDir()
	worktrees := filepath.Join(nmHome, "worktrees")
	native := strings.ReplaceAll(worktrees, "/", `\`)
	text := native + `\ab12\run-0\out.log`
	if got, want := RedactRunPaths(text, "", nmHome), WorktreePlaceholder+`\out.log`; got != want {
		t.Errorf("RedactRunPaths(%q) = %q, want %q", text, got, want)
	}
}

func TestRedactRunPaths_RewritesScratchDirectories(t *testing.T) {
	nmHome := t.TempDir()
	scratch := filepath.ToSlash(filepath.Join(nmHome, "scratch"))
	for _, tc := range []struct{ name, in, want string }{
		{"path inside a run scratch", "ran " + scratch + "/run-1/bin/app", "ran {run-scratch}/bin/app"},
		{"run scratch itself", "cd " + scratch + "/run-1", "cd {run-scratch}"},
		{"scratch root", "listed " + scratch, "listed {scratch}"},
		{"json escape after the root", scratch + `\nnext`, `{scratch}\nnext`},
		{"json escape after a run", scratch + `/run-1\nnext`, `{run-scratch}\nnext`},
		{"backslash spelling", strings.ReplaceAll(scratch, "/", `\`) + `\run-1\bin\app`, `{run-scratch}\bin\app`},
		{"scratch directory elsewhere", "kept /opt/build/scratch/run-1/x", "kept /opt/build/scratch/run-1/x"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := RedactRunPaths(tc.in, "", nmHome); got != tc.want {
				t.Errorf("RedactRunPaths(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}
