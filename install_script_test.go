package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestInstallScriptInstallsUserOwnedBinaryAndPathSymlink(t *testing.T) {
	skipInstallScriptTestsOnWindows(t)

	home := t.TempDir()
	archivePath := filepath.Join(t.TempDir(), "no-mistakes-v1.2.3-darwin-arm64.tar.gz")
	binaryScript := "#!/bin/sh\nexit 0\n"
	makeInstallArchive(t, archivePath, binaryScript)
	fakeBin := makeFakeInstallCommands(t)
	localBin := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(localBin, 0o755); err != nil {
		t.Fatal(err)
	}

	runInstallScript(t, home, fakeBin, map[string]string{
		"FAKE_RELEASE_ARCHIVE": archivePath,
	})

	realBin := filepath.Join(home, ".no-mistakes", "bin", "no-mistakes")
	assertFileContent(t, realBin, binaryScript)
	assertSymlinkTarget(t, filepath.Join(localBin, "no-mistakes"), realBin)
}

func TestInstallScriptReplacesExistingPathEntryWithSymlink(t *testing.T) {
	skipInstallScriptTestsOnWindows(t)

	home := t.TempDir()
	archivePath := filepath.Join(t.TempDir(), "no-mistakes-v1.2.3-darwin-arm64.tar.gz")
	binaryScript := "#!/bin/sh\nexit 0\n"
	makeInstallArchive(t, archivePath, binaryScript)
	fakeBin := makeFakeInstallCommands(t)
	linkDir := filepath.Join(t.TempDir(), "link-bin")
	if err := os.MkdirAll(linkDir, 0o755); err != nil {
		t.Fatal(err)
	}
	oldPath := filepath.Join(linkDir, "no-mistakes")
	if err := os.WriteFile(oldPath, []byte("old-binary"), 0o755); err != nil {
		t.Fatal(err)
	}

	runInstallScript(t, home, fakeBin, map[string]string{
		"FAKE_RELEASE_ARCHIVE": archivePath,
		"NO_MISTAKES_LINK_DIR": linkDir,
	})

	realBin := filepath.Join(home, ".no-mistakes", "bin", "no-mistakes")
	assertFileContent(t, realBin, binaryScript)
	assertSymlinkTarget(t, oldPath, realBin)
}

func TestInstallScriptRestartsDaemonAfterInstall(t *testing.T) {
	skipInstallScriptTestsOnWindows(t)

	home := t.TempDir()
	archivePath := filepath.Join(t.TempDir(), "no-mistakes-v1.2.3-darwin-arm64.tar.gz")
	callLog := filepath.Join(t.TempDir(), "calls.log")
	makeInstallArchive(t, archivePath, "#!/bin/sh\nprintf '%s\n' \"$*\" >> \"$NO_MISTAKES_CALL_LOG\"\n")
	fakeBin := makeFakeInstallCommands(t)
	localBin := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(localBin, 0o755); err != nil {
		t.Fatal(err)
	}

	runInstallScript(t, home, fakeBin, map[string]string{
		"FAKE_RELEASE_ARCHIVE": archivePath,
		"NO_MISTAKES_CALL_LOG": callLog,
	})

	data, err := os.ReadFile(callLog)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "daemon restart") {
		t.Fatalf("install.sh should restart the daemon after install, got calls %q", string(data))
	}
}

func TestInstallScriptFailsWhenDaemonRestartFails(t *testing.T) {
	skipInstallScriptTestsOnWindows(t)

	home := t.TempDir()
	archivePath := filepath.Join(t.TempDir(), "no-mistakes-v1.2.3-darwin-arm64.tar.gz")
	callLog := filepath.Join(t.TempDir(), "calls.log")
	makeInstallArchive(t, archivePath, "#!/bin/sh\nprintf '%s\n' \"$*\" >> \"$NO_MISTAKES_CALL_LOG\"\nif [ \"$1\" = \"daemon\" ] && [ \"$2\" = \"restart\" ]; then\n  exit 23\nfi\n")
	fakeBin := makeFakeInstallCommands(t)
	localBin := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(localBin, 0o755); err != nil {
		t.Fatal(err)
	}

	output, err := runInstallScriptCommand(t, home, fakeBin, map[string]string{
		"FAKE_RELEASE_ARCHIVE": archivePath,
		"NO_MISTAKES_CALL_LOG": callLog,
	})
	if err == nil {
		t.Fatalf("install.sh should fail when daemon restart fails\n%s", output)
	}

	data, err := os.ReadFile(callLog)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "daemon restart") {
		t.Fatalf("install.sh should still attempt daemon restart, got calls %q", string(data))
	}
}

func TestInstallScriptResolvesVersionFromLatestRedirect(t *testing.T) {
	skipInstallScriptTestsOnWindows(t)

	home := t.TempDir()
	archivePath := filepath.Join(t.TempDir(), "no-mistakes-v1.2.3-darwin-arm64.tar.gz")
	binaryScript := "#!/bin/sh\nexit 0\n"
	makeInstallArchive(t, archivePath, binaryScript)
	fakeBin := makeFakeInstallCommands(t)
	localBin := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(localBin, 0o755); err != nil {
		t.Fatal(err)
	}
	curlLog := filepath.Join(t.TempDir(), "curl.log")

	runInstallScript(t, home, fakeBin, map[string]string{
		"FAKE_RELEASE_ARCHIVE":      archivePath,
		"FAKE_CURL_LOG":             curlLog,
		"FAKE_LATEST_EFFECTIVE_URL": "https://github.com/kunchenguid/no-mistakes/releases/tag/v1.2.3",
	})

	data, err := os.ReadFile(curlLog)
	if err != nil {
		t.Fatal(err)
	}
	logged := string(data)
	if strings.Contains(logged, "api.github.com") {
		t.Fatalf("install.sh default path must not call api.github.com, got curl URLs:\n%s", logged)
	}
	if !strings.Contains(logged, "https://github.com/kunchenguid/no-mistakes/releases/latest") {
		t.Fatalf("install.sh should resolve the latest tag via the /releases/latest redirect, got curl URLs:\n%s", logged)
	}
	if !strings.Contains(logged, "https://github.com/kunchenguid/no-mistakes/releases/download/v1.2.3/no-mistakes-v1.2.3-darwin-arm64.tar.gz") {
		t.Fatalf("install.sh should download the versioned asset parsed from the redirect, got curl URLs:\n%s", logged)
	}
	if !strings.Contains(logged, "https://github.com/kunchenguid/no-mistakes/releases/download/v1.2.3/checksums.txt") {
		t.Fatalf("install.sh should download checksums.txt for the same release version, got curl URLs:\n%s", logged)
	}

	realBin := filepath.Join(home, ".no-mistakes", "bin", "no-mistakes")
	assertFileContent(t, realBin, binaryScript)
}

func TestInstallScriptFailsWhenLatestRedirectHasNoTag(t *testing.T) {
	skipInstallScriptTestsOnWindows(t)

	home := t.TempDir()
	archivePath := filepath.Join(t.TempDir(), "no-mistakes-v1.2.3-darwin-arm64.tar.gz")
	makeInstallArchive(t, archivePath, "#!/bin/sh\nexit 0\n")
	fakeBin := makeFakeInstallCommands(t)
	localBin := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(localBin, 0o755); err != nil {
		t.Fatal(err)
	}

	output, err := runInstallScriptCommand(t, home, fakeBin, map[string]string{
		"FAKE_RELEASE_ARCHIVE":      archivePath,
		"FAKE_LATEST_EFFECTIVE_URL": "https://github.com/kunchenguid/no-mistakes/releases/latest",
	})
	if err == nil {
		t.Fatalf("install.sh should fail when the latest URL has no tag\n%s", output)
	}
	if !strings.Contains(string(output), "Could not determine latest release") {
		t.Fatalf("install.sh should keep the empty-version guard, got:\n%s", output)
	}
}

func TestInstallScriptVerifiesChecksumBeforeInstalling(t *testing.T) {
	skipInstallScriptTestsOnWindows(t)

	for _, shell := range installScriptTestShells() {
		t.Run(shell, func(t *testing.T) {
			t.Run("match_release_checksum_entry", func(t *testing.T) {
				cases := []struct {
					name   string
					format func(sum, filename string) string
				}{
					{
						name: "standard_lowercase",
						format: func(sum, filename string) string {
							return fmt.Sprintf("0000000000000000000000000000000000000000000000000000000000000000  other.tar.gz\n%s  %s\n", sum, filename)
						},
					},
					{
						name: "duplicate_entry_uses_last_match",
						format: func(sum, filename string) string {
							return fmt.Sprintf("0000000000000000000000000000000000000000000000000000000000000000  %s\n%s  %s\n", filename, sum, filename)
						},
					},
				}

				for _, tc := range cases {
					t.Run(tc.name, func(t *testing.T) {
						home := t.TempDir()
						archiveName := "no-mistakes-v1.2.3-darwin-arm64.tar.gz"
						archivePath := filepath.Join(t.TempDir(), archiveName)
						callLog := filepath.Join(t.TempDir(), "calls.log")
						binaryScript := "#!/bin/sh\nprintf '%s\n' \"$*\" >> \"$NO_MISTAKES_CALL_LOG\"\n"
						makeInstallArchive(t, archivePath, binaryScript)
						checksumsPath := filepath.Join(t.TempDir(), "checksums.txt")
						content := tc.format(sha256File(t, archivePath), archiveName)
						if err := os.WriteFile(checksumsPath, []byte(content), 0o644); err != nil {
							t.Fatal(err)
						}

						fakeBin := makeFakeInstallCommands(t)
						localBin := filepath.Join(home, ".local", "bin")
						if err := os.MkdirAll(localBin, 0o755); err != nil {
							t.Fatal(err)
						}

						stdout, stderr, err := runInstallScriptWithShell(t, shell, home, fakeBin, "", map[string]string{
							"FAKE_RELEASE_ARCHIVE": archivePath,
							"FAKE_CHECKSUMS_FILE":  checksumsPath,
							"NO_MISTAKES_CALL_LOG": callLog,
						})
						if err != nil {
							t.Fatalf("%s docs/install.sh failed: %v\nstdout:\n%s\nstderr:\n%s", shell, err, stdout, stderr)
						}

						realBin := filepath.Join(home, ".no-mistakes", "bin", "no-mistakes")
						assertFileContent(t, realBin, binaryScript)
						calls, err := os.ReadFile(callLog)
						if err != nil {
							t.Fatal(err)
						}
						if !strings.Contains(string(calls), "daemon restart") {
							t.Fatalf("expected daemon restart after verified install, got %q", string(calls))
						}
					})
				}
			})

			t.Run("fallback_to_shasum_when_sha256sum_absent", func(t *testing.T) {
				shasumPath, err := exec.LookPath("shasum")
				if err != nil {
					t.Skip("shasum not installed on host")
				}
				home := t.TempDir()
				archivePath := filepath.Join(t.TempDir(), "no-mistakes-v1.2.3-darwin-arm64.tar.gz")
				binaryScript := "#!/bin/sh\nexit 0\n"
				makeInstallArchive(t, archivePath, binaryScript)
				fakeBin := makeFakeInstallCommands(t)
				restrictedBin := makeMinimalInstallPath(t, []string{shasumPath})
				localBin := filepath.Join(home, ".local", "bin")
				if err := os.MkdirAll(localBin, 0o755); err != nil {
					t.Fatal(err)
				}

				pathOverride := strings.Join([]string{fakeBin, restrictedBin, localBin}, string(os.PathListSeparator))
				stdout, stderr, err := runInstallScriptWithShell(t, shell, home, fakeBin, pathOverride, map[string]string{
					"FAKE_RELEASE_ARCHIVE": archivePath,
				})
				if err != nil {
					t.Fatalf("install.sh with shasum fallback failed: %v\nstdout:\n%s\nstderr:\n%s", err, stdout, stderr)
				}
				assertFileContent(t, filepath.Join(home, ".no-mistakes", "bin", "no-mistakes"), binaryScript)
			})
		})
	}
}

func TestInstallScriptRefusesUnverifiedArchiveWithoutMutatingInstall(t *testing.T) {
	skipInstallScriptTestsOnWindows(t)

	for _, shell := range installScriptTestShells() {
		t.Run(shell, func(t *testing.T) {
			type refusalCase struct {
				name       string
				setup      func(t *testing.T, archivePath, fakeBin string) (pathOverride string, extraEnv map[string]string)
				wantStderr string
			}

			cases := []refusalCase{
				{
					name: "checksum_mismatch",
					setup: func(t *testing.T, archivePath, fakeBin string) (string, map[string]string) {
						checksumsPath := filepath.Join(t.TempDir(), "checksums.txt")
						wrong := strings.Repeat("a", 64) + "  " + filepath.Base(archivePath) + "\n"
						if err := os.WriteFile(checksumsPath, []byte(wrong), 0o644); err != nil {
							t.Fatal(err)
						}
						return "", map[string]string{"FAKE_CHECKSUMS_FILE": checksumsPath}
					},
					wantStderr: "checksum mismatch",
				},
				{
					name: "duplicate_entry_last_mismatch",
					setup: func(t *testing.T, archivePath, fakeBin string) (string, map[string]string) {
						checksumsPath := filepath.Join(t.TempDir(), "checksums.txt")
						filename := filepath.Base(archivePath)
						content := fmt.Sprintf("%s  %s\n%s  %s\n", sha256File(t, archivePath), filename, strings.Repeat("0", 64), filename)
						if err := os.WriteFile(checksumsPath, []byte(content), 0o644); err != nil {
							t.Fatal(err)
						}
						return "", map[string]string{"FAKE_CHECKSUMS_FILE": checksumsPath}
					},
					wantStderr: "checksum mismatch",
				},
				{
					name: "checksums_not_downloadable",
					setup: func(t *testing.T, archivePath, fakeBin string) (string, map[string]string) {
						return "", map[string]string{"FAKE_CHECKSUMS_FAIL": "1"}
					},
					wantStderr: "checksums.txt",
				},
				{
					name: "entry_missing",
					setup: func(t *testing.T, archivePath, fakeBin string) (string, map[string]string) {
						checksumsPath := filepath.Join(t.TempDir(), "checksums.txt")
						sum := sha256File(t, archivePath)
						// Include another platform and a suffix lookalike, but not the exact archive name.
						content := fmt.Sprintf("%s  no-mistakes-v1.2.3-linux-amd64.tar.gz\n%s  %s.sig\n", sum, sum, filepath.Base(archivePath))
						if err := os.WriteFile(checksumsPath, []byte(content), 0o644); err != nil {
							t.Fatal(err)
						}
						return "", map[string]string{"FAKE_CHECKSUMS_FILE": checksumsPath}
					},
					wantStderr: filepath.Base("no-mistakes-v1.2.3-darwin-arm64.tar.gz"),
				},
				{
					name: "invalid_checksum_length",
					setup: func(t *testing.T, archivePath, fakeBin string) (string, map[string]string) {
						checksumsPath := filepath.Join(t.TempDir(), "checksums.txt")
						short := sha256File(t, archivePath)[:63]
						content := fmt.Sprintf("%s  %s\n", short, filepath.Base(archivePath))
						if err := os.WriteFile(checksumsPath, []byte(content), 0o644); err != nil {
							t.Fatal(err)
						}
						return "", map[string]string{"FAKE_CHECKSUMS_FILE": checksumsPath}
					},
					wantStderr: "no valid SHA-256 checksum",
				},
				{
					name: "binary_marker_entry",
					setup: func(t *testing.T, archivePath, fakeBin string) (string, map[string]string) {
						checksumsPath := filepath.Join(t.TempDir(), "checksums.txt")
						content := fmt.Sprintf("%s *%s\n", sha256File(t, archivePath), filepath.Base(archivePath))
						if err := os.WriteFile(checksumsPath, []byte(content), 0o644); err != nil {
							t.Fatal(err)
						}
						return "", map[string]string{"FAKE_CHECKSUMS_FILE": checksumsPath}
					},
					wantStderr: "no valid SHA-256 checksum",
				},
				{
					name: "no_sha256_tool_on_path",
					setup: func(t *testing.T, archivePath, fakeBin string) (string, map[string]string) {
						restrictedBin := makeMinimalInstallPath(t, nil)
						return strings.Join([]string{fakeBin, restrictedBin}, string(os.PathListSeparator)), nil
					},
					wantStderr: "SHA-256",
				},
				{
					name: "sha256_tool_fails",
					setup: func(t *testing.T, archivePath, fakeBin string) (string, map[string]string) {
						badBin := t.TempDir()
						// Print a plausible line AND exit non-zero to prove pipeline masking cannot hide failure.
						writeExecutable(t, filepath.Join(badBin, "sha256sum"), fmt.Sprintf("#!/bin/sh\nprintf '%%s  -\n' '%s'\nexit 1\n", sha256File(t, archivePath)))
						return strings.Join([]string{badBin, fakeBin, os.Getenv("PATH")}, string(os.PathListSeparator)), nil
					},
					wantStderr: "SHA-256",
				},
				{
					name: "sha256_tool_prints_nothing",
					setup: func(t *testing.T, archivePath, fakeBin string) (string, map[string]string) {
						badBin := t.TempDir()
						writeExecutable(t, filepath.Join(badBin, "sha256sum"), "#!/bin/sh\nexit 0\n")
						return strings.Join([]string{badBin, fakeBin, os.Getenv("PATH")}, string(os.PathListSeparator)), nil
					},
					wantStderr: "SHA-256",
				},
			}

			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					home := t.TempDir()
					archivePath := filepath.Join(t.TempDir(), "no-mistakes-v1.2.3-darwin-arm64.tar.gz")
					callLog := filepath.Join(t.TempDir(), "calls.log")
					newBinary := "#!/bin/sh\nprintf 'new-binary %s\n' \"$*\" >> \"$NO_MISTAKES_CALL_LOG\"\nexit 0\n"
					makeInstallArchive(t, archivePath, newBinary)

					installDir := filepath.Join(home, ".no-mistakes", "bin")
					if err := os.MkdirAll(installDir, 0o755); err != nil {
						t.Fatal(err)
					}
					existingBinPath := filepath.Join(installDir, "no-mistakes")
					existingContent := "#!/bin/sh\nprintf 'existing-binary %s\n' \"$*\" >> \"$NO_MISTAKES_CALL_LOG\"\nexit 0\n"
					if err := os.WriteFile(existingBinPath, []byte(existingContent), 0o755); err != nil {
						t.Fatal(err)
					}

					localBin := filepath.Join(home, ".local", "bin")
					if err := os.MkdirAll(localBin, 0o755); err != nil {
						t.Fatal(err)
					}

					fakeBin := makeFakeInstallCommands(t)
					writeExecutable(t, filepath.Join(fakeBin, "tar"), "#!/bin/sh\nprintf 'tar %s\\n' \"$*\" >> \"$NO_MISTAKES_CALL_LOG\"\nexit 1\n")
					pathOverride, extraEnv := tc.setup(t, archivePath, fakeBin)
					if extraEnv == nil {
						extraEnv = map[string]string{}
					}
					extraEnv["FAKE_RELEASE_ARCHIVE"] = archivePath
					extraEnv["NO_MISTAKES_CALL_LOG"] = callLog
					extraEnv["NO_MISTAKES_LINK_DIR"] = localBin

					stdout, stderr, err := runInstallScriptWithShell(t, shell, home, fakeBin, pathOverride, extraEnv)
					if err == nil {
						t.Fatalf("expected install.sh to refuse (%s), but it succeeded\nstdout:\n%s\nstderr:\n%s", tc.name, stdout, stderr)
					}
					if data, readErr := os.ReadFile(callLog); readErr == nil {
						t.Fatalf("expected no extraction or daemon restart on refusal, got calls:\n%s", string(data))
					} else if !errors.Is(readErr, os.ErrNotExist) {
						t.Fatalf("reading call log: %v", readErr)
					}
					if !strings.Contains(string(stderr), tc.wantStderr) {
						t.Fatalf("expected stderr to mention %q, got stderr:\n%s\nstdout:\n%s", tc.wantStderr, stderr, stdout)
					}
					assertFileContent(t, existingBinPath, existingContent)
				})
			}
		})
	}
}

func TestPowerShellInstallScriptChecksDaemonRestartFailure(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("docs", "install.ps1"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	if !strings.Contains(text, "$restart = Start-Process -FilePath \"$installDir\\no-mistakes.exe\" -ArgumentList @(") {
		t.Fatal("install.ps1 should run daemon restart in a way that exposes the exit code")
	}
	if !strings.Contains(text, "-Wait -PassThru") {
		t.Fatal("install.ps1 should wait for daemon restart to finish and inspect the process result")
	}
	if !strings.Contains(text, "if ($restart.ExitCode -ne 0)") {
		t.Fatal("install.ps1 should fail the install when daemon restart returns a non-zero exit code")
	}
	if !strings.Contains(text, "throw \"Failed to restart daemon (exit code $($restart.ExitCode))\"") {
		t.Fatal("install.ps1 should surface the daemon restart exit code")
	}
}

func skipInstallScriptTestsOnWindows(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("install.sh is a POSIX installer; Windows uses install.ps1")
	}
}

func runInstallScript(t *testing.T, home, fakeBin string, extraEnv map[string]string) {
	t.Helper()
	output, err := runInstallScriptCommand(t, home, fakeBin, extraEnv)
	if err != nil {
		t.Fatalf("install.sh failed: %v\n%s", err, output)
	}
}

func runInstallScriptCommand(t *testing.T, home, fakeBin string, extraEnv map[string]string) ([]byte, error) {
	t.Helper()
	stdout, stderr, err := runInstallScriptWithShell(t, "sh", home, fakeBin, "", extraEnv)
	combined := append(stdout, stderr...)
	return combined, err
}

func runInstallScriptWithShell(t *testing.T, shell, home, fakeBin, pathOverride string, extraEnv map[string]string) ([]byte, []byte, error) {
	t.Helper()

	home = filepath.Clean(home)

	envMap := make(map[string]string, len(extraEnv)+1)
	for k, v := range extraEnv {
		envMap[k] = v
	}
	if archive := envMap["FAKE_RELEASE_ARCHIVE"]; archive != "" && envMap["FAKE_CHECKSUMS_FILE"] == "" && envMap["FAKE_CHECKSUMS_FAIL"] == "" {
		checksumsPath := filepath.Join(t.TempDir(), "checksums.txt")
		line := fmt.Sprintf("%s  %s\n", sha256File(t, archive), filepath.Base(archive))
		if err := os.WriteFile(checksumsPath, []byte(line), 0o644); err != nil {
			t.Fatal(err)
		}
		envMap["FAKE_CHECKSUMS_FILE"] = checksumsPath
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, shell, "docs/install.sh")
	pathValue := pathOverride
	if pathValue == "" {
		pathValue = strings.Join([]string{fakeBin, filepath.Join(home, ".local", "bin"), os.Getenv("PATH")}, string(os.PathListSeparator))
	}
	cmd.Env = append(filteredEnv(os.Environ(), "HOME", "PATH", "NO_MISTAKES_INSTALL_DIR", "NO_MISTAKES_LINK_DIR"), []string{
		"HOME=" + home,
		"PATH=" + pathValue,
	}...)
	for key, value := range envMap {
		cmd.Env = append(cmd.Env, key+"="+value)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	return stdout.Bytes(), stderr.Bytes(), err
}

func installScriptTestShells() []string {
	shells := []string{"sh"}
	if _, err := exec.LookPath("dash"); err == nil {
		shells = append(shells, "dash")
	}
	return shells
}

func sha256File(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func makeMinimalInstallPath(t *testing.T, extraTools []string) string {
	t.Helper()
	dir := t.TempDir()
	tools := []string{"tr", "mktemp", "rm", "cp", "tar", "gzip", "mkdir", "mv", "chmod", "ln"}
	for _, name := range tools {
		src, err := exec.LookPath(name)
		if err != nil {
			continue
		}
		if err := os.Symlink(src, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	for _, src := range extraTools {
		if err := os.Symlink(src, filepath.Join(dir, filepath.Base(src))); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func filteredEnv(env []string, excluded ...string) []string {
	blocked := make(map[string]struct{}, len(excluded))
	for _, key := range excluded {
		blocked[key] = struct{}{}
	}
	filtered := make([]string, 0, len(env))
	for _, entry := range env {
		key, _, found := strings.Cut(entry, "=")
		if !found {
			filtered = append(filtered, entry)
			continue
		}
		if _, skip := blocked[key]; skip {
			continue
		}
		filtered = append(filtered, entry)
	}
	return filtered
}

func makeInstallArchive(t *testing.T, archivePath, binaryContent string) {
	t.Helper()

	file, err := os.Create(archivePath)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	gz := gzip.NewWriter(file)
	tw := tar.NewWriter(gz)
	data := []byte(binaryContent)
	hdr := &tar.Header{Name: "no-mistakes", Mode: 0o755, Size: int64(len(data))}
	if err := tw.WriteHeader(hdr); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
}

func makeFakeInstallCommands(t *testing.T) string {
	t.Helper()

	binDir := t.TempDir()
	writeExecutable(t, filepath.Join(binDir, "uname"), `#!/bin/sh
case "$1" in
  -s) printf 'Darwin\n' ;;
  -m) printf 'arm64\n' ;;
  *) command uname "$@" ;;
esac
`)
	writeExecutable(t, filepath.Join(binDir, "curl"), `#!/bin/sh
out=""
url=""
while [ "$#" -gt 0 ]; do
  case "$1" in
    -o|--output) out="$2"; shift 2 ;;
    -w|--write-out) shift 2 ;;
    -*) shift ;;
    *) url="$1"; shift ;;
  esac
done
if [ -n "$FAKE_CURL_LOG" ]; then
  printf '%s\n' "$url" >> "$FAKE_CURL_LOG"
fi
case "$url" in
  */releases/latest)
    printf '%s' "${FAKE_LATEST_EFFECTIVE_URL:-https://github.com/kunchenguid/no-mistakes/releases/tag/v1.2.3}"
    exit 0
    ;;
  */checksums.txt)
    if [ -n "$FAKE_CHECKSUMS_FAIL" ]; then
      exit 22
    fi
    if [ -n "$out" ] && [ "$out" != "/dev/null" ] && [ -n "$FAKE_CHECKSUMS_FILE" ]; then
      cp "$FAKE_CHECKSUMS_FILE" "$out"
      exit 0
    fi
    exit 1
    ;;
esac
if [ -n "$out" ] && [ "$out" != "/dev/null" ]; then
  cp "$FAKE_RELEASE_ARCHIVE" "$out"
  exit 0
fi
exit 1
`)
	writeExecutable(t, filepath.Join(binDir, "sudo"), "#!/bin/sh\nexec \"$@\"\n")
	return binDir
}

func writeExecutable(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
}

func assertFileContent(t *testing.T, path, want string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != want {
		t.Fatalf("file %s = %q, want %q", path, string(data), want)
	}
}

func assertSymlinkTarget(t *testing.T, path, wantTarget string) {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("%s is not a symlink", path)
	}
	target, err := os.Readlink(path)
	if err != nil {
		t.Fatal(err)
	}
	if target != wantTarget {
		t.Fatalf("symlink %s -> %s, want %s", path, target, wantTarget)
	}
}
