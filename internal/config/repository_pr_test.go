package config

import (
	"fmt"
	"strings"
	"testing"
)

func TestRepositoryPRPublicationPrecedence(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, override, trusted, remote, template, appendix string
	}{
		{"override applies", "template: operator.md\n      appendix: minimal", "", "widget", "operator.md", PRAppendixMinimal},
		{"trusted policy wins", "template: operator.md\n      appendix: minimal", "template: maintainer.md\n  appendix: full", "widget", "maintainer.md", PRAppendixFull},
		{"trusted template only", "template: operator.md\n      appendix: minimal", "template: maintainer.md", "widget", "maintainer.md", PRAppendixMinimal},
		{"trusted appendix only", "template: operator.md\n      appendix: minimal", "appendix: collapsed", "widget", "operator.md", PRAppendixCollapsed},
		{"unset override", "{}", "", "widget", "", PRAppendixFull},
		{"unset override preserves repo", "{}", "template: maintainer.md\n  appendix: collapsed", "widget", "maintainer.md", PRAppendixCollapsed},
		{"unmatched remote", "template: operator.md\n      appendix: minimal", "", "other", "", PRAppendixFull},
		{"appendix only", "appendix: collapsed", "", "widget", "", PRAppendixCollapsed},
		{"template only", "template: operator.md", "", "widget", "operator.md", PRAppendixFull},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			global, err := LoadGlobalFromBytes([]byte("repository_overrides:\n  https://github.com/acme/widget.git:\n    pr:\n      " + tc.override + "\n"))
			if err != nil {
				t.Fatal(err)
			}
			trusted, err := LoadRepoFromBytes([]byte("pr:\n  " + tc.trusted + "\n"))
			if err != nil {
				t.Fatal(err)
			}
			yes := true
			pushed := &RepoConfig{PR: PRRaw{Template: "pushed.md", Appendix: PRAppendixMinimal, PublishIntent: &yes}}
			for _, allow := range []bool{false, true} {
				cfg := MergeForRemote(global, EffectiveRepoConfig(pushed, trusted, allow), "git@github.com:acme/"+tc.remote+".git")
				if cfg.PR.Template != tc.template || cfg.PR.AppendixMode() != tc.appendix || cfg.PR.PublishIntent != nil {
					t.Fatalf("allow=%v: PR = %+v, want template %q, appendix %q, no pushed publication policy", allow, cfg.PR, tc.template, tc.appendix)
				}
			}
		})
	}
}

func TestRepositoryPRValidation(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"", ".github/pull_request_template.md", "docs/PR template.md", "templates/[team].md"} {
		for _, mode := range []string{"", PRAppendixFull, PRAppendixCollapsed, PRAppendixMinimal} {
			data := fmt.Sprintf("repository_overrides:\n  https://github.com/acme/widget:\n    pr:\n      template: %q\n      appendix: %q\n", name, mode)
			if _, err := LoadGlobalFromBytes([]byte(data)); err != nil {
				t.Errorf("valid template %q, appendix %q: %v", name, mode, err)
			}
		}
	}
	for _, name := range []string{".", "..", "../outside", "a/../../outside", "/etc/passwd", `C:\Users\who\x`, `a\b`, "https://example.test/a", "main:x", "./a", "a//b", "a/", ".git/config", "a/.git/x", " x", "x\n", "a\x00b", "-template"} {
		data := fmt.Sprintf("repository_overrides:\n  https://github.com/acme/widget:\n    pr:\n      template: %q\n", name)
		if _, err := LoadGlobalFromBytes([]byte(data)); err == nil {
			t.Errorf("unsafe template %q accepted", name)
		}
	}
	for _, field := range []string{"appendix: hidden", "appendix: FULL", "appendix: none", "appendix: off", "publish_intent: true", "base_branch: main"} {
		if _, err := LoadGlobalFromBytes([]byte("repository_overrides:\n  https://github.com/acme/widget:\n    pr:\n      " + field + "\n")); err == nil {
			t.Errorf("invalid or out-of-scope field %q accepted", field)
		}
	}
}

// The per-repository intent preference is tighten-only, like the global one:
// either can withhold the Intent section and neither can restore it.
func TestRepositoryPublishIntentOnlyWithholds(t *testing.T) {
	t.Parallel()
	const entry = "repository_overrides:\n  https://github.com/acme/widget.git:\n    intent:\n      publish_intent: "
	for _, tc := range []struct {
		name, data   string
		widget, rest bool
	}{
		{"unset", "{}\n", true, true},
		{"override withholds one repository", entry + "false\n", false, true},
		{"global withholds everywhere", "intent:\n  publish_intent: false\n", false, false},
		{"null inherits the global default", "intent:\n  publish_intent: false\n" + entry + "null\n", false, false},
	} {
		global, err := LoadGlobalFromBytes([]byte(tc.data))
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if got := global.PublishesIntentFor("git@github.com:acme/widget.git"); got != tc.widget {
			t.Errorf("%s: widget publishes = %v, want %v", tc.name, got, tc.widget)
		}
		if got := global.PublishesIntentFor("git@github.com:acme/other.git"); got != tc.rest {
			t.Errorf("%s: other publishes = %v, want %v", tc.name, got, tc.rest)
		}
	}
	if _, err := LoadGlobalFromBytes([]byte(entry + "true\n")); err == nil || !strings.Contains(err.Error(), "publish_intent accepts only false") {
		t.Fatalf("publish_intent: true was not refused: %v", err)
	}
	if _, err := LoadGlobalFromBytes([]byte("repository_overrides:\n  https://github.com/acme/widget:\n    intent:\n      enabled: false\n")); err == nil {
		t.Fatal("an intent field other than publish_intent was accepted")
	}
}

func TestRepositoryPRUpdateText(t *testing.T) {
	t.Parallel()
	for _, value := range []string{"", PRUpdateTextKeep, PRUpdateTextRegenerate} {
		data := fmt.Sprintf("repository_overrides:\n  https://github.com/acme/widget.git:\n    pr:\n      update_text: %q\n", value)
		global, err := LoadGlobalFromBytes([]byte(data))
		if err != nil {
			t.Fatalf("update_text %q: %v", value, err)
		}
		cfg := MergeForRemote(global, &RepoConfig{}, "git@github.com:acme/widget.git")
		if cfg.PR.UpdateText != value || cfg.PR.KeepsUpdateText() != (value == PRUpdateTextKeep) {
			t.Fatalf("update_text %q: got %q keep=%v", value, cfg.PR.UpdateText, cfg.PR.KeepsUpdateText())
		}
		other := MergeForRemote(global, &RepoConfig{}, "git@github.com:acme/other.git")
		if other.PR.KeepsUpdateText() || other.PR.UpdateText != "" {
			t.Fatalf("unmatched remote inherited %q", other.PR.UpdateText)
		}
	}
	for _, value := range []string{"KEEP", "keep ", "preserve", "full", "true"} {
		data := fmt.Sprintf("repository_overrides:\n  https://github.com/acme/widget.git:\n    pr:\n      update_text: %q\n", value)
		if _, err := LoadGlobalFromBytes([]byte(data)); err == nil || !strings.Contains(err.Error(), "update_text") {
			t.Fatalf("update_text %q: %v", value, err)
		}
	}
	if _, err := LoadGlobalFromBytes([]byte("pr:\n  update_text: keep\n")); err == nil || !strings.Contains(err.Error(), "update_text") {
		t.Fatalf("machine-wide update_text: %v", err)
	}
	repo, err := LoadRepoFromBytes([]byte("pr:\n  update_text: keep\n"))
	if err != nil {
		t.Fatal(err)
	}
	if got := MergeForRemote(DefaultGlobalConfig(), repo, "git@github.com:acme/widget.git"); got.PR.KeepsUpdateText() {
		t.Fatal("repository config enabled update_text")
	}
}
