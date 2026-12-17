package scm

import (
	"os"
	"path/filepath"
	"testing"
)

// teaTestHome points HOME at a fresh temp dir with XDG_CONFIG_HOME and
// TEA_CONFIG_DIR unset, makes the tea config lookup behave as on goos, and
// returns the home dir. No real tea config on the host can leak in.
func teaTestHome(t *testing.T, goos string) string {
	t.Helper()
	t.Setenv("GLAB_CONFIG_DIR", t.TempDir())
	t.Setenv("GH_CONFIG_DIR", t.TempDir())
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("TEA_CONFIG_DIR", "")
	prev := teaGOOS
	teaGOOS = goos
	t.Cleanup(func() { teaGOOS = prev })
	return home
}

func writeTeaFile(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

const teaMacLogin = `logins:
    - name: work
      url: https://gitea.internal
      user: someuser
      token: xxx
`

// macAppSupportTea is where tea itself keeps its config on macOS: adrg/xdg's
// config home there is ~/Library/Application Support.
func macAppSupportTea(home string) string {
	return filepath.Join(home, "Library", "Application Support", "tea")
}

func TestDetectProvider_GiteaViaTea0ConfigInMacOSApplicationSupport(t *testing.T) {
	home := teaTestHome(t, "darwin")
	writeTeaFile(t, macAppSupportTea(home), "config.yml", teaMacLogin)

	if got := DetectProvider("https://gitea.internal/group/repo.git"); got != ProviderGitea {
		t.Errorf("DetectProvider(tea 0.x login in ~/Library/Application Support/tea) = %q, want %q", got, ProviderGitea)
	}
	if got := ResolveTeaAccount("gitea.internal"); got.Login != "work" {
		t.Errorf("ResolveTeaAccount = %+v, want Login work", got)
	}
}

func TestResolveTeaAccount_Tea1HostsInMacOSApplicationSupport(t *testing.T) {
	home := teaTestHome(t, "darwin")
	writeTeaFile(t, macAppSupportTea(home), "hosts.yml", "hosts:\n    https://gitea.internal:\n        users: {}\n")

	if got := ResolveTeaAccount("gitea.internal"); got != (TeaAccount{Instance: "https://gitea.internal"}) {
		t.Errorf("ResolveTeaAccount(tea 1.0 hosts.yml in Application Support) = %+v, want Instance https://gitea.internal", got)
	}
}

func TestResolveTeaAccount_MacOSStillReadsDotConfigTea(t *testing.T) {
	// A macOS setup that already put tea's config under ~/.config/tea (a
	// link, or a copy) keeps working when Application Support has none.
	home := teaTestHome(t, "darwin")
	writeTeaFile(t, filepath.Join(home, ".config", "tea"), "config.yml", teaMacLogin)

	if got := ResolveTeaAccount("gitea.internal"); got.Login != "work" {
		t.Errorf("ResolveTeaAccount(~/.config/tea on macOS) = %+v, want Login work", got)
	}
}

func TestResolveTeaAccount_MacOSPrefersApplicationSupport(t *testing.T) {
	// tea itself reads only Application Support on macOS, so its logins win.
	home := teaTestHome(t, "darwin")
	writeTeaFile(t, macAppSupportTea(home), "config.yml", teaMacLogin)
	writeTeaFile(t, filepath.Join(home, ".config", "tea"), "config.yml", `logins:
    - name: stale
      url: https://gitea.internal
`)

	if got := ResolveTeaAccount("gitea.internal"); got.Login != "work" {
		t.Errorf("ResolveTeaAccount(both dirs on macOS) = %+v, want Login work from Application Support", got)
	}
}

func TestResolveTeaAccount_MacOSXDGConfigHomeWins(t *testing.T) {
	home := teaTestHome(t, "darwin")
	writeTeaFile(t, macAppSupportTea(home), "config.yml", teaMacLogin)
	xdg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg)

	if got := ResolveTeaAccount("gitea.internal"); got != (TeaAccount{}) {
		t.Errorf("ResolveTeaAccount(XDG_CONFIG_HOME set, empty) = %+v, want empty: XDG_CONFIG_HOME replaces Application Support", got)
	}
	writeTeaFile(t, filepath.Join(xdg, "tea"), "config.yml", `logins:
    - name: xdg
      url: https://gitea.internal
`)
	if got := ResolveTeaAccount("gitea.internal"); got.Login != "xdg" {
		t.Errorf("ResolveTeaAccount(XDG_CONFIG_HOME set) = %+v, want Login xdg", got)
	}
}

func TestResolveTeaAccount_ApplicationSupportIsMacOSOnly(t *testing.T) {
	for _, goos := range []string{"linux", "windows"} {
		t.Run(goos, func(t *testing.T) {
			home := teaTestHome(t, goos)
			writeTeaFile(t, macAppSupportTea(home), "config.yml", teaMacLogin)
			writeTeaFile(t, macAppSupportTea(home), "hosts.yml", "hosts:\n    https://gitea.internal:\n        users: {}\n")

			if got := ResolveTeaAccount("gitea.internal"); got != (TeaAccount{}) {
				t.Errorf("ResolveTeaAccount(Application Support on %s) = %+v, want empty", goos, got)
			}
		})
	}
}
