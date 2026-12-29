package shellenv

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// Intent: neither a test nor a daemon that a test starts can run the installed
// gh. A test without a fake once ran it with the developer's sign-in.
//
// Each case is a child test binary, whose PATH and login profile name a
// stand-in gh first, so a broken guard runs that and never a real one.
func TestInstalledGHIsOutOfReachUnderGoTest(t *testing.T) {
	if want := os.Getenv("NM_GH_GUARD_WANT"); want != "" {
		requireGHSays(t, "a test", want)
		if err := ApplyToProcess(); err != nil {
			t.Fatal(err)
		}
		requireGHSays(t, "a daemon after its login shell probe", want)
		return
	}
	dir := t.TempDir()
	profileShell := filepath.Join(dir, "profile-shell")
	for path, script := range map[string]string{
		filepath.Join(dir, "gh"):     "#!/bin/sh\necho the stand-in gh ran\n",
		filepath.Join(dir, "gh.bat"): "@echo the stand-in gh ran\r\n",
		profileShell:                 "#!/bin/sh\nPATH='" + dir + "':\"$PATH\" exec env -0\n",
	} {
		if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	system := ""
	if runtime.GOOS != "windows" {
		system = "/usr/bin:/bin"
	}
	for _, tc := range []struct{ name, path, want string }{
		{"installed gh", system, "a test may not run the installed gh"},
		{"fake from the parent test", os.Getenv("PATH"), "the stand-in gh ran"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd := exec.Command(os.Args[0], "-test.run=^TestInstalledGHIsOutOfReachUnderGoTest$")
			cmd.Env = append(os.Environ(), "NM_GH_GUARD_WANT="+tc.want,
				"PATH="+dir+string(os.PathListSeparator)+tc.path, "SHELL="+profileShell,
				"NO_MISTAKES_PATH_AUGMENT=0")
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
		})
	}
}

func requireGHSays(t *testing.T, who, want string) {
	t.Helper()
	out, err := exec.Command("gh", "--version").CombinedOutput()
	if !strings.Contains(string(out), want) {
		t.Errorf("%s ran gh: %v, %q; want %q", who, err, out, want)
	}
}

// script(1) runs its command through $SHELL, so the guard's shell must run what
// it is given, with or without the login flags of the daemon's probe.
func TestGuardShellRunsTheCommandItIsGiven(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the guard's shell is a Unix script")
	}
	for _, flags := range [][]string{{"-c"}, {"-l", "-c"}, {"-l", "-i", "-c"}} {
		out, err := exec.Command(os.Getenv("SHELL"), append(flags, "echo ran")...).CombinedOutput()
		if err != nil || string(out) != "ran\n" {
			t.Errorf("$SHELL %v: %v, %q; want %q", flags, err, out, "ran\n")
		}
	}
}
