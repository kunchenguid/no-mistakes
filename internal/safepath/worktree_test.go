package safepath

import (
	"path/filepath"
	"strings"
	"testing"
)

// A JSON string escape right after a repo-level worktrees path is the escape,
// not a separator plus a run id, so the next word survives.
func TestRedactWorktrees_KeepsJSONEscapeAfterRepoLevelPath(t *testing.T) {
	worktrees := filepath.Join(t.TempDir(), "worktrees")
	for _, esc := range []string{`\n`, `\r`, `\t`} {
		// A slash-spelled root: a backslash after it can only start an escape.
		text := filepath.ToSlash(filepath.Join(worktrees, "ab12")) + esc + "next"
		if got, want := RedactWorktrees(text, "", worktrees), WorktreesPlaceholder+esc+"next"; got != want {
			t.Errorf("RedactWorktrees(%q) = %q, want %q", text, got, want)
		}
	}
}

// In text that spells the root with single backslashes (native Windows
// output), a backslash before a run id that starts with n, r or t is still a
// separator.
func TestRedactWorktrees_SingleBackslashRootKeepsBackslashSeparators(t *testing.T) {
	worktrees := filepath.Join(t.TempDir(), "worktrees")
	native := strings.ReplaceAll(worktrees, "/", `\`)
	text := native + `\ab12\run-0\out.log`
	if got, want := RedactWorktrees(text, "", worktrees), WorktreePlaceholder+`\out.log`; got != want {
		t.Errorf("RedactWorktrees(%q) = %q, want %q", text, got, want)
	}
}

// Issue #1177: with evidence kept on the operator's machine, published prose
// must not say where. Agents write the directory absolute or home-shortened.
func TestRedactEvidence(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	run := filepath.Join(home, "Library", "Application Support", "测试 R&D", "01MAA4VMTC5SHX8ZPNPZ5A5501")
	redact := EvidenceRedactor(run)
	sep := string(filepath.Separator)
	for text, want := range map[string]string{
		`cat ~/Library/Application\ Support/测试\ R\&D/01MAA4VMTC5SHX8ZPNPZ5A5501/01-base.txt`: "cat {run-evidence}/01-base.txt",
		"saved in " + run + ".": "saved in {run-evidence}.",
		"saved in " + run + ". See " + run + ".old and " + run + "-2":   "saved in {run-evidence}. See " + run + ".old and " + run + "-2",
		"saved in ~" + strings.TrimPrefix(run, home) + ".":              "saved in {run-evidence}.",
		"saved " + run + sep + "01-base.txt":                            "saved {run-evidence}" + sep + "01-base.txt",
		"saved ~" + strings.TrimPrefix(run, home) + sep + "01-base.txt": "saved {run-evidence}" + sep + "01-base.txt",
		"saved " + run + "-copy" + sep + "01-base.txt":                  "saved " + run + "-copy" + sep + "01-base.txt",
	} {
		if got := redact(text); got != want {
			t.Errorf("redact(%q) = %q, want %q", text, got, want)
		}
	}
	for _, tc := range []struct{ dir, uri, want string }{
		{"/srv/QA Logs/01RUN", "file:///srv/QA%20Logs/01RUN/preview.html", "file://{run-evidence}/preview.html"},
		{`D:\evidence\01RUN`, "file:///D:/evidence/01RUN/preview.html", "file:///{run-evidence}/preview.html"},
		{`D:\测试 Logs\01RUN`, "file:///D:/%E6%B5%8B%E8%AF%95%20Logs/01RUN/preview.html", "file:///{run-evidence}/preview.html"},
	} {
		if got := EvidenceRedactor(tc.dir)(tc.uri); got != tc.want {
			t.Errorf("redact(%q) = %q, want %q", tc.uri, got, tc.want)
		}
	}
	if got := EvidenceRedactor("")("saved 01-base.txt"); got != "saved 01-base.txt" {
		t.Errorf("an unknown evidence directory changed the text to %q", got)
	}
}
