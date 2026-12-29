package forgecontext

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/kunchenguid/no-mistakes/internal/config"
	"github.com/kunchenguid/no-mistakes/internal/scm"
)

// Intent: maintainer's routing question on pull request 1968. Configuration
// naming the address an SSH config pins a public forge to must still match it.
func TestPinnedAddressKeptWhenConfigurationNamesIt(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("stands in for ssh with a shell script")
	}
	bin := t.TempDir()
	// The line `ssh -G` prints for a Host block with an address as HostName.
	if err := os.WriteFile(filepath.Join(bin, "ssh"), []byte("#!/bin/sh\necho 'hostname 192.0.2.70'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("GH_CONFIG_DIR", t.TempDir())
	t.Setenv("GLAB_CONFIG_DIR", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("TEA_CONFIG_DIR", "")
	const remote = "git@github.com:owner/repo.git"

	t.Run("provider plugin overlapping a profile", func(t *testing.T) {
		plugins := config.ProviderPlugins{"ssm": {Command: "nm-ssm", Hosts: []string{"192.0.2.70"}}}
		profile := &Context{Provider: scm.ProviderGitHub, ProfileHost: "github.com"}
		err := RefuseProviderPluginOverlap(context.Background(), profile, plugins, remote)
		if err == nil || !strings.Contains(err.Error(), "provider_plugins.ssm") {
			t.Fatalf("overlap on the pinned address error = %v", err)
		}
	})

	t.Run("forge profile configured for the address", func(t *testing.T) {
		dir := t.TempDir()
		hosts := "192.0.2.70:\n    users:\n        octo:\n    user: octo\n"
		if err := os.WriteFile(filepath.Join(dir, "hosts.yml"), []byte(hosts), 0o600); err != nil {
			t.Fatal(err)
		}
		resolved, err := Resolve(context.Background(), config.ForgeProfiles{"github.com": {GHConfigDir: dir}}, remote, "")
		if err != nil {
			t.Fatalf("Resolve: %v", err)
		}
		if resolved == nil || resolved.Host != "192.0.2.70" {
			t.Fatalf("Resolve() = %+v, want host 192.0.2.70", resolved)
		}
	})

	t.Run("GitLab profile whose api_host is the IPv6 address", func(t *testing.T) {
		if err := os.WriteFile(filepath.Join(bin, "ssh"), []byte("#!/bin/sh\necho 'hostname 2001:db8::70'\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		dir := t.TempDir()
		hosts := "hosts:\n    gitlab.internal:\n        api_host: \"[2001:db8::70]\"\n        user: octo\n"
		if err := os.WriteFile(filepath.Join(dir, "config.yml"), []byte(hosts), 0o600); err != nil {
			t.Fatal(err)
		}
		profiles := config.ForgeProfiles{"gitlab.com": {GLabConfigDir: dir, ExpectedLogin: "octo"}}
		resolved, err := Resolve(context.Background(), profiles, "git@gitlab.com:owner/repo.git", "")
		if err != nil {
			t.Fatalf("Resolve: %v", err)
		}
		if resolved == nil || resolved.Host != "2001:db8::70" {
			t.Fatalf("Resolve() = %+v, want host 2001:db8::70", resolved)
		}
	})
}
