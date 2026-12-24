package steps

import (
	"encoding/json"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"

	"github.com/kunchenguid/no-mistakes/internal/db"
	"github.com/kunchenguid/no-mistakes/internal/evidence"
	"github.com/kunchenguid/no-mistakes/internal/paths"
	"github.com/kunchenguid/no-mistakes/internal/pipeline"
	"github.com/kunchenguid/no-mistakes/internal/reviewqa"
	"github.com/kunchenguid/no-mistakes/internal/safepath"
)

// evidenceLinks describes a published evidence commit well enough to turn a
// local artifact path into a stable PR link.
type evidenceLinks struct {
	// blobBase and rawBase are the provider URL prefixes for the evidence
	// COMMIT, not the branch: a later run may overwrite the same paths at the
	// branch tip, and an old PR must keep showing the bytes it was reviewed
	// against.
	blobBase string
	rawBase  string
	// root is the local directory the artifacts were published from.
	root string
	// dir is the run's directory inside the evidence branch, "" at root.
	dir string
	// files is the set of published paths relative to root (slash separated).
	files map[string]bool
	// withheld means the operator keeps evidence on this machine, so the PR
	// body leaves it out. A nil *evidenceLinks instead means there is no
	// published copy, and the body cites the local file.
	withheld   bool
	fileInHead func(string) bool
}

// evidencePublishDisabledReason is what the step log gives for every surface
// the opt-out skips, so a skip is not read as a failed publication.
const evidencePublishDisabledReason = "global test.evidence.publish is false"

func (e *evidenceLinks) isWithheld() bool {
	return e != nil && e.withheld
}

// publishRunEvidence copies this run's evidence directory onto the repository's
// orphan evidence branch and returns the links the PR body should use. It
// returns nil whenever evidence is not opted in, there is nothing to publish,
// or publication failed. The renderer then omits evidence-branch links that
// would not resolve; it may still use an uploaded media attachment, otherwise
// the artifact keeps its local-path rendering. When the operator's global
// test.evidence.publish is false it publishes nothing and returns withheld
// links.
func publishRunEvidence(sctx *pipeline.StepContext) *evidenceLinks {
	if sctx != nil && sctx.Config != nil && sctx.Config.Test.Evidence.PublishDisabled {
		target := ""
		if sctx.Config.Test.Evidence.StoreInRepo {
			target = " to " + sctx.Config.Test.Evidence.Branch
		}
		sctx.Log(fmt.Sprintf("test evidence not published%s: %s; files stay in %s and the pull request body leaves them out", target, evidencePublishDisabledReason, testEvidenceDir(sctx)))
		return &evidenceLinks{
			withheld: true,
			fileInHead: func(rel string) bool {
				if rel == "" || sctx.Run == nil || sctx.WorkDir == "" || !isHexObjectID(sctx.Run.HeadSHA) {
					return false
				}
				kind, err := stepGitRun(sctx, "cat-file", "-t", sctx.Run.HeadSHA+":"+rel)
				return err == nil && kind == "blob"
			},
		}
	}
	if sctx == nil || sctx.Config == nil || sctx.Repo == nil || sctx.Run == nil || !sctx.Config.Test.Evidence.StoreInRepo {
		return nil
	}
	sourceDir := testEvidenceDir(sctx)
	if sourceDir == "" {
		return nil
	}
	branch := strings.TrimPrefix(sctx.Run.Branch, "refs/heads/")
	segments := evidenceBranchSlug(branch)
	if len(segments) == 0 {
		segments = []string{sctx.Run.ID}
	}
	// Links are built from the registered repository URL, never from the push
	// URL: the latter can carry an embedded credential, and a PR body must
	// never publish one. Without a link base there is nothing to gain from
	// publishing, so the branch is not pushed at all rather than pushed and
	// never referenced. Only GitHub blob/raw URLs are derivable today.
	linkURL := sctx.Repo.UpstreamURL
	if forkURL := strings.TrimSpace(sctx.Repo.ForkURL); forkURL != "" {
		linkURL = forkURL
	}
	repoPath := githubRepoPath(linkURL)
	if repoPath == "" {
		sctx.Log("test evidence not published: this provider has no derivable file links, linking local paths instead")
		return nil
	}

	message, err := sctx.Config.Test.Evidence.RenderCommitMessage(branch, sctx.Run.ID)
	if err != nil {
		sctx.Log(fmt.Sprintf("test evidence not published, linking local paths instead: %v", err))
		return nil
	}
	result, err := evidence.Publish(sctx.Ctx, evidence.Request{
		RepoDir:       sctx.WorkDir,
		RunWorktree:   sctx.WorkDir,
		WorktreesRoot: nmWorktreesRoot(),
		PushURL:       resolvePushURL(sctx),
		Branch:        sctx.Config.Test.Evidence.Branch,
		Dir:           sctx.Config.Test.Evidence.Dir,
		Segments:      segments,
		SourceDir:     sourceDir,
		// The review conversation lives in this same directory but is NOT test
		// evidence and must never be published: the operator's questions and
		// answers would land on the orphan branch verbatim and permanently,
		// with none of the bounding or home-path redaction the deliberate
		// PR-body rendering applies. The name comes from the package that owns
		// the location, so the two cannot drift.
		ExcludeDirs:       []string{reviewqa.DirName},
		Message:           message,
		ForbiddenBranches: []string{branch, sctx.Repo.DefaultBranch},
	})
	if err != nil {
		sctx.Log(fmt.Sprintf("test evidence not published, linking local paths instead: %v", err))
		return nil
	}
	if result == nil || result.CommitSHA == "" {
		return nil
	}
	sctx.Log(fmt.Sprintf("published %d test evidence file(s) to %s (%s)", len(result.Files), result.Branch, result.CommitSHA))

	links := &evidenceLinks{root: sourceDir, dir: result.Dir, files: map[string]bool{}}
	for _, file := range result.Files {
		links.files[file] = true
	}
	links.blobBase = "https://github.com/" + repoPath + "/blob/" + url.PathEscape(result.CommitSHA) + "/"
	links.rawBase = "https://raw.githubusercontent.com/" + repoPath + "/" + url.PathEscape(result.CommitSHA) + "/"
	return links
}

// target returns the PR link for an artifact path published by this run, or ""
// when the path is not one of them. raw selects the rendering host used for
// images and videos so they display inline instead of as a page link.
func (e *evidenceLinks) target(artifactPath string, raw bool) string {
	if e == nil || e.blobBase == "" || artifactPath == "" {
		return ""
	}
	rel, ok := artifactPathRelativeToRoot(artifactPath, e.root)
	if !ok {
		return ""
	}
	slashed := filepath.ToSlash(rel)
	if !e.files[slashed] {
		return ""
	}
	base := e.blobBase
	if raw {
		base = e.rawBase
	}
	return base + joinURLPath(e.dir, slashed)
}

// redactStepEvidence rewrites the run's evidence directory in the stored step
// text a PR body quotes: findings, tested commands, scenarios, artifacts, and
// errors. It edits the caller's copies before rendering, because the Testing
// and Pipeline sections both cap scenario cells, and a path cut inside the
// directory would no longer match.
func redactStepEvidence(steps []*db.StepResult, rounds map[string][]*db.StepRound, evidenceDir string) {
	redactFindings := func(text **string) {
		if *text != nil {
			redacted := redactEvidenceFindings(**text, evidenceDir)
			*text = &redacted
		}
	}
	for _, sr := range steps {
		redactFindings(&sr.FindingsJSON)
		if sr.Error != nil {
			redacted := safepath.RedactEvidence(*sr.Error, evidenceDir)
			sr.Error = &redacted
		}
		for _, round := range rounds[sr.ID] {
			redactFindings(&round.FindingsJSON)
		}
	}
}

func redactEvidenceFindings(raw, evidenceDir string) string {
	if !json.Valid([]byte(raw)) {
		return safepath.RedactEvidence(raw, evidenceDir)
	}
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.UseNumber()
	var out strings.Builder
	last := 0
	for {
		start := int(dec.InputOffset())
		token, err := dec.Token()
		if err != nil {
			break
		}
		value, ok := token.(string)
		if !ok || !strings.ContainsAny(value, `/\`) {
			continue
		}
		end := int(dec.InputOffset())
		if strings.HasPrefix(strings.TrimLeft(raw[end:], " \t\r\n"), ":") {
			continue
		}
		if redacted := safepath.RedactEvidence(value, evidenceDir); redacted != value {
			quote := start + strings.IndexByte(raw[start:end], '"')
			out.WriteString(raw[last:quote])
			encoded, _ := json.Marshal(redacted)
			out.Write(encoded)
			last = end
		}
	}
	if last == 0 {
		return raw
	}
	out.WriteString(raw[last:])
	return out.String()
}

func joinURLPath(dir, rel string) string {
	joined := strings.TrimPrefix(rel, "/")
	if dir != "" {
		joined = strings.TrimSuffix(dir, "/") + "/" + joined
	}
	segments := strings.Split(joined, "/")
	for i, segment := range segments {
		segments[i] = url.PathEscape(segment)
	}
	return strings.Join(segments, "/")
}

// nmWorktreesRoot is the NM_HOME worktrees root published text is redacted
// against. Without a resolvable NM_HOME only the run's own worktree is
// rewritten.
func nmWorktreesRoot() string {
	if p, err := paths.New(); err == nil {
		return p.WorktreesDir()
	}
	return ""
}
