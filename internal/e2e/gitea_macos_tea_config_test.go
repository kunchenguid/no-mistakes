//go:build e2e

package e2e

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/kunchenguid/no-mistakes/internal/types"
)

// TestGiteaProviderJourney_MacOSTeaConfigLocation drives a real pipeline run
// against a self-hosted Gitea upstream whose tea 0.x login lives where tea
// itself saves it on macOS. tea 0.16.0 run with XDG_CONFIG_HOME unset writes
// ~/Library/Application Support/tea/config.yml and never creates
// ~/.config/tea; with XDG_CONFIG_HOME set it reads only $XDG_CONFIG_HOME/tea.
// That tea behavior is the oracle here, not no-mistakes' own lookup.
//
// Before the fix the first case skipped PR creation with "provider unknown
// is not supported yet". The binary's runtime.GOOS decides the lookup, so
// this only runs on macOS.
func TestGiteaProviderJourney_MacOSTeaConfigLocation(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("tea keeps its config in ~/Library/Application Support only on macOS")
	}
	const (
		giteaHost = "gitea.example.com"
		repoSlug  = "owner/repo"
		loginName = "work"
		remoteURL = "https://" + giteaHost + "/" + repoSlug + ".git"
	)
	// The shape tea 0.16.0 writes for `tea login add`.
	teaConfig := "logins:\n" +
		"    - name: " + loginName + "\n" +
		"      url: https://" + giteaHost + "\n" +
		"      token: xxx\n" +
		"      default: false\n" +
		"      ssh_host: " + giteaHost + "\n" +
		"      user: someuser\n"

	cases := []struct {
		name string
		// teaDir returns the directory to write config.yml into.
		teaDir func(h *Harness) string
		// xdg, when true, sets XDG_CONFIG_HOME to an empty directory.
		xdg        bool
		wantGitea  bool
		branchName string
	}{
		{
			name:       "application_support_only",
			teaDir:     func(h *Harness) string { return filepath.Join(h.HomeDir, "Library", "Application Support", "tea") },
			wantGitea:  true,
			branchName: "feature/gitea-macos-app-support",
		},
		{
			name:       "dot_config_fallback",
			teaDir:     func(h *Harness) string { return filepath.Join(h.HomeDir, ".config", "tea") },
			wantGitea:  true,
			branchName: "feature/gitea-macos-dot-config",
		},
		{
			name:       "xdg_config_home_replaces_application_support",
			teaDir:     func(h *Harness) string { return filepath.Join(h.HomeDir, "Library", "Application Support", "tea") },
			xdg:        true,
			wantGitea:  false,
			branchName: "feature/gitea-macos-xdg",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := NewHarness(t, SetupOpts{Agent: "claude"})
			t.Setenv("TEA_CONFIG_DIR", "")
			if tc.xdg {
				xdg := filepath.Join(h.HomeDir, "xdg-empty")
				if err := os.MkdirAll(xdg, 0o755); err != nil {
					t.Fatal(err)
				}
				t.Setenv("XDG_CONFIG_HOME", xdg)
			} else {
				t.Setenv("XDG_CONFIG_HOME", "")
			}

			configureGitURLRewrite(t, h, remoteURL, h.UpstreamDir)
			if out, err := h.runGit(t.Context(), h.WorkDir, "remote", "set-url", "origin", remoteURL); err != nil {
				t.Fatalf("set gitea origin: %v\n%s", err, out)
			}
			dir := tc.teaDir(h)
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "config.yml"), []byte(teaConfig), 0o600); err != nil {
				t.Fatal(err)
			}

			teaLog := filepath.Join(filepath.Dir(h.AgentLog), "tea-provider.log")
			t.Setenv("FAKEAGENT_TEA_LOG", teaLog)
			t.Setenv("FAKEAGENT_TEA_HOST", giteaHost)

			if out, err := h.Run("init"); err != nil {
				t.Fatalf("init: %v\n%s", err, out)
			}
			h.CommitChange(tc.branchName, "gitea.txt", "gitea macos e2e\n", "add gitea macos e2e file")
			h.PushToGate(tc.branchName)

			run := h.WaitForRun(tc.branchName, 90*time.Second)
			prLog := readStepLog(t, h, run.ID, "pr")
			t.Logf("tea config.yml at %s; run status=%s pr_url=%q\n--- pr step log ---\n%s",
				strings.TrimPrefix(dir, h.HomeDir+string(filepath.Separator)), run.Status, deref(run.PRURL), prLog)
			if run.Status != types.RunCompleted {
				t.Fatalf("run did not complete: status=%s error=%v", run.Status, deref(run.Error))
			}

			var sawCreate bool
			if data, err := os.ReadFile(teaLog); err == nil && len(data) > 0 {
				for _, inv := range readTeaStubInvocations(t, teaLog) {
					if len(inv.Args) >= 2 && inv.Args[0] == "pulls" && inv.Args[1] == "create" {
						sawCreate = true
						if inv.Login != loginName {
							t.Errorf("tea pulls create --login = %q, want %q", inv.Login, loginName)
						}
					}
				}
			}

			if tc.wantGitea {
				if run.PRURL == nil || !strings.HasPrefix(*run.PRURL, "http://"+giteaHost+"/"+repoSlug+"/pulls/") {
					t.Fatalf("PR URL = %q, want a Gitea pull URL under %s/%s", deref(run.PRURL), giteaHost, repoSlug)
				}
				if !sawCreate {
					t.Fatal("PR step never called `tea pulls create`")
				}
				return
			}
			if run.PRURL != nil {
				t.Fatalf("PR URL = %q, want none: XDG_CONFIG_HOME is set and holds no tea login", *run.PRURL)
			}
			if sawCreate {
				t.Fatal("PR step called `tea pulls create` with no tea login under XDG_CONFIG_HOME")
			}
			if !strings.Contains(prLog, "provider unknown is not supported yet") {
				t.Fatalf("PR step log does not show the unknown-provider skip:\n%s", prLog)
			}
		})
	}
}
