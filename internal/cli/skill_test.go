package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kunchenguid/no-mistakes/internal/skill"
)

func TestSkillInstallOutsideRepository(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	state := filepath.Join(t.TempDir(), "state")
	t.Setenv("NM_HOME", state)
	t.Chdir(t.TempDir())

	for _, base := range skill.InstallBases {
		path := filepath.Join(home, base, skill.Name, "SKILL.md")
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("stale skill"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		var out bytes.Buffer
		cmd := newRootCmd()
		cmd.SetOut(&out)
		cmd.SetArgs([]string{"skill", "install"})
		if err := cmd.Execute(); err != nil {
			t.Fatal(err)
		}
		for _, base := range skill.InstallBases {
			rel := filepath.Join(base, skill.Name, "SKILL.md")
			content, err := os.ReadFile(filepath.Join(home, rel))
			if err != nil {
				t.Fatal(err)
			}
			if string(content) != skill.Markdown() {
				t.Fatalf("skill at %s was not refreshed", rel)
			}
			if !strings.Contains(out.String(), rel) {
				t.Fatalf("output does not report %s: %s", rel, &out)
			}
		}
	}
	if _, err := os.Stat(state); !os.IsNotExist(err) {
		t.Fatalf("skill install touched application state: %v", err)
	}
}

func TestSkillInstallClaudeConfigDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	config := filepath.Join(t.TempDir(), "claude profile")
	t.Setenv("CLAUDE_CONFIG_DIR", config)

	var out bytes.Buffer
	cmd := newRootCmd()
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"skill", "install"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	claude := filepath.Join(config, "skills", skill.Name, "SKILL.md")
	agents := filepath.Join(".agents", "skills", skill.Name, "SKILL.md")
	if want := "Installed " + claude + "\nInstalled ~/" + agents + "\n"; out.String() != want {
		t.Errorf("output = %q, want %q", out.String(), want)
	}
	for _, path := range []string{claude, filepath.Join(home, agents)} {
		data, err := os.ReadFile(path)
		if err != nil || string(data) != skill.Markdown() {
			t.Errorf("skill missing or stale at %s: %v", path, err)
		}
	}
	if _, err := os.Stat(filepath.Join(home, ".claude")); !os.IsNotExist(err) {
		t.Errorf("unexpected default Claude directory: %v", err)
	}
}

func TestSkillInstallRelativeClaudeConfigDirReportsAgentsCopy(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "~/account")
	t.Chdir(t.TempDir())

	var out bytes.Buffer
	cmd := newRootCmd()
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"skill", "install"})
	if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), "CLAUDE_CONFIG_DIR") {
		t.Fatalf("expected CLAUDE_CONFIG_DIR error, got %v", err)
	}
	agents := filepath.Join(".agents", "skills", skill.Name, "SKILL.md")
	if want := "Installed ~/" + agents + "\n"; out.String() != want {
		t.Errorf("output = %q, want %q", out.String(), want)
	}
}

func TestInitRelativeClaudeConfigDirReportsPartialInstall(t *testing.T) {
	setupTestRepo(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "~/account")

	out, err := executeCmd("init")
	if err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	if !strings.Contains(out, "partially installed: ") || !strings.Contains(out, "CLAUDE_CONFIG_DIR") || strings.Contains(out, "skipped: ") {
		t.Errorf("init did not report the partial skill install:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(home, ".agents", "skills", skill.Name, "SKILL.md")); err != nil {
		t.Error(err)
	}
}

func TestSkillInstallFailure(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if err := os.WriteFile(filepath.Join(home, ".claude"), []byte("blocked"), 0o644); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	cmd := newRootCmd()
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"skill", "install"})
	if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), "install user skill") {
		t.Fatalf("expected installation error, got %v", err)
	}
	if out.Len() != 0 {
		t.Fatalf("failed installation reported success: %s", &out)
	}
}

func TestSkillInstallRejectsArguments(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	cmd := newRootCmd()
	cmd.SetArgs([]string{"skill", "install", "unexpected"})
	if err := cmd.Execute(); err == nil {
		t.Fatal("expected unexpected argument to be rejected")
	}
	entries, err := os.ReadDir(home)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatal("invalid invocation wrote to the home directory")
	}
}
