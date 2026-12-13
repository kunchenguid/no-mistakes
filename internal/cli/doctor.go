package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sort"
	"strings"

	"github.com/kunchenguid/no-mistakes/internal/config"
	"github.com/kunchenguid/no-mistakes/internal/daemon"
	"github.com/kunchenguid/no-mistakes/internal/db"
	"github.com/kunchenguid/no-mistakes/internal/forgecontext"
	"github.com/kunchenguid/no-mistakes/internal/paths"
	"github.com/kunchenguid/no-mistakes/internal/scm"
	"github.com/kunchenguid/no-mistakes/internal/shellenv"
	"github.com/kunchenguid/no-mistakes/internal/types"
	"github.com/kunchenguid/no-mistakes/internal/winproc"
	"github.com/spf13/cobra"
)

type doctorAgentCheck struct {
	name     string
	binaries []string
}

func newDoctorCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "doctor",
		Short: "Check system health and dependencies",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return trackCommandStatus("doctor", func() (string, error) {
				w := cmd.OutOrStdout()
				allOK := true

				ok := func(label, detail string) {
					fmt.Fprintf(w, "  %s %s  %s\n", sGreen.Render("✓"), sDim.Render(label), detail)
				}
				warn := func(label, detail string) {
					fmt.Fprintf(w, "  %s %s  %s\n", sYellow.Render("–"), sDim.Render(label), detail)
				}
				fail := func(label, detail string) {
					fmt.Fprintf(w, "  %s %s  %s\n", sRed.Render("✗"), sDim.Render(label), detail)
				}

				fmt.Fprintf(w, "  %s\n", sCyan.Render("System"))

				if _, err := exec.LookPath("git"); err != nil {
					fail("git           ", "not found")
					allOK = false
				} else {
					gitCmd := exec.Command("git", "--version")
					winproc.Harden(gitCmd)
					out, err := gitCmd.Output()
					if err != nil {
						fail("git           ", fmt.Sprintf("error (%v)", err))
						allOK = false
					} else {
						ok("git           ", strings.TrimSpace(string(out)))
					}
				}

				if ghPath, err := exec.LookPath("gh"); err != nil {
					warn("gh            ", "not found "+sDim.Render("(optional, needed for PR/CI)"))
				} else {
					ghCmd := exec.Command(ghPath, "api", "--help")
					winproc.Harden(ghCmd)
					out, err := ghCmd.Output()
					if err != nil {
						// The probe itself could not run (a wrapper or stub that
						// does not answer --help, a locked binary). That is not
						// evidence of missing --slurp support, so it must not be
						// reported as a failed check: doctor would then fail on a
						// healthy machine.
						ok("gh            ", fmt.Sprintf("%s (could not verify api --slurp support)", ghPath))
					} else if !strings.Contains(string(out), "--slurp") {
						fail("gh            ", fmt.Sprintf("%s: missing required gh api --slurp support", ghPath))
						allOK = false
					} else {
						ok("gh            ", ghPath+" (api --slurp supported)")
					}
				}

				if _, err := exec.LookPath("az"); err != nil {
					warn("az            ", "not found "+sDim.Render("(optional, needed for Azure DevOps PR/CI)"))
				} else {
					ok("az            ", "ok")
				}

				if _, err := exec.LookPath("origin"); err != nil {
					warn("origin        ", "not found "+sDim.Render("(optional, needed for Cursor Origin PR/CI)"))
				} else {
					ok("origin        ", "ok")
				}

				p, err := paths.New()
				if err != nil {
					fail("data directory", fmt.Sprintf("error resolving paths (%v)", err))
					allOK = false
				} else if _, err := os.Stat(p.Root()); os.IsNotExist(err) {
					fail("data directory", fmt.Sprintf("not found (%s)", p.Root()))
					allOK = false
				} else {
					ok("data directory", p.Root())
				}

				if p != nil {
					if _, err := os.Stat(p.DB()); os.IsNotExist(err) {
						warn("database      ", "not found "+sDim.Render("(will be created on first use)"))
					} else {
						d, err := db.Open(p.DB())
						if err != nil {
							fail("database      ", fmt.Sprintf("error (%v)", err))
							allOK = false
						} else {
							d.Close()
							ok("database      ", "ok")
						}
					}
				}

				if p != nil {
					alive, _ := daemon.IsRunning(p)
					if alive {
						// A daemon holding pushes for a restart must not look idle.
						if status, err := daemon.RestartStatus(p); err == nil && status.Pending {
							warn("daemon        ", "running; "+daemon.DescribePendingRestart(status))
						} else {
							ok("daemon        ", "running")
						}
					} else {
						warn("daemon        ", "stopped")
					}
				}

				agents := doctorAgentChecks()
				fmt.Fprintln(w)
				fmt.Fprintf(w, "  %s\n", sCyan.Render("Agents"))
				for _, a := range agents {
					label := fmt.Sprintf("%-14s", a.name)
					var found, missing []string
					for _, bin := range a.binaries {
						if path, err := exec.LookPath(bin); err != nil {
							missing = append(missing, bin)
						} else {
							found = append(found, path)
						}
					}
					switch {
					case len(missing) == 0:
						ok(label, strings.Join(found, ", "))
					case len(a.binaries) > 1:
						warn(label, "not found ("+strings.Join(missing, ", ")+")")
					default:
						warn(label, "not found")
					}
				}

				if p == nil {
					fail("gate validation", "unavailable: data directory could not be resolved")
					allOK = false
				} else {
					globalCfg, err := config.LoadGlobal(p.ConfigFile())
					if err != nil {
						fail("gate validation", fmt.Sprintf("unavailable: load config (%v)", err))
						allOK = false
					} else {
						if !doctorForgeProfiles(cmd.Context(), w, globalCfg.ForgeProfiles, ok, fail) {
							allOK = false
						}
						if !doctorProviderPlugins(w, globalCfg.ProviderPlugins, exec.LookPath, ok, fail) {
							allOK = false
						}
						cfg := config.Merge(globalCfg, &config.RepoConfig{})
						if err := cfg.ResolveAgent(cmd.Context(), exec.LookPath); err != nil {
							fail("gate validation", err.Error())
							allOK = false
						} else {
							ok("gate validation", fmt.Sprintf("%s is runnable", cfg.Agent))
						}
					}
				}

				if !allOK {
					fmt.Fprintln(w)
					fmt.Fprintf(w, "  %s\n", sRed.Render("some checks failed"))
					return "error", nil
				}

				return "success", nil
			})
		},
	}
}

func doctorForgeProfiles(
	ctx context.Context,
	w io.Writer,
	profiles config.ForgeProfiles,
	ok func(string, string),
	fail func(string, string),
) bool {
	if len(profiles) == 0 {
		return true
	}
	fmt.Fprintln(w)
	fmt.Fprintf(w, "  %s\n", sCyan.Render("Forge profiles"))
	hosts := make([]string, 0, len(profiles))
	for host := range profiles {
		hosts = append(hosts, host)
	}
	sort.Strings(hosts)
	allOK := true
	for _, profileHost := range hosts {
		host, owner := config.SplitForgeProfileKey(profileHost)
		if owner == "" {
			owner = "no-mistakes"
		}
		remote := "git@" + host + ":" + owner + "/doctor.git"
		resolved, err := forgecontext.Resolve(ctx, config.ForgeProfiles{profileHost: profiles[profileHost]}, remote, "")
		label := fmt.Sprintf("%-14s", "forge "+profileHost)
		if err != nil {
			fail(label, err.Error())
			allOK = false
			continue
		}
		if resolved == nil {
			fail(label, "profile did not resolve")
			allOK = false
			continue
		}

		var name string
		var args []string
		switch resolved.Provider {
		case scm.ProviderGitHub:
			name = "gh"
			args = []string{"auth", "status", "--active", "--hostname", resolved.Host}
		case scm.ProviderGitLab:
			name = "glab"
			args = []string{"auth", "status", "--hostname", resolved.Host}
		default:
			fail(label, fmt.Sprintf("unsupported provider %s", resolved.Provider))
			allOK = false
			continue
		}
		if _, err := exec.LookPath(name); err != nil {
			fail(label, fmt.Sprintf("%s not found", name))
			allOK = false
			continue
		}
		check := exec.CommandContext(ctx, name, args...)
		check.Env = resolved.Environment.Apply(nil)
		shellenv.ConfigureShellCommand(check)
		if output, err := shellenv.CombinedOutputShellCommand(check); err != nil {
			detail := strings.TrimSpace(string(output))
			if detail == "" {
				detail = err.Error()
			}
			fail(label, fmt.Sprintf("authentication failed (%s)", detail))
			allOK = false
			continue
		}
		ok(label, fmt.Sprintf("%s authenticated for %s", resolved.Provider, resolved.Host))
	}
	return allOK
}

// doctorProviderPlugins reports each configured provider plugin and whether
// its command resolves. It deliberately does not run the plugin's handshake:
// doctor has no repository, and a plugin is free to check authentication per
// repository, so a synthetic handshake could fail for a correctly configured
// plugin. The PR step skips with a refused handshake's message and fails on
// a handshake that breaks the protocol.
func doctorProviderPlugins(
	w io.Writer,
	plugins config.ProviderPlugins,
	lookPath func(string) (string, error),
	ok func(string, string),
	fail func(string, string),
) bool {
	if len(plugins) == 0 {
		return true
	}
	fmt.Fprintln(w)
	fmt.Fprintf(w, "  %s\n", sCyan.Render("Provider plugins"))
	names := make([]string, 0, len(plugins))
	for name := range plugins {
		names = append(names, name)
	}
	sort.Strings(names)
	allOK := true
	for _, name := range names {
		plugin := plugins[name]
		label := fmt.Sprintf("%-14s", "plugin "+name)
		path, err := lookPath(plugin.Command)
		if err != nil {
			fail(label, fmt.Sprintf("command %q not found", plugin.Command))
			allOK = false
			continue
		}
		ok(label, fmt.Sprintf("%s %s", path, sDim.Render("(hosts: "+strings.Join(plugin.Hosts, ", ")+")")))
	}
	return allOK
}

func doctorAgentChecks() []doctorAgentCheck {
	agents := []doctorAgentCheck{
		{"claude", []string{"claude"}},
		{"codex", []string{"codex"}},
		{"grok", []string{"grok"}},
		{"rovodev", []string{"acli"}},
		{"opencode", []string{"opencode"}},
		{"pi", []string{"pi"}},
		{"copilot", []string{"copilot"}},
		{"antigravity", []string{"agy"}},
		{"acpx", []string{"acpx"}},
	}
	for _, alias := range types.ACPAliases() {
		agents = append(agents, doctorAgentCheck{
			name: string(alias.Name),
			binaries: []string{
				alias.DefaultCommandBinary(),
				"acpx",
			},
		})
	}
	return agents
}
