package cli

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	toon "github.com/toon-format/toon-go"

	"github.com/kunchenguid/no-mistakes/internal/agentcfg"
	"github.com/kunchenguid/no-mistakes/internal/branchsync"
	"github.com/kunchenguid/no-mistakes/internal/callerrestrictions"
	"github.com/kunchenguid/no-mistakes/internal/cimonitor"
	"github.com/kunchenguid/no-mistakes/internal/closingissues"
	"github.com/kunchenguid/no-mistakes/internal/config"
	"github.com/kunchenguid/no-mistakes/internal/daemon"
	"github.com/kunchenguid/no-mistakes/internal/db"
	"github.com/kunchenguid/no-mistakes/internal/gate"
	"github.com/kunchenguid/no-mistakes/internal/git"
	"github.com/kunchenguid/no-mistakes/internal/integration"
	"github.com/kunchenguid/no-mistakes/internal/ipc"
	"github.com/kunchenguid/no-mistakes/internal/paths"
	"github.com/kunchenguid/no-mistakes/internal/pipeline"
	"github.com/kunchenguid/no-mistakes/internal/pipeline/steps"
	"github.com/kunchenguid/no-mistakes/internal/runenv"
	"github.com/kunchenguid/no-mistakes/internal/telemetry"
	"github.com/kunchenguid/no-mistakes/internal/types"
	"github.com/kunchenguid/no-mistakes/internal/verificationplan"
	"github.com/spf13/cobra"
)

// triggerWaitTimeout bounds how long we wait for the daemon to register a run
// after pushing to the gate before falling back to a rerun.
const triggerWaitTimeout = 5 * time.Second

// abortStateWaitTimeout bounds the post-cancel wait for the executor to
// persist its terminal state before AXI renders refreshed custody guidance.
// It is a variable only so regression tests can shorten the bounded wait;
// production always uses the default.
var abortStateWaitTimeout = 10 * time.Second

// defaultAxiWait is the hold cap for axi run/respond. It sits under a typical
// 10-minute agent tool budget so the command returns with a reattach error
// instead of hanging until the harness kills it.
const defaultAxiWait = 8 * time.Minute

func bindAxiWaitFlag(cmd *cobra.Command, wait *time.Duration) {
	cmd.Flags().DurationVar(wait, "wait", defaultAxiWait, "maximum time to block driving this run before returning so the caller can reattach")
}

func boundAxiWait(ctx context.Context, wait time.Duration) (context.Context, context.CancelFunc, error) {
	if err := validateAxiWait(wait); err != nil {
		return nil, nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, wait)
	return ctx, cancel, nil
}

func validateAxiWait(wait time.Duration) error {
	if wait <= 0 {
		return fmt.Errorf("--wait must be a positive duration")
	}
	return nil
}

func isAxiWaitElapsed(parent, drive context.Context, err error) bool {
	if err == nil || parent.Err() != nil || !errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	return deadlinePassed(drive)
}

// emitAxiWaitElapsed reports a bounded hold ending without an outcome. Lead
// fields open the document, so a call that recorded something first (a respond
// echoing its dispositions, an answer echoing its own) still reports it.
func emitAxiWaitElapsed(cmd *cobra.Command, wait time.Duration, reattach string, lead ...toon.Field) error {
	return emitAxiWaitElapsedForRun(cmd, wait, "", reattach, lead...)
}

// emitAxiWaitElapsedForRun is emitAxiWaitElapsed for a call that selected its
// run by id: status carries --run, and a reattach command without a --run form
// is named as one that must run in the clone of that run.
func emitAxiWaitElapsedForRun(cmd *cobra.Command, wait time.Duration, runID, reattach string, lead ...toon.Field) error {
	if wait != defaultAxiWait {
		reattach += " --wait " + wait.String()
	}
	reattachLine := fmt.Sprintf("Re-run `%s` to reattach for another %s", reattach, wait)
	if runID != "" && !strings.Contains(reattach, "--run") {
		reattachLine = fmt.Sprintf("Re-run `%s` in the clone of run %s to reattach for another %s", reattach, runID, wait)
	}
	fields := append([]toon.Field{}, lead...)
	fields = append(fields,
		toon.Field{Key: "error", Value: fmt.Sprintf("wait of %s elapsed while driving the run", wait)},
		toon.Field{Key: "help", Value: []string{
			"This bounded hold ended; it is not a pipeline failure and does not mean the daemon is dead.",
			"Run `no-mistakes axi status" + runFlag(runID) + "` to inspect progress",
			reattachLine,
		}},
	)
	emitDoc(cmd, fields...)
	return &exitError{code: 1}
}

// terminalStatus reports whether a run has reached a final state.
func terminalStatus(status string) bool {
	return types.RunStatus(status).Terminal()
}

// outcomeFor maps a terminal run status onto an agent-facing outcome word.
func outcomeFor(status string) string {
	switch types.RunStatus(status) {
	case types.RunCompleted:
		return "passed"
	case types.RunChecksPassed:
		// The run reached its validation verdict and stopped observing the PR,
		// so this is the same word the still-monitoring acknowledgement uses:
		// checks passed, the PR is ready for a human to merge. It stays
		// checks-passed for good, because the merge is never observed here.
		return "checks-passed"
	case types.RunFailed:
		return "failed"
	case types.RunCancelled:
		return "cancelled"
	case types.RunHandedOff:
		return "handed-off"
	case types.RunCIMonitorInterrupted:
		return "ci-monitor-interrupted"
	default:
		return status
	}
}

// outcomeForRun qualifies successful terminal runs whose external checks were overridden
// or whose publication/verification automatically skipped. Explicit per-run
// skips carry no automatic cause and retain their existing outcome.
func outcomeForRun(rv runView) string {
	return qualifyOutcome(outcomeFor(rv.Status), rv)
}

func qualifyOutcome(word string, rv runView) string {
	if (word == "passed" || word == "checks-passed") && (rv.CIOverrideReason != "" || rv.TestOverrideReason != "") {
		return "passed-with-override"
	}
	if word == "passed" && len(rv.automaticSkips()) > 0 {
		return "passed-with-skips"
	}
	return word
}

func newAxiRunCmd() *cobra.Command {
	var autoYes bool
	var skipValue, skipReason string
	var intent, intentFile string
	var launchNonce string
	var validationGeneration string
	var baseBranch string
	var noPublishIntent bool
	var model, effort string
	var wait time.Duration
	var closesIssues []string
	var prTitle, prBodyFile string

	cmd := &cobra.Command{
		Use:   "run",
		Short: "Validate your code changes, blocking until a decision point or the outcome",
		Long: "Triggers a pipeline run for the current branch and drives it. Without\n" +
			"--yes it blocks until the first approval gate, CI-ready point, or final outcome and\n" +
			"prints it. With --yes it auto-resolves eligible gates (fixing actionable\n" +
			"findings - including ask-user findings, with no escalation - then\n" +
			"accepting the result) until a decision point or outcome.\n" +
			"Protected-path and Test unvalidated-work refusals require an explicit\n" +
			"response, even with --yes, and so does an open review question, which is\n" +
			"settled by `axi answer` rather than by a verdict.\n\n" +
			"Starting a new run requires --intent TEXT, --intent-file PATH, or --intent -\n" +
			"(read stdin to EOF). Pass what the user set out to accomplish, not a\n" +
			"description of the diff. Inputs are mutually exclusive and must not be\n" +
			"empty or whitespace-only; no transcript inference is used. File/stdin\n" +
			"text reaches the run request unchanged; ordinary runs still trim outer\n" +
			"whitespace when storing intent. Prefer file/stdin to interpolating prose\n" +
			"into shell commands: the caller's shell can expand\n" +
			"backticks and dollars in --intent TEXT before no-mistakes receives it.\n" +
			"Ordinary reattachment needs no input and keeps the existing run's intent.\n\n" +
			"--wait bounds this hold (default 8m) so an agent harness with a 10-minute\n" +
			"tool cap gets a structured return instead of an unbounded hang. Elapsed wait\n" +
			"is not a failed run: inspect with axi status and reattach. A slow live daemon\n" +
			"is retried after a health probe rather than reported as I/O failure.\n\n" +
			"--launch-nonce with --validation-generation enables strict proof mode.\n" +
			"Before driving, AXI emits a receipt with the durable run ID, created or\n" +
			"reused disposition, full submitted head, and a digest of the exact\n" +
			"persisted intent; raw intent is never included.\n\n" +
			"--base-branch targets an integration branch other than the repository default\n" +
			"for this run only (for example an epic branch). It overrides pr.base_branch\n" +
			"in repo config and is persisted on the run for rebase, PR, and CI steps.\n\n" +
			"--no-publish-intent keeps the generated public Intent section out of the\n" +
			"PR body for this run. It is tighten-only: it can never publish intent on a\n" +
			"repository whose trusted pr.publish_intent disabled it. The full intent\n" +
			"still reaches every step prompt except the PR-drafting turns, which then\n" +
			"draft from the diff and commit messages only. It is persisted on the run;\n" +
			"the global intent.publish_intent: false default applies to runs started\n" +
			"without it. The running daemon must honor it; an older daemon is refused.\n\n" +
			"--closes <issue> adds a closing reference (Closes #42) to the PR body's\n" +
			"Issues section. Repeat it for each issue the PR fully resolves; a value is\n" +
			"an issue number or a project-qualified reference (owner/repo#42, or\n" +
			"group/subgroup/repo#42 on GitLab). References are deduplicated, kept through\n" +
			"that run's PR-body refreshes, inherited by rerun, and verified on the live\n" +
			"PR; a later run started without --closes drops them. Without it no closing\n" +
			"reference is added or inferred. The forge closes the issue only when the PR\n" +
			"merges into the default branch. A provider that does not close issues from\n" +
			"the PR body fails the step instead of publishing a reference that would\n" +
			"close nothing. Reattaching may add references until the PR body has been\n" +
			"composed. It cannot be combined with --skip pr.\n\n" +
			"--pr-title TEXT and --pr-body-file PATH (- reads stdin) supply the PR\n" +
			"title and description when this run creates or updates the PR: the\n" +
			"usual appendix (Intent, evidence in the pr.appendix mode, Issues) and the\n" +
			"attestation follow the description. Either works alone; the other is\n" +
			"drafted. pr.title_format applies to a supplied title, and a configured\n" +
			"pr.title_check checks it but never rewrites it. Under pr.template\n" +
			"the description must keep the template's top-level # headings. A supplied\n" +
			"description is owned author text that later runs keep byte for byte. On\n" +
			"an existing PR freshly passed flags replace only their named fields;\n" +
			"inherited rerun values do not request an update. Empty or oversized titles,\n" +
			"control or bidi characters, and no-mistakes markers are refused before any\n" +
			"push. They are inherited by rerun and retry, and cannot be combined with\n" +
			"--skip pr.\n\n" +
			"--model and/or --effort opt into an immutable Pi profile for a new run.\n" +
			"An omitted field comes from agent_config.pi; both must resolve. Requires\n" +
			"Pi-only agents; raw native selection flags conflict. The pin outranks\n" +
			"configured review-role profiles and survives config edits, retries and recovery.\n" +
			"--reviewer selects an independent immutable reviewer harness. Its model and\n" +
			"effort come from --reviewer-model/--reviewer-effort or agent_config defaults.\n" +
			"Supported reviewer pins: claude, codex, copilot, grok, opencode, pi. Both\n" +
			"model and effort must resolve; harnesses without both mechanisms are refused.\n" +
			"It overrides reviewer routing, including a Pi run pin, without changing the\n" +
			"primary or fixer. Reruns inherit it unless explicitly replaced.\n" +
			"Omit flags to reattach; a different selection cannot change an active run.\n\n" +
			"The calling agent drives AXI approval gates but does not become the pipeline\n" +
			"agent. The daemon requires a supported native agent binary, the `agent: cursor`\n" +
			"or `agent: devin` ACP alias, or an explicit `acp:<target>` through `acpx`, and\n" +
			"fails before the first step when none can run.\n\n" +
			preserveGateFixCommitsGuidance,
		Args:          cobra.NoArgs,
		SilenceErrors: true,
		SilenceUsage:  true,
		RunE: func(cmd *cobra.Command, args []string) error {
			// Read --pr-body-file before --intent: both may name stdin, and the
			// conflict must be refused before either consumes it.
			prText, err := resolvePRTextFlags(cmd, prTitle, prBodyFile, cmd.Flags().Changed("intent") && intent == "-")
			if err != nil {
				return emitError(cmd, 2, err.Error())
			}
			resolvedIntent, err := resolveAxiRunIntent(cmd, intent, intentFile)
			if err != nil {
				return emitError(cmd, 2, err.Error())
			}
			return trackAxiSurface("axi-run", "/axi/run", telemetry.Fields{
				"auto_yes":          autoYes,
				"has_intent":        strings.TrimSpace(resolvedIntent) != "",
				"has_skip":          strings.TrimSpace(skipValue) != "",
				"has_base_branch":   strings.TrimSpace(baseBranch) != "",
				"has_launch_nonce":  launchNonce != "",
				"no_publish_intent": noPublishIntent,
				"has_closes":        len(closesIssues) > 0,
				"has_pr_title":      prText.Title != "",
				"has_pr_body":       prText.Body != "",
			}, func() error {
				skipSteps, err := parseSkipSteps(skipValue)
				if err != nil {
					return emitError(cmd, 2, err.Error(),
						"Valid steps: intent, rebase, review, test, document, lint, push, pr, ci")
				}
				reason := strings.TrimSpace(skipReason)
				if len(skipSteps) > 0 && reason == "" {
					return emitError(cmd, 2, "--skip requires --skip-reason <text>: every explicitly skipped step records the operator's reason",
						"Run `no-mistakes axi run --skip "+skipValue+" --skip-reason \"why these steps are skipped\"`")
				}
				if reason != "" && len(skipSteps) == 0 {
					return emitError(cmd, 2, "--skip-reason applies only with --skip")
				}
				profile, err := piProfileFromFlags(cmd, model, effort)
				if err != nil {
					return emitError(cmd, 2, err.Error())
				}
				return runAxiRunWithPRText(cmd, autoYes, skipSteps, reason, resolvedIntent, baseBranch, noPublishIntent, launchNonce, validationGeneration, wait, prText, profile)
			})
		},
	}
	cmd.Flags().BoolVarP(&autoYes, "yes", "y", false, "auto-resolve eligible gates (fix findings, then accept) until a decision point or outcome; protected-path and Test unvalidated-work refusals require an explicit response, and an open review question requires `axi answer`")
	cmd.Flags().StringVar(&skipValue, "skip", "", "comma-separated pipeline steps to skip (requires --skip-reason)")
	cmd.Flags().StringVar(&skipReason, "skip-reason", "", "why the --skip steps are skipped; required with --skip and recorded on every skipped step and in the PR attestation")
	cmd.Flags().StringVar(&intent, "intent", "", "what the user set out to accomplish; '-' reads stdin to EOF (exclusive with --intent-file)")
	cmd.Flags().StringVar(&intentFile, "intent-file", "", "read intent from this file, relative to the current directory (exclusive with --intent)")
	cmd.Flags().StringVar(&launchNonce, "launch-nonce", "", "opaque nonce for a daemon-bound pre-drive launch receipt")
	cmd.Flags().StringVar(&validationGeneration, "validation-generation", "", "opaque generation bound to --launch-nonce proof mode")
	cmd.Flags().StringVar(&baseBranch, "base-branch", "", "integration branch to open the PR against for this run only (overrides pr.base_branch)")
	cmd.Flags().String("base-remote", "", "integration remote for this run only (default origin; independent of the fork push target)")
	cmd.Flags().BoolVar(&noPublishIntent, "no-publish-intent", false, "keep the generated Intent section out of the PR body for this run (tighten-only; full intent still reaches every step prompt except PR drafting)")
	cmd.Flags().StringArrayVar(&closesIssues, "closes", nil, "issue this PR closes when merged; repeat for multiple issues (42, owner/repo#42, or a nested GitLab project path)")
	cmd.Flags().String("verification-plan", "", "capture a nonempty UTF-8 verification plan as separate run evidence (new runs only)")
	bindCallerRestrictionsFlag(cmd)
	bindPRTextFlags(cmd, &prTitle, &prBodyFile)
	bindAxiWaitFlag(cmd, &wait)
	bindPiProfileFlags(cmd, &model, &effort)
	bindReviewerFlags(cmd)
	return cmd
}

func runAxiRun(cmd *cobra.Command, autoYes bool, skipSteps []types.StepName, intent, baseBranch string) error {
	return runAxiRunWithLaunchProof(cmd, autoYes, skipSteps, intent, baseBranch, false, "", "", defaultAxiWait)
}

func runAxiRunWithLaunchProof(cmd *cobra.Command, autoYes bool, skipSteps []types.StepName, intent, baseBranch string, omitIntent bool, launchNonce, validationGeneration string, wait time.Duration, profiles ...agentcfg.RunSelection) error {
	return runAxiRunWithPRText(cmd, autoYes, skipSteps, "", intent, baseBranch, omitIntent, launchNonce, validationGeneration, wait, db.RunPRText{}, profiles...)
}

// runAxiRunWithPRText is runAxiRunWithLaunchProof with the caller-supplied PR
// text already read and validated by resolvePRTextFlags.
func runAxiRunWithPRText(cmd *cobra.Command, autoYes bool, skipSteps []types.StepName, skipReason, intent, baseBranch string, omitIntent bool, launchNonce, validationGeneration string, wait time.Duration, prText db.RunPRText, profiles ...agentcfg.RunSelection) error {
	profile := agentcfg.OptionalPiProfile(profiles)
	reviewer := agentcfg.OptionalReviewerProfile(profiles)
	if reviewer == nil {
		var err error
		reviewer, err = reviewerFromFlags(cmd)
		if err != nil {
			return emitError(cmd, 2, err.Error())
		}
	}
	if err := profile.ValidateRequest(); err != nil {
		return emitError(cmd, 2, err.Error())
	}
	if err := validateAxiWait(wait); err != nil {
		return emitError(cmd, 2, err.Error(), "Pass a positive duration such as --wait 8m")
	}
	planPath := ""
	planRequested := cmd.Flags().Changed("verification-plan")
	if planRequested {
		planPath, _ = cmd.Flags().GetString("verification-plan")
		if strings.TrimSpace(planPath) == "" {
			return emitError(cmd, 2, "--verification-plan requires a file path")
		}
	}
	// Validate --closes before any daemon or Git work so a malformed value
	// never starts or touches a run.
	closesIssues, err := closingIssueRefsFromFlags(cmd)
	if err != nil {
		return emitError(cmd, 2, err.Error(), "Use a positive issue number or project-qualified reference, e.g. --closes 42 --closes owner/repo#99 (group/subgroup/repo#99 on GitLab).")
	}
	if len(closesIssues) > 0 && slices.Contains(skipSteps, types.StepPR) {
		return emitError(cmd, 2, "--closes cannot be combined with --skip pr: skipping the PR step publishes no closing reference", "Drop pr from --skip, or drop --closes.")
	}
	if hasRunPRText(prText) && slices.Contains(skipSteps, types.StepPR) {
		return emitError(cmd, 2, "--pr-title and --pr-body-file cannot be combined with --skip pr: skipping the PR step creates no PR to use them", "Drop pr from --skip, or drop --pr-title and --pr-body-file.")
	}
	baseRemote, _ := cmd.Flags().GetString("base-remote")
	if cmd.Flags().Changed("base-remote") {
		if err := integration.ValidateRemote(baseRemote); err != nil {
			return emitError(cmd, 2, err.Error())
		}
	}
	ctx := integration.WithRemote(cmd.Context(), baseRemote)
	driveCtx, cancel, err := boundAxiWait(ctx, wait)
	if err != nil {
		return emitError(cmd, 2, err.Error(), "Pass a positive duration such as --wait 8m")
	}
	defer cancel()
	env, err := openAxiRunEnv()
	if err != nil {
		return emitError(cmd, 1, err.Error(), repoInitHelp(err)...)
	}
	defer env.close()
	if baseRemote != "" {
		var probe ipc.ProbeTranscriptHomesResult
		if err := env.client.Call(ipc.MethodProbeBaseRemote, nil, &probe); err != nil || !probe.OK {
			return emitError(cmd, 2, "daemon does not support --base-remote; update it before submitting this run")
		}
	}
	// Probe before any RPC carries omit_intent: an older daemon would drop
	// the unknown field silently and publish the intent it was asked to
	// withhold, so the run is refused instead. An unreadable global config
	// (env.cfg holds defaults) cannot rule omission out, so it probes too.
	globalCfg := env.cfg
	if env.globalConfigErr != nil {
		globalCfg = nil
	}
	if err := requireDaemonHonorsOmitIntent(env.client, omitIntent, globalCfg); err != nil {
		return emitError(cmd, 2, err.Error())
	}
	// Same reasoning: an older daemon would drop closing_issue_refs silently
	// and open a PR that never closes the requested issues.
	if err := requireDaemonHonorsClosingIssueRefs(env.client, closesIssues); err != nil {
		return emitError(cmd, 2, err.Error())
	}
	if err := requireDaemonHonorsRunPRText(env.client, prText); err != nil {
		return emitError(cmd, 2, err.Error())
	}
	// Same reasoning: an older daemon would drop skip_reason and skip the
	// steps without recording the reason --skip requires.
	if err := requireDaemonHonorsSkipReason(env.client, skipReason); err != nil {
		return emitError(cmd, 2, err.Error())
	}
	// The first receipt lookup can already claim a competing run. Capture and
	// bind restrictions before that lookup, as well as before the push.
	restrictions, captureErr := captureCallerRestrictions(cmd)
	if captureErr != nil {
		return emitError(cmd, 2, captureErr.Error())
	}
	if err := requireDaemonCallerRestrictions(env.client, restrictions); err != nil {
		return emitError(cmd, 2, err.Error())
	}
	ctx = callerrestrictions.WithLaunchRecord(ctx, restrictions)

	branch, err := git.CurrentBranch(ctx, ".")
	if err != nil {
		return emitError(cmd, 1, fmt.Sprintf("get current branch: %v", err))
	}
	if branch == "HEAD" {
		return emitError(cmd, 1, "detached HEAD: check out a branch before validating",
			"Run `git switch -c <branch>` to put your commits on a branch")
	}

	headSHA, err := git.Run(ctx, ".", "rev-parse", "HEAD")
	if err != nil {
		return emitError(cmd, 1, fmt.Sprintf("get current HEAD: %v", err))
	}

	if strings.TrimSpace(baseBranch) != "" {
		if _, err := steps.ValidateRunPRBaseBranchName(baseBranch); err != nil {
			return emitError(cmd, 2, fmt.Sprintf("--base-branch: %v", err))
		}
	}

	runID := ""
	var launchReceipt *ipc.LaunchReceipt
	if launchNonce != "" {
		if strings.TrimSpace(validationGeneration) == "" {
			return emitError(cmd, 2, "--validation-generation is required with --launch-nonce")
		}
		receipt, err := claimLaunchReceipt(ctx, env.client, env.repo.ID, branch, launchNonce, headSHA, validationGeneration, digestLaunchIntent(intent), baseBranch, baseRemote, omitIntent, prText, profile, reviewer)
		if err != nil {
			return emitError(cmd, 1, fmt.Sprintf("claim launch receipt: %v", err))
		}
		if receipt != nil {
			launchReceipt = receipt
			runID = receipt.RunID
		}
	} else {
		if validationGeneration != "" {
			return emitError(cmd, 2, "--validation-generation requires --launch-nonce")
		}
		active, err := activeRunInfo(driveCtx, env, branch, headSHA)
		if err != nil {
			if isAxiWaitElapsed(ctx, driveCtx, err) {
				return emitAxiWaitElapsed(cmd, wait, "no-mistakes axi run")
			}
			return emitError(cmd, 1, fmt.Sprintf("get active run: %v", err))
		}
		if active != nil {
			if !integration.MatchesRemote(active.BaseRemote, baseRemote) {
				return emitError(cmd, 2, "active run has a different integration remote; omit --base-remote to reattach")
			}
			if !active.ReviewerProfile.Matches(reviewer) {
				return emitError(cmd, 2, "active run has a different reviewer; omit --reviewer flags to reattach")
			}
			if !active.PiProfile.Matches(profile) {
				return emitError(cmd, 2, "active run has a different Pi profile; omit --model/--effort to reattach")
			}
			if err := conflictingActiveRunPRBaseBranch(active, baseBranch); err != nil {
				return emitError(cmd, 2, err.Error(),
					"Omit --base-branch to reattach, or abort the active run before starting a new one")
			}
			if err := conflictingActiveRunOmitIntent(active, omitIntent); err != nil {
				return emitError(cmd, 2, err.Error(),
					"Omit --no-publish-intent to reattach, or abort the active run before starting a new one")
			}
			if err := conflictingActiveRunPRText(active, prText); err != nil {
				return emitError(cmd, 2, err.Error(),
					"Omit --pr-title and --pr-body-file to reattach, or abort the active run before starting a new one")
			}
			runID = active.ID
		}
	}
	if runID != "" && planRequested {
		return emitError(cmd, 2, "--verification-plan is accepted only when starting a new run; omit it to reattach")
	}
	if runID != "" && callerRestrictionsRequested(cmd) {
		return emitError(cmd, 2, "--caller-restrictions is accepted only when starting a new run; omit it to reattach")
	}
	if runID == "" {
		resolvedReviewer, resolveErr := resolveReviewer(env.client, env.repo.ID, reviewer)
		if resolveErr != nil {
			return emitError(cmd, 2, resolveErr.Error())
		}
		reviewer = resolvedReviewer
		if err := configErrorForFreshAxiRun(env, runID); err != nil {
			return emitError(cmd, 1, err.Error(), repoInitHelp(err)...)
		}
		// A distinct RPC is also the capability check: an older daemon must
		// refuse before a push, not silently ignore an unknown profile field.
		if profile != nil {
			var resolved agentcfg.PiProfile
			if err := env.client.Call(ipc.MethodResolvePiProfile, profile, &resolved); err != nil {
				return emitError(cmd, 2, fmt.Sprintf("resolve Pi profile: %v", err))
			}
			if err := resolved.Validate(); err != nil {
				return emitError(cmd, 2, err.Error())
			}
			profile = &resolved
		}
		// Intent is mandatory when starting a run: the agent driving this knows
		// the change's intent, so we take it directly instead of inferring it
		// from transcripts. Reattaching to an in-flight run does not need it.
		if strings.TrimSpace(intent) == "" {
			return emitError(cmd, 2, "--intent or --intent-file is required to start a run",
				`Pass the user's goal with --intent TEXT, --intent-file PATH, or --intent - for stdin`)
		}
		if err := validateAxiRunBaseBranch(ctx, baseBranch); err != nil {
			return emitError(cmd, 2, err.Error())
		}
		// Starting a fresh run: apply the same pre-flight the human wizard
		// enforces, but as structured errors the agent acts on rather than
		// silent auto-branching/auto-committing. The gate validates committed
		// history, so a wrong branch or uncommitted work would otherwise be
		// validated incorrectly or not at all.
		if guard := preflightGuard(ctx, env, branch); guard != nil {
			return guard(cmd)
		}
		planID := ""
		if planRequested {
			source, err := filepath.Abs(planPath)
			if err != nil {
				return emitError(cmd, 2, err.Error())
			}
			var snapshot verificationplan.Snapshot
			if err := env.client.Call(ipc.MethodCaptureVerificationPlan, &ipc.CaptureVerificationPlanParams{SourcePath: source, RepoID: env.repo.ID, Branch: branch, HeadSHA: headSHA}, &snapshot); err != nil {
				return emitError(cmd, 2, fmt.Sprintf("capture verification plan before push: %v", err))
			}
			if snapshot.ID == "" {
				return emitError(cmd, 2, "daemon returned no verification plan capture; refusing to push")
			}
			planID = snapshot.ID
			defer func() {
				if err := env.client.Call(ipc.MethodReleaseVerificationPlan, &ipc.ReleaseVerificationPlanParams{CaptureID: snapshot.ID, RepoID: env.repo.ID, Branch: branch, HeadSHA: headSHA}, nil); err != nil {
					fmt.Fprintf(cmd.ErrOrStderr(), "release unowned verification plan capture: %v\n", err)
				}
			}()
		}
		var err error
		if launchNonce != "" {
			launchReceipt, err = triggerProofRun(ctx, env, branch, headSHA, skipSteps, skipReason, intent, baseBranch, omitIntent, launchNonce, validationGeneration, planID, closesIssues, prText, profile, reviewer)
			if err == nil {
				runID = launchReceipt.RunID
			}
		} else {
			runID, err = triggerRunWithPRText(ctx, env, branch, skipSteps, skipReason, intent, baseBranch, omitIntent, planID, closesIssues, prText, profile, reviewer)
		}
		if err == nil && planID != "" && runID != planID {
			err = fmt.Errorf("launched run does not own the captured verification plan")
		}
		if err != nil {
			if ownershipErr, ok := err.(*branchOwnershipError); ok {
				return emitBranchOwnershipError(cmd, ownershipErr)
			}
			return emitError(cmd, 1, err.Error())
		}
	}
	if launchReceipt != nil {
		emitLaunchReceipt(cmd, *launchReceipt)
	}
	// Record --closes on the run whichever path selected it. A new run already
	// carries them from its push options, so this is an idempotent check there;
	// for a reattached or replayed run it is how they reach the PR step.
	if err := forwardClosingIssueRefsToActiveRun(env.client, runID, closesIssues); err != nil {
		if errors.Is(err, errClosingIssueRefsPRBodyComposed) {
			return emitError(cmd, 1, err.Error(),
				"The closing reference was NOT added. Add it to the PR description by hand, or pass --closes when starting a fresh run.")
		}
		return emitError(cmd, 1, err.Error(),
			"Retry once the daemon is healthy; the PR will not include --closes unless this update succeeds.")
	}

	run, ciReady, err := driveRun(driveCtx, cmd.ErrOrStderr(), env.client, env.p.Socket(), runID, autoYes)
	if err != nil {
		if isAxiWaitElapsed(ctx, driveCtx, err) {
			return emitAxiWaitElapsed(cmd, wait, "no-mistakes axi run")
		}
		return emitError(cmd, 1, fmt.Sprintf("drive run: %v", err))
	}
	return renderDriveResult(cmd, run, ciReady)
}

func digestLaunchIntent(intent string) string {
	sum := sha256.Sum256([]byte(intent))
	return fmt.Sprintf("%x", sum)
}

// closingIssueRefsFromFlags reads and canonicalizes --closes. A command
// without the flag (tests driving runAxiRunWithLaunchProof directly) has none.
func closingIssueRefsFromFlags(cmd *cobra.Command) ([]string, error) {
	if cmd.Flags().Lookup("closes") == nil {
		return nil, nil
	}
	values, err := cmd.Flags().GetStringArray("closes")
	if err != nil {
		return nil, err
	}
	return normalizeClosingIssueRefs(values)
}

// requireDaemonHonorsClosingIssueRefs refuses --closes before any push when
// the running daemon predates it. Daemon requests decode JSON permissively, so
// an older daemon would drop closing_issue_refs from the push and still open
// the PR; it does refuse the unknown update method, which is the probe. An
// empty update is a no-op for a daemon that knows the method.
func requireDaemonHonorsClosingIssueRefs(client closingIssueRefsUpdateClient, refs []string) error {
	if len(refs) == 0 {
		return nil
	}
	var result ipc.UpdateRunClosingIssueRefsResult
	err := client.Call(ipc.MethodUpdateRunClosingIssueRefs, &ipc.UpdateRunClosingIssueRefsParams{}, &result)
	if err == nil && !result.OK {
		err = errors.New("daemon declined the closing-reference capability")
	}
	if err != nil {
		return fmt.Errorf("the running daemon is too old to honor --closes (%v); restart it with `no-mistakes daemon restart` so the current binary serves it", err)
	}
	return nil
}

func normalizeClosingIssueRefs(values []string) ([]string, error) {
	refs, err := closingissues.Normalize(values)
	if err != nil {
		return nil, fmt.Errorf("invalid --closes: %w", err)
	}
	return refs, nil
}

type closingIssueRefsUpdateClient interface {
	Call(method string, params interface{}, result interface{}) error
}

func forwardClosingIssueRefsToActiveRun(client closingIssueRefsUpdateClient, runID string, refs []string) error {
	if len(refs) == 0 {
		return nil
	}
	if client == nil {
		return errors.New("forward closing issue references to active run: daemon client unavailable")
	}
	var result ipc.UpdateRunClosingIssueRefsResult
	if err := client.Call(ipc.MethodUpdateRunClosingIssueRefs, &ipc.UpdateRunClosingIssueRefsParams{
		RunID:            runID,
		ClosingIssueRefs: refs,
	}, &result); err != nil {
		return fmt.Errorf("forward closing issue references to active run: %w", err)
	}
	if !result.OK {
		if result.Reason == ipc.ClosingIssueRefsRejectedPRBodyComposed {
			return errClosingIssueRefsPRBodyComposed
		}
		return errors.New("forward closing issue references to active run: daemon rejected update")
	}
	return nil
}

// errClosingIssueRefsPRBodyComposed reports that the run's PR body was already
// composed, so --closes could not reach its Issues section. Retrying cannot help.
var errClosingIssueRefsPRBodyComposed = errors.New(
	"forward closing issue references to active run: the PR body was already composed, so --closes could not be applied")

func configErrorForFreshAxiRun(env *axiEnv, runID string) error {
	if runID != "" {
		return nil
	}
	return env.globalConfigErr
}

func validateAxiRunBaseBranch(ctx context.Context, baseBranch string) error {
	normalized, err := steps.ValidateRunPRBaseBranchName(baseBranch)
	if err != nil {
		return fmt.Errorf("--base-branch: %w", err)
	}
	if integration.RequestedRemote(ctx) != "" {
		destination, err := integration.ResolveRequest(ctx, ".")
		if err != nil {
			return err
		}
		remote, err := destination.RuntimeURL(ctx, ".")
		if err != nil {
			return err
		}
		return steps.VerifyRemoteBranchExistsOn(ctx, ".", remote, normalized)
	}
	if normalized == "" {
		return nil
	}
	return steps.VerifyRemoteBranchExists(ctx, ".", normalized)
}

// conflictingActiveRunPRBaseBranch reports when --base-branch would be
// discarded by reattaching to an in-flight run that already has a different
// (or empty) per-run PR target.
func conflictingActiveRunPRBaseBranch(run *ipc.RunInfo, requested string) error {
	requested = strings.TrimSpace(requested)
	if requested == "" || run == nil {
		return nil
	}
	stored := ""
	if run.PRBaseBranch != nil {
		stored = strings.TrimSpace(*run.PRBaseBranch)
	}
	if stored == requested {
		return nil
	}
	if stored == "" {
		return fmt.Errorf("active run %s is already in progress without --base-branch %s", run.ID, requested)
	}
	return fmt.Errorf("active run %s is already targeting %s, not %s", run.ID, stored, requested)
}

func activeRunInfo(ctx context.Context, env *axiEnv, branch, headSHA string) (*ipc.RunInfo, error) {
	var active ipc.GetActiveRunResult
	source := &ipcRunStateSource{socketPath: env.p.Socket()}
	if err := source.callWithSlowReplyRetry(ctx, ipc.MethodGetActiveRun, activeRunLookupParams(env.repo.ID, branch), &active); err != nil {
		return nil, err
	}
	return activeRunInfoForHead(active.Run, headSHA), nil
}

func activeRunIDForHead(active *ipc.GetActiveRunResult, headSHA string) string {
	run := activeRunInfoForHead(active.Run, headSHA)
	if run == nil {
		return ""
	}
	return run.ID
}

func activeRunInfoForHead(run *ipc.RunInfo, headSHA string) *ipc.RunInfo {
	if run == nil || terminalStatus(string(run.Status)) {
		return nil
	}
	matchesSubmitted := run.SubmittedHeadSHA != nil && *run.SubmittedHeadSHA == headSHA
	if run.HeadSHA != headSHA && !matchesSubmitted {
		return nil
	}
	return run
}

// preflightGuard returns an emitter for the first unmet pre-flight condition
// when starting a new run, or nil when the branch is ready to validate. It
// mirrors the wizard's branch/commit hygiene as detect-and-guide: refuse the
// default branch, and refuse an uncommitted working tree, each with the
// command the agent should run.
func preflightGuard(ctx context.Context, env *axiEnv, branch string) func(*cobra.Command) error {
	if env.repo.DefaultBranch != "" && branch == env.repo.DefaultBranch {
		return func(cmd *cobra.Command) error {
			return emitError(cmd, 1, fmt.Sprintf("refusing to validate %q: it is the default branch", branch),
				"Put your changes on a feature branch: `git switch -c <branch>`, then re-run")
		}
	}
	dirty, err := git.HasUncommittedChanges(ctx, ".")
	if err != nil {
		return func(cmd *cobra.Command) error {
			return emitError(cmd, 1, fmt.Sprintf("inspect working tree: %v", err),
				"Run `git status` to check the repository state, then re-run")
		}
	}
	if dirty {
		help := []string{
			"Commit the files that belong to this change (`git add <path> && git commit`), or gitignore / add the rest to `.git/info/exclude`",
			"Run `git status` to see what is uncommitted",
		}
		if untracked, err := git.UntrackedFiles(ctx, "."); err == nil && len(untracked) > 0 {
			help = append([]string{untrackedHint(untracked)}, help...)
		}
		return func(cmd *cobra.Command) error {
			return emitError(cmd, 1, "uncommitted changes in the working tree", help...)
		}
	}
	return nil
}

// untrackedHint renders the untracked paths named in the dirty-worktree error,
// bounded so a large untracked tree cannot bloat the error document. Paths stay
// in git's order and the hint states how many were left out.
func untrackedHint(untracked []string) string {
	const maxUntrackedPaths = 5
	const sep = ", "
	shown := untracked
	if len(shown) > maxUntrackedPaths {
		shown = shown[:maxUntrackedPaths]
	}
	renderedPaths := make([]string, len(shown))
	for i, path := range shown {
		renderedPaths[i] = displayUntrackedPath(path)
	}
	rendered := strings.Join(renderedPaths, sep)
	if dropped := len(untracked) - len(shown); dropped > 0 {
		rendered += fmt.Sprintf("%s(+%d more)", sep, dropped)
	}
	return fmt.Sprintf("Untracked files (not in git yet): %s", rendered)
}

func displayUntrackedPath(path string) string {
	if strings.TrimSpace(path) != path || strings.IndexFunc(path, func(r rune) bool { return !unicode.IsGraphic(r) }) >= 0 {
		return strconv.QuoteToGraphic(path)
	}
	return path
}

// branchOwnershipError carries the shared branch-sync classification that
// blocked a fresh trigger. Keeping the state intact lets AXI render the exact
// structured next action instead of reducing the refusal to a Git push error.
type branchOwnershipError struct {
	state branchsync.State
}

func (e *branchOwnershipError) Error() string {
	if e.state.Error != "" {
		return e.state.Error
	}
	return "the pipeline still owns this branch; no fresh run was started"
}

func emitBranchOwnershipError(cmd *cobra.Command, ownershipErr *branchOwnershipError) error {
	state := ownershipErr.state
	fields := []toon.Field{
		{Key: "error", Value: ownershipErr.Error()},
		branchSyncField(state),
	}
	if state.NextAction != nil {
		fields = append(fields, toon.Field{Key: "help", Value: []string{
			"Run `" + state.NextAction.Command + "`",
			branchSyncAgentGuidance,
		}})
	}
	emitDoc(cmd, fields...)
	return &exitError{code: 1}
}

func inspectAxiBranchSync(ctx context.Context, env *axiEnv) branchsync.State {
	service := &branchsync.Service{
		DB:            env.d,
		Repo:          env.repo,
		WorkDir:       ".",
		GateDir:       env.p.RepoDir(env.repo.ID),
		Paths:         env.p,
		RemoteTimeout: env.cfg.BranchSyncRemoteTimeout,
	}
	return service.InspectCached(ctx)
}

func freshRunBranchOwnershipState(ctx context.Context, env *axiEnv) *branchsync.State {
	state := inspectAxiBranchSync(ctx, env)
	switch state.State {
	case branchsync.StatePipelineOwned:
		// The ownership block exists to keep a fresh push from discarding
		// pipeline commits that live only in the gate. An ACTIVE run whose
		// head has not moved yet holds none, so the pre-existing supersede
		// flow (push new commits over an in-flight run) stays available; a
		// terminal unmoved run never reaches here because cancellation
		// releases the branch as user_owned.
		if branchsync.RunHeadUnmoved(state) {
			return nil
		}
		return &state
	case branchsync.StatePushInProgress:
		return &state
	default:
		return nil
	}
}

// triggerRun starts a fresh run for branch: it pushes the current HEAD through
// the gate to trigger a pipeline, and falls back to a rerun when the push was a
// no-op (the gate already had this commit). Callers must check for an existing
// active run first (see activeRunID) and apply pre-flight guards.
func triggerRun(ctx context.Context, env *axiEnv, branch string, skipSteps []types.StepName, intent, baseBranch string, omitIntent bool, planID string, closesIssues []string, profiles ...agentcfg.RunSelection) (string, error) {
	return triggerRunWithPRText(ctx, env, branch, skipSteps, "", intent, baseBranch, omitIntent, planID, closesIssues, db.RunPRText{}, profiles...)
}

// triggerRunWithPRText is triggerRun carrying caller-supplied PR text on the
// push and on the rerun fallback.
func triggerRunWithPRText(ctx context.Context, env *axiEnv, branch string, skipSteps []types.StepName, skipReason, intent, baseBranch string, omitIntent bool, planID string, closesIssues []string, prText db.RunPRText, profiles ...agentcfg.RunSelection) (string, error) {
	restrictions := callerrestrictions.LaunchRecord(ctx)
	if err := requireDaemonCallerRestrictions(env.client, restrictions); err != nil {
		return "", err
	}
	if err := env.client.RequireTranscriptHomes(); err != nil {
		return "", err
	}
	homes := runenv.CaptureTranscriptHomes()
	identity, err := captureSubmissionIdentity(ctx, env.client, ".")
	if err != nil {
		return "", err
	}
	profile := agentcfg.OptionalPiProfile(profiles)
	pushOptions := append(formatSkipPushOptions(skipSteps, skipReason), formatPiProfilePushOptions(profile)...)
	pushOptions = append(pushOptions, formatReviewerPushOptions(agentcfg.OptionalReviewerProfile(profiles))...)
	pushOptions = append(pushOptions, formatVerificationPlanPushOptions(planID)...)
	pushOptions = append(pushOptions, formatClosingIssueRefsPushOptions(closesIssues)...)
	pushOptions = append(pushOptions, formatPRTextPushOptions(prText)...)
	pushOptions = append(pushOptions, formatCallerRestrictionsPushOptions(restrictions)...)
	if remote := integration.RequestedRemote(ctx); remote != "" {
		pushOptions = append(pushOptions, baseRemotePushOptionPrefix+remote)
	}
	pushOptions = append(pushOptions, formatCommitIdentityPushOption(*identity))
	if opt := formatIntentPushOption(intent); opt != "" {
		pushOptions = append(pushOptions, opt)
	}
	if opt := formatPRBaseBranchPushOption(baseBranch); opt != "" {
		pushOptions = append(pushOptions, opt)
	}
	if opt := formatOmitIntentPushOption(omitIntent); opt != "" {
		pushOptions = append(pushOptions, opt)
	}
	observedHead, err := git.HeadSHA(ctx, ".")
	if err != nil {
		return "", fmt.Errorf("prepare private mirror for %q: resolve submission head: %w", branch, err)
	}
	priorRunIDs, err := runIDsForHead(env.client, env.repo.ID, branch, observedHead)
	if err != nil {
		// An active run can still be found below. Without a baseline, however,
		// a matching terminal run may predate this push, so do not attach to it.
		priorRunIDs = nil
	}
	if state := freshRunBranchOwnershipState(ctx, env); state != nil {
		return "", &branchOwnershipError{state: *state}
	}
	// The ownership lookup above is an IPC boundary. Preserve AXI's existing
	// behavior of accepting a clean commit made while that lookup is in flight,
	// then bind every later operation to the newly observed immutable commit.
	submissionHead, err := git.HeadSHA(ctx, ".")
	if err != nil {
		return "", fmt.Errorf("prepare private mirror for %q: refresh submission head: %w", branch, err)
	}
	if submissionHead != observedHead {
		priorRunIDs, err = runIDsForHead(env.client, env.repo.ID, branch, submissionHead)
		if err != nil {
			priorRunIDs = nil
		}
	}
	if _, err := verificationplan.Resolve(env.p.RunInputsDir(), planID, env.repo.ID, branch, submissionHead); err != nil {
		return "", err
	}
	resolveUpstream := func() gate.ReconciliationUpstream {
		return submissionReconciliationUpstream(ctx, env, submissionHead, baseBranch)
	}
	reconciliation, err := gate.ReconcileStaleBranch(ctx, env.p.RepoDir(env.repo.ID), ".", branch, submissionHead, "", resolveUpstream)
	if err != nil {
		return "", fmt.Errorf("prepare private mirror for %q: %w", branch, err)
	}
	// A reconciled branch is re-created by this push, so the hook reports no
	// previous head. Carry the archived pre-reconciliation head so the run's
	// base stays the head the caller actually rewrote, rather than a zero SHA
	// that would make a deliberate rewrite look like an ordinary push.
	if opt := formatReconciledPreviousHeadPushOption(reconciliation.PreviousHead); opt != "" {
		pushOptions = append(pushOptions, opt)
	}
	pushErr := git.PushCommitWithOptionsSkippingHooks(ctx, ".", gate.RemoteName, submissionHead, "refs/heads/"+branch, "", false, pushOptions)
	if pushErr != nil {
		restoreCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), triggerWaitTimeout)
		restoreErr := gate.RestoreReconciledBranch(restoreCtx, env.p.RepoDir(env.repo.ID), branch, reconciliation)
		cancel()
		if restoreErr != nil {
			return "", fmt.Errorf("push %q to gate: %v; restore reconciled branch: %w", branch, pushErr, restoreErr)
		}
		// Close the inspection-to-push race: if the pipeline advanced ownership
		// after the pre-push check, preserve the structured branch-sync refusal
		// instead of leaking the resulting Git non-fast-forward.
		if state := freshRunBranchOwnershipState(ctx, env); state != nil {
			return "", &branchOwnershipError{state: *state}
		}
	}

	if run, _ := waitForTriggeredRunForHead(ctx, env.client, env.repo.ID, branch, submissionHead, priorRunIDs, triggerWaitTimeout); run != nil {
		if !run.ReviewerProfile.Matches(agentcfg.OptionalReviewerProfile(profiles)) {
			return "", fmt.Errorf("triggered run has a conflicting reviewer")
		}
		if !run.PiProfile.Matches(profile) {
			return "", fmt.Errorf("triggered run has a conflicting Pi profile")
		}
		if planID != "" && (run.VerificationPlan == nil || run.VerificationPlan.ID != planID) {
			return "", fmt.Errorf("triggered run has a conflicting verification plan")
		}
		if restrictions != nil && run.CallerRestrictionsDigest != restrictions.Digest() {
			return "", fmt.Errorf("triggered run has conflicting caller restrictions")
		}
		return run.ID, nil
	}
	if !shouldRerunAfterNoActiveRun(pushErr) {
		return "", fmt.Errorf("push %q to gate: %v", branch, pushErr)
	}

	// No run appeared: the push was likely up-to-date. Refresh the caller's
	// clean-head evidence because it may have changed while waiting above.
	var rr ipc.RerunResult
	params := rerunParams(env.repo.ID, branch, skipSteps, skipReason, intent, baseBranch)
	params.TranscriptHomes = homes
	params.CallerRestrictions = restrictions
	params.BaseRemote = integration.RequestedRemote(ctx)
	params.CommitIdentity = identity
	params.OmitIntent = omitIntent
	params.FreshLaunch = true
	params.PiProfile = profile
	params.ReviewerProfile = agentcfg.OptionalReviewerProfile(profiles)
	params.ClosingIssueRefs = closesIssues
	params.PRTitle, params.PRBody = prText.Title, prText.Body
	params.VerificationPlanID = planID
	params.CallerHeadSHA, err = rerunCallerHead(ctx)
	if err != nil {
		return "", err
	}
	if _, err := verificationplan.Resolve(env.p.RunInputsDir(), planID, env.repo.ID, branch, params.CallerHeadSHA); err != nil {
		return "", err
	}
	if err := env.client.Call(ipc.MethodRerun, params, &rr); err != nil {
		return "", fmt.Errorf("no run started for %q: %v", branch, err)
	}
	return rr.RunID, nil
}

func submissionReconciliationUpstream(ctx context.Context, env *axiEnv, head, requested string) gate.ReconciliationUpstream {
	var upstreamURL string
	var err error
	base := strings.TrimSpace(env.repo.DefaultBranch)
	if integration.RequestedRemote(ctx) != "" {
		destination, resolveErr := integration.ResolveRequest(ctx, ".")
		if resolveErr != nil {
			return gate.ReconciliationUpstream{}
		}
		upstreamURL, err = destination.RuntimeURL(ctx, ".")
		base = destination.DefaultBranch
	} else {
		upstreamURL, err = git.GetRemoteURL(ctx, ".", "origin")
	}
	if err != nil || strings.TrimSpace(upstreamURL) == "" {
		return gate.ReconciliationUpstream{}
	}
	if requested = strings.TrimSpace(requested); requested != "" {
		return gate.ReconciliationUpstream{URL: upstreamURL, BaseBranch: requested}
	}
	if base == "" {
		return gate.ReconciliationUpstream{}
	}
	ref := "refs/heads/" + base
	sha, err := git.LsRemote(ctx, ".", upstreamURL, ref)
	if err != nil || sha == "" {
		return gate.ReconciliationUpstream{}
	}
	if err := git.FetchRemoteRef(ctx, ".", upstreamURL, ref, sha); err != nil {
		return gate.ReconciliationUpstream{}
	}
	readConfig := func(commit string) (*config.RepoConfig, error) {
		entry, err := git.Run(ctx, ".", "ls-tree", "--full-tree", commit, "--", ".no-mistakes.yaml")
		if err != nil {
			return nil, err
		}
		if entry == "" {
			return &config.RepoConfig{}, nil
		}
		content, err := git.ShowFile(ctx, ".", commit, ".no-mistakes.yaml")
		if err != nil {
			return nil, err
		}
		return config.LoadRepoFromBytes([]byte(content))
	}
	trusted, err := readConfig(sha)
	if err != nil {
		return gate.ReconciliationUpstream{}
	}
	pushed, err := readConfig(head)
	if err != nil {
		return gate.ReconciliationUpstream{}
	}
	effective := config.EffectiveRepoConfig(pushed, trusted, trusted.AllowRepoCommands)
	if selected := strings.TrimSpace(effective.PR.BaseBranch); selected != "" {
		return gate.ReconciliationUpstream{URL: upstreamURL, BaseBranch: selected}
	}
	return gate.ReconciliationUpstream{URL: upstreamURL, BaseBranch: base}
}

func claimLaunchReceipt(ctx context.Context, client *ipc.Client, repoID, branch, launchNonce, submittedHeadSHA, validationGeneration, intentDigest, baseBranch, baseRemote string, omitIntent bool, prText db.RunPRText, profiles ...agentcfg.RunSelection) (*ipc.LaunchReceipt, error) {
	var result ipc.ClaimLaunchReceiptResult
	if err := client.Call(ipc.MethodClaimLaunchReceipt, &ipc.ClaimLaunchReceiptParams{
		RepoID: repoID, Branch: branch, LaunchNonce: launchNonce, PiProfile: agentcfg.OptionalPiProfile(profiles),
		ReviewerProfile:  agentcfg.OptionalReviewerProfile(profiles),
		SubmittedHeadSHA: submittedHeadSHA, ValidationGeneration: validationGeneration, IntentDigest: intentDigest, PRBaseBranch: baseBranch, OmitIntent: omitIntent,
		PRTextDigest:             db.PRTextDigest(prText.Title, prText.Body),
		CallerRestrictionsDigest: callerrestrictions.LaunchRecord(ctx).Digest(),
		BaseRemote:               baseRemote,
	}, &result); err != nil {
		return nil, err
	}
	if result.Receipt != nil && !result.Receipt.PiProfile.Matches(agentcfg.OptionalPiProfile(profiles)) {
		return nil, fmt.Errorf("launch receipt has a conflicting Pi profile")
	}
	if result.Receipt != nil && !result.Receipt.ReviewerProfile.Matches(agentcfg.OptionalReviewerProfile(profiles)) {
		return nil, fmt.Errorf("launch receipt has a conflicting reviewer")
	}
	return result.Receipt, nil
}

// triggerProofRun captures the immutable submitted commit and waits only for
// the matching nonce-bound receipt. Ordinary active-run heuristics never prove
// strict launch identity.
func triggerProofRun(ctx context.Context, env *axiEnv, branch, headSHA string, skipSteps []types.StepName, skipReason, intent, baseBranch string, omitIntent bool, launchNonce, validationGeneration, planID string, closesIssues []string, prText db.RunPRText, profiles ...agentcfg.RunSelection) (*ipc.LaunchReceipt, error) {
	restrictions := callerrestrictions.LaunchRecord(ctx)
	if err := requireDaemonCallerRestrictions(env.client, restrictions); err != nil {
		return nil, err
	}
	if err := env.client.RequireTranscriptHomes(); err != nil {
		return nil, err
	}
	homes := runenv.CaptureTranscriptHomes()
	profile := agentcfg.OptionalPiProfile(profiles)
	identity, err := captureSubmissionIdentity(ctx, env.client, ".")
	if err != nil {
		return nil, err
	}
	pushOptions := append(formatSkipPushOptions(skipSteps, skipReason), formatPiProfilePushOptions(profile)...)
	pushOptions = append(pushOptions, formatReviewerPushOptions(agentcfg.OptionalReviewerProfile(profiles))...)
	pushOptions = append(pushOptions, formatVerificationPlanPushOptions(planID)...)
	pushOptions = append(pushOptions, formatClosingIssueRefsPushOptions(closesIssues)...)
	pushOptions = append(pushOptions, formatPRTextPushOptions(prText)...)
	pushOptions = append(pushOptions, formatCallerRestrictionsPushOptions(restrictions)...)
	if remote := integration.RequestedRemote(ctx); remote != "" {
		pushOptions = append(pushOptions, baseRemotePushOptionPrefix+remote)
	}
	pushOptions = append(pushOptions, formatCommitIdentityPushOption(*identity))
	pushOptions = append(pushOptions,
		formatIntentPushOption(intent),
		formatLaunchNoncePushOption(launchNonce),
		formatValidationGenerationPushOption(validationGeneration),
	)
	if opt := formatPRBaseBranchPushOption(baseBranch); opt != "" {
		pushOptions = append(pushOptions, opt)
	}
	if opt := formatOmitIntentPushOption(omitIntent); opt != "" {
		pushOptions = append(pushOptions, opt)
	}
	if state := freshRunBranchOwnershipState(ctx, env); state != nil {
		return nil, &branchOwnershipError{state: *state}
	}
	pushErr := git.PushCommitWithOptionsSkippingHooks(ctx, ".", gate.RemoteName, headSHA, "refs/heads/"+branch, "", false, pushOptions)
	if pushErr != nil {
		if state := freshRunBranchOwnershipState(ctx, env); state != nil {
			return nil, &branchOwnershipError{state: *state}
		}
		return nil, fmt.Errorf("push %q to gate: %w", branch, pushErr)
	}
	if receipt, err := waitForLaunchReceipt(ctx, env.client, env.repo.ID, branch, launchNonce, headSHA, validationGeneration, intent, baseBranch, omitIntent, prText, triggerWaitTimeout, profiles...); err != nil {
		return nil, err
	} else if receipt != nil {
		return receipt, nil
	}
	var result ipc.StartFreshRunResult
	if err := env.client.Call(ipc.MethodStartFreshRun, &ipc.StartFreshRunParams{
		CallerRestrictions: restrictions,
		CommitIdentity:     identity,
		TranscriptHomes:    homes,
		BaseRemote:         integration.RequestedRemote(ctx),
		RepoID:             env.repo.ID, Branch: branch, HeadSHA: headSHA, SkipSteps: skipSteps, SkipReason: skipReason,
		Intent: intent, LaunchNonce: launchNonce, ValidationGeneration: validationGeneration, PRBaseBranch: baseBranch, OmitIntent: omitIntent, PiProfile: profile, VerificationPlanID: planID,
		ClosingIssueRefs: closesIssues, PRTitle: prText.Title, PRBody: prText.Body,
		ReviewerProfile: agentcfg.OptionalReviewerProfile(profiles),
	}, &result); err != nil {
		return nil, fmt.Errorf("start fresh run: %w", err)
	}
	return &result.Receipt, nil
}

func waitForLaunchReceipt(ctx context.Context, client *ipc.Client, repoID, branch, launchNonce, submittedHeadSHA, validationGeneration, intent, baseBranch string, omitIntent bool, prText db.RunPRText, timeout time.Duration, profiles ...agentcfg.RunSelection) (*ipc.LaunchReceipt, error) {
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	poll := time.NewTicker(150 * time.Millisecond)
	defer poll.Stop()
	for {
		receipt, err := claimLaunchReceipt(ctx, client, repoID, branch, launchNonce, submittedHeadSHA, validationGeneration, digestLaunchIntent(intent), baseBranch, integration.RequestedRemote(ctx), omitIntent, prText, profiles...)
		if err != nil {
			return nil, err
		}
		if receipt != nil {
			return receipt, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-deadline.C:
			return nil, nil
		case <-poll.C:
		}
	}
}

// runIDsForHead snapshots the run IDs already present for a repo's exact branch
// and head SHA before a push, so waitForTriggeredRunForHead can tell a run this
// push created apart from a terminal run an earlier push left behind. Scoping to
// the head keeps this lookup, and the poll that reuses the same method, bounded
// to the handful of runs for one head rather than the repo's whole history.
func runIDsForHead(client *ipc.Client, repoID, branch, headSHA string) (map[string]struct{}, error) {
	runs, err := runsForHead(client, repoID, branch, headSHA)
	if err != nil {
		return nil, err
	}
	ids := make(map[string]struct{}, len(runs))
	for _, run := range runs {
		ids[run.ID] = struct{}{}
	}
	return ids, nil
}

func runsForHead(client *ipc.Client, repoID, branch, headSHA string) ([]ipc.RunInfo, error) {
	var result ipc.GetRunsResult
	if err := client.Call(ipc.MethodGetRunsForHead, &ipc.GetRunsForHeadParams{RepoID: repoID, Branch: branch, HeadSHA: headSHA}, &result); err != nil {
		return nil, err
	}
	return result.Runs, nil
}

// waitForTriggeredRunForHead waits for the run created by this trigger. The
// active-run lookup handles normal execution; the head lookup catches a run
// that fails before it can be observed as active. priorRunIDs prevents an
// up-to-date push from attaching to a terminal run created by an earlier one.
func waitForTriggeredRunForHead(ctx context.Context, client *ipc.Client, repoID, branch, headSHA string, priorRunIDs map[string]struct{}, timeout time.Duration) (*ipc.RunInfo, error) {
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()

	poll := time.NewTicker(150 * time.Millisecond)
	defer poll.Stop()

	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var result ipc.GetActiveRunResult
		if err := client.Call(ipc.MethodGetActiveRun, &ipc.GetActiveRunParams{RepoID: repoID, Branch: branch}, &result); err != nil {
			return nil, err
		}
		if run := activeRunInfoForHead(result.Run, headSHA); run != nil {
			return run, nil
		}
		if priorRunIDs != nil {
			runs, err := runsForHead(client, repoID, branch, headSHA)
			if err != nil {
				return nil, err
			}
			for i := range runs {
				run := &runs[i]
				if _, existed := priorRunIDs[run.ID]; !existed {
					return run, nil
				}
				break
			}
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-deadline.C:
			return nil, nil
		case <-poll.C:
		}
	}
}

func shouldRerunAfterNoActiveRun(pushErr error) bool {
	return pushErr == nil
}

func activeRunLookupParams(repoID, branch string) *ipc.GetActiveRunParams {
	return &ipc.GetActiveRunParams{RepoID: repoID, Branch: branch}
}

func rerunParams(repoID, branch string, skipSteps []types.StepName, skipReason, intent, baseBranch string) *ipc.RerunParams {
	return &ipc.RerunParams{RepoID: repoID, Branch: branch, SkipSteps: skipSteps, SkipReason: skipReason, Intent: intent, PRBaseBranch: baseBranch}
}

// conflictingActiveRunOmitIntent reports when --no-publish-intent would be
// discarded by reattaching to an in-flight run that was started without it,
// so the driving agent cannot believe the run omits the public Intent
// section while the active run will actually publish it.
func conflictingActiveRunOmitIntent(run *ipc.RunInfo, requested bool) error {
	if !requested || run == nil {
		return nil
	}
	if run.OmitIntent {
		return nil
	}
	return fmt.Errorf("active run %s is already in progress without --no-publish-intent", run.ID)
}

// emitLaunchReceipt writes the proof before driveRun subscribes, so callers
// retain the daemon-authored binding even if later driving blocks or fails.
func emitLaunchReceipt(cmd *cobra.Command, receipt ipc.LaunchReceipt) {
	fields := []toon.Field{
		toon.Field{Key: "run_id", Value: receipt.RunID},
		toon.Field{Key: "disposition", Value: receipt.Disposition},
		toon.Field{Key: "launch_nonce", Value: receipt.LaunchNonce},
		toon.Field{Key: "validation_generation", Value: receipt.ValidationGeneration},
		toon.Field{Key: "branch", Value: receipt.Branch},
		toon.Field{Key: "head_sha", Value: receipt.HeadSHA},
		toon.Field{Key: "submitted_head_sha", Value: receipt.SubmittedHeadSHA},
		toon.Field{Key: "intent_digest", Value: receipt.IntentDigest},
	}
	if receipt.ReviewerProfile != nil {
		fields = append(fields, toon.Field{Key: "reviewer_profile", Value: toon.NewObject(
			toon.Field{Key: "agent", Value: string(receipt.ReviewerProfile.Agent)},
			toon.Field{Key: "model", Value: receipt.ReviewerProfile.Model},
			toon.Field{Key: "effort", Value: string(receipt.ReviewerProfile.Effort)},
		)})
	}
	emitDoc(cmd, toon.Field{Key: "launch_receipt", Value: toon.NewObject(fields...)})
}

// driveRun subscribes to a run and reconciles authoritative state on transition
// events until it reaches an approval gate, a terminal state, or CI checks
// pass, streaming step transitions to progress (stderr). When
// autoApprove is set it resolves each gate and continues; otherwise it returns
// at the first gate so the caller can surface it for a human/agent decision.
//
// Auto-resolution means "agree to fix every finding": a gate with actionable
// findings is fixed (every finding selected), and the resulting fix_review is
// accepted; gates with only non-actionable findings are approved. Each step is
// fixed at most once so a finding the fix cannot clear converges to an approval
// instead of looping forever. Protected-path and Test unvalidated-work refusals
// always return their gate for an explicit response, including under --yes, as
// does a gate holding an open review question or an unreadable question history
// (pipeline.HasUnansweredReviewQuestion / HasUnreadableReviewQuestionHistory).
//
// The CI step keeps monitoring an open PR until a human merges or closes it, or
// explicitly hands it off (a live status the TUI shows), so it never reaches a
// terminal state on its own by default. An agent driving the run must not block
// on that human action, so
// once CI checks pass driveRun returns with ciReady=true: the change is
// validated and the PR is ready for a human to merge. The daemon keeps
// monitoring in the background. Under the opt-in ci.release_after_checks_pass
// the step finishes there instead and the run completes, so driveRun returns
// the terminal checks-passed outcome.
func driveRun(ctx context.Context, progress io.Writer, client *ipc.Client, socketPath, runID string, autoApprove bool) (run *ipc.RunInfo, ciReady bool, err error) {
	return driveRunSelected(ctx, progress, client, socketPath, runID, autoApprove, false)
}

// driveRunSelected is driveRun for a caller that may have selected its run by
// id, whose progress lines then name the run's clone for commands without a
// --run form.
func driveRunSelected(ctx context.Context, progress io.Writer, client *ipc.Client, socketPath, runID string, autoApprove, explicitRun bool) (run *ipc.RunInfo, ciReady bool, err error) {
	reconciler := newRunReconciler(&ipcRunStateSource{socketPath: socketPath}, runID)
	defer reconciler.Close()
	return driveRunScoped(ctx, progress, client, reconciler, runID, autoApprove, explicitRun)
}

func driveRunWithReconciler(ctx context.Context, progress io.Writer, client *ipc.Client, reconciler *runReconciler, runID string, autoApprove bool) (run *ipc.RunInfo, ciReady bool, err error) {
	return driveRunScoped(ctx, progress, client, reconciler, runID, autoApprove, false)
}

func driveRunScoped(ctx context.Context, progress io.Writer, client *ipc.Client, reconciler *runReconciler, runID string, autoApprove, explicitRun bool) (run *ipc.RunInfo, ciReady bool, err error) {
	pp := &progressPrinter{w: progress, seen: map[string]string{}}
	fixedSteps := map[string]bool{}
	pendingGate := ""
	for {
		run, err := reconciler.Next(ctx)
		if err != nil {
			return nil, false, err
		}
		if run == nil {
			return nil, false, fmt.Errorf("run %s not found", runID)
		}
		pp.update(run)

		rv := runViewFromIPC(run)
		if terminalStatus(rv.Status) {
			return run, false, nil
		}
		if gate, ok := rv.awaitingStep(); ok {
			if !autoApprove {
				return run, false, nil
			}
			if pipeline.HasReviewFixRoundLimit(gate.FindingsJSON) {
				fmt.Fprintf(progress, "%s: total fix-round budget exhausted; --yes leaves the remaining findings awaiting an explicit response\n", gate.Name)
				return run, false, nil
			}
			if pipeline.HasProtectedPathRefusal(gate.FindingsJSON) {
				fmt.Fprintf(progress, "%s: protected-path refusal requires an explicit response; --yes leaves this gate awaiting a response\n", gate.Name)
				return run, false, nil
			}
			// An open review question is resolved by an answer, so --yes has no
			// standing consent to give. Without this it had: the question is an
			// ask-user finding on the ordinary channel, so gateResolution
			// selected its id like any other and sent --action fix, handing the
			// FIXER the question text as work. It guessed an answer and edited
			// code, the rereview re-emitted the still-open question, and the
			// second gate was approved as already-fixed - pipeline-authored
			// changes derived from a question no human ever saw. Same carve-out
			// shape as the protected-path refusal above, and inert when the
			// review conversation is off, because a review-question finding
			// cannot exist then.
			if pipeline.HasUnansweredReviewQuestion(gate.FindingsJSON) {
				cloneNote := ""
				if explicitRun {
					cloneNote = fmt.Sprintf(" run in the clone of run %s, because `axi answer` has no --run form;", runID)
				}
				fmt.Fprintf(progress, "%s: an open review question needs an explicit answer (no-mistakes axi answer --question <id> --answer \"...\");%s --yes leaves this gate awaiting one\n", gate.Name, cloneNote)
				return run, false, nil
			}
			// The reviewer's question history could not be read in full, so
			// the gate asks a human to decide it: answers are refused, and a
			// fixer handed "decide this gate yourself" can only edit code and
			// converge on an approve. Keyed on the finding ID rather than the
			// review-question category, which this marker deliberately does not
			// carry because the answer-first help would be wrong for it.
			if pipeline.HasUnreadableReviewQuestionHistory(gate.FindingsJSON) {
				fmt.Fprintf(progress, "%s: the reviewer's question history could not be read in full, so only a human can decide this gate; --yes leaves it awaiting a response\n", gate.Name)
				return run, false, nil
			}
			if pipeline.HasUnvalidatedWorkRefusal(gate.FindingsJSON) {
				fmt.Fprintf(progress, "%s: unvalidated work in the run worktree requires an explicit response; --yes leaves this gate awaiting a response\n", gate.Name)
				return run, false, nil
			}
			gateKey := gate.Name + "\x00" + gate.Status
			if pendingGate == gateKey {
				// Duplicate or delayed events can race persistence after a response.
				// Keep waiting for an authoritative transition rather than answering
				// the same gate twice.
				continue
			}
			action, findingIDs := gateResolution(gate, fixedSteps[gate.Name])
			if action == types.ActionFix {
				fixedSteps[gate.Name] = true
			}
			if _, err := sendRespond(client, runID, types.StepName(gate.Name), action, findingIDs, nil, nil, nil, "", types.ResponseOriginAutoYes); err != nil {
				return nil, false, fmt.Errorf("auto-resolve %s: %w", gate.Name, err)
			}
			pendingGate = gateKey
			continue
		}
		pendingGate = ""
		// CI readiness is established but the PR is unmerged: hand control back
		// rather than waiting on a human merge. This holds even under autoApprove,
		// since the agent cannot approve away a human's merge.
		if ciReadyToMerge(rv) {
			return run, true, nil
		}
	}
}

// ciReadyToMerge reports whether the CI step is actively monitoring and the
// daemon has persisted checks-passed readiness.
func ciReadyToMerge(rv runView) bool {
	activity := cimonitor.FromAuthoritative(rv.CIReady, rv.CIReadyNoCI, nil)
	for _, s := range rv.Steps {
		if s.Name == string(types.StepCI) {
			return s.Status == string(types.StepStatusRunning) && activity.Ready
		}
	}
	return false
}

// gateResolution decides how --yes answers an approval gate. A gate with
// actionable findings (anything other than purely informational "no-op") is
// fixed with every finding selected, unless this step was already fixed once -
// in which case the gate is approved so the run converges instead of looping on
// a finding the fix cannot clear. Gates with only non-actionable findings, no
// findings, or actionable findings that carry no IDs (which a fix would resolve
// to zero selections) are approved.
func gateResolution(gate stepView, alreadyFixed bool) (types.ApprovalAction, []string) {
	if alreadyFixed || gate.Status == string(types.StepStatusFixReview) {
		return types.ActionApprove, nil
	}
	parsed, err := types.ParseFindingsJSON(gate.FindingsJSON)
	if err != nil || !types.HasActionableFindings(parsed) {
		return types.ActionApprove, nil
	}
	ids := make([]string, 0, len(parsed.Items))
	for _, f := range parsed.Items {
		if f.ID != "" {
			ids = append(ids, f.ID)
		}
	}
	if len(ids) == 0 {
		return types.ActionApprove, nil
	}
	return types.ActionFix, ids
}

// gateIdentity identifies the exact park a wait is leaving: the parked step's
// status and the round it parked at. The status alone cannot tell a re-park
// apart from the park just answered, since the next round can park at the same
// status before any wait observes the intervening running state. Every
// execution round is persisted before the step parks again (InsertStepRound),
// so a re-park always carries a higher round count. A daemon that reports no
// round count leaves both sides zero and degrades to the status-only check.
type gateIdentity struct {
	status string
	round  int
}

func (s stepView) identity() gateIdentity {
	return gateIdentity{status: s.Status, round: s.RoundCount}
}

// waitStepLeavesGate blocks until the named step leaves the gate we just
// answered, or the run terminates. This prevents a double-approve race:
// respond is asynchronous, so without waiting the next event reconciliation
// could still observe the same gate and approve it twice.
func waitStepLeavesGate(ctx context.Context, socketPath, runID, step string, gate gateIdentity) error {
	reconciler := newRunReconciler(&ipcRunStateSource{socketPath: socketPath}, runID)
	defer reconciler.Close()
	for {
		run, err := reconciler.Next(ctx)
		if err != nil {
			return err
		}
		if run == nil || terminalStatus(string(run.Status)) {
			return nil
		}
		for _, s := range run.Steps {
			if string(s.StepName) == step {
				if string(s.Status) != gate.status || s.RoundCount != gate.round {
					return nil
				}
				break
			}
		}
	}
}

func getRunInfo(ctx context.Context, socketPath, runID string) (*ipc.RunInfo, error) {
	return (&ipcRunStateSource{socketPath: socketPath}).Reconcile(ctx, runID)
}

// sendRespond issues an approval action to the daemon for a step and returns
// what it recorded. A response the daemon refused is returned as a
// *respondRefusalError - the gate is still parked and the response can be
// corrected.
func sendRespond(client *ipc.Client, runID string, step types.StepName, action types.ApprovalAction, findingIDs, ignoreFindingIDs []string, instructions map[string]string, added []types.Finding, approvalReason string, origin types.ResponseOrigin, coverage ...*ipc.CoverageBinding) (ipc.RespondResult, error) {
	params := &ipc.RespondParams{
		Origin:           origin,
		RunID:            runID,
		Step:             step,
		Action:           action,
		FindingIDs:       findingIDs,
		IgnoreFindingIDs: ignoreFindingIDs,
		Instructions:     instructions,
		// axi is the agent-driver surface: its --instructions are the
		// driving agent's fix guidance, never the user's own decision.
		InstructionsFromDriver: len(instructions) > 0,
		AddedFindings:          added,
		ApprovalReason:         approvalReason,
	}
	if len(coverage) == 1 {
		params.Coverage = coverage[0]
	}
	var result ipc.RespondResult
	if err := client.Call(ipc.MethodRespond, params, &result); err != nil {
		return ipc.RespondResult{}, err
	}
	if !result.OK {
		if result.Refusal != "" {
			return result, &respondRefusalError{refusal: result.Refusal, missing: result.Missing, help: result.Help}
		}
		return result, fmt.Errorf("daemon rejected the response")
	}
	return result, nil
}

// respondRefusalError carries a refusal the daemon reported for a response that
// left the gate parked.
type respondRefusalError struct {
	refusal string
	missing []string
	help    string
}

func (e *respondRefusalError) Error() string { return e.refusal }

// helpLines renders the refusal as the structured error's help entries: the
// daemon's own next action plus the missing pending IDs the response has to
// cover.
func (e *respondRefusalError) helpLines(runID string) []string {
	var help []string
	if len(e.missing) > 0 {
		help = append(help, fmt.Sprintf("Unaccounted finding IDs: %s - add them to --findings or --ignore", strings.Join(e.missing, ",")))
	}
	if e.help != "" {
		help = append(help, e.help)
	}
	if len(help) == 0 {
		help = append(help, "Run `no-mistakes axi status` to list the gate's finding IDs")
	}
	if runID != "" {
		for i := range help {
			help[i] = strings.ReplaceAll(help[i], "`no-mistakes axi status`", "`no-mistakes axi status"+runFlag(runID)+"`")
		}
	}
	return help
}

// respondDispositionFields renders what a response recorded for its gate. It is
// empty for actions that record no finding-level decision, so only a fix
// response is echoed.
func respondDispositionFields(result ipc.RespondResult) []toon.Field {
	if !result.OK || (result.Fixed == nil && result.Ignored == nil && result.Kept == nil) {
		return nil
	}
	fixed, ignored, kept := result.Fixed, result.Ignored, result.Kept
	if fixed == nil {
		fixed = []string{}
	}
	if ignored == nil {
		ignored = []string{}
	}
	if kept == nil {
		kept = []string{}
	}
	return []toon.Field{{Key: "recorded", Value: toon.NewObject(
		toon.Field{Key: "fixed", Value: fixed},
		toon.Field{Key: "ignored", Value: ignored},
		toon.Field{Key: "kept", Value: kept},
	)}}
}

// renderDriveResult prints the run snapshot plus one of: the active gate (exit
// 0, a normal decision point), a checks-passed outcome (exit 0, CI readiness is
// established by green checks or the trusted no_ci declaration and the PR is
// ready for a human to merge), or the terminal outcome (exit 0 when passed or
// handed off, exit 1 when blocked, failed, or cancelled). Successful outcomes also carry
// the fixes the pipeline applied and reporting instructions, so the agent
// closes the loop with the user instead of stopping at "it passed". lead
// fields, when given, open the document ahead of the run object, so a command
// that did something before driving (axi answer) reports it in the same return.
func renderDriveResult(cmd *cobra.Command, run *ipc.RunInfo, ciReady bool, lead ...toon.Field) error {
	return renderDriveResultForRun(cmd, run, ciReady, "", lead...)
}

// renderDriveResultForRun is renderDriveResult for a call that selected its run
// by id: the gate's follow-up commands carry that id.
func renderDriveResultForRun(cmd *cobra.Command, run *ipc.RunInfo, ciReady bool, runID string, lead ...toon.Field) error {
	rv := runViewFromIPC(run)
	fields := append(append([]toon.Field{}, lead...), runObjectField(rv))
	cloneScopedNote := func(help []string) []string {
		if runID == "" {
			return help
		}
		return append(help, fmt.Sprintf("The follow-up commands above (`no-mistakes rerun`, `axi run`, `axi sync`, and the bare `axi status`) have no --run form: run them in the clone of run %s", runID))
	}
	hasBranchSync := false
	if syncField := cachedBranchSyncField(cmd, run.ID); syncField != nil {
		fields = append(fields, *syncField)
		hasBranchSync = true
	}

	// CI readiness is established but the run is intentionally still monitoring
	// for a human merge. Report it as a distinct, successful outcome so the
	// agent stops and asks the user to review and merge instead of waiting.
	if ciReady {
		activity := cimonitor.FromAuthoritative(rv.CIReady, rv.CIReadyNoCI, nil)
		fields = append(fields, toon.Field{Key: "outcome", Value: "checks-passed"})
		merge := "CI checks passed - the PR is ready. Ask the user to review and merge it."
		if activity.DeclaredNoCI {
			merge = "Repository declares no CI (no_ci: true on the trusted default branch) and no checks are registered - treated as all checks passed. Ask the user to review and merge it."
		}
		if rv.PRURL != "" {
			merge = fmt.Sprintf("%s: %s", strings.TrimSuffix(merge, "."), rv.PRURL)
		}
		fixes := rv.fixRows()
		fields = appendFixesField(fields, fixes)
		help := append([]string{merge}, successReportHelp(fixes)...)
		if rv.TestOverrideReason != "" {
			help = append(help, "Report the approved Test exception, not a clean Test pass: "+rv.TestOverrideReason)
		}
		if hasBranchSync {
			help = append(help, branchSyncAgentGuidance)
		}
		help = cloneScopedNote(append(help, staleMonitorGuidance))
		fields = append(fields, toon.Field{Key: "help", Value: help})
		emitDoc(cmd, fields...)
		return nil
	}

	// The opt-in release verdict: only ci.release_after_checks_pass ends the run
	// at its checks verdict and releases the branch, so this shape reports the
	// same outcome word with the released contract instead of the
	// still-monitoring one.
	if rv.Status == string(types.RunChecksPassed) {
		activity := cimonitor.FromAuthoritative(rv.CIReady, rv.CIReadyNoCI, nil)
		fields = append(fields, toon.Field{Key: "outcome", Value: qualifyOutcome("checks-passed", rv)})
		fixes := rv.fixRows()
		fields = appendFixesField(fields, fixes)
		help := append([]string{checksPassedMergeLine(rv, activity)}, successReportHelp(fixes)...)
		if rv.CIOverrideReason != "" {
			help = append(help, fmt.Sprintf("A human approved past a live CI failure: %s", rv.CIOverrideReason))
		}
		if rv.TestOverrideReason != "" {
			help = append(help, "Report the approved Test exception, not a clean Test pass: "+rv.TestOverrideReason)
		}
		if hasBranchSync {
			help = append(help, branchSyncAgentGuidance)
		}
		help = cloneScopedNote(append(help, releasedChecksPassedGuidance))
		fields = append(fields, toon.Field{Key: "help", Value: help})
		emitDoc(cmd, fields...)
		return nil
	}

	if gate, ok := rv.awaitingStep(); ok {
		fields = append(fields, gateFieldsForRun(gate, runID)...)
		emitDoc(cmd, fields...)
		return nil
	}

	fields = append(fields, toon.Field{Key: "outcome", Value: outcomeForRun(rv)})
	if run.Error != nil && *run.Error != "" {
		fields = append(fields, toon.Field{Key: "error", Value: *run.Error})
	}

	if rv.Status == string(types.RunCompleted) || rv.Status == string(types.RunHandedOff) {
		fixes := rv.fixRows()
		fields = appendFixesField(fields, fixes)
		var help []string
		if rv.Status == string(types.RunHandedOff) {
			help = append(help, "Green CI monitoring ended explicitly for human review; the PR remains open and was not merged or cancelled.")
		}
		if rv.CIOverrideReason != "" {
			help = append(help, fmt.Sprintf("A human approved past a live CI failure: %s", rv.CIOverrideReason))
		}
		if rv.TestOverrideReason != "" {
			help = append(help, "Report the approved Test exception, not a clean Test pass: "+rv.TestOverrideReason)
		}
		if len(rv.automaticSkips()) > 0 {
			help = append(help, "Publication or CI verification did not run (see `run.automatic_skips` and `run.head_sha`). Report the missing evidence and its cause; this outcome does not establish CI readiness or a code failure.")
		}
		if rv.PRURL != "" {
			help = append(help, fmt.Sprintf("Open the PR: %s", rv.PRURL))
		}
		help = append(help, successReportHelp(fixes)...)
		if hasBranchSync {
			help = cloneScopedNote(append(help, branchSyncAgentGuidance))
		}
		fields = append(fields, toon.Field{Key: "help", Value: help})
		emitDoc(cmd, fields...)
		return nil
	}

	if rv.Status == string(types.RunCIMonitorInterrupted) {
		help := []string{"The daemon restarted while monitoring CI; the PR remains open and was not marked failed."}
		if rv.PRURL != "" {
			help = append(help, fmt.Sprintf("Open the PR: %s", rv.PRURL))
		}
		fields = append(fields, toon.Field{Key: "help", Value: help})
		emitDoc(cmd, fields...)
		return nil
	}

	help := []string{preserveGateFixCommitsGuidance}
	if hasBranchSync {
		help = cloneScopedNote(append(help, branchSyncAgentGuidance))
	}
	if rv.PRURL != "" {
		help = append([]string{fmt.Sprintf("Open the PR: %s", rv.PRURL)}, help...)
	}
	fields = append(fields, toon.Field{Key: "help", Value: help})
	emitDoc(cmd, fields...)
	return &exitError{code: 1}
}

// checksPassedMergeLine is the shared "checks passed, the PR is ready for a
// human to merge" sentence, used both at the opt-in monitor's stopping point
// and by a run that reached its validation verdict and released the lane.
func checksPassedMergeLine(rv runView, activity cimonitor.Activity) string {
	merge := "CI checks passed - the PR is ready. Ask the user to review and merge it."
	if activity.DeclaredNoCI {
		merge = "Repository declares no CI (no_ci: true on the trusted default branch) and no checks are registered - treated as all checks passed. Ask the user to review and merge it."
	}
	if rv.PRURL != "" {
		merge = fmt.Sprintf("%s: %s", strings.TrimSuffix(merge, "."), rv.PRURL)
	}
	return merge
}

// appendFixesField adds a fixes table when the pipeline applied any fixes.
func appendFixesField(fields []toon.Field, fixes []fixRow) []toon.Field {
	if len(fixes) == 0 {
		return fields
	}
	return append(fields, toon.Field{Key: "fixes", Value: fixes})
}

// successReportHelp returns the reporting instructions for a successful
// outcome: always summarize the run for the user, and when the pipeline
// applied fixes, own the misses and list every fix for the user's review.
func successReportHelp(fixes []fixRow) []string {
	help := []string{"Summarize this pipeline run for the user in a concise, easily readable format: what was validated and what was found."}
	if len(fixes) > 0 {
		help = append(help, "The pipeline fixed findings the original change missed (see `fixes`) - acknowledge the misses and list each fix so the user can review them.")
	}
	help = append(help, preserveGateFixCommitsGuidance)
	return help
}

// legacyApprovalReasonRefusal is what a daemon that predates `--action abort`
// answers to the reason an abort carries: it only accepted one for a Test
// approval. It refused before recording anything, so the gate stays parked.
const legacyApprovalReasonRefusal = "an approval reason applies only to Test approval"

// legacySkipReasonRefusal is what every daemon that predates skip reasons
// answers to the reason a skip carries. It refused before recording anything,
// so the gate stays parked.
const legacySkipReasonRefusal = "applies only to Test approval"

// testApprovalIsException reports whether approving a Test gate parked on
// findingsJSON records a Test exception, which requires the operator's
// reason: a failing configured commands.test, or a condition
// types.TestApprovalException names. An unreadable payload counts as one, so
// the refusal fails toward asking for a reason.
func testApprovalIsException(findingsJSON string) bool {
	findings, err := types.ParseFindingsJSON(findingsJSON)
	if err != nil || types.TestApprovalException(findings) != "" {
		return true
	}
	for _, item := range findings.Items {
		if item.Category == types.FindingCategoryTestCommand {
			return true
		}
	}
	return false
}

func newAxiRespondCmd() *cobra.Command {
	var action, step, findings, ignore, instructions, instructionsFile, addFinding, addFindingFile, reason, runID string
	var autoYes bool
	var wait time.Duration

	cmd := &cobra.Command{
		Use:   "respond",
		Short: "Answer the current approval gate and continue the run",
		Long: "Sends approve/fix/skip/abort/complete-coverage for the step currently awaiting approval, then\n" +
			"blocks until the next gate, CI-ready decision point, or final outcome.\n" +
			"With no flags it answers the active run on the current branch. Pass\n" +
			"--run <id> to answer a specific run by its id from anywhere - including\n" +
			"outside its worktree; it is refused when the id is unknown or the run is\n" +
			"not parked at a gate, and never answers a different run.\n\n" +
			"With --action fix, declines are explicit: every finding the gate shows must\n" +
			"be listed in --findings or --ignore, or the response is refused and the gate\n" +
			"stays parked. A finding an earlier round of the same step already decided may\n" +
			"be omitted to keep that decision, and naming one that round chose to fix in\n" +
			"--ignore is refused too: reverting an applied fix is out of scope for a gate\n" +
			"response. The recorded dispositions (fixed, ignored, kept) are echoed in the\n" +
			"output.\n\n" +
			"--reason records why. It is required with --action skip, with --action\n" +
			"abort, and with --action approve on a Test gate whose approval is a Test\n" +
			"exception (a failing configured commands.test, a no-go or inconclusive\n" +
			"verdict, or a budget-cut Test turn). The reason is recorded on the step,\n" +
			"and a skip or Test exception is listed with it in the PR attestation.\n\n" +
			"With --action abort, the operator rejects the parked gate: the round is\n" +
			"recorded as declined, the step fails as \"aborted by user: <reason>\", and the\n" +
			"run ends failed. --reason is required and is kept in the step error and the\n" +
			"run error. No fix round starts and nothing is approved or pushed. Saved\n" +
			"commits, findings and evidence stay available, but the failed run removes its\n" +
			"worktree, so save any uncommitted edits first. Return branch custody through\n" +
			"the structured branch_sync next_action in the output. Unlike `axi abort`,\n" +
			"which cancels whatever the run is doing, this records a rejection at one\n" +
			"gate and is refused unless the run is parked there.\n\n" +
			"Warning: inline text is expanded by your shell; backticks can execute commands\n" +
			"and silently replace content. Use --instructions-file or --add-finding-file\n" +
			"for text containing backticks, quotes, or newlines. Use --instructions - or --add-finding - to read\n" +
			"stdin until EOF, cancellation, or --wait; file paths are literal (including '-').\n\n" +
			"--wait bounds this hold (default 8m) so an agent harness with a 10-minute\n" +
			"tool cap gets a structured return instead of an unbounded hang. Elapsed wait\n" +
			"is not a failed run: inspect with axi status and reattach. A slow live daemon\n" +
			"is retried after a health probe rather than reported as I/O failure.\n\n" +
			preserveGateFixCommitsGuidance,
		Args:          cobra.NoArgs,
		SilenceErrors: true,
		SilenceUsage:  true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return trackAxiSurface("axi-respond", "/axi/respond", telemetry.Fields{
				"action":   sanitizeAxiTelemetryAction(action),
				"auto_yes": autoYes,
			}, func() error {
				return runAxiRespond(cmd, respondArgs{
					action:           action,
					step:             step,
					findings:         findings,
					ignore:           ignore,
					instructions:     instructions,
					instructionsFile: instructionsFile,
					addFinding:       addFinding,
					addFindingFile:   addFindingFile,
					reason:           reason,
					autoYes:          autoYes,
					wait:             wait,
					runID:            strings.TrimSpace(runID),
					runFlagSet:       cmd.Flags().Changed("run"),
				})
			})
		},
	}
	cmd.Flags().StringVar(&action, "action", "", "approve | fix | skip | abort | complete-coverage (required)")
	cmd.Flags().StringVar(&runID, "run", "", "answer this run id directly, without resolving the current branch or worktree")
	cmd.Flags().StringVar(&step, "step", "", "step to respond to (default: the step awaiting approval)")
	cmd.Flags().StringVar(&findings, "findings", "", "comma-separated finding IDs to fix (with --action fix)")
	cmd.Flags().StringVar(&ignore, "ignore", "", "comma-separated finding IDs to decline (with --action fix); every finding the gate shows must be in --findings or --ignore unless an earlier round of this step already decided it, and a finding that round chose to fix cannot be declined")
	cmd.Flags().StringVar(&instructions, "instructions", "", "guidance applied to selected findings; '-' reads stdin (exclusive with --instructions-file)")
	cmd.Flags().StringVar(&instructionsFile, "instructions-file", "", "read fix guidance from a file (exclusive with --instructions)")
	cmd.Flags().StringVar(&reason, "reason", "", "operator's reason, required with --action skip, --action abort, and a Test exception approval (--step test --action approve)")
	cmd.Flags().StringVar(&addFinding, "add-finding", "", "JSON finding object to add and fix; '-' reads stdin (exclusive with --add-finding-file)")
	cmd.Flags().StringVar(&addFindingFile, "add-finding-file", "", "read JSON finding object from a file (exclusive with --add-finding)")
	cmd.Flags().BoolVarP(&autoYes, "yes", "y", false, "auto-resolve subsequent eligible gates until a decision point or outcome; protected-path and Test unvalidated-work refusals require an explicit response, and an open review question requires `axi answer`")
	bindAxiWaitFlag(cmd, &wait)
	return cmd
}

type respondArgs struct {
	action           string
	step             string
	findings         string
	ignore           string
	instructions     string
	instructionsFile string
	addFinding       string
	addFindingFile   string
	reason           string
	autoYes          bool
	wait             time.Duration
	runID            string
	runFlagSet       bool
}

func runAxiRespond(cmd *cobra.Command, ra respondArgs) error {
	if ra.runFlagSet && ra.runID == "" {
		return emitError(cmd, 2, "--run requires a run id; an empty value would answer the current branch's run instead",
			"Pass `--run <id>`, or omit --run to answer the active run of the current branch")
	}
	if err := validateAxiWait(ra.wait); err != nil {
		return emitError(cmd, 2, err.Error(), "Pass a positive duration such as --wait 8m")
	}
	ctx := cmd.Context()
	driveCtx, cancel, err := boundAxiWait(ctx, ra.wait)
	if err != nil {
		return emitError(cmd, 2, err.Error(), "Pass a positive duration such as --wait 8m")
	}
	defer cancel()

	respondCmd := "no-mistakes axi respond" + runFlag(ra.runID)
	act := types.ApprovalAction(strings.TrimSpace(ra.action))
	switch act {
	case types.ActionApprove, types.ActionFix, types.ActionSkip, types.ActionAbort, types.ActionCompleteCoverage:
	case "":
		return emitError(cmd, 2, "--action is required",
			"Run `"+respondCmd+" --action approve|fix|skip|abort`")
	default:
		return emitError(cmd, 2, fmt.Sprintf("unknown action %q", ra.action),
			"Valid actions: approve, fix, skip, abort, complete-coverage")
	}
	if act == types.ActionCompleteCoverage && (ra.autoYes || ra.findings != "" || ra.ignore != "" || ra.instructions != "" || ra.addFinding != "" || ra.reason != "") {
		return emitError(cmd, 2, "complete-coverage cannot approve subsequent gates or change findings")
	}

	instructionsStdin := cmd.Flags().Changed("instructions") && ra.instructions == "-"
	findingStdin := cmd.Flags().Changed("add-finding") && ra.addFinding == "-"
	if instructionsStdin && findingStdin {
		return emitError(cmd, 2, "only one respond input may read stdin")
	}
	resolvedInstructions, err := resolveAxiRespondInput(driveCtx, cmd, "instructions", ra.instructions, ra.instructionsFile)
	if err != nil {
		if isAxiWaitElapsed(ctx, driveCtx, err) {
			return emitAxiWaitElapsedForRun(cmd, ra.wait, ra.runID, respondCmd+" --action approve|fix|skip")
		}
		return emitError(cmd, 2, err.Error())
	}
	resolvedFinding, err := resolveAxiRespondInput(driveCtx, cmd, "add-finding", ra.addFinding, ra.addFindingFile)
	if err != nil {
		if isAxiWaitElapsed(ctx, driveCtx, err) {
			return emitAxiWaitElapsedForRun(cmd, ra.wait, ra.runID, respondCmd+" --action approve|fix|skip")
		}
		return emitError(cmd, 2, err.Error())
	}
	if act != types.ActionFix && (cmd.Flags().Changed("instructions-file") || cmd.Flags().Changed("add-finding-file")) {
		return emitError(cmd, 2, "--instructions-file and --add-finding-file apply only to --action fix")
	}

	var env *axiEnv
	runID := ra.runID
	if runID != "" {
		env, err = openAxiEnvWithOptions(axiEnvOptions{ensureDaemonConn: true, deferGlobalConfigErrorForRunningDaemon: true, explicitRunID: runID})
		if err != nil {
			return emitError(cmd, 1, err.Error())
		}
		defer env.close()
	} else {
		env, err = openAxiDaemonEnv()
		if err != nil {
			return emitError(cmd, 1, err.Error(), repoInitHelp(err)...)
		}
		defer env.close()
		branch, err := git.CurrentBranch(ctx, ".")
		if err != nil {
			return emitError(cmd, 1, fmt.Sprintf("get current branch: %v", err))
		}

		var active ipc.GetActiveRunResult
		source := &ipcRunStateSource{socketPath: env.p.Socket()}
		if err := source.callWithSlowReplyRetry(driveCtx, ipc.MethodGetActiveRun, activeRunLookupParams(env.repo.ID, branch), &active); err != nil {
			if isAxiWaitElapsed(ctx, driveCtx, err) {
				return emitAxiWaitElapsed(cmd, ra.wait, "no-mistakes axi respond --action approve|fix|skip")
			}
			return emitError(cmd, 1, fmt.Sprintf("get active run: %v", err))
		}
		if active.Run == nil {
			return emitError(cmd, 1, "no active run to respond to",
				"Run `no-mistakes axi run --intent \"...\"` to start one")
		}
		runID = active.Run.ID
	}

	run, err := getRunInfo(driveCtx, env.p.Socket(), runID)
	if err != nil {
		if isAxiWaitElapsed(ctx, driveCtx, err) {
			return emitAxiWaitElapsedForRun(cmd, ra.wait, ra.runID, respondCmd+" --action approve|fix|skip")
		}
		if ra.runID != "" && isExactRunNotFound(err, runID) {
			return emitError(cmd, 1, fmt.Sprintf("no run with id %s", runID),
				"Check the run id; `no-mistakes axi status`, run in a clone of the repository, lists its runs")
		}
		return emitError(cmd, 1, fmt.Sprintf("load run: %v", err))
	}
	if run == nil {
		return emitError(cmd, 1, "load run: daemon returned no run")
	}
	if run.ID != runID {
		return emitError(cmd, 1, fmt.Sprintf("load run: daemon returned run %s instead of the requested run %s", run.ID, runID))
	}
	rv := runViewFromIPC(run)
	if ra.runID != "" {
		if _, ok := rv.awaitingStep(); !ok {
			return emitError(cmd, 1, fmt.Sprintf("run %s is not parked at a gate (status: %s)", runID, run.Status),
				"Run `no-mistakes axi status --run "+runID+"` to see the run state")
		}
	}

	stepName := types.StepName(strings.TrimSpace(ra.step))
	if stepName == "" {
		gate, ok := rv.awaitingStep()
		if !ok {
			return emitError(cmd, 1, "no step is awaiting approval",
				"Run `no-mistakes axi status"+runFlag(ra.runID)+"` to see the run state")
		}
		stepName = types.StepName(gate.Name)
	}

	reason := ra.reason
	switch {
	case act == types.ActionAbort:
		reason = strings.TrimSpace(reason)
		if reason == "" {
			return emitError(cmd, 2, "--action abort requires --reason <text>: the rejection is recorded with the operator's reason",
				"Run `"+respondCmd+" --action abort --reason \"why this gate is rejected\"`")
		}
	case act == types.ActionSkip:
		reason = strings.TrimSpace(reason)
		if reason == "" {
			return emitError(cmd, 2, "--action skip requires --reason <text>: the skip is recorded with the operator's reason",
				"Run `"+respondCmd+" --action skip --reason \"why this step is skipped\"`")
		}
	case act == types.ActionApprove && stepName == types.StepTest:
		if strings.TrimSpace(reason) == "" && testApprovalIsException(rv.step(stepName).FindingsJSON) {
			return emitError(cmd, 2, "approving this Test gate records a Test exception, which requires --reason <text>: the approval is recorded with the operator's reason",
				"Run `"+respondCmd+" --step test --action approve --reason \"why the change ships without this validation\"`, or use fix, skip, or abort")
		}
	case ra.reason != "":
		return emitError(cmd, 2, "--reason applies only to --action approve on the Test step, --action skip, or --action abort")
	}
	if act == types.ActionCompleteCoverage && stepName != types.StepReview {
		return emitError(cmd, 2, "complete-coverage applies only to a parked Review")
	}

	findingIDs := splitCSV(ra.findings)
	ignoreIDs := splitCSV(ra.ignore)
	var instructions map[string]string
	var added []types.Finding

	if act == types.ActionFix {
		if len(findingIDs) == 0 && resolvedFinding == "" && len(ignoreIDs) == 0 {
			return emitError(cmd, 2, "--action fix requires --findings <id,...>, --ignore <id,...>, or --add-finding <json>",
				"Run `no-mistakes axi status"+runFlag(ra.runID)+"` to list finding IDs")
		}
		if strings.TrimSpace(resolvedInstructions) != "" && len(findingIDs) > 0 {
			if !cmd.Flags().Changed("instructions-file") && ra.instructions != "-" {
				resolvedInstructions = strings.TrimSpace(resolvedInstructions) // retain inline behavior
			}
			instructions = make(map[string]string, len(findingIDs))
			for _, id := range findingIDs {
				instructions[id] = resolvedInstructions
			}
		}
		if resolvedFinding != "" {
			f, err := parseAddFinding(resolvedFinding)
			if err != nil {
				return emitError(cmd, 2, fmt.Sprintf("invalid --add-finding: %v", err),
					`Expected a JSON object, e.g. {"description":"...","action":"auto-fix"}`)
			}
			added = append(added, f)
		}
	} else if len(ignoreIDs) > 0 || ra.findings != "" {
		return emitError(cmd, 2, "--findings and --ignore apply only to --action fix")
	}

	var coverage *ipc.CoverageBinding
	if act == types.ActionCompleteCoverage {
		for _, s := range run.Steps {
			if s.StepName == stepName {
				coverage = &ipc.CoverageBinding{HeadSHA: run.HeadSHA, StepResultID: s.ID, RoundID: s.LatestRoundID}
			}
		}
		if coverage == nil || coverage.RoundID == "" {
			return emitError(cmd, 1, "daemon did not provide a bound review round for coverage continuation")
		}
	}
	result, err := sendRespond(env.client, runID, stepName, act, findingIDs, ignoreIDs, instructions, added, reason, types.ResponseOriginInteractive, coverage)
	if err != nil {
		var refusal *respondRefusalError
		if errors.As(err, &refusal) {
			return emitError(cmd, 2, refusal.refusal, refusal.helpLines(ra.runID)...)
		}
		if act == types.ActionSkip && strings.Contains(err.Error(), legacySkipReasonRefusal) {
			return emitError(cmd, 1, "the running daemon is too old to record a skip reason; nothing was recorded",
				"A plain `no-mistakes daemon restart` refuses while runs are active and lists every run, in all repositories, that a restart would interrupt: read that list, then run `no-mistakes daemon restart --force` so the current binary serves it, and send the skip again")
		}
		if act == types.ActionAbort && strings.Contains(err.Error(), legacyApprovalReasonRefusal) {
			return emitError(cmd, 1, "the running daemon is too old to record an abort reason; nothing was recorded",
				"A plain `no-mistakes daemon restart` refuses while runs are active and lists every run, in all repositories, that a restart would interrupt: read that list, then run `no-mistakes daemon restart --force` so the current binary serves it, and send the abort again")
		}
		return emitError(cmd, 1, fmt.Sprintf("respond to %s: %v", stepName, err))
	}
	// Echo what the response recorded. It is led into every output this
	// successful call can produce - the next gate, checks-passed, a terminal
	// outcome, or the bounded wait elapsing - so a driver always sees the
	// dispositions of the decision it just made.
	lead := respondDispositionFields(result)
	if act == types.ActionAbort {
		lead = append(lead, toon.Field{Key: "rejected", Value: toon.NewObject(
			toon.Field{Key: "run", Value: runID},
			toon.Field{Key: "step", Value: string(stepName)},
			toon.Field{Key: "reason", Value: reason},
		)})
	}

	// Let the executor consume the response before we re-read state, so we
	// don't immediately observe the same gate we just answered.
	if err := waitStepLeavesGate(driveCtx, env.p.Socket(), runID, string(stepName), gateIdentityFor(rv, string(stepName))); err != nil {
		if isAxiWaitElapsed(ctx, driveCtx, err) {
			return emitAxiWaitElapsedForRun(cmd, ra.wait, ra.runID, "no-mistakes axi run", lead...)
		}
		return emitError(cmd, 1, fmt.Sprintf("wait for %s: %v", stepName, err))
	}

	final, ciReady, err := driveRunSelected(driveCtx, cmd.ErrOrStderr(), env.client, env.p.Socket(), runID, ra.autoYes, ra.runID != "")
	if err != nil {
		if isAxiWaitElapsed(ctx, driveCtx, err) {
			return emitAxiWaitElapsedForRun(cmd, ra.wait, ra.runID, "no-mistakes axi run", lead...)
		}
		return emitError(cmd, 1, fmt.Sprintf("drive run: %v", err))
	}
	return renderDriveResultForRun(cmd, final, ciReady, ra.runID, lead...)
}

// gateIdentityFor returns the identity of step's current park in rv, defaulting
// to the awaiting-approval status so the post-respond wait still functions if
// the step was not found.
func gateIdentityFor(rv runView, step string) gateIdentity {
	for _, s := range rv.Steps {
		if s.Name == step {
			return s.identity()
		}
	}
	return gateIdentity{status: string(types.StepStatusAwaitingApproval)}
}

func newAxiAbortCmd() *cobra.Command {
	var runID string
	cmd := &cobra.Command{
		Use:   "abort",
		Short: "Cancel the active pipeline run",
		Long: "Cancel a pipeline run. With no flags, cancels the active run on the\n" +
			"current branch. Pass --run <id> to cancel a specific run by its id from\n" +
			"anywhere - including outside its worktree - so an orphaned CI monitor\n" +
			"(e.g. after a worktree was torn down) can be reaped deterministically.\n\n" +
			"While a run is active, do NOT abort (or rerun) to go fix a finding\n" +
			"yourself - that discards the pipeline's in-flight work and forces a full\n" +
			"re-validation. abort and rerun are for between runs (after a failed or\n" +
			"cancelled outcome), never to circumvent a gate.\n\n" +
			preserveGateFixCommitsGuidance,
		Args:          cobra.NoArgs,
		SilenceErrors: true,
		SilenceUsage:  true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return trackAxiSurface("axi-abort", "/axi/abort", nil, func() error {
				return runAxiAbort(cmd, strings.TrimSpace(runID))
			})
		},
	}
	cmd.Flags().StringVar(&runID, "run", "", "cancel this run id directly, without resolving the current branch or worktree")
	return cmd
}

func runAxiAbort(cmd *cobra.Command, runID string) error {
	if runID != "" {
		return runAxiAbortByRunID(cmd, runID)
	}

	ctx := cmd.Context()
	env, err := openAxiDaemonEnv()
	if err != nil {
		return emitError(cmd, 1, err.Error(), repoInitHelp(err)...)
	}
	defer env.close()
	branch, err := git.CurrentBranch(ctx, ".")
	if err != nil {
		return emitError(cmd, 1, fmt.Sprintf("get current branch: %v", err))
	}

	var active ipc.GetActiveRunResult
	if err := env.client.Call(ipc.MethodGetActiveRun, activeRunLookupParams(env.repo.ID, branch), &active); err != nil {
		return emitError(cmd, 1, fmt.Sprintf("get active run: %v", err))
	}

	if active.Run == nil {
		// Idempotent: nothing to abort is a successful no-op that still
		// reports the branch's current structured ownership state, so a
		// repeated abort returns the same final truth as the aborting call.
		fields := []toon.Field{
			{Key: "aborted", Value: false},
			{Key: "detail", Value: "no active run (no-op)"},
		}
		if state := inspectAxiBranchSync(ctx, env); relevantCachedSyncState(state) {
			fields = append(fields, branchSyncField(state))
		}
		emitDoc(cmd, fields...)
		return nil
	}

	var result ipc.CancelRunResult
	if err := env.client.Call(ipc.MethodCancelRun, &ipc.CancelRunParams{RunID: active.Run.ID}, &result); err != nil {
		return emitError(cmd, 1, fmt.Sprintf("abort run: %v", err))
	}
	// Success and the final ownership state may only be reported after the
	// exact run positively confirmed terminal quiescence; anything else exits
	// nonzero with the unconfirmed contract.
	final, confirmed, reason := waitForTerminalRun(ctx, env.client, active.Run.ID, abortStateWaitTimeout)
	if !confirmed {
		return emitUnconfirmedAbort(cmd, active.Run.ID, active.Run.Branch, reason, runViewPtrFromIPC(final), true)
	}
	fields := []toon.Field{
		toon.Field{Key: "aborted", Value: true},
		toon.Field{Key: "run", Value: active.Run.ID},
		toon.Field{Key: "branch", Value: active.Run.Branch},
		toon.Field{Key: "run_status", Value: string(final.Status)},
	}
	state := inspectAxiBranchSync(ctx, env)
	if state.Pipeline.RunID == active.Run.ID && relevantCachedSyncState(state) {
		fields = append(fields, branchSyncField(state))
	}
	help := []string{
		"Run `no-mistakes axi sync --check` before any local follow-up commit - a cancelled run can leave unpublished pipeline commits preserved in the local gate, and the check offers the guarded custody recovery",
	}
	if state.Pipeline.RunID == active.Run.ID {
		switch {
		case state.NextAction != nil:
			help = []string{
				"Run `" + state.NextAction.Command + "`",
				branchSyncAgentGuidance,
			}
		case state.State == branchsync.StateUserOwned:
			help = []string{
				"Cancellation released this branch: the exact branch and head are yours and immediately usable - no sync action is needed",
			}
		}
	}
	fields = append(fields,
		toon.Field{Key: "help", Value: help},
	)
	emitDoc(cmd, fields...)
	return nil
}

// waitForTerminalRun polls until the exact run reports a terminal status.
// confirmed is true only when a fresh read positively proved terminal
// quiescence; a cancelled context, an exhausted bounded wait, or a failed
// status read returns the last observed run state (possibly nil) with
// confirmed false and a reason naming what prevented confirmation. Callers
// must never present a completed abort or authoritative final ownership
// guidance without confirmed true.
func waitForTerminalRun(ctx context.Context, client *ipc.Client, runID string, timeout time.Duration) (run *ipc.RunInfo, confirmed bool, reason string) {
	waitCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	var last *ipc.RunInfo
	for {
		remaining := timeout
		if deadline, ok := waitCtx.Deadline(); ok {
			remaining = time.Until(deadline)
			if remaining <= 0 {
				return last, false, fmt.Sprintf("the run did not report a terminal state within the bounded %s wait", timeout)
			}
		}
		var result ipc.GetRunResult
		err := client.CallWithContext(waitCtx, ipc.MethodGetRun, &ipc.GetRunParams{RunID: runID}, &result, remaining)
		if err != nil {
			switch waitCtx.Err() {
			case context.Canceled:
				return last, false, "the in-flight run state read was cancelled before a terminal state was observed"
			case context.DeadlineExceeded:
				return last, false, fmt.Sprintf("the in-flight run state read did not complete within the bounded %s wait", timeout)
			default:
				var timeoutErr interface{ Timeout() bool }
				if errors.As(err, &timeoutErr) && timeoutErr.Timeout() {
					return last, false, fmt.Sprintf("the in-flight run state read did not complete within the bounded %s wait", timeout)
				}
				return last, false, fmt.Sprintf("the run state could not be read: %v", err)
			}
		}
		observed := result.Run
		if observed == nil {
			return last, false, "the run state response did not identify a run"
		}
		if observed.ID != runID {
			return last, false, fmt.Sprintf("the run state response identified run %s instead of the requested run %s", observed.ID, runID)
		}
		last = observed
		if terminalStatus(string(observed.Status)) {
			return observed, true, ""
		}
		select {
		case <-waitCtx.Done():
			if waitCtx.Err() == context.Canceled {
				return last, false, "the wait was cancelled before a terminal state was observed"
			}
			return last, false, fmt.Sprintf("the run did not report a terminal state within the bounded %s wait", timeout)
		case <-ticker.C:
		}
	}
}

// emitUnconfirmedAbort reports the accepted not-yet-quiescent abort contract:
// terminal quiescence is unconfirmed, so the command exits nonzero, includes
// the last structured run state when one is available, and presents no
// completed-abort claim and no authoritative user-owned or recoverable
// ownership guidance. requested records whether a cancellation request
// actually reached the daemon; a daemon-unavailable path never requested one
// and must not claim it did.
func emitUnconfirmedAbort(cmd *cobra.Command, runID, branch, reason string, last *runView, requested bool) error {
	message := fmt.Sprintf("cancellation was requested for run %s, but terminal quiescence is unconfirmed: %s", runID, reason)
	if !requested {
		message = fmt.Sprintf("cancellation could not be requested for run %s, and terminal quiescence is unconfirmed: %s", runID, reason)
	}
	fields := []toon.Field{
		{Key: "error", Value: message},
		{Key: "cancellation_requested", Value: requested},
		{Key: "terminal_confirmed", Value: false},
		{Key: "run", Value: runID},
	}
	if branch != "" {
		fields = append(fields, toon.Field{Key: "branch", Value: branch})
	}
	if last != nil {
		fields = append(fields, runObjectFieldWithKey("run_state", *last))
	}
	fields = append(fields, toon.Field{Key: "help", Value: []string{
		"Run `no-mistakes axi status --run " + runID + "` to observe the run until it reports a terminal status",
		"Re-run `no-mistakes axi abort` once the daemon is reachable; a repeated abort is an idempotent no-op",
		"Do not treat the branch as released or recoverable until a terminal status is confirmed",
	}})
	emitDoc(cmd, fields...)
	return &exitError{code: 1}
}

// runAxiAbortByRunID cancels a run by its id directly via the daemon, without
// resolving a repo, branch, or worktree. This is how an orphaned monitor run -
// one whose worktree was torn down before the PR merged - gets reaped from
// outside. A stopped daemon is never started: the durable database record then
// decides whether the exact run is terminal, still nonterminal, or unknown.
// Likewise, a daemon's no-active-run response is resolved through one bounded
// durable-state read before this command reports success.
func runAxiAbortByRunID(cmd *cobra.Command, runID string) error {
	p, err := paths.New()
	if err != nil {
		return emitError(cmd, 1, fmt.Sprintf("resolve paths: %v", err))
	}
	if err := p.EnsureDirs(); err != nil {
		return emitError(cmd, 1, fmt.Sprintf("create directories: %v", err))
	}

	if alive, _ := daemon.IsRunning(p); !alive {
		return resolveDaemonDownAbortTruth(cmd, p, runID)
	}

	client, err := ipc.Dial(p.Socket())
	if err != nil {
		return emitError(cmd, 1, fmt.Sprintf("connect to daemon: %v", err))
	}
	defer client.Close()

	var result ipc.CancelRunResult
	if err := client.Call(ipc.MethodCancelRun, &ipc.CancelRunParams{RunID: runID}, &result); err != nil {
		// The daemon reports an unknown/inactive run id as "no active run
		// <id>". That result alone is not terminal truth: resolve the exact
		// run's durable state before deciding between the idempotent
		// terminal no-op, the documented unknown-id no-op, and the nonzero
		// terminal-unconfirmed contract.
		if strings.Contains(err.Error(), "no active run") {
			return resolveInactiveAbortTruth(cmd, client, runID)
		}
		return emitError(cmd, 1, fmt.Sprintf("abort run: %v", err))
	}
	// Explicit --run cancellation carries the same quiescence contract as the
	// ordinary surface: no completed abort without a positively confirmed
	// terminal state for the exact run.
	final, confirmed, reason := waitForTerminalRun(cmd.Context(), client, runID, abortStateWaitTimeout)
	if !confirmed {
		return emitUnconfirmedAbort(cmd, runID, "", reason, runViewPtrFromIPC(final), true)
	}
	emitDoc(cmd,
		toon.Field{Key: "aborted", Value: true},
		toon.Field{Key: "run", Value: runID},
		toon.Field{Key: "run_status", Value: string(final.Status)},
	)
	return nil
}

// runViewPtrFromIPC adapts an optional IPC run snapshot for the unconfirmed
// abort emission, which renders whatever last structured state is available.
func runViewPtrFromIPC(run *ipc.RunInfo) *runView {
	if run == nil {
		return nil
	}
	view := runViewFromIPC(run)
	return &view
}

// resolveInactiveAbortTruth decides what a cancel_run "no active run" result
// actually means by resolving the exact run's durable state through one
// bounded, cancellation-aware get_run read: an already-terminal run is an
// idempotent success carrying its terminal run_status (no new cancellation is
// fabricated), a positively proven unknown id keeps the documented no-op, and
// a still-nonterminal or unreadable run is the nonzero terminal-unconfirmed
// contract.
func resolveInactiveAbortTruth(cmd *cobra.Command, client *ipc.Client, runID string) error {
	ctx, cancel := context.WithTimeout(cmd.Context(), abortStateWaitTimeout)
	defer cancel()
	var result ipc.GetRunResult
	err := client.CallWithContext(ctx, ipc.MethodGetRun, &ipc.GetRunParams{RunID: runID}, &result, abortStateWaitTimeout)
	if err != nil {
		// The daemon's durable lookup names a genuinely unknown id
		// explicitly; only that exact proof preserves the documented no-op.
		if isExactRunNotFound(err, runID) {
			emitDoc(cmd,
				toon.Field{Key: "aborted", Value: false},
				toon.Field{Key: "run", Value: runID},
				toon.Field{Key: "detail", Value: "no run with that id exists (no-op)"},
			)
			return nil
		}
		return emitUnconfirmedAbort(cmd, runID, "", fmt.Sprintf("the daemon reported no active run, and the exact run's durable state could not be read: %v", err), nil, true)
	}
	run := result.Run
	if run == nil {
		return emitUnconfirmedAbort(cmd, runID, "", "the daemon returned a run state response without the requested run", nil, true)
	}
	if run.ID != runID {
		return emitUnconfirmedAbort(cmd, runID, "", fmt.Sprintf("the daemon returned durable state for run %s instead of the requested run %s", run.ID, runID), nil, true)
	}
	if terminalStatus(string(run.Status)) {
		emitDoc(cmd,
			toon.Field{Key: "aborted", Value: false},
			toon.Field{Key: "run", Value: runID},
			toon.Field{Key: "run_status", Value: string(run.Status)},
			toon.Field{Key: "detail", Value: "run is already terminal (idempotent no-op)"},
		)
		return nil
	}
	return emitUnconfirmedAbort(cmd, runID, run.Branch, fmt.Sprintf("the daemon reported no active run, but the exact run's durable state is still %s", run.Status), runViewPtrFromIPC(run), true)
}

// resolveDaemonDownAbortTruth is the consistent daemon-unavailable treatment:
// nothing can be cancelled without a daemon, so the durable run record alone
// decides. A recorded terminal run resolves idempotently with its terminal
// status, an id with no durable record keeps the documented no-op, and a
// recorded nonterminal or unreadable run is the nonzero terminal-unconfirmed
// contract - never a claimed cancellation and never a started daemon.
func resolveDaemonDownAbortTruth(cmd *cobra.Command, p *paths.Paths, runID string) error {
	database, err := db.Open(p.DB())
	if err != nil {
		return emitUnconfirmedAbort(cmd, runID, "", fmt.Sprintf("the daemon is not running and the durable run record could not be opened: %v", err), nil, false)
	}
	defer database.Close()
	run, err := database.GetRun(runID)
	if err != nil {
		return emitUnconfirmedAbort(cmd, runID, "", fmt.Sprintf("the daemon is not running and the durable run record could not be read: %v", err), nil, false)
	}
	if run == nil {
		emitDoc(cmd,
			toon.Field{Key: "aborted", Value: false},
			toon.Field{Key: "run", Value: runID},
			toon.Field{Key: "detail", Value: "daemon not running and no run with that id is recorded (no-op)"},
		)
		return nil
	}
	if run.ID != runID {
		return emitUnconfirmedAbort(cmd, runID, "", fmt.Sprintf("the durable record identified run %s instead of the requested run %s", run.ID, runID), nil, false)
	}
	if terminalStatus(string(run.Status)) {
		emitDoc(cmd,
			toon.Field{Key: "aborted", Value: false},
			toon.Field{Key: "run", Value: runID},
			toon.Field{Key: "run_status", Value: string(run.Status)},
			toon.Field{Key: "detail", Value: "daemon not running; run is already terminal (idempotent no-op)"},
		)
		return nil
	}
	return emitUnconfirmedAbort(cmd, runID, run.Branch, fmt.Sprintf("the daemon is not running, so cancellation cannot be requested, and the durable run record is still %s", run.Status), nil, false)
}

func isExactRunNotFound(err error, runID string) bool {
	var rpcErr *ipc.RPCError
	return errors.As(err, &rpcErr) && rpcErr.Message == "run not found: "+runID
}

func splitCSV(s string) []string {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
