package steps

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/kunchenguid/no-mistakes/internal/agent"
	"github.com/kunchenguid/no-mistakes/internal/pipeline"
	"github.com/kunchenguid/no-mistakes/internal/types"
)

// prTitleCheckTimeout bounds one run of pr.title_check. A title linter
// answers in seconds; a command still running after this is treated as a
// rejection so a hung checker cannot hold the PR step open.
const prTitleCheckTimeout = 2 * time.Minute

const prTitleCheckLabel = "pr.title_check"

func prTitleCheckCommand(sctx *pipeline.StepContext) string {
	if sctx == nil || sctx.Config == nil {
		return ""
	}
	return strings.TrimSpace(sctx.Config.PR.TitleCheck)
}

// enforcePRTitleCheck runs the trusted pr.title_check command against the
// exact title about to be published and returns the title to publish.
//
// A title the agent drafted is redrafted, title only, with the command's
// output as feedback, at most pr.title_check_attempts times. A title the
// caller supplied with --pr-title is never rewritten: a rejection fails the
// step. Either way a title that still fails is never published, and the check
// runs before anything is written to the forge, so a failure leaves no PR
// created or updated. It touches only the PR title, never commits.
func (s *PRStep) enforcePRTitleCheck(sctx *pipeline.StepContext, title string, supplied bool, branch, baseBranch, baseSHA string) (string, error) {
	command := prTitleCheckCommand(sctx)
	if command == "" || title == "" {
		return title, nil
	}
	title = redactPRTitle(sctx, title)
	output, passed, err := s.runPRTitleCheck(sctx, command, title)
	if err != nil {
		return "", err
	}
	if passed {
		sctx.Log("PR title passed pr.title_check")
		return title, nil
	}
	if supplied {
		return "", fmt.Errorf("supplied PR title %q failed pr.title_check and is never rewritten; pass a title the check accepts:\n%s", title, output)
	}
	attempts := sctx.Config.PR.TitleCheckAttempts
	for attempt := 1; attempt <= attempts; attempt++ {
		sctx.Log(fmt.Sprintf("PR title %q failed pr.title_check; redrafting the title (attempt %d of %d)", title, attempt, attempts))
		redrafted, err := s.redraftPRTitle(sctx, branch, baseBranch, baseSHA, title, output)
		if err != nil {
			return "", fmt.Errorf("redraft PR title rejected by pr.title_check: %w; refusing to publish %q:\n%s", err, title, output)
		}
		title = redactPRTitle(sctx, redrafted)
		output, passed, err = s.runPRTitleCheck(sctx, command, title)
		if err != nil {
			return "", err
		}
		if passed {
			sctx.Log(fmt.Sprintf("redrafted PR title %q passed pr.title_check", title))
			return title, nil
		}
	}
	return "", fmt.Errorf("PR title %q still fails pr.title_check after %d redraft(s); refusing to publish:\n%s", title, attempts, output)
}

func redactPRTitle(sctx *pipeline.StepContext, title string) string {
	return redactPRContent(prContent{Title: title}, resolvedProviderForBody(sctx), sctx.WorkDir, publicationNMHome()).Title
}

// runPRTitleCheck runs command in the run worktree with title on stdin. It
// reports whether the command accepted the title and a bounded copy of its
// output; the complete output is kept in the step log. Only the step's own
// cancellation is an error: a non-zero exit, a command that cannot start, and
// a timeout are all rejections.
func (s *PRStep) runPRTitleCheck(sctx *pipeline.StepContext, command, title string) (string, bool, error) {
	timeout := prTitleCheckTimeout
	if s.titleCheckTimeout > 0 {
		timeout = s.titleCheckTimeout
	}
	ctx, cancel := context.WithTimeout(sctx.Ctx, timeout)
	defer cancel()
	sctx.Log(fmt.Sprintf("checking PR title with pr.title_check: %s", command))
	output, exitCode, runErr := runStepShellCommandWithInput(sctx, ctx, command, title+"\n")
	if parentErr := sctx.Ctx.Err(); parentErr != nil {
		return "", false, fmt.Errorf("pr.title_check interrupted: %w", parentErr)
	}
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		output = strings.TrimRight(output, "\n") + fmt.Sprintf("\n(pr.title_check did not finish within %s)", timeout)
	case runErr != nil:
		output = strings.TrimRight(output, "\n") + "\n" + runErr.Error()
	case exitCode == 0:
		return "", true, nil
	default:
		output = strings.TrimRight(output, "\n") + fmt.Sprintf("\n(pr.title_check exited with status %d)", exitCode)
	}
	summary := strings.TrimSpace(logCommandOutput(sctx, strings.TrimSpace(output), prTitleCheckLabel, types.StepPR))
	return summary, false, nil
}

// redraftPRTitle asks the agent for a replacement title only. The body and
// any public Intent brief were already composed from the first draft and stay
// as they are, so the schema carries the title alone.
func (s *PRStep) redraftPRTitle(sctx *pipeline.StepContext, branch, baseBranch, baseSHA, rejected, feedback string) (string, error) {
	titleRules := prTitlePromptRules(sctx)
	if scope := prTitleScopeRules(sctx); scope != "" {
		titleRules += "\n" + scope
	}
	formatNote := ""
	if sctx.Config != nil && sctx.Config.PR.TitleFormat != "" {
		formatNote = "\n- The rejected title is shown as published, after the repository's title format was applied. Return only the bare title component; the format is applied again after drafting."
	}
	prompt := fmt.Sprintf(`The repository's PR title check rejected the pull request title below. Draft a replacement title only.

Context:
- branch: %s
- base commit: %s
- target commit: %s
- PR base branch: %s

Rejected title:
%s

Title check output:
%s

Rules:
- Return only the title in the structured title field.
- Fix exactly what the title check output reports, and keep the rejected title's meaning.
%s%s
- Do not change any file, commit, or branch.
- Do not invent behavior.%s`, branch, baseSHA, sctx.Run.HeadSHA, baseBranch, rejected, feedback, titleRules, formatNote, executionContextPromptSection(sctx.WorkDir))
	prompt += agent.MemoryFilesRule
	result, err := sctx.RunAgentContext(sctx.Ctx, agent.RunOpts{
		Purpose:    "pr-draft",
		Prompt:     prompt,
		CWD:        sctx.WorkDir,
		JSONSchema: prTitleSchema,
		OnChunk:    sctx.LogChunk,
	})
	if err != nil {
		return "", err
	}
	var content prContent
	if result == nil || json.Unmarshal(result.Output, &content) != nil || strings.TrimSpace(content.Title) == "" {
		return "", fmt.Errorf("agent returned no valid PR title")
	}
	return renderPRTitle(sctx, strings.TrimSpace(content.Title))
}
