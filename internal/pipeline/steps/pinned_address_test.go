package steps

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/kunchenguid/no-mistakes/internal/config"
	"github.com/kunchenguid/no-mistakes/internal/scm"
)

// Intent: maintainer's routing question on pull request 1968. A provider
// plugin or Forgejo setting naming the pinned address still routes the steps.
func TestPinnedAddressRoutesStepsToTheConfiguredProvider(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("stands in for ssh with a shell script")
	}
	bin := t.TempDir()
	// The line `ssh -G` prints for a Host block with an address as HostName.
	if err := os.WriteFile(filepath.Join(bin, "ssh"), []byte("#!/bin/sh\necho 'hostname 192.0.2.70'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	dir, baseSHA, headSHA := setupGitRepo(t)
	sctx := newTestContextWithDBRecords(t, &mockAgent{name: "test"}, dir, baseSHA, headSHA, config.Commands{})
	sctx.Repo.UpstreamURL = "git@github.com:owner/repo.git"

	sctx.Config.ProviderPlugins = config.ProviderPlugins{"ssm": {Command: "nm-ssm", Hosts: []string{"192.0.2.70"}}}
	if got := resolvedProvider(sctx); got != scm.PluginProvider("ssm") {
		t.Errorf("resolvedProvider = %q, want plugin:ssm", got)
	}

	sctx.Config.ProviderPlugins = nil
	sctx.Env = []string{"FORGEJO_BASE_URL=https://192.0.2.70"}
	if host, reason := buildHost(sctx, scm.ProviderForgejo); host == nil {
		t.Errorf("buildHost(forgejo) skipped: %s", reason)
	}
}
