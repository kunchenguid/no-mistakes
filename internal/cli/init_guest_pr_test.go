package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kunchenguid/no-mistakes/internal/config"
	"github.com/kunchenguid/no-mistakes/internal/db"
	"github.com/kunchenguid/no-mistakes/internal/paths"
)

const guestParentURL = "https://github.com/parent/widget.git"

// guestForkRepo is a fork registration whose clone has fetched a parent default
// branch holding the named files.
func guestForkRepo(t *testing.T, files ...string) *db.Repo {
	t.Helper()
	dir := t.TempDir()
	cliGit(t, dir, "init", "-b", "main")
	cliGit(t, dir, "config", "user.name", "Test")
	cliGit(t, dir, "config", "user.email", "test@example.com")
	for _, name := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("{}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		cliGit(t, dir, "add", name)
	}
	cliGit(t, dir, "commit", "--allow-empty", "-m", "base")
	cliGit(t, dir, "update-ref", "refs/remotes/origin/main", "HEAD")
	return &db.Repo{WorkingPath: dir, UpstreamURL: guestParentURL, ForkURL: "https://github.com/me/widget.git", DefaultBranch: "main"}
}

func guestOffer(t *testing.T, repo *db.Repo, configYAML string) string {
	t.Helper()
	p := paths.WithRoot(t.TempDir())
	if configYAML != "" {
		if err := os.WriteFile(p.ConfigFile(), []byte(configYAML), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var out bytes.Buffer
	offerGuestPRProfile(context.Background(), &out, p, repo)
	after, err := os.ReadFile(p.ConfigFile())
	if string(after) != configYAML || (configYAML == "" && !os.IsNotExist(err)) {
		t.Fatalf("the offer touched the global config: %q (%v)", after, err)
	}
	return ansiEscape.ReplaceAllString(out.String(), "")
}

// printedYAML is what an operator would paste: every line from the first one
// reading start, without the display margin.
func printedYAML(t *testing.T, offer, start string) string {
	t.Helper()
	var block []string
	for _, raw := range strings.Split(offer, "\n") {
		line := strings.TrimPrefix(raw, "  ")
		if len(block) > 0 || strings.TrimSpace(line) == start {
			block = append(block, line)
		}
	}
	if len(block) == 0 {
		t.Fatalf("offer never printed %q:\n%s", start, offer)
	}
	return strings.Join(block, "\n")
}

// Following the offer literally has to produce a config that loads, selects the
// whole profile for the parent, and keeps what was there.
func TestGuestPRProfileOfferIsPasteable(t *testing.T) {
	const topLevel = "repository_overrides:"
	const entry = guestParentURL + ":"
	other := "https://github.com/acme/other"
	for _, tc := range []struct {
		name, before, start string
		merge               func(pasted string) string
		keepsOther          bool
	}{
		{name: "no config file", start: topLevel, merge: func(s string) string { return s }},
		{name: "unrelated config", before: "agent: claude\n", start: topLevel, merge: func(s string) string { return "agent: claude\n" + s }},
		{name: "existing block, four-space indent", before: topLevel + "\n    " + other + ":\n        pr:\n            appendix: collapsed\n", start: entry,
			merge: func(s string) string {
				return topLevel + "\n    " + other + ":\n        pr:\n            appendix: collapsed\n" + s
			}, keepsOther: true},
		{name: "empty flow map", before: topLevel + " {}\n", start: topLevel, merge: func(s string) string { return s }},
		{name: "key without a value", before: topLevel + "\n", start: "with:", merge: func(s string) string { return strings.TrimPrefix(s, "with:\n") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			offer := guestOffer(t, guestForkRepo(t), tc.before)
			merged := tc.merge(printedYAML(t, offer, tc.start))
			cfg, err := config.LoadGlobalFromBytes([]byte(merged))
			if err != nil {
				t.Fatalf("following the offer does not load: %v\n%s", err, merged)
			}
			pr := config.MergeForRemote(cfg, &config.RepoConfig{}, "git@github.com:parent/widget.git").PR
			override, _ := cfg.RepositoryOverrideFor(guestParentURL)
			if !pr.KeepsUpdateText() || pr.AppendixMode() != config.PRAppendixMinimal ||
				cfg.PublishesIntentFor(guestParentURL) || !override.PR.WarnMissingCloses {
				t.Fatalf("pasted profile is incomplete: %+v\n%s", override, merged)
			}
			if got, _ := cfg.RepositoryOverrideFor(other); tc.keepsOther && got.PR.Appendix != config.PRAppendixCollapsed {
				t.Fatalf("existing entry was lost:\n%s", merged)
			}
		})
	}
}

func TestGuestPRProfileOfferNamesAnExistingEntry(t *testing.T) {
	const spelled = "git@github.com:Parent/widget"
	offer := guestOffer(t, guestForkRepo(t), "repository_overrides:\n  "+spelled+":\n    pr:\n      title_format: '{{.Title}}'\n")
	if !strings.Contains(offer, "Merge these settings into the existing entry") || !containsYAMLLine(offer, spelled+":") {
		t.Fatalf("offer does not name the entry to extend:\n%s", offer)
	}
	if containsYAMLLine(offer, guestParentURL+":") {
		t.Fatalf("offer adds a second key for one repository, which does not load:\n%s", offer)
	}
}

func TestGuestPRProfileOfferNeverPrintsACredential(t *testing.T) {
	repo := guestForkRepo(t)
	repo.UpstreamURL = "https://redacted@github.com/parent/widget.git"
	if offer := guestOffer(t, repo, ""); !containsYAMLLine(offer, guestParentURL+":") {
		t.Fatalf("offer does not spell a clean key:\n%s", offer)
	}
}

func TestGuestPRProfileIsNotOffered(t *testing.T) {
	entry := func(body string) string {
		return "repository_overrides:\n  " + guestParentURL + ":\n    " + body + "\n"
	}
	for _, tc := range []struct {
		name, config string
		files        []string
		change       func(*db.Repo)
	}{
		{name: "not a fork", change: func(r *db.Repo) { r.ForkURL = "" }},
		{name: "parent has a config", files: []string{".no-mistakes.yaml"}},
		{name: "parent branch never fetched", change: func(r *db.Repo) { r.DefaultBranch = "trunk" }},
		{name: "appendix chosen", config: entry("pr: {appendix: full}")},
		{name: "declined with the default", config: entry("pr: {update_text: regenerate}")},
		{name: "intent chosen", config: entry("intent: {publish_intent: false}")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := guestForkRepo(t, tc.files...)
			if tc.change != nil {
				tc.change(repo)
			}
			if offer := guestOffer(t, repo, tc.config); offer != "" {
				t.Fatalf("unexpected offer:\n%s", offer)
			}
		})
	}
}

// The offer is wired into the real command: a fork registration prints it, and
// the same parent stops producing it once it publishes a .no-mistakes.yaml.
func TestInitOffersGuestPRProfileForAForkOfAPlainParent(t *testing.T) {
	repoDir := setupTestRepo(t)
	run(t, repoDir, "git", "branch", "-M", "main")
	run(t, repoDir, "git", "push", "origin", "main")
	parentDir := strings.TrimSpace(cliGit(t, repoDir, "remote", "get-url", "origin"))
	run(t, parentDir, "git", "symbolic-ref", "HEAD", "refs/heads/main")
	run(t, repoDir, "git", "remote", "set-url", "origin", guestParentURL)
	run(t, repoDir, "git", "config", "url."+parentDir+".insteadOf", guestParentURL)

	out, err := executeCmd("init", "--skip-user-skill", "--fork-url", "https://github.com/me/widget.git")
	if err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	if !containsYAMLLine(out, guestParentURL+":") || !containsYAMLLine(out, "update_text: keep") {
		t.Fatalf("init did not offer the guest profile:\n%s", out)
	}

	if err := os.WriteFile(filepath.Join(repoDir, ".no-mistakes.yaml"), []byte("no_ci: true\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run(t, repoDir, "git", "add", ".no-mistakes.yaml")
	run(t, repoDir, "git", "commit", "-m", "adopt no-mistakes")
	run(t, repoDir, "git", "push", "origin", "main")
	out, err = executeCmd("init", "--skip-user-skill")
	if err != nil {
		t.Fatalf("refresh init: %v\n%s", err, out)
	}
	if strings.Contains(out, "update_text: keep") {
		t.Fatalf("offer survived the parent adopting no-mistakes:\n%s", out)
	}
}
