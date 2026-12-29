package steps

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/kunchenguid/no-mistakes/internal/config"
	"github.com/kunchenguid/no-mistakes/internal/forgecontext"
	"github.com/kunchenguid/no-mistakes/internal/scm"
)

// pinSSHHostName makes `ssh -G` report address for every host and isolates the
// forge CLI configuration.
func pinSSHHostName(t *testing.T, address string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("stands in for ssh with a shell script")
	}
	bin := t.TempDir()
	// The line `ssh -G` prints for a Host block with an address as HostName.
	if err := os.WriteFile(filepath.Join(bin, "ssh"), []byte("#!/bin/sh\necho 'hostname "+address+"'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("GH_CONFIG_DIR", t.TempDir())
	t.Setenv("GLAB_CONFIG_DIR", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("TEA_CONFIG_DIR", "")
}

// Intent: maintainer's routing question on pull request 1968. A provider
// plugin or Forgejo setting naming the pinned address still routes the steps.
func TestPinnedAddressRoutesStepsToTheConfiguredProvider(t *testing.T) {
	pinSSHHostName(t, "192.0.2.70")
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

// Intent: an address a provider plugin names still identifies the repository
// when a numbered PR read is checked against --repo.
func TestPinnedAddressPluginPRReadMatchesRepository(t *testing.T) {
	pinSSHHostName(t, "192.0.2.70")
	bin := fakeCLIBinDir(t)
	linkTestBinary(t, bin, "appendix-provider")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("FAKE_CLI_MODE", "pr-appendix-verify")
	t.Setenv("FAKE_CLI_STATUS_JSON", `{"protocol_version":1,"max_pr_body_chars":0,"capabilities":{}}`)
	t.Setenv("FAKE_CLI_PR_CONTENT_JSON", `{"pr":{"number":"7","url":"https://192.0.2.70/owner/repo/pulls/7"},"title":"Target PR","body":"author"}`)
	cfg := config.Merge(config.DefaultGlobalConfig(), &config.RepoConfig{})
	cfg.ProviderPlugins = config.ProviderPlugins{"test": {Command: "appendix-provider", Hosts: []string{"192.0.2.70"}}}

	reader, err := NewPRAppendixReader(context.Background(), cfg, "git@github.com:owner/repo.git")
	if err != nil {
		t.Fatal(err)
	}
	if content, err := reader(context.Background(), "7"); err != nil || content.Body != "author" {
		t.Fatalf("read = %+v, %v", content, err)
	}
}

// Oracle: Gitea reports a PR's html_url under its web address, whose brackets
// and port are URL syntax. The same IPv6 address is the same repository host,
// and an address differing only in its last group is another one.
func TestPinnedIPv6AddressGiteaPRReadMatchesRepository(t *testing.T) {
	pinSSHHostName(t, "2001:db8::50")
	teaDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(teaDir, "hosts.yml"), []byte("hosts:\n    http://[2001:db8::50]:3000:\n        users: {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TEA_CONFIG_DIR", teaDir)
	bin := fakeCLIBinDir(t)
	linkTestBinary(t, bin, "tea")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("FAKE_CLI_MODE", "pr-appendix-identity")
	reader, err := NewPRAppendixReader(context.Background(), config.Merge(config.DefaultGlobalConfig(), &config.RepoConfig{}), "git@gitea-work:owner/repo.git")
	if err != nil {
		t.Fatal(err)
	}
	for webHost, wantErr := range map[string]bool{
		"[2001:db8::50]:3000": false,
		"[2001:db8::50]":      false,
		"[2001:db8::51]":      true,
	} {
		t.Setenv("FAKE_CLI_PR_CONTENT_JSON", `{"number":7,"title":"Target PR","body":"author","html_url":"http://`+webHost+`/owner/repo/pulls/7"}`)
		content, err := reader(context.Background(), "7")
		if (err != nil) != wantErr || (!wantErr && content.Body != "author") {
			t.Errorf("read from %s = %+v, %v; want error %t", webHost, content, err, wantErr)
		}
	}
}

type acceptingHeadVerifier struct{ scm.Host }

func (acceptingHeadVerifier) VerifyPRHead(context.Context, *scm.PR, string, string) error { return nil }

// Intent: a fork and its parent pinned to one address stay on one forge when
// only the selected profile's config directory names that address.
func TestPinnedAddressForkSharesTheProfileHost(t *testing.T) {
	pinSSHHostName(t, "192.0.2.70")
	ghDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(ghDir, "hosts.yml"), []byte("192.0.2.70:\n    user: octo\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	dir, base, head := setupGitRepo(t)
	sctx := newPRTestContext(t, &mockAgent{name: "test"}, dir, base, head, config.Commands{})
	sctx.Repo.UpstreamURL = "git@github.com:parent/repo.git"
	sctx.Repo.ForkURL = "git@github.com:me/repo.git"
	forge, err := forgecontext.Resolve(context.Background(), config.ForgeProfiles{"github.com": {GHConfigDir: ghDir}}, sctx.Repo.UpstreamURL, sctx.Repo.ForkURL)
	if err != nil {
		t.Fatal(err)
	}
	sctx.ForgeContext = forge
	recordPRTestPush(t, sctx)

	if err := verifyPublishedPR(sctx, acceptingHeadVerifier{}, &scm.PR{Number: "7"}); err != nil {
		t.Fatalf("fork on the parent's pinned address refused: %v", err)
	}
}
