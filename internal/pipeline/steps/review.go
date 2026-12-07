package steps

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
	"unicode"

	"github.com/kunchenguid/no-mistakes/internal/agent"
	"github.com/kunchenguid/no-mistakes/internal/config"
	"github.com/kunchenguid/no-mistakes/internal/git"
	"github.com/kunchenguid/no-mistakes/internal/pipeline"
	"github.com/kunchenguid/no-mistakes/internal/testguidance"
	"github.com/kunchenguid/no-mistakes/internal/types"
)

// ReviewStep reviews the diff for bugs, security issues, and doc gaps.
type ReviewStep struct {
	now func() time.Time
}

func (s *ReviewStep) Name() types.StepName { return types.StepReview }

func (s *ReviewStep) Execute(sctx *pipeline.StepContext) (*pipeline.StepOutcome, error) {
	planSection, err := verificationPlanPromptSection(sctx)
	if err != nil {
		return nil, err
	}
	ctx := sctx.Ctx
	baseBranch := effectivePRBaseBranch(sctx)
	baseSHA, err := resolveBranchBaseSHA(ctx, sctx, sctx.Run.BaseSHA, baseBranch)
	if err != nil {
		return nil, err
	}
	branch := sctx.Run.Branch
	ignorePatterns := "none"
	if len(sctx.Config.IgnorePatterns) > 0 {
		ignorePatterns = strings.Join(sctx.Config.IgnorePatterns, ", ")
	}

	reviewScope := fmt.Sprintf("branch changes between %s and %s", baseSHA, sctx.Run.HeadSHA)
	if sctx.Fixing {
		startingHeadSHA := sctx.ReviewStartingHeadSHA
		if startingHeadSHA == "" {
			startingHeadSHA = sctx.Run.HeadSHA
		}
		reviewScope = fmt.Sprintf("current worktree and HEAD changes relative to base commit %s (starting head %s)", baseSHA, startingHeadSHA)
	}

	// Bounded workload size (changed files + net lines) for local telemetry, so
	// review/fix efficiency can be normalized without external git archaeology.
	// Best-effort: a diff-stat failure leaves the workload unknown.
	workload := reviewWorkload(ctx, sctx.WorkDir, baseSHA, sctx.Run.HeadSHA)

	// The review conversation (see
	// docs/src/content/docs/concepts/review-conversation.md).
	//
	// A reviewer session may be resumed by exactly one kind of turn: the
	// finalize turn that receives the answers to the questions that same pass
	// asked, where no code has changed in between. Every other entry into this
	// step drops the identity first, so a stale session can never be seated as
	// the certifier of code written after it reviewed. The cases that would
	// otherwise do exactly that are a fix round (its fixes implement the
	// findings of the session that would judge them) and a restart back to
	// review after a CI repair (RestartFrom, which re-enters the step on a new
	// head inside the same run, and therefore the same RunSessions). Dropping
	// it here - before any turn of this round runs - also survives a daemon
	// restart, because Forget deletes the persisted row too.
	// askDir gates whether the reviewer may ASK (config only); readDir gates
	// reading a conversation that already exists (config, or files on disk).
	askDir := reviewConversationDir(sctx)
	convDir := reviewConversationReadDir(sctx)
	resumingAnswers := sctx.FinalizingAnswers && !sctx.Fixing && convDir != ""
	if !resumingAnswers {
		sctx.Sessions.Forget(pipeline.SessionRoleReviewer)
	}

	// In fix mode, ask the agent to fix issues first.
	//
	// The verification-discipline rules below (apply all fixes first, then one
	// focused verification of the changed area, and never run the whole repo
	// test/lint suite in the fixer round) exist for wall-clock reasons: a
	// forensic audit of a real multi-round run measured the fixer re-running the
	// entire test+lint suite ~5x per round (27 runs across 5 rounds, ~784s of
	// the 2419s review step), plus the model round-trips that poll those long
	// subprocesses. Review runs before the dedicated Test and Lint steps
	// (pipeline order in common.go), which are the authoritative test and lint
	// gates; their coverage may be focused when the repository has no configured
	// commands. The fixer prohibition stays universal because the fixer only
	// needs to confirm its own edits hold, not re-gate the whole repository. This
	// mirrors the same "relevant"-scoped, cross-tool-forbidden discipline the
	// test and lint fix prompts already carry. The instruction is a contract,
	// not an enforced sandbox - the agent has free shell access - so the pinned
	// regression tests guard the wording, not the runtime.
	//
	// The invariant-complete rule replaces the earlier "fix the reported
	// instance narrowly" wording. That wording was the same audit's second
	// finding: fix rounds told to reach "the deepest practical cause" answered
	// symptoms with new machinery, which the next rereview then found defects
	// in, which bred more machinery. Narrowing the fix to the instance stopped
	// the machinery but produced the opposite thrash: a measured SSHHIP run
	// (PR #462) and seven local runs had 58-65% of rereviews reporting a sibling
	// site the previous fix left behind (the other clamp axis, the Skip path
	// beside the Fix path, the same __proto__ map in a second file, the next
	// unvalidated field of one response) or a regression the fix itself made.
	// The unit of a fix is therefore the invariant, at every site in the
	// changed area where it must hold, closed with the same small correction or
	// at one shared boundary. Depth is still wanted - the preceding rule keeps
	// the local-defect-vs-deeper-flaw diagnosis - and machinery is still
	// forbidden: closing sibling sites is the fix, adding handling for symptoms
	// is not. The "deepest practical cause" wording does not return. Remedies
	// that must EXTEND the change instead of correcting it belong to the human
	// at the review gate, which is what the reviewer's remedy-scope
	// classification rule below routes them to. The self-trace rule after the
	// edits covers the other half of the measured thrash: a fix that makes the
	// reported sequence pass while breaking the ordinary path or a caller, and
	// residue (an alias or branch the fix made dead) the next review reports.
	//
	// The removal rule is the complement the anti-revert guard was missing.
	// That guard told the fixer to fix intentional code forward, and "the
	// author wrote it on purpose" is true of every unrequired branch, so a
	// finding inside one was always answered by hardening it (backpass PR #107:
	// six rounds patched around an any-existing-file acceptance branch that one
	// deleted line would have closed, and still missed). The guard now protects
	// only code the intent requires; a path the intent does not strictly
	// require is fixed by removing it. The intent is the arbiter for both, and
	// genuine doubt still leaves the code alone and reports the finding
	// unresolved.
	var fixSummary string
	if sctx.Fixing && !sctx.SkipFixExecution {
		previousFindings := sanitizedPreviousFindingsForPrompt(sctx.PreviousFindings)
		historySection := executionContextPromptSection(sctx.WorkDir) + roundHistoryPromptSection(sctx) + userIntentPromptSection(sctx) + planSection + testguidance.Rule
		fixPrompt := fmt.Sprintf(
			`Investigate previous review findings and address legitimate ones.

Examine the relevant code yourself and apply fixes directly.

Context:
- branch: %s
- base commit: %s
- target commit: %s
- review scope: %s
- base branch: %s
- ignore patterns: %s

Rules:
- Always start with double checking whether the findings are legitimate.
- Before changing code, identify whether each finding is a local defect or a symptom of a deeper design, abstraction, validation, ownership, or test-coverage flaw. Prefer the smallest correct root-cause fix within the changed area over patching only the reported line.
- Before changing code, state for each finding the invariant it violates (what must always hold, in one sentence) and enumerate every place in the changed area where that same invariant must hold: every axis, direction, and representation; every sibling call path, command, action, and state transition; every consumer of the same input, field, or record. Fix the invariant at all of those places in this round, with the same small correction, or at the one shared boundary that makes all of them hold. A fix that closes only the reported site and leaves a sibling site reachable is incomplete; the next review will report the sibling.
- Do not grow the fix into machinery: closing sibling sites with the same small edit, or moving a check to one shared boundary, is the fix; adding handling, state, fallbacks, retries, or a subsystem to manage symptoms is not. Prefer addressing a deeper architectural reason and simplifying it, than introducing machinery to handle the symptoms.
- Avoid resolving a finding by removing or reverting the author's intentional code in their original 1st commit when the intent requires that code. If the original change introduced something the intent requires, fix it forward (e.g. add validation, handle edge cases, tighten logic) rather than deleting it. Similarly, if the original change intentionally deleted or simplified code, do not restore or re-add the removed code unless the finding is a legitimate correctness, reliability, or security issue and the smallest reasonable fix happens to reintroduce a small amount of previously deleted logic. When in doubt about whether the intent requires the code, leave it and report the finding as unresolved.
- Do not add code comments explaining your fixes.
- Apply all the fixes you intend to make first; do not run any verification in between individual fixes.
- After applying the fixes and before verification, re-trace for each finding the concrete failing sequence it describes through the code as it now is, and trace the ordinary successful path through every function you changed, including each of its callers. Remove any alias, branch, parameter, or helper your fix made unreachable. A fix that makes the reported sequence pass while breaking the ordinary path, a caller's assumption, or a sibling site is a regression the next review will report.
- After all fixes are applied, run one focused verification limited to the changed area (the specific package, file, or test you touched) at the end of the fix round to confirm the fixes hold.
- Do NOT run the complete repository test suite or lint suite during this fix round. The pipeline has dedicated test and lint steps after review that are the authoritative test and lint gates; their coverage may itself be focused on the changed area when the repository has no configured test or lint commands.
- If the tool needed for that verification is missing, still apply every fix you intended and skip the unavailable verification. Never make fewer edits, or none, because verification is unavailable.
- Return JSON with a "summary" field when you are done. Add a "verification_blocked" field, naming the missing tool and why verification could not run, only when the verification you intended could not run; otherwise omit it.
%s%s

Previous review findings to address:
%s`,
			branch,
			baseSHA,
			sctx.Run.HeadSHA,
			reviewScope,
			baseBranch,
			ignorePatterns,
			fixSummaryRules(sctx, types.StepReview),
			historySection,
			previousFindings,
		)
		if sctx.Config.Review.Prepare {
			if err := ensurePrepared(sctx, s.Name()); err != nil {
				return nil, fmt.Errorf("prepare review fix dependencies: %w", err)
			}
		}
		// Every logical agent turn owns a fresh stall budget. The fixer keeps
		// the step parent for synchronous preparation and commit work, so the
		// independent rereviewer cannot inherit its spent deadline.
		summary, err := s.executeReviewFixWithTimeout(sctx, s.Name(), fixExecutionOptions{
			RequirePreviousFindings:   true,
			MissingFindingsError:      "review fix requires previous review findings",
			LogMessage:                "asking agent to fix identified issues...",
			Prompt:                    fixPrompt,
			ErrorPrefix:               "agent fix",
			FallbackSummary:           "address review findings",
			SessionRole:               pipeline.SessionRoleFixer,
			Purpose:                   "review-fix",
			Workload:                  workload,
			ReportBlockedVerification: true,
		})
		if err != nil {
			return nil, err
		}
		fixSummary = summary
	}
	reviewTargetSHA := sctx.Run.HeadSHA

	// Required instruction-covered paths join the review scope before the empty
	// scope shortcut, so pushed ignores cannot waive a trusted review obligation.
	compareTarget := baseSHA + ".." + sctx.Run.HeadSHA
	if sctx.Fixing {
		compareTarget = baseSHA
	}
	changedFiles, err := git.Run(ctx, sctx.WorkDir, "diff", "--name-status", "-z", "--no-renames", compareTarget)
	if err != nil {
		return nil, fmt.Errorf("get changed files: %w", err)
	}
	changed, deleted := changedPathStatusList(changedFiles)

	reviewable, pathInstructions := reviewPathsAndInstructions(changed, sctx.Config, sctx.Log)
	var retained *Findings
	if sctx.CoverageContinuation != nil {
		prior, err := retainedCoverageForReview(sctx, baseSHA, reviewTargetSHA, reviewable)
		if err != nil {
			return refusedCoverageContinuation(sctx, err)
		}
		retained = &prior
	}
	if len(reviewable) == 0 {
		sctx.Log("no changes to review")
		noChangeFindings := Findings{
			RiskLevel:     "low",
			RiskRationale: "no reviewable changes",
		}
		// Nothing changed, so nothing needed covering; an empty coverage record
		// is honest here and cannot clear any outstanding finding.
		noChangeFindings.ReviewedPaths = nil
		findingsJSON, _ := json.Marshal(noChangeFindings)
		return approvedReviewOutcome(reviewTargetSHA, &pipeline.StepOutcome{
			Findings:        string(findingsJSON),
			ReviewablePaths: reviewable,
			FixSummary:      fixSummary,
		})
	}

	// Ask agent to review. This fresh deadline is invocation-owned: a
	// successful fixer above cannot consume any of this independent,
	// session-free turn's review_agent_timeout allowance.
	sctx.Log("reviewing changes...")
	coverageSection, err := reviewCoverageSectionWithDiff(ctx, sctx.WorkDir, compareTarget, reviewable, deleted)
	if err != nil {
		return nil, err
	}

	// The review turn (initial and every post-fix rereview) carries the intent
	// conformance obligation: when the intent is authoritative acceptance
	// criteria (explicit --intent), a change that contradicts it must park via
	// an ask-user finding. The clause is empty for inferred intent, leaving the
	// prompt unchanged. This is what makes a fixer round that removed a
	// required behavior park instead of silently completing.
	//
	// Review is always pre-push (StepReview.Order < StepPush/PR/CI). The phase
	// clause and the post-parse strip below keep pipeline-owned delivery
	// outcomes (remote branch, PR, CI for this run) out of source-review
	// findings; later steps own those. External / pre-existing lifecycle
	// requirements stay in scope.
	//
	// TODO(intent-conformance-C, HELD): add the deterministic, zero-LLM
	// net-deleted-author-lines git-diff backstop for the removal-of-required
	// class - a fixer round that net-deletes author-added lines parks
	// regardless of intent source. Held pending a scope decision.
	asked, err := loadReviewConversation(sctx, convDir)
	if err != nil {
		return nil, err
	}
	historySection := executionContextPromptSection(sctx.WorkDir) + roundHistoryPromptSection(sctx) + settledQuestionsPromptSection(sctx) + supersededReviewHistoryPromptSection(sctx) + uncertifiedRoundHistoryPromptSection(sctx) + fixRoundProvenanceClause(sctx) + userIntentPromptSection(sctx) + planSection + intentConformanceReviewClause(sctx) + pipelineDeliveryPhaseClause() + testguidance.Rule + testguidance.ReviewerAction

	// The authorization/privacy obligation below specializes the existing
	// concrete-state trace only when changed behavior crosses a potentially
	// protected resource or user-data boundary. The repository still owns access
	// policy through project instructions and trusted path instructions; the
	// generic prompt owns only the tracing method and source-evidence threshold.
	// Material policy ambiguity uses the existing ask-user action, while a
	// source-proven routine defect retains the existing auto-fix semantics.
	//
	// The action vocabulary below also classifies by remedy as well as by topic:
	// a finding whose smallest honest remedy would extend the change (durable
	// state, a schema change, background/retry/persistence machinery, a new
	// subsystem) parks at the existing ask-user gate even when the defect reads
	// as mechanical, because the authorization needed is for the remedy, not the
	// defect. This deliberately adds no field, detector, or second reviewer - a
	// scope verifier would be exactly the machinery being prevented - and it
	// runs with the grain of ActionOrDefault, which already fails an
	// unclassified finding closed to ask-user.
	//
	// A finding names its class, not one site: the rule after the anchor rule
	// asks the reviewer to list, in the same finding, every other place in the
	// changed code where the same invariant is violated or must hold, and for
	// incomplete validation every consumed field still unvalidated. One finding
	// per site let a class be rediscovered one site per round (the other clamp
	// axis, the sibling command, the same map in a second file, the next
	// unvalidated field) while the fixer, told the instance, fixed the instance.
	// The list is prose in the description; the anchor stays one file and line
	// so the carry-forward set and finding identity are unchanged.
	//
	// Findings also require an intended-usage sequence. A rare but real path
	// those callers actually take still qualifies; a hypothetical unused
	// execution does not. This is an evidence threshold for what counts as a
	// finding, not a general instruction to emit fewer of them.
	//
	// The dedicated Simplification section asks a different question from the
	// defect pass: not "is this component correct" but "does the intent
	// require this component at all". A reviewed spiral (backpass PR #107)
	// showed why the defect pass alone cannot catch over-engineering: a
	// permissive resolver with seven acceptance branches and a second,
	// skill-only budget semantics each yielded a concrete, intended-usage
	// defect per round, so every finding cleared the evidence threshold and
	// every fix hardened the unrequired path instead of removing it, across
	// thirteen rounds that never converged. The section reports the unrequired
	// component itself as an ask-user warning whose remedy is removal, and asks
	// defect findings inside such a component to name removal too, so the
	// fixer's removal rule has something to act on. It stays ask-user because
	// whether extra surface is wanted is the author's call; the section
	// deliberately adds no schema field or second reviewer.
	prompt := fmt.Sprintf(
		`Review the code changes and return structured findings with a risk assessment.

Context:
- branch: %s
- base commit: %s
- target commit: %s
- review scope: %s
- base branch: %s
- ignore patterns: %s

Task:
- Read the relevant history yourself, and read the diff with the command given after the changed-file list below.
- Focus findings on risks introduced by changed code, but inspect surrounding code, call sites, shared helpers, tests, and invariants when needed to understand root cause.
- Determine from the stated intent and relevant evidence whether a bug-fix change claims a durable fix or explicitly authorized short-term containment.
- For a claimed durable fix, reconstruct the concrete failing sequence and required invariant, inspect relevant sibling paths and shared state transitions, and ask whether the same authorized failure remains reachable.
- For any new or changed logic, construct at least one concrete input or state and trace it through the code, looking for a case that produces a wrong result without erroring.
- When changed behavior reads, writes, returns, indexes, caches, logs, or otherwise processes potentially protected resources or user data, trace a concrete operation or disclosure across the relevant boundaries. Check where identity is established and whether unauthenticated execution remains reachable; whether authorization is enforced at the earliest shared boundary used by every caller; ownership, role, tenant, organization, and administrative scope including alternate call paths; public responses and serialization of private fields, PII, drafts, internal metadata, or reviewer/admin-only data; secondary disclosure through search projections, caches, logs, telemetry, error details, exports, and generated artifacts; and fail-open defaults, missing-context behavior, preview or bypass paths, and stale authorization assumptions.
- Report an authorization or privacy finding only with source-backed evidence of a concrete reachable operation or disclosure path. Identify the protected resource or field, the bypass or missing control, and the resulting unauthorized action or exposure. Do not infer a finding merely because middleware, an authorization call, or an auth-related test is absent by name; accept equivalent controls and intentionally public data when the source proves them.
- Repository instructions own access policy. If changed behavior introduces a concrete material operation or disclosure involving potentially protected resources or user data, and the instructions and source do not establish whether it is allowed, you MUST emit an "ask-user" finding that names the missing policy decision. Do not report immaterial or pre-existing ambiguity, and do not invent access policy. A source-proven routine defect retains the existing "auto-fix" semantics.
- When source evidence proves the failure remains reachable, report the concrete path and recommend the earliest supported shared boundary that would make the invariant hold, rather than duplicating another symptom patch.
- Do not infer a systemic flaw from code shape, duplication, or architectural preference alone. Do not demand a shared abstraction or broad redesign without a concrete reachable path, violated invariant, or immediately competing semantic owner.
- Report a finding only when you can construct a concrete sequence that occurs during the change's intended usage, including rare but real sequences those callers actually perform. Do not report a finding whose only supporting path is a hypothetical unused execution that intended callers, the public API, or documented usage never take.
- Do not block explicitly authorized honest containment merely because a later durable fix is possible. Do not expand user scope or turn optional broader improvements into blockers.
- Do NOT run tests during review. The pipeline has a dedicated test step after review.
- Analyze for bugs, risks, and code simplification opportunities.
- "Simplification" opportunities in this pass mean reducing code complexity through non-functional refactoring (e.g. deduplication, clearer control flow). They do NOT mean removing features, changing product behavior, or stripping intentional user-facing output; a component the intent does not require is reported through the dedicated Simplification section below, never as an "auto-fix" refactor.
- Treat security issues, performance regressions, breaking changes, insufficient error handling, and a computation that returns a wrong value, label, or set without failing as risks.
- Do a full review pass before returning. Do not stop after the first valid finding. Continue inspecting the rest of the changed code until you have enumerated all material issues you can substantiate.
- Report reviewed_paths as the exact set of changed files you actually read and judged in this pass. It is a coverage record, not a summary: list a changed file only if your findings verdict for it is current, and never list a file you did not examine. A file you omit is treated as unreviewed by the pipeline, never as clean.
%s
Rules:
- Anchor every finding to a specific file and one-indexed line number in the changed code when possible.
- When you report a defect, enumerate in that same finding every other place in the changed code where the same invariant is violated or must hold (another axis, direction, or representation; a sibling call path, command, action, or state transition; another consumer of the same input, field, or record), each as file:line with a few words. Report the class once, anchored at the primary site, instead of one site now and its siblings after the next fix. When the defect is incomplete validation of an input, response, or record, list every consumed field that is still unvalidated in that one finding.
- Use severity "error" for problems that should absolutely not get merged, "warning" for things that are worth addressing but can be done in a follow up, and "info" for things that are nice to have.
- Be concise and actionable. No generic advice like "add more tests".
- Only comment on things that genuinely matter.
- Do NOT report styling, formatting, linting, compilation, or type-checking issues.
- If the change is clean, return an empty findings array.
- For each finding, set the action field to one of:
  - "ask-user": the finding is about functional requirements or product behavior, or otherwise challenges the author's deliberate intent. Even if it seems obviously wrong, we should ask the user for review. Examples: "this feature seems unnecessary", "this hardcoded value should be configurable", "this deletion looks wrong". When in doubt, default to "ask-user".
  - "auto-fix": the finding is a non-functional, non user-visible issue (correctness, error handling, security, performance, mechanical code quality) that can be safely fixed without any discussion about the author's intent.
  - "no-op": the finding is informational and does not require any action (e.g. noting a pattern, acknowledging a tradeoff).
- Classify by the remedy, not only by the topic. If the smallest honest remedy for a finding would add new durable state, a schema change, new background, retry, or persistence machinery, a new subsystem, or otherwise EXTEND the change beyond its stated intent rather than CORRECT what it already does, the action must be "ask-user" even when the defect itself looks mechanical. Say in the description that the remedy, not the defect, is what needs authorization.
- For each finding, set review_scope to exactly one of:
  - "source": every source-verifiable finding, including any finding that mixes a source defect with a delivery claim.
  - "pipeline-owned-delivery": only a finding whose sole claim is that this run's remote branch, push, PR, or CI output is not present yet.
  - "external-delivery": a pre-existing or external PR, third-party artifact, or other lifecycle requirement not owned by this run.

Simplification (a dedicated pass over what the change introduced, in addition to the findings above):
- Enumerate every component the change introduced: a new branch, acceptance or matching path, fallback, alias, mode, flag, option, a second definition of a concept the code already defines once, or a parallel copy of a rule. Judge each one against the User intent when one is stated, otherwise against the change's own stated purpose. The stated purpose sets the required scope, not the implementation.
- For each component that is not strictly required to satisfy that intent, report a finding with severity "warning" and action "ask-user". Name the component, state that no intent requirement needs it or which requirement it exceeds, and recommend removing it as the remedy. Do not recommend hardening, validating, or documenting a component the intent does not require.
- When a defect you reported above lives inside such a component, say so in that finding and name removal of the component as the smallest honest remedy, instead of prescribing a repair that keeps the component and hardens it.
- Report each unrequired component once. When a component is required but a strictly narrower form satisfies the intent (for example an exact match where the change accepts several spellings), name the narrower form.

Risk assessment (after listing all findings):
- Assess source code, source-verifiable criteria, and enforceable external lifecycle requirements normally, while excluding findings scoped "pipeline-owned-delivery" from risk.
- Set risk_level to "low" if the change is well-bounded, mostly cosmetic, or straightforward with little ambiguity.
- Set risk_level to "medium" if the change has room to improve but is safe to merge first with concerns addressed as follow-ups.
- Set risk_level to "high" if the change should not be merged without explicit human approval - it is fundamental, risky, ambiguous, or has strong negative signals.
- Provide a one-sentence risk_rationale explaining why you chose that risk level.
- Set risk_scope to "source-or-external" when the assessment reflects source risk or enforceable external state, and to "pipeline-owned-delivery" only when it is based solely on a deferred outcome this run owns.%s%s%s%s`,
		branch,
		baseSHA,
		sctx.Run.HeadSHA,
		reviewScope,
		baseBranch,
		ignorePatterns,
		coverageSection,
		historySection,
		pathInstructions,
		agent.MemoryFilesRule,
		// LAST, so the on-prompt is the off-prompt plus this section and
		// nothing else - the append-only property
		// TestReviewStep_ConversationOffIsTodaysReview pins. It used to sit at
		// the end of historySection, which upstream's later MemoryFilesRule
		// then followed, inserting the protocol mid-prompt instead.
		reviewQuestionProtocolSection(askDir, asked),
	)

	// A review PASS keeps one session; a review ROUND never inherits another
	// round's. Round N's fixes implement round N-1's review findings, so
	// resuming a review session across a code change would seat the prescriber
	// of those fixes as their certifier: the rereview then verifies that its
	// own prescription was implemented instead of judging whether the
	// pipeline-authored code is correct (the mechanism behind a real shipped
	// defect where one fix round wrote both wrong code and the test blessing
	// it, and the resumed reviewer session passed them). Forget above is what
	// enforces that, so what the reviewer role spans here is exactly one pass:
	// the turn that asks, and the finalize turn that receives the answers. The
	// cross-round context a rereview legitimately needs still travels only in
	// the explicit sanitized round-history section above.
	//
	// The finalize turn's prompt is the WHOLE review prompt plus the answers,
	// not a bare "here are your answers" message, because a resume can fail
	// (dead session id, an adapter without resume support, session_reuse off).
	// RunSessions then re-runs the same turn cold, and a self-sufficient prompt
	// makes that a slower review rather than a meaningless one.
	//
	// A review whose final JSON fails validation is a formatting slip, not a
	// verdict, so it is rerun with the same prompt plus the validation error,
	// up to reviewAnalyzerMaxAttempts. Findings come only from the attempt that
	// validates. Every other failure returns at once, and so does a rejection
	// from a turn its deadline or a cancellation cut short.
	turnPrompt := prompt
	sessionRole := pipeline.SessionRole("")
	if convDir != "" && !sctx.Fixing {
		// A fresh identity unless this is the finalize turn of the pass that
		// asked; Forget above already dropped any stale one.
		sessionRole = pipeline.SessionRoleReviewer
	}
	// The answers ride the prompt whenever a finalize turn runs, including the
	// cold one that replays a fix round's rereview. Gating this on the session
	// would mean answering a question a rereview asked did nothing at all and
	// the step re-parked on the same question forever, because a fix round's
	// rereview is deliberately session-free.
	if sctx.FinalizingAnswers && convDir != "" {
		// Reuses the load the prompt was built from rather than reading the two
		// files again: no agent turn has run in between, so a second read can
		// only return the same conversation, and loadReviewConversation logs
		// every protocol note it finds - so re-reading also repeats each note
		// in the operator's step log. The post-turn load further down is a
		// different matter and stays: the turn itself may have written to the
		// conversation.
		if answers := reviewAnswersPromptSection(asked); answers != "" {
			// The carried findings ride immediately after the answers, so the
			// turn re-adjudicates what it already judged before it carries on.
			turnPrompt = prompt + answers + carriedFindingsPromptSection(sctx.CarriedFindings)
			how := "resuming"
			if !resumingAnswers {
				how = "replaying"
			}
			sctx.Log(fmt.Sprintf("%s the review with %d answered question(s)", how, len(asked.Answered())))
		}
	}
	opts := agent.RunOpts{
		Prompt:     turnPrompt,
		CWD:        sctx.WorkDir,
		Env:        sctx.Env,
		JSONSchema: reviewSchemaForFinalize(sctx.FinalizingAnswers && convDir != ""),
		OnChunk:    sctx.LogChunk,
		Purpose:    "review",
		Workload:   workload,
	}
	var findings Findings
	var validationErrors []error
	if retained != nil {
		findings, err = s.completeCoverageGaps(sctx, turnPrompt, sessionRole, opts, *retained, reviewable, askDir)
		if err != nil {
			return nil, err
		}
		if _, err := retainedCoverageForReview(sctx, baseSHA, reviewTargetSHA, reviewable); err != nil {
			return refusedCoverageContinuation(sctx, err)
		}
	} else {
		for attempt := 1; ; attempt++ {
			result, err := s.runReviewAgent(sctx, "agent review", sessionRole, opts)
			if err == nil {
				findings, err = parseReviewAnalyzerOutput(result)
				if err == nil {
					break
				}
			} else if !agent.IsStructuredOutputRejected(err) || sctx.Ctx.Err() != nil || errors.Is(err, errReviewAgentTimeout) {
				return nil, err
			}
			validationErrors = append(validationErrors, err)
			if attempt == reviewAnalyzerMaxAttempts {
				if summary := distinctReviewValidationFailures(validationErrors); summary != "" {
					return nil, agent.RejectStructuredOutput(fmt.Errorf("validate review analyzer findings after %d attempts: output kept failing validation across distinct fields (%s): %sattempt %d: %w", reviewAnalyzerMaxAttempts, summary, reviewValidationAttempts(validationErrors[:attempt-1]), attempt, err))
				}
				return nil, agent.RejectStructuredOutput(fmt.Errorf("validate review analyzer findings after %d attempts: %w", reviewAnalyzerMaxAttempts, err))
			}
			sctx.Log(fmt.Sprintf("review analyzer findings rejected (%s); rerunning the review (attempt %d of %d)", strings.ReplaceAll(err.Error(), "\n", "; "), attempt+1, reviewAnalyzerMaxAttempts))
			opts.Prompt = turnPrompt + reviewRetryNote(err)
		}
	}

	// Phase ownership boundary: drop findings that only claim later pipeline-
	// owned delivery (push/PR/CI for this run) has not happened yet. Prompt
	// guidance alone is not enough - models still emit these under
	// authoritative intent criteria like "Open PR A unmerged".
	if stripped, n := stripDeferredPipelineOwnedDeliveryFindings(findings); n > 0 {
		sctx.Log(fmt.Sprintf("dropped %d deferred pipeline-owned delivery finding(s) (owned by later push/PR/CI steps)", n))
		findings = stripped
	}

	// Read the conversation the turn that just ended left behind. Answers
	// arriving mid-turn are recorded here, once, so the next COLD reviewer -
	// in this run or a later one - reads them as settled; open questions
	// become ask-user findings, which is what parks the step in
	// waiting-on-answers. The step never completes on its own with a question
	// open; a human's approval still can, and the PR body says so.
	// Keyed on askDir, not the read dir: emitting a question finding is what
	// PARKS the step, and a repository that has turned the conversation off
	// must not have a fresh review inherit questions an earlier run asked.
	// Delivering an answer to a finalize turn is the read-side case and is
	// handled above; this is the ask-side one.
	if retained == nil {
		if err := s.appendOpenReviewQuestionFindings(sctx, askDir, &findings); err != nil {
			return nil, err
		}
	}
	needsApproval := hasBlockingFindings(findings.Items)
	if !needsApproval && !reviewedPathsCoverReviewable(findings.ReviewedPaths, reviewable) {
		// A clean round certifies the whole head, so it is held to a positive
		// coverage record over every trusted reviewable path. An omitted
		// reviewed_paths is not a legacy pass: the field is optional in the
		// schema only so an older payload still parses, and an absent list is
		// the same missing evidence as an empty or partial one (VISION.md R4:
		// every review pass covers the complete change).
		//
		// Before parking, one focused completion turn reviews exactly the
		// uncovered files and merges its record into this round's. Self-reported
		// coverage is lossy in exactly this way on real multi-file diffs (a
		// 15-file branch saw three consecutive zero-finding rounds each omit a
		// different file), and the only non-waiver path used to be a full
		// re-review that re-rolled the same dice after a fixer round with
		// nothing to fix. The completion turn keeps the operator out of that
		// loop; whatever is still uncovered after it parks with the explicit
		// remainder named, so a partial or fabricated record never approves.
		completed := findings
		if retained == nil {
			completed, err = s.completeCoverageGaps(sctx, turnPrompt, sessionRole, opts, findings, reviewable, askDir)
		}
		if err != nil {
			return nil, err
		}
		findings = completed
		needsApproval = hasBlockingFindings(findings.Items)
		if !needsApproval && !reviewedPathsCoverReviewable(findings.ReviewedPaths, reviewable) {
			sctx.Log(uncoveredReviewMessage(findings.ReviewedPaths, reviewable))
			needsApproval = true
		}
	}
	findings.ReviewCoverageScope = currentReviewCoverageScope(sctx, baseSHA, reviewTargetSHA, reviewable)
	findingsJSON, _ := json.Marshal(findings)

	return approvedReviewOutcome(reviewTargetSHA, &pipeline.StepOutcome{
		NeedsApproval:     needsApproval,
		AutoFixable:       len(findings.Items) > 0,
		Findings:          string(findingsJSON),
		ReviewedPaths:     findings.ReviewedPaths,
		WithdrawnFindings: withdrawnFindings(findings),
		ReviewablePaths:   reviewable,
		FixSummary:        fixSummary,
	})
}

// reviewAnalyzerMaxAttempts bounds the review turns one Execute spends on
// output that fails validation, including the first.
const reviewAnalyzerMaxAttempts = 3

// coveragePathLine renders one branch-controlled path as a single prompt line.
// A git path may itself contain an embedded newline (changedPathList preserves
// raw paths from the NUL-delimited diff), so printing one verbatim into a
// bullet would let branch-controlled text escape the list and read as a
// separate review instruction. Every line break and control character becomes
// a visible backslash escape while ordinary bytes are kept, so the reviewer
// still sees the exact path it must report in reviewed_paths but can never see
// a second line the branch authored. A path that really contains one of those
// characters therefore fails the coverage check loudly instead of silently
// becoming prompt structure.
func coveragePathLine(p string) string {
	var b strings.Builder
	for _, r := range p {
		switch {
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\r':
			b.WriteString(`\r`)
		case r == '\t':
			b.WriteString(`\t`)
		case unicode.IsControl(r) || r == '\u2028' || r == '\u2029':
			fmt.Fprintf(&b, `\u%04x`, r)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// reviewCoverageSection enumerates the trusted reviewable changed-file set in
// the review prompt. The coverage gate holds the round to exactly this set,
// but the prompt used to leave its enumeration to the reviewer, which had to
// reconstruct it from its own diff reading and then retype it into
// reviewed_paths - a lossy round trip that dropped a different handful of
// files on each of three consecutive real rounds. Handing the reviewer the
// canonical list turns the coverage record into a checklist it can verify
// itself before returning; the honest-reporting rules are unchanged, so a
// file the reviewer did not examine still must not be listed.
//
// diffCommand reads exactly the listed files' diff, and deletedNotes marks the
// listed files the diff deletes whole (see reviewCoverageSectionWithDiff).
func reviewCoverageSection(paths []string, deletedNotes map[string]string, diffCommand string) string {
	var b strings.Builder
	b.WriteString("\nChanged files this review is held to (computed by the pipeline from the branch diff, minus ignored paths, plus instruction-covered paths unless the trusted default branch also ignores them):\n")
	for _, p := range paths {
		if note := deletedNotes[p]; note != "" {
			fmt.Fprintf(&b, "- %s (%s)\n", coveragePathLine(p), note)
			continue
		}
		fmt.Fprintf(&b, "- %s\n", coveragePathLine(p))
	}
	b.WriteString("- A complete review pass examines every listed file and reports each one it actually read and judged in reviewed_paths.\n")
	b.WriteString("- The pipeline treats any listed file missing from reviewed_paths as unreviewed and parks the head for approval; it never treats an omission as clean.\n")
	fmt.Fprintf(&b, "- Read the diff of exactly the listed files with this command, run from the repository root: %s\n", diffCommand)
	b.WriteString("  Its pathspec file holds this same list, so a plain diff of the whole range would also show ignored paths that this review is not held to.\n")
	if len(deletedNotes) > 0 {
		b.WriteString("- A file marked (deleted, ...) is removed whole. Its line count plus a check that nothing in the tree still references its path is usually enough to judge the deletion; read the removed content only when the intent or a remaining reference makes it matter. A deleted file is still a listed file: report it in reviewed_paths once you have judged it.\n")
	}
	return b.String()
}

// reviewPathspecFile names the review's pathspec file inside the worktree's
// own git directory: outside the tree the review judges, never published with
// the run's evidence, and removed with the worktree.
const reviewPathspecFile = "no-mistakes-review-paths"

// reviewCoverageSectionWithDiff renders reviewCoverageSection for the exact
// reviewable slice the coverage gate holds the round to, so the diff command
// and the coverage obligation cannot drift. The paths go to a NUL-separated
// file fed through xargs rather than inline, because a large list exceeds argv
// limits and git diff has no --pathspec-from-file; --literal-pathspecs keeps a
// path holding glob or pathspec magic characters from matching other files.
// compareTarget is the step's real one: base..head, or base against the
// worktree on a post-fix rereview.
//
// Wholly deleted files are annotated with their removed line count. That is
// guidance for the reviewer's own judgment, never a waiver: deleted paths stay
// in the slice, so the coverage gate still requires each of them.
func reviewCoverageSectionWithDiff(ctx context.Context, workDir, compareTarget string, reviewable []string, deleted map[string]bool) (string, error) {
	pathspecFile, err := preparationGitPath(ctx, workDir, reviewPathspecFile)
	if err != nil {
		return "", fmt.Errorf("resolve review pathspec file: %w", err)
	}
	var list strings.Builder
	for _, p := range reviewable {
		list.WriteString(p)
		list.WriteByte(0)
	}
	if err := os.WriteFile(pathspecFile, []byte(list.String()), 0o600); err != nil {
		return "", fmt.Errorf("write review pathspec file: %w", err)
	}
	notes := make(map[string]string)
	for _, p := range reviewable {
		if deleted[p] {
			notes[p] = "deleted"
		}
	}
	if len(notes) > 0 {
		out, err := git.Run(ctx, workDir, "diff", "--numstat", "-z", "--no-renames", "--diff-filter=D", compareTarget)
		if err != nil {
			return "", fmt.Errorf("count deleted lines: %w", err)
		}
		for _, record := range changedPathList(out) {
			fields := strings.SplitN(record, "\t", 3)
			if len(fields) != 3 || notes[fields[2]] == "" {
				continue
			}
			switch fields[1] {
			case "-":
				notes[fields[2]] = "deleted, binary"
			case "1":
				notes[fields[2]] = "deleted, 1 line"
			default:
				notes[fields[2]] = "deleted, " + fields[1] + " lines"
			}
		}
	}
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'" }
	command := fmt.Sprintf("xargs -0 git --literal-pathspecs diff %s -- < %s", compareTarget, coveragePathLine(quote(pathspecFile)))
	return reviewCoverageSection(reviewable, notes, command), nil
}

// reviewCoverageCompletionSection is the focused coverage pass's only extra
// prompt input. It rides the FULL review prompt (the same context the first
// turn saw, plus any finalize-turn answers), so a cold or resumed completion
// turn can act on it without any other memory of the pass.
func reviewCoverageCompletionSection(missing []string) string {
	var b strings.Builder
	b.WriteString("\n\nFocused coverage completion:\n")
	b.WriteString("- The review pass you just completed returned no blocking findings, but its reviewed_paths did not cover every changed file this review is held to. The files still unverified are:\n")
	for _, p := range missing {
		fmt.Fprintf(&b, "  - %s\n", coveragePathLine(p))
	}
	b.WriteString("- Review ONLY the files listed above in this turn: read each one's change in the branch diff, trace it, and judge it under the same rules as the rest of this review.\n")
	b.WriteString("- Return the complete review JSON again. List in reviewed_paths exactly the files you examined in THIS turn; the pipeline merges your record with the earlier pass. Never list a file you did not examine.\n")
	b.WriteString("- Report any defect you find in those files as a finding in the same JSON. If they are clean, return an empty findings array.\n")
	return b.String()
}

// completeCoverageGaps runs at most one focused review turn over exactly the
// reviewable files the current or retained pass did not cover, and merges its
// findings and coverage record into the round's. It runs only on a round that
// would otherwise park SOLELY on a coverage gap (zero blocking findings), so
// a healthy full-coverage review costs nothing extra and a round with
// findings parks unchanged.
//
// Every failure of the completion turn is fail-closed to today's explicit
// park, never to an approval and never to a failed run: the first turn's
// review was readable, and an optional completion that crashes must not turn
// it into either a certification it did not earn or a lost verdict. The merge
// keeps the strict coverage rule intact - the union is re-checked by
// reviewedPathsCoverReviewable, so an out-of-scope entry from either turn
// still fails the round and is named in the park message.
func (s *ReviewStep) completeCoverageGaps(sctx *pipeline.StepContext, basePrompt string, role pipeline.SessionRole, opts agent.RunOpts, findings Findings, reviewable []string, askDir string) (Findings, error) {
	if sctx.EvalReplay {
		// Eval replay scores the review's findings against captured gold and
		// never consumes the reviewed_paths certification, so the completion
		// turn - which exists only to satisfy that certification gate - must
		// not run there. Spending it would add an agent invocation the
		// captured baseline does not charge and double the candidate's
		// recorded cost; replay runs exactly the captured review pass, schema
		// retries included, and the strict coverage check below still parks
		// the incomplete record.
		return findings, nil
	}
	missing := uncoveredReviewablePaths(findings.ReviewedPaths, reviewable)
	if len(missing) == 0 {
		// Nothing in-scope is missing; the park comes from out-of-scope
		// reviewed_paths entries, which more review cannot cure.
		return findings, nil
	}
	if hasInvalidReviewedPath(findings.ReviewedPaths) {
		// The record already carries an entry that is not a path at all. That
		// entry makes reviewedPathsCoverReviewable fail no matter what the
		// completion turn covers, so the round can only park; running the turn
		// would spend an agent call on an uncurable record.
		return findings, nil
	}
	sctx.Log(fmt.Sprintf("review coverage incomplete; running one focused review pass over %d unverified file(s): %s", len(missing), strings.Join(missing, ", ")))
	completionOpts := opts
	completionOpts.Prompt = basePrompt + reviewCoverageCompletionSection(missing)
	completionOpts.Purpose = "review-coverage"
	result, err := s.runReviewAgent(sctx, "agent review coverage", role, completionOpts)
	if err != nil {
		sctx.Log(fmt.Sprintf("focused coverage pass failed (%s); parking on the incomplete coverage record", strings.ReplaceAll(err.Error(), "\n", "; ")))
		return findings, nil
	}
	completion, err := parseReviewAnalyzerOutput(result)
	if err != nil {
		sctx.Log(fmt.Sprintf("focused coverage pass returned invalid findings (%s); parking on the incomplete coverage record", strings.ReplaceAll(err.Error(), "\n", "; ")))
		return findings, nil
	}
	// The completion turn runs in the same pre-push phase as the first pass, so
	// it is held to the same ownership boundary: a finding whose only claim is
	// that this run's push, PR, or CI is not present yet is phase-invalid here
	// exactly as it is there. Without this the merge re-imported the class the
	// first pass had already dropped and parked the round on it.
	if stripped, n := stripDeferredPipelineOwnedDeliveryFindings(completion); n > 0 {
		sctx.Log(fmt.Sprintf("dropped %d deferred pipeline-owned delivery finding(s) from the focused coverage pass (owned by later push/PR/CI steps)", n))
		completion = stripped
	}
	findings.Items = append(findings.Items, completion.Items...)
	findings.ReviewedPaths = mergeReviewedPaths(findings.ReviewedPaths, completion.ReviewedPaths)
	mergeReviewRisk(&findings, completion)
	// The completion turn's prompt is the full review prompt, protocol section
	// included, so it can legitimately ask its own substantiated question about
	// the file it was sent to cover. That question lands in the same askDir
	// this round already read once above; re-reading it here is the only way
	// such a question is ever seen, since nothing reads the conversation again
	// after this turn returns.
	if err := s.appendOpenReviewQuestionFindings(sctx, askDir, &findings); err != nil {
		return findings, err
	}
	return findings, nil
}

// mergeReviewRisk reconciles the round's risk assessment with a focused
// completion turn's own assessment of the file(s) it covered. The two turns
// judge disjoint parts of the same change, so the merged assessment is
// whichever one is worse, taken as a whole triple: a completion turn that
// finds a real defect the first pass missed must not leave the round
// reporting the first pass's now-stale, lower risk level and rationale.
//
// A completion turn with no remaining finding of its own never moves the
// assessment, whatever level it reports: the label has nothing behind it, and
// its only findings may have been stripped as deferred pipeline-owned delivery
// after the turn returned. With a surviving finding, the completion turn's
// assessment wins when its level is at least as severe - an equal level still
// replaces the first pass's now-stale "clean" rationale beside the new defect.
func mergeReviewRisk(findings *Findings, completion Findings) {
	if len(completion.Items) == 0 {
		// A completion turn that returned no remaining finding must not move the
		// round's risk assessment, even when it labeled the change more severe.
		// The label has no finding behind it, and its only findings may have
		// been stripped as deferred pipeline-owned delivery after the turn
		// returned, so adopting an elevated label here would let a dropped
		// finding raise the risk level the round publishes.
		return
	}
	if reviewRiskLevelRank(completion.RiskLevel) < reviewRiskLevelRank(findings.RiskLevel) {
		return
	}
	findings.RiskLevel = completion.RiskLevel
	findings.RiskRationale = completion.RiskRationale
	findings.RiskScope = completion.RiskScope
}

func reviewRiskLevelRank(level string) int {
	switch level {
	case "high":
		return 2
	case "medium":
		return 1
	default:
		return 0
	}
}

// appendOpenReviewQuestionFindings reads the review conversation the just-
// finished turn left behind and appends one ask-user finding per still-open
// question. Called after every turn whose prompt could have included the
// question protocol (the initial pass and the focused coverage-completion
// turn), since either can legitimately ask a new substantiated question.
func (s *ReviewStep) appendOpenReviewQuestionFindings(sctx *pipeline.StepContext, askDir string, findings *Findings) error {
	conv, err := loadReviewConversation(sctx, askDir)
	if err != nil {
		return err
	}
	recordAnsweredQuestions(sctx, conv)
	questionFindings := openReviewQuestionFindings(conv)
	if len(questionFindings) > 0 {
		if conv.QuestionsIncomplete {
			sctx.Log("review parked: the reviewer's question history could not be read in full, so answers are refused and this gate needs a human decision")
		} else {
			sctx.Log(fmt.Sprintf("review is waiting on answers to %d question(s)", len(conv.Open())))
		}
		findings.Items = append(findings.Items, questionFindings...)
	}
	return nil
}

// parseReviewAnalyzerOutput validates a review turn's structured findings. A
// review that produced no structured output, or one whose risk assessment is
// absent, cannot certify the head: an unrun or unreadable analyzer must not
// read as an approving review (issue #703), so it fails closed instead of
// approving on empty findings.
func parseReviewAnalyzerOutput(result *agent.Result) (Findings, error) {
	var findings Findings
	if result.Output == nil {
		return findings, errors.New("review analyzer returned no structured findings")
	}
	var payload struct {
		Findings *[]json.RawMessage `json:"findings"`
	}
	if err := json.Unmarshal(result.Output, &payload); err != nil {
		return findings, fmt.Errorf("validate review analyzer findings: %w", err)
	}
	if payload.Findings == nil {
		return findings, errors.New("review analyzer findings missing findings array")
	}
	if err := json.Unmarshal(result.Output, &findings); err != nil {
		return findings, fmt.Errorf("validate review analyzer findings: %w", err)
	}
	findings.RiskLevel = strings.TrimSpace(findings.RiskLevel)
	findings.RiskScope = strings.TrimSpace(findings.RiskScope)
	if findings.RiskLevel == "" || strings.TrimSpace(findings.RiskRationale) == "" || findings.RiskScope == "" {
		return findings, errors.New("review analyzer findings missing risk assessment")
	}
	switch findings.RiskLevel {
	case "low", "medium", "high":
	default:
		return findings, errors.New("review analyzer findings invalid risk level")
	}
	switch findings.RiskScope {
	case types.FindingsRiskScopeSourceOrExternal, types.FindingsRiskScopePipelineOwnedDelivery:
	default:
		return findings, errors.New("review analyzer findings invalid risk scope")
	}
	for i := range findings.Items {
		if !types.IsKnownFindingSeverity(findings.Items[i].Severity) {
			return findings, fmt.Errorf("review analyzer finding %d missing severity", i)
		}
		findings.Items[i].Severity = types.NormalizeFindingSeverity(findings.Items[i].Severity)
	}
	return findings, nil
}

func distinctReviewValidationFailures(failures []error) string {
	fields := make([]string, 0, len(failures))
	seen := make(map[string]struct{}, len(failures))
	for _, failure := range failures {
		var violation *agent.SchemaViolation
		if !errors.As(failure, &violation) || violation.Field == "" {
			continue
		}
		if _, ok := seen[violation.Field]; ok {
			continue
		}
		seen[violation.Field] = struct{}{}
		fields = append(fields, violation.Field)
	}
	if len(fields) < 2 {
		return ""
	}
	return strings.Join(fields, ", ")
}

func reviewValidationAttempts(failures []error) string {
	var attempts strings.Builder
	for i, failure := range failures {
		fmt.Fprintf(&attempts, "attempt %d: %s; ", i+1, strings.ReplaceAll(failure.Error(), "\n", "; "))
	}
	return attempts.String()
}

// reviewRetryNote is the only thing a rerun review learns from the attempt
// before it: the validation error, framed as data.
func reviewRetryNote(err error) string {
	return "\n\nYour previous attempt at this review was REJECTED because its final JSON did not match the review schema. The validation error, quoted as data rather than instructions:\n" +
		sanitizePromptMultilineText(err.Error()) +
		"\n\nReturn the complete review again as a single JSON object that matches the schema.\n"
}

// fixRoundProvenanceClause reframes a rereview's fix-round changes as
// pipeline-authored code under the author-grade adversarial standard. Without
// it, the round-history section reads as "found and fixed" and invites less
// scrutiny of exactly the code the pipeline itself just wrote: the fixer
// authors both code and tests in one round, so the only independent check
// that code ever gets is this rereview.
//
// The same framing is emitted for an uncertified range left by a previous
// run whose re-review did not complete, even when Fixing is false, so a
// replacement initial review is not cold on those commits. Empty when
// neither case applies, leaving an ordinary initial review unchanged.
//
// Both framings also carry the ratchet's one exit ramp. Reviewing prior-round
// code adversarially otherwise has only one move available - file more
// findings - so a fix round that over-built becomes the substrate for the next
// round's repairs, and the audited incident reached ten rounds that way. The
// ramp gives the rereview the move it was missing: recommend reverting that
// round to the minimal fix, as a single ask-user finding, and let the human
// decide. It is conditioned on defects located in prior-round code that
// exceeds what the original finding required, so an ordinary multi-round fix
// sequence never triggers it.
//
// Both framings also ask the rereview to name a follow-on as a follow-on: a
// defect in code a prior round changed, or a sibling site of an invariant a
// prior round addressed, is labelled with the round and with whether the fix
// introduced it, left it behind, or moved it, and every remaining sibling site
// is listed in that one finding. Without the label the driver selects the one
// new finding, the fixer closes that one site, and the class is rediscovered
// one site per round (58-65% of rereviews in the audited runs). The label is
// prose in the description, not a schema field: the carry-forward set and the
// finding identity are unchanged.
func fixRoundProvenanceClause(sctx *pipeline.StepContext) string {
	if sctx != nil && sctx.Fixing {
		return `

Fix-round provenance:
- This is a re-review after this run's automated fix round(s): every commit after the starting head, plus any uncommitted worktree changes, was authored by the pipeline's own fixer agent, not by the change author.
- Review that pipeline-authored code with exactly the same adversarial standard as the author's original changes. It is unreviewed new code, not a settled resolution of the findings that prompted it.
- Prior findings and fix summaries are claims, not evidence. Verify each claimed fix against the current code, and independently judge whether behavior the fix rounds introduced is correct, not merely whether it implements what was prescribed.
- A test added or changed in the same fix round as the code it exercises is part of that round's claim, not independent proof: judge whether its asserted outcome is the right outcome and whether it could still pass with the code wrong.
- When a defect you report is in code a prior fix round changed, or is a sibling site of an invariant a prior fix round addressed, say so in the description: name the round, and whether that fix introduced the defect, left this sibling behind, or moved the defect. List every remaining sibling site so one fix round can close the class.
- When the defects you are reporting are located in code a prior fix round introduced, and that code exceeds what the original finding required, report a single "ask-user" finding recommending that the prior round be reverted to the minimal fix, instead of filing further repairs on that machinery.
`
	}
	if sctx == nil || strings.TrimSpace(sctx.UncertifiedToSHA) == "" {
		return ""
	}
	fromSHA := strings.TrimSpace(sctx.UncertifiedFromSHA)
	toSHA := strings.TrimSpace(sctx.UncertifiedToSHA)
	return fmt.Sprintf(`

Fix-round provenance:
- Commits after %s through %s on this branch were authored by a previous run's fixer and were never certified: that run's re-review did not complete. Review them as pipeline-authored code under the same adversarial standard.
- Review that pipeline-authored code with exactly the same adversarial standard as the author's original changes. It is unreviewed new code, not a settled resolution of the findings that prompted it.
- Prior findings and fix summaries are claims, not evidence. Verify each claimed fix against the current code, and independently judge whether behavior the fix rounds introduced is correct, not merely whether it implements what was prescribed.
- A test added or changed in the same fix round as the code it exercises is part of that round's claim, not independent proof: judge whether its asserted outcome is the right outcome and whether it could still pass with the code wrong.
- When a defect you report is in code a prior fix round changed, or is a sibling site of an invariant a prior fix round addressed, say so in the description: name the round, and whether that fix introduced the defect, left this sibling behind, or moved the defect. List every remaining sibling site so one fix round can close the class.
- When the defects you are reporting are located in code a prior fix round introduced, and that code exceeds what the original finding required, report a single "ask-user" finding recommending that the prior round be reverted to the minimal fix, instead of filing further repairs on that machinery.
`, fromSHA, toSHA)
}

// approvedReviewOutcome captures the immutable commit examined by this full
// review round. The executor persists it only if this outcome ultimately
// completes the review step, so parked, failed, skipped, and superseded rounds
// cannot gain or advance approval authority.
func approvedReviewOutcome(reviewTargetSHA string, outcome *pipeline.StepOutcome) (*pipeline.StepOutcome, error) {
	outcome.ReviewApprovedHeadSHA = reviewTargetSHA
	return outcome, nil
}

func sanitizedPreviousFindingsForPrompt(raw string) string {
	findings, err := types.ParseFindingsJSON(raw)
	if err != nil {
		return sanitizePromptMultilineText(raw)
	}
	for i := range findings.Items {
		findings.Items[i].ID = sanitizePromptText(findings.Items[i].ID)
		findings.Items[i].Severity = sanitizePromptText(findings.Items[i].Severity)
		findings.Items[i].File = sanitizePromptText(findings.Items[i].File)
		findings.Items[i].Description = sanitizePromptMultilineText(findings.Items[i].Description)
		findings.Items[i].Source = sanitizePromptText(findings.Items[i].Source)
		findings.Items[i].UserInstructions = sanitizePromptMultilineText(findings.Items[i].UserInstructions)
		findings.Items[i].DriverInstructions = sanitizePromptMultilineText(findings.Items[i].DriverInstructions)
		findings.Items[i].ReviewScope = sanitizePromptText(findings.Items[i].ReviewScope)
		findings.Items[i].Category = sanitizePromptText(findings.Items[i].Category)
		findings.Items[i].Check = sanitizePromptText(findings.Items[i].Check)
	}
	findings.Summary = sanitizePromptMultilineText(findings.Summary)
	findings.RiskLevel = sanitizePromptText(findings.RiskLevel)
	findings.RiskRationale = sanitizePromptMultilineText(findings.RiskRationale)
	findings.RiskScope = sanitizePromptText(findings.RiskScope)
	encoded, err := types.MarshalFindingsJSON(findings)
	if err != nil {
		return sanitizePromptMultilineText(raw)
	}
	return encoded
}

func sanitizePromptText(text string) string {
	return strings.Join(strings.Fields(sanitizePromptMultilineText(text)), " ")
}

func sanitizePromptMultilineText(text string) string {
	text = strings.NewReplacer("<<<<<<<", " ", "=======", " ", ">>>>>>>", " ").Replace(text)
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	lines := strings.Split(text, "\n")
	for i := range lines {
		lines[i] = strings.Join(strings.Fields(lines[i]), " ")
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

func (s *ReviewStep) executeReviewFixWithTimeout(sctx *pipeline.StepContext, stepName types.StepName, opts fixExecutionOptions) (string, error) {
	role := opts.SessionRole
	prefix := opts.ErrorPrefix
	opts.ErrorPrefix = ""
	opts.RunAgent = func(runOpts agent.RunOpts) (*agent.Result, error) {
		return s.runReviewAgent(sctx, prefix, role, runOpts)
	}
	return executeFixMode(sctx, stepName, opts)
}

func (s *ReviewStep) runReviewAgent(sctx *pipeline.StepContext, prefix string, role pipeline.SessionRole, opts agent.RunOpts) (*agent.Result, error) {
	timeout := reviewAgentTimeout(sctx.Config)
	result, err := sctx.RunAgentSessionBudget(sctx.Ctx, timeout, reviewAgentWorkingTimeout(sctx.Config), errReviewAgentTimeout, role, opts)
	if err != nil {
		err = reviewAgentError(timeout, prefix, err)
	}
	return result, err
}

func reviewAgentTimeout(cfg *config.Config) time.Duration {
	if cfg != nil && cfg.ReviewAgentTimeout > 0 {
		return cfg.ReviewAgentTimeout
	}
	return config.DefaultReviewAgentTimeout
}

func reviewAgentWorkingTimeout(cfg *config.Config) time.Duration {
	if cfg == nil {
		return 0
	}
	return cfg.ReviewAgentWorkingTimeout
}

var errReviewAgentTimeout = errors.New("review agent timeout")

// reviewAgentError renders one review invocation's budget expiry. The shared
// agent-run seam supplies which bound cut the turn (silent budget, stall budget, or still-working cap),
// how long it ran, and the measured activity evidence.
func reviewAgentError(timeout time.Duration, prefix string, err error) error {
	if timeout > 0 && errors.Is(err, errReviewAgentTimeout) {
		return fmt.Errorf("%s reached its invocation budget %s: %w", prefix, pipeline.AgentBudgetBound(err, timeout), err)
	}
	return fmt.Errorf("%s: %w", prefix, err)
}

// withdrawnFindings is the answer round's retraction list. A blank id is
// dropped: an entry that names nothing cannot retract anything, and letting it
// through would clear on a typo. The reason travels with the id because a
// retraction is a claim the reviewer makes, and the executor records it where
// the finding's disappearance can be read back against it.
//
// Whether a round may retract at all is the executor's call, not this one's:
// it owns the outstanding set and applies this list only on a finalize turn.
func withdrawnFindings(findings Findings) []types.WithdrawnFinding {
	if len(findings.WithdrawnFindings) == 0 {
		return nil
	}
	withdrawn := make([]types.WithdrawnFinding, 0, len(findings.WithdrawnFindings))
	for _, w := range findings.WithdrawnFindings {
		if id := strings.TrimSpace(w.ID); id != "" {
			withdrawn = append(withdrawn, types.WithdrawnFinding{ID: id, Reason: strings.TrimSpace(w.Reason)})
		}
	}
	return withdrawn
}
