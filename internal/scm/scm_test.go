package scm

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestDetectProvider(t *testing.T) {
	// Point glab, gh, and tea configs at empty temp dirs so a real CLI install
	// on the host cannot influence the substring-based assertions below.
	t.Setenv("GLAB_CONFIG_DIR", t.TempDir())
	t.Setenv("GH_CONFIG_DIR", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	tests := []struct {
		url  string
		want Provider
	}{
		{"https://github.com/user/repo.git", ProviderGitHub},
		{"git@github.com:user/repo.git", ProviderGitHub},
		{"https://gitlab.com/user/repo.git", ProviderGitLab},
		{"https://gitlab.mycorp.com/group/repo.git", ProviderGitLab},
		{"https://bitbucket.org/user/repo.git", ProviderBitbucket},
		{"https://dev.azure.com/org/project/_git/repo", ProviderAzureDevOps},
		{"git@ssh.dev.azure.com:v3/org/project/repo", ProviderAzureDevOps},
		{"https://org.visualstudio.com/project/_git/repo", ProviderAzureDevOps},
		{"https://codeberg.org/user/repo.git", ProviderForgejo},
		{"https://codeberg.org/user/github.com.git", ProviderForgejo},
		{"https://forgejo.example/user/repo.git", ProviderForgejo},
		{"https://forgejo.gitlab.example/user/repo.git", ProviderForgejo},
		{"https://forgejo.github.com.example/user/repo.git", ProviderForgejo},
		{"https://origin.cursor.com/owner/repo.git", ProviderOrigin},
		{"git@origin.cursor.com:owner/repo.git", ProviderOrigin},
		{"https://cursor.com/codebase/owner/repo/pull/6", ProviderOrigin},
		{"https://cursor.com/changelog", ProviderUnknown},
		{"https://origin.cursor.com.example.net/owner/repo.git", ProviderUnknown},
		{"https://notorigin.cursor.com.evil.test/owner/repo.git", ProviderUnknown},
		{"https://cursor.com.example.net/codebase/owner/repo/pull/6", ProviderUnknown},
		{"https://example.com/user/repo.git", ProviderUnknown},
	}

	for _, tt := range tests {
		if got := DetectProvider(tt.url); got != tt.want {
			t.Errorf("DetectProvider(%q) = %q, want %q", tt.url, got, tt.want)
		}
	}
}

func TestDetectProvider_SSHHostAlias(t *testing.T) {
	t.Setenv("GLAB_CONFIG_DIR", t.TempDir())
	t.Setenv("GH_CONFIG_DIR", t.TempDir())
	t.Setenv("FORGEJO_BASE_URL", "https://github.com")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	tests := []struct {
		name     string
		url      string
		hostname string
		want     Provider
	}{
		{
			name:     "GitHub scp remote",
			url:      "git@github-personal:owner/repo.git",
			hostname: "github.com",
			want:     ProviderGitHub,
		},
		{
			name:     "GitLab SSH URL",
			url:      "ssh://git@gitlab-work/group/repo.git",
			hostname: "gitlab.com",
			want:     ProviderGitLab,
		},
		{
			name:     "Forgejo-named GitHub alias",
			url:      "git@forgejo-github:owner/repo.git",
			hostname: "github.com",
			want:     ProviderGitHub,
		},
		{
			name:     "Cursor Origin SSH alias",
			url:      "git@origin-work:owner/repo.git",
			hostname: "origin.cursor.com",
			want:     ProviderOrigin,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := detectProvider(context.Background(), tt.url, func(context.Context, string) (string, error) {
				return tt.hostname, nil
			})
			if got != tt.want {
				t.Fatalf("detectProvider(%q) = %q, want %q", tt.url, got, tt.want)
			}
		})
	}
}

// Intent (bug report): a git@github.com: origin whose ssh -G HostName is an IP
// address was classified unknown, so the PR and CI steps were skipped. Only public
// hosted names outrank the address, and only while no forge CLI is configured for
// the address; every other remote still resolves to it.
func TestDetectProvider_SSHHostNameIsAnAddress(t *testing.T) {
	ghDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(ghDir, "hosts.yml"), []byte("ghe.example.com:\n  user: a\n192.0.2.20:\n  user: a\n\"2001:db8::20\":\n  user: a\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GH_CONFIG_DIR", ghDir)
	t.Setenv("TEA_CONFIG_DIR", "")
	writeGlabConfig(t, `hosts:
    192.0.2.40:
        token: xxx
        api_host: 192.0.2.40
    gitlab.internal:
        token: xxx
        api_host: "[2001:db8::40]:8443"
`)
	writeTeaConfig(t, `logins:
    - name: work
      url: https://192.0.2.50:3000
      ssh_host: 192.0.2.50
      user: someuser
      token: xxx
    - name: work6
      url: http://[2001:db8::50]:3000
      ssh_host: 2001:db8::51
      user: someuser
      token: xxx
`)
	t.Setenv("FORGEJO_BASE_URL", "")
	t.Setenv("FORGEJO_SSH_DOMAIN", "")

	tests := []struct {
		name     string
		url      string
		hostname string
		wantHost string
		want     Provider
	}{
		{"github.com pinned to IPv4", "git@github.com:owner/repo.git", "140.82.116.3", "github.com", ProviderGitHub},
		{"github.com pinned to IPv6", "git@github.com:owner/repo.git", "2606:50c0:8000::153", "github.com", ProviderGitHub},
		{"SSH-over-HTTPS name pinned to an address", "ssh://git@ssh.github.com:443/owner/repo.git", "140.82.116.35", "github.com", ProviderGitHub},
		{"gitlab.com pinned to an address", "git@gitlab.com:group/repo.git", "172.65.251.78", "gitlab.com", ProviderGitLab},
		{"codeberg.org pinned to an address", "git@codeberg.org:owner/repo.git", "217.197.84.140", "codeberg.org", ProviderForgejo},
		{"configured address outranks a hosted name", "git@gitlab.com:group/repo.git", "192.0.2.20", "192.0.2.20", ProviderGitHub},
		{"configured IPv6 address outranks a hosted name", "git@gitlab.com:group/repo.git", "2001:db8::20", "2001:db8::20", ProviderGitHub},
		{"glab-only address outranks a hosted name", "git@github.com:owner/repo.git", "192.0.2.40", "192.0.2.40", ProviderGitLab},
		{"tea-only address outranks a hosted name", "git@github.com:owner/repo.git", "192.0.2.50", "192.0.2.50", ProviderGitea},
		{"glab-only IPv6 address outranks a hosted name", "git@github.com:owner/repo.git", "2001:db8::40", "2001:db8::40", ProviderGitLab},
		{"tea-only IPv6 address outranks a hosted name", "git@github.com:owner/repo.git", "2001:db8::50", "2001:db8::50", ProviderGitea},
		{"tea-only IPv6 SSH host outranks a hosted name", "git@github.com:owner/repo.git", "2001:db8::51", "2001:db8::51", ProviderGitea},
		{"alias to a tea-only IPv6 address", "git@gitea-work:owner/repo.git", "2001:db8::50", "2001:db8::50", ProviderGitea},
		{"IPv6 address in a longer spelling", "git@gitlab.com:group/repo.git", "2001:db8:0:0::20", "2001:db8::20", ProviderGitHub},
		{"IPv6 address in brackets", "git@gitlab.com:group/repo.git", "[2001:db8::20]", "2001:db8::20", ProviderGitHub},
		{"gh-configured enterprise host pinned to an address", "git@ghe.example.com:org/repo.git", "192.0.2.10", "192.0.2.10", ProviderUnknown},
		{"enterprise host pinned to a configured address", "git@ghe.example.com:org/repo.git", "192.0.2.20", "192.0.2.20", ProviderGitHub},
		{"alias to a configured address", "git@work:org/repo.git", "192.0.2.20", "192.0.2.20", ProviderGitHub},
		{"alias to a configured IPv6 address", "git@work:org/repo.git", "2001:db8::20", "2001:db8::20", ProviderGitHub},
		{"alias to an unconfigured address", "git@work:owner/repo.git", "192.0.2.30", "192.0.2.30", ProviderUnknown},
		{"real alias name still resolves", "git@github-personal:owner/repo.git", "github.com", "github.com", ProviderGitHub},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			lookup := func(context.Context, string) (string, error) { return tt.hostname, nil }
			if got := resolveHost(context.Background(), tt.url, lookup); got != tt.wantHost {
				t.Errorf("resolveHost() = %q, want %q", got, tt.wantHost)
			}
			if got := detectProvider(context.Background(), tt.url, lookup); got != tt.want {
				t.Errorf("detectProvider() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestResolveHost_SSHConfigLookup(t *testing.T) {
	t.Run("canonical hostname", func(t *testing.T) {
		got := resolveHost(context.Background(), "git@github-personal:owner/repo.git", func(_ context.Context, alias string) (string, error) {
			if alias != "github-personal" {
				t.Fatalf("alias = %q, want github-personal", alias)
			}
			return "GitHub.COM", nil
		})
		if got != "github.com" {
			t.Fatalf("resolveHost() = %q, want github.com", got)
		}
	})

	t.Run("lookup failure preserves alias", func(t *testing.T) {
		got := resolveHost(context.Background(), "git@github-personal:owner/repo.git", func(context.Context, string) (string, error) {
			return "", errors.New("ssh unavailable")
		})
		if got != "github-personal" {
			t.Fatalf("resolveHost() = %q, want github-personal", got)
		}
	})

	t.Run("HTTPS does not invoke SSH", func(t *testing.T) {
		got := resolveHost(context.Background(), "https://code.example.com/owner/repo.git", func(context.Context, string) (string, error) {
			t.Fatal("SSH lookup invoked for HTTPS remote")
			return "", nil
		})
		if got != "code.example.com" {
			t.Fatalf("resolveHost() = %q, want code.example.com", got)
		}
	})

	t.Run("Windows path does not invoke SSH", func(t *testing.T) {
		got := resolveHost(context.Background(), `C:\repo`, func(context.Context, string) (string, error) {
			t.Fatal("SSH lookup invoked for Windows path")
			return "", nil
		})
		if got != "c" {
			t.Fatalf("resolveHost() = %q, want c", got)
		}
	})
}

func TestResolveHost_CanonicalSSHEndpoints(t *testing.T) {
	tests := []struct {
		name   string
		remote string
		lookup string
		want   string
	}{
		{"github ssh-over-https", "git@github.com:owner/repo.git", "ssh.github.com", "github.com"},
		{"github ssh-over-https mixed case", "git@github.com:owner/repo.git", "SSH.GitHub.COM", "github.com"},
		{"github ssh-over-https with port", "git@github.com:owner/repo.git", "ssh.github.com:443", "github.com"},
		{"alias to github ssh-over-https", "git@work:owner/repo.git", "ssh.github.com", "github.com"},
		{"gitlab alt ssh", "git@gitlab.com:group/repo.git", "altssh.gitlab.com", "gitlab.com"},
		{"ghe alias", "git@ghe:org/repo.git", "ghe.example.com", "ghe.example.com"},
		{"self-hosted gitlab alias", "git@gitlab-self:group/repo.git", "gitlab.example.com", "gitlab.example.com"},
		{"unrecognized lookup", "git@mirror:owner/repo.git", "git.example.com", "git.example.com"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := resolveHost(context.Background(), tt.remote, func(context.Context, string) (string, error) {
				return tt.lookup, nil
			})
			if got != tt.want {
				t.Fatalf("resolveHost() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestDetectProvider_CanonicalSSHEndpoints(t *testing.T) {
	t.Setenv("GLAB_CONFIG_DIR", t.TempDir())
	t.Setenv("GH_CONFIG_DIR", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("FORGEJO_BASE_URL", "")

	t.Run("ssh.github.com", func(t *testing.T) {
		got := detectProvider(context.Background(), "git@github.com:owner/repo.git", func(context.Context, string) (string, error) {
			return "ssh.github.com", nil
		})
		if got != ProviderGitHub {
			t.Fatalf("detectProvider() = %q, want %q", got, ProviderGitHub)
		}
	})

	t.Run("ghe alias", func(t *testing.T) {
		got := detectProvider(context.Background(), "git@ghe:org/repo.git", func(context.Context, string) (string, error) {
			return "ghe.example.com", nil
		})
		if got != ProviderUnknown {
			t.Fatalf("detectProvider() = %q, want %q", got, ProviderUnknown)
		}
	})
}

func TestDetectProvider_ConfiguredForgejoBaseResolvesSSHHostAlias(t *testing.T) {
	t.Setenv("GLAB_CONFIG_DIR", t.TempDir())
	t.Setenv("GH_CONFIG_DIR", t.TempDir())

	got := detectProviderWithForgejoBaseURL(
		context.Background(),
		"git@github.com-work:scm/octo/widgets.git",
		"https://forgejo.gitlab.example:3443/scm",
		func(_ context.Context, alias string) (string, error) {
			if alias != "github.com-work" {
				t.Fatalf("alias = %q, want github.com-work", alias)
			}
			return "forgejo.gitlab.example", nil
		},
	)
	if got != ProviderForgejo {
		t.Fatalf("detectProviderWithForgejoBaseURL() = %q, want %q", got, ProviderForgejo)
	}
}

func TestDetectProvider_ConfiguredForgejoBaseSupportsSelfHostedPrefixesAndPorts(t *testing.T) {
	t.Setenv("GLAB_CONFIG_DIR", t.TempDir())
	t.Setenv("GH_CONFIG_DIR", t.TempDir())

	base := "https://code.example:3443/scm"
	for _, remote := range []string{
		"https://code.example:3443/scm/octo/widgets.git",
		"https://code.example:3443/scm/octo/widgets/pulls/42",
		"ssh://git@code.example:2222/scm/octo/widgets.git",
		"git@code.example:scm/octo/widgets.git",
	} {
		if got := DetectProviderWithForgejoBaseURL(remote, base); got != ProviderForgejo {
			t.Errorf("DetectProviderWithForgejoBaseURL(%q) = %q, want %q", remote, got, ProviderForgejo)
		}
	}
	if got := DetectProviderWithForgejoBaseURL("https://code.example:3443/other/octo/widgets.git", base); got != ProviderUnknown {
		t.Errorf("mismatched path prefix detected as %q, want unknown", got)
	}
	base = "https://forgejo.gitlab.example:3443/scm"
	if got := DetectProviderWithForgejoBaseURL(base+"/octo/widgets.git", base); got != ProviderForgejo {
		t.Errorf("configured Forgejo host with provider substring detected as %q, want %q", got, ProviderForgejo)
	}
}

func TestDetectProvider_ConfiguredForgejoBaseUsesAdapterURLRules(t *testing.T) {
	t.Setenv("GLAB_CONFIG_DIR", t.TempDir())
	t.Setenv("GH_CONFIG_DIR", t.TempDir())

	for _, tt := range []struct {
		name   string
		base   string
		remote string
		want   Provider
	}{
		{
			name:   "canonical path",
			base:   "https://code.example/scm/../forgejo",
			remote: "https://code.example/forgejo/octo/widgets.git",
			want:   ProviderForgejo,
		},
		{
			name:   "unsupported base scheme",
			base:   "ftp://code.example/forgejo",
			remote: "ftp://code.example/forgejo/octo/widgets.git",
			want:   ProviderUnknown,
		},
		{
			name:   "unsupported remote scheme",
			base:   "https://code.example/forgejo",
			remote: "ftp://code.example/forgejo/octo/widgets.git",
			want:   ProviderUnknown,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := DetectProviderWithForgejoBaseURL(tt.remote, tt.base); got != tt.want {
				t.Fatalf("DetectProviderWithForgejoBaseURL() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestDetectProvider_ForgejoConfigDoesNotOverrideKnownProviders(t *testing.T) {
	t.Setenv("GLAB_CONFIG_DIR", t.TempDir())
	t.Setenv("GH_CONFIG_DIR", t.TempDir())
	for _, tt := range []struct {
		remote string
		want   Provider
	}{
		{"https://github.com/octo/widgets.git", ProviderGitHub},
		{"https://gitlab.com/octo/widgets.git", ProviderGitLab},
		{"https://bitbucket.org/octo/widgets.git", ProviderBitbucket},
		{"https://dev.azure.com/octo/project/_git/widgets", ProviderAzureDevOps},
	} {
		if got := DetectProviderWithForgejoBaseURL(tt.remote, "https://"+ExtractHost(tt.remote)); got != tt.want {
			t.Errorf("known provider %q detected as %q, want %q", tt.remote, got, tt.want)
		}
	}
}

func TestDetectProvider_UsesForgejoBaseEnvironment(t *testing.T) {
	t.Setenv("GLAB_CONFIG_DIR", t.TempDir())
	t.Setenv("GH_CONFIG_DIR", t.TempDir())
	tests := []struct {
		name   string
		base   string
		remote string
	}{
		{name: "non-default port and prefix", base: "https://code.example:3443/scm", remote: "https://code.example:3443/scm/octo/widgets.git"},
		{name: "configured HTTPS default port", base: "https://code.example:443", remote: "https://code.example/octo/widgets.git"},
		{name: "remote HTTPS default port", base: "https://code.example", remote: "https://code.example:443/octo/widgets.git"},
		{name: "HTTP default port", base: "http://CODE.EXAMPLE:80", remote: "http://code.example/octo/widgets.git"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("FORGEJO_BASE_URL", tt.base)
			if got := DetectProvider(tt.remote); got != ProviderForgejo {
				t.Fatalf("DetectProvider() = %q, want %q", got, ProviderForgejo)
			}
		})
	}
}

// writeGlabConfig writes a synthetic glab config.yml into a temp dir and points
// GLAB_CONFIG_DIR at it. The host names are placeholders only.
func writeGlabConfig(t *testing.T, body string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "config.yml"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GLAB_CONFIG_DIR", dir)
}

func TestDetectProvider_SelfHostedGitLabViaGlabConfig(t *testing.T) {
	t.Setenv("GH_CONFIG_DIR", t.TempDir())
	t.Setenv("FORGEJO_BASE_URL", "https://gitlab.example.com")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	writeGlabConfig(t, `hosts:
    gitlab.example.com:
        token: xxx
        api_host: gitlab.example.com
        api_protocol: https
`)

	cases := []string{
		"https://gitlab.example.com/group/repo.git",
		"git@gitlab.example.com:group/repo.git",
		"ssh://git@gitlab.example.com:22/group/repo.git",
	}
	for _, url := range cases {
		if got := DetectProvider(url); got != ProviderGitLab {
			t.Errorf("DetectProvider(%q) = %q, want %q", url, got, ProviderGitLab)
		}
	}

	// A host not in the config still resolves to unknown.
	if got := DetectProvider("https://other.example.org/group/repo.git"); got != ProviderUnknown {
		t.Errorf("DetectProvider(unconfigured host) = %q, want %q", got, ProviderUnknown)
	}
}

func TestDetectProvider_SelfHostedGitLabViaAPIHost(t *testing.T) {
	t.Setenv("GH_CONFIG_DIR", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	// The remote host differs from the config key but matches api_host.
	writeGlabConfig(t, `hosts:
    git.example.com:
        token: xxx
        api_host: api.example.com
`)

	if got := DetectProvider("https://api.example.com/group/repo.git"); got != ProviderGitLab {
		t.Errorf("DetectProvider(api_host match) = %q, want %q", got, ProviderGitLab)
	}
	if got := DetectProvider("https://git.example.com/group/repo.git"); got != ProviderGitLab {
		t.Errorf("DetectProvider(host key match) = %q, want %q", got, ProviderGitLab)
	}
}

func TestDetectProvider_GlabConfigMissingFailsClosed(t *testing.T) {
	// All CLI configs point at empty dirs: no config files present.
	t.Setenv("GLAB_CONFIG_DIR", t.TempDir())
	t.Setenv("GH_CONFIG_DIR", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if got := DetectProvider("https://selfhosted.example.com/group/repo.git"); got != ProviderUnknown {
		t.Errorf("DetectProvider(no glab config) = %q, want %q", got, ProviderUnknown)
	}
}

func TestDetectProvider_GlabConfigMalformedFailsClosed(t *testing.T) {
	t.Setenv("GH_CONFIG_DIR", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	writeGlabConfig(t, "this: is: not: valid: yaml: ::::\n\t- broken")
	if got := DetectProvider("https://selfhosted.example.com/group/repo.git"); got != ProviderUnknown {
		t.Errorf("DetectProvider(malformed glab config) = %q, want %q", got, ProviderUnknown)
	}
}

// writeGhConfig writes a synthetic gh hosts.yml into a temp dir and points
// GH_CONFIG_DIR at it. The host names are placeholders only.
func writeGhConfig(t *testing.T, body string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "hosts.yml"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GH_CONFIG_DIR", dir)
}

func TestDetectProvider_GHEViaGhConfig(t *testing.T) {
	t.Setenv("GLAB_CONFIG_DIR", t.TempDir())
	t.Setenv("FORGEJO_BASE_URL", "https://bbgithub.dev.bloomberg.com")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	writeGhConfig(t, `bbgithub.dev.bloomberg.com:
    user: someuser
    oauth_token: xxx
    git_protocol: ssh
`)

	cases := []string{
		"git@bbgithub.dev.bloomberg.com:org/repo.git",
		"https://bbgithub.dev.bloomberg.com/org/repo.git",
		"ssh://git@bbgithub.dev.bloomberg.com/org/repo.git",
	}
	for _, url := range cases {
		if got := DetectProvider(url); got != ProviderGitHub {
			t.Errorf("DetectProvider(%q) = %q, want %q", url, got, ProviderGitHub)
		}
	}

	// A host not in the config still resolves to unknown.
	if got := DetectProvider("https://other.example.org/org/repo.git"); got != ProviderUnknown {
		t.Errorf("DetectProvider(unconfigured GHE host) = %q, want %q", got, ProviderUnknown)
	}
}

func TestDetectProvider_GhConfigMissingFailsClosed(t *testing.T) {
	t.Setenv("GLAB_CONFIG_DIR", t.TempDir())
	t.Setenv("GH_CONFIG_DIR", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if got := DetectProvider("https://ghe.example.com/org/repo.git"); got != ProviderUnknown {
		t.Errorf("DetectProvider(no gh config) = %q, want %q", got, ProviderUnknown)
	}
}

func TestDetectProvider_GhConfigMalformedFailsClosed(t *testing.T) {
	t.Setenv("GLAB_CONFIG_DIR", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	writeGhConfig(t, "this: is: not: valid: yaml: ::::\n\t- broken")
	if got := DetectProvider("https://ghe.example.com/org/repo.git"); got != ProviderUnknown {
		t.Errorf("DetectProvider(malformed gh config) = %q, want %q", got, ProviderUnknown)
	}
}

// writeTeaConfig writes a synthetic tea config.yml into a temp dir and points
// XDG_CONFIG_HOME at it. The host names are placeholders only.
func writeTeaConfig(t *testing.T, body string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "tea"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "tea", "config.yml"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("TEA_CONFIG_DIR", "")
}

func TestDetectProvider_SelfHostedGiteaViaTeaConfig(t *testing.T) {
	t.Setenv("GLAB_CONFIG_DIR", t.TempDir())
	t.Setenv("GH_CONFIG_DIR", t.TempDir())
	writeTeaConfig(t, `logins:
    - name: work
      url: https://git.example.com
      ssh_host: git.example.com
      user: someuser
      token: xxx
`)

	cases := []string{
		"https://git.example.com/group/repo.git",
		"git@git.example.com:group/repo.git",
		"ssh://git@git.example.com:22/group/repo.git",
	}
	for _, url := range cases {
		if got := DetectProvider(url); got != ProviderGitea {
			t.Errorf("DetectProvider(%q) = %q, want %q", url, got, ProviderGitea)
		}
	}

	// A host not in the config still resolves to unknown.
	if got := DetectProvider("https://other.example.org/group/repo.git"); got != ProviderUnknown {
		t.Errorf("DetectProvider(unconfigured host) = %q, want %q", got, ProviderUnknown)
	}
}

func TestDetectProvider_SelfHostedGiteaViaSSHHost(t *testing.T) {
	t.Setenv("GLAB_CONFIG_DIR", t.TempDir())
	t.Setenv("GH_CONFIG_DIR", t.TempDir())
	// The remote host differs from the login's url but matches ssh_host.
	writeTeaConfig(t, `logins:
    - name: work
      url: https://gitea.internal:3000
      ssh_host: git.internal
      user: someuser
      token: xxx
`)

	if got := DetectProvider("https://gitea.internal/group/repo.git"); got != ProviderGitea {
		t.Errorf("DetectProvider(url host match) = %q, want %q", got, ProviderGitea)
	}
	if got := DetectProvider("git@git.internal:group/repo.git"); got != ProviderGitea {
		t.Errorf("DetectProvider(ssh_host match) = %q, want %q", got, ProviderGitea)
	}
}

func TestDetectProvider_TeaConfigMissingFailsClosed(t *testing.T) {
	// All CLI configs point at empty dirs: no config files present.
	t.Setenv("GLAB_CONFIG_DIR", t.TempDir())
	t.Setenv("GH_CONFIG_DIR", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if got := DetectProvider("https://selfhosted.example.com/group/repo.git"); got != ProviderUnknown {
		t.Errorf("DetectProvider(no tea config) = %q, want %q", got, ProviderUnknown)
	}
}

func TestDetectProvider_TeaConfigMalformedFailsClosed(t *testing.T) {
	t.Setenv("GLAB_CONFIG_DIR", t.TempDir())
	t.Setenv("GH_CONFIG_DIR", t.TempDir())
	writeTeaConfig(t, "this: is: not: valid: yaml: ::::\n\t- broken")
	if got := DetectProvider("https://selfhosted.example.com/group/repo.git"); got != ProviderUnknown {
		t.Errorf("DetectProvider(malformed tea config) = %q, want %q", got, ProviderUnknown)
	}
}

func TestResolveTeaAccount_Tea0Logins(t *testing.T) {
	writeTeaConfig(t, `logins:
    - name: work
      url: https://gitea.internal:3000
      ssh_host: git.internal
      user: someuser
      token: xxx
    - name: personal
      url: https://gitea.example.org
      ssh_host: gitea.example.org
      user: otheruser
      token: yyy
`)

	cases := map[string]string{
		"gitea.internal":           "work",     // url host match
		"git.internal":             "work",     // ssh_host match
		"gitea.example.org":        "personal", // second login
		"unconfigured.example.net": "",
	}
	for host, want := range cases {
		if got := ResolveTeaAccount(host); got != (TeaAccount{Login: want}) {
			t.Errorf("ResolveTeaAccount(%q) = %+v, want Login %q and no tea 1.0 instance", host, got, want)
		}
	}
}

func TestResolveTeaAccount_NoConfigFailsClosed(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("TEA_CONFIG_DIR", "")
	if got := ResolveTeaAccount("gitea.internal"); got != (TeaAccount{}) {
		t.Errorf("ResolveTeaAccount(no config) = %+v, want empty", got)
	}
}

// writeTeaHosts writes a synthetic tea 1.0 hosts.yml (gitea/tea#1126) into
// dir, the directory tea 1.0 reads its config from.
func writeTeaHosts(t *testing.T, dir, body string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "hosts.yml"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestResolveTeaAccount_Tea1Hosts(t *testing.T) {
	t.Setenv("GLAB_CONFIG_DIR", t.TempDir())
	t.Setenv("GH_CONFIG_DIR", t.TempDir())
	xdg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg)
	t.Setenv("TEA_CONFIG_DIR", "")
	writeTeaHosts(t, filepath.Join(xdg, "tea"), `version: "1"
hosts:
    https://gitea.internal:3000:
        user: someuser
        ssh_host: git.internal:2222
        users:
            someuser: {}
    https://gitea.example.org:
        user: otheruser
        users:
            otheruser: {}
    http://[2001:db8::50]:3000:
        ssh_host: 2001:db8::51
        users: {}
    https://dup.example.com:
        users: {}
    https://dup.example.com/sub:
        users: {}
`)

	cases := map[string]string{
		"gitea.internal":           "https://gitea.internal:3000", // url host match
		"git.internal":             "https://gitea.internal:3000", // ssh_host match, port ignored
		"gitea.example.org":        "https://gitea.example.org",
		"2001:db8::50":             "http://[2001:db8::50]:3000",
		"2001:db8::51":             "http://[2001:db8::50]:3000",
		"dup.example.com":          "", // two instances on one host: ambiguous, fail closed
		"unconfigured.example.net": "",
	}
	for host, want := range cases {
		if got := ResolveTeaAccount(host); got != (TeaAccount{Instance: want}) {
			t.Errorf("ResolveTeaAccount(%q) = %+v, want Instance %q and no tea 0.x login", host, got, want)
		}
	}
	// A host known only to tea 1.0 still detects as Gitea.
	if got := DetectProvider("git@git.internal:group/repo.git"); got != ProviderGitea {
		t.Errorf("DetectProvider(tea 1.0 ssh_host) = %q, want %q", got, ProviderGitea)
	}
}

func TestResolveTeaAccount_Tea1HonorsTeaConfigDir(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	dir := t.TempDir()
	t.Setenv("TEA_CONFIG_DIR", dir)
	writeTeaHosts(t, dir, "hosts:\n    https://gitea.internal:\n        users: {}\n")
	if got := ResolveTeaAccount("gitea.internal"); got.Instance != "https://gitea.internal" {
		t.Errorf("ResolveTeaAccount(TEA_CONFIG_DIR) = %+v, want Instance https://gitea.internal", got)
	}
}

// Intent: maintainer's routing question on pull request 1968. An address the
// Forgejo settings name routed to Forgejo before the public-name fallback and
// must still do so.
func TestDetectProvider_ForgejoSettingsNameThePinnedAddress(t *testing.T) {
	t.Setenv("GH_CONFIG_DIR", t.TempDir())
	t.Setenv("GLAB_CONFIG_DIR", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("TEA_CONFIG_DIR", "")

	const remote = "git@github.com:owner/repo.git"
	for _, tt := range []struct {
		name     string
		forgejo  ForgejoEnvironment
		hostname string
		want     Provider
	}{
		{"base URL", ForgejoEnvironment{BaseURL: "https://192.0.2.60"}, "192.0.2.60", ProviderForgejo},
		{"IPv6 base URL", ForgejoEnvironment{BaseURL: "https://[2001:db8::60]"}, "2001:db8::60", ProviderForgejo},
		{"IPv6 base URL in a longer spelling", ForgejoEnvironment{BaseURL: "https://[2001:db8:0:0::60]"}, "2001:db8::60", ProviderForgejo},
		{"SSH domain", ForgejoEnvironment{BaseURL: "https://git.example.com", SSHDomain: "192.0.2.61"}, "192.0.2.61", ProviderForgejo},
		{"settings naming another host", ForgejoEnvironment{BaseURL: "https://git.example.com", SSHDomain: "192.0.2.61"}, "140.82.116.3", ProviderGitHub},
		{"SSH domain without a base URL", ForgejoEnvironment{SSHDomain: "192.0.2.61"}, "192.0.2.61", ProviderGitHub},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := detectProviderWithForgejo(context.Background(), remote, tt.forgejo, fixedSSHHostname(tt.hostname)); got != tt.want {
				t.Errorf("detectProvider() = %q, want %q", got, tt.want)
			}
		})
	}
}
