package cli

import (
	"context"
	"fmt"
	"io"
	"net/url"
	"strings"

	"github.com/kunchenguid/no-mistakes/internal/config"
	"github.com/kunchenguid/no-mistakes/internal/db"
	"github.com/kunchenguid/no-mistakes/internal/git"
	"github.com/kunchenguid/no-mistakes/internal/paths"
)

// offerGuestPRProfile prints the repository_overrides entry that keeps
// no-mistakes' own reporting out of pull requests to a parent repository that
// does not appear to use it (issue #1873).
//
// It is an offer: nothing is applied, and like the worktree_roots guidance it
// prints the entry instead of editing the hand-maintained global config. It is
// made only for a fork, only when the parent's default branch was read and has
// no .no-mistakes.yaml, and not once the operator has chosen how pull requests
// to that parent are published. Anything it cannot establish means no offer,
// never a failed init.
func offerGuestPRProfile(ctx context.Context, w io.Writer, p *paths.Paths, repo *db.Repo) {
	if strings.TrimSpace(repo.ForkURL) == "" || !parentLacksRepoConfig(ctx, repo) {
		return
	}
	key := overrideKeyForRemote(repo.UpstreamURL)
	if !config.SameRepositoryRemote(key, repo.UpstreamURL) {
		return
	}
	cfg, err := config.LoadGlobal(p.ConfigFile())
	if err != nil {
		return
	}
	if override, ok := cfg.RepositoryOverrideFor(repo.UpstreamURL); ok && override.SetsPRPublication() {
		return
	}

	const topLevel = "repository_overrides:"
	shape := config.InspectGlobalConfigMapping(p.ConfigFile(), "repository_overrides")
	indent := "  "
	if shape.AppendableBlock && shape.EntryIndent > 0 {
		indent = strings.Repeat(" ", shape.EntryIndent)
	}
	configured := false
	for _, entry := range shape.Entries {
		if config.SameRepositoryRemote(entry.Key, repo.UpstreamURL) {
			key, configured = entry.Key, true
		}
	}

	say := func(line string) { fmt.Fprintf(w, "  %s\n", sDim.Render(line)) }
	show := func(line string) { fmt.Fprintf(w, "  %s\n", sBold.Render(line)) }
	fmt.Fprintln(w)
	say("The parent repository has no .no-mistakes.yaml, so its maintainers may not use no-mistakes.")
	say("Optional: publish shorter PRs there, without the Intent section, test evidence or pipeline report.")
	switch {
	case configured:
		say("Merge these settings into the existing entry in " + p.ConfigFile() + ":")
	case !shape.Present:
		say("To opt in, add this to " + p.ConfigFile() + ":")
		show(topLevel)
	case shape.AppendableBlock:
		say("To opt in, add this under the existing " + topLevel + " in " + p.ConfigFile() + ":")
	case len(shape.Entries) == 0 && shape.Line != "":
		say("To opt in, replace this line in " + p.ConfigFile() + ":")
		show(shape.Line)
		say("with:")
		show(topLevel)
	default:
		say("To opt in, rewrite " + topLevel + " in " + p.ConfigFile() + " as an indented block and add this entry to it:")
	}
	for _, line := range guestPRProfile(key) {
		show(indent + line)
	}
}

// guestPRProfile is the override entry for key, indented relative to it.
func guestPRProfile(key string) []string {
	return []string{
		key + ":",
		"  pr:",
		"    update_text: keep",
		"    appendix: minimal",
		"    warn_missing_closes: true",
		"  intent:",
		"    publish_intent: false",
	}
}

// overrideKeyForRemote spells remote as a config key. The recorded URL keeps a
// "redacted" username in place of an HTTP credential, which is only noise here:
// matching ignores userinfo.
func overrideKeyForRemote(remote string) string {
	remote = strings.TrimSpace(remote)
	parsed, err := url.Parse(remote)
	if err != nil || parsed.User == nil || (parsed.Scheme != "https" && parsed.Scheme != "http") {
		return remote
	}
	parsed.User = nil
	return parsed.String()
}

// parentLacksRepoConfig reports positive proof that the parent's default
// branch, as last fetched into this clone, has no .no-mistakes.yaml. A missing
// or unreadable tracking ref proves nothing.
func parentLacksRepoConfig(ctx context.Context, repo *db.Repo) bool {
	ref := "refs/remotes/origin/" + repo.DefaultBranch
	entry, err := git.Run(ctx, repo.WorkingPath, "ls-tree", ref, "--", ".no-mistakes.yaml")
	return err == nil && strings.TrimSpace(entry) == ""
}
