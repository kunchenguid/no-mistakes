package config

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/kunchenguid/no-mistakes/internal/agentcfg"
	"github.com/kunchenguid/no-mistakes/internal/evidence"
	"github.com/kunchenguid/no-mistakes/internal/types"
	"github.com/kunchenguid/no-mistakes/internal/winproc"
	"github.com/kunchenguid/no-mistakes/internal/worktrees"
	"gopkg.in/yaml.v3"
)

// CI monitor timeout constants.
//
// CITimeout is interpreted by the CI step as the maximum time to babysit an
// open PR with no base-branch movement before giving up. The monitor re-arms
// this timer every time the base branch advances (see internal/pipeline/steps
// ci.go), so an actively-rebased PR keeps its monitor. The value is
// deliberately long because a green PR can legitimately wait days on a
// dependency PR or on review; a torn-down or abandoned run is reaped
// explicitly via `no-mistakes axi abort --run <id>` rather than by a short
// timeout.
const (
	// DefaultCITimeout is the monitor's idle timeout when ci_timeout is unset.
	DefaultCITimeout = 7 * 24 * time.Hour
	// DefaultStepQuietWarning is how long a running/fixing step can go without
	// a new log or lifecycle activity before AXI status marks it quiet.
	DefaultStepQuietWarning = 10 * time.Minute
	// DefaultAgentTimeout is the silent-kill budget for one pipeline agent
	// invocation that does not install a more specific deadline, so a silent
	// agent cannot leave a run active forever. A still-working invocation
	// continues past it only when the matching working timeout is set.
	// Review and Test keep their own knobs; this is the default-by-construction
	// budget for every other step.
	DefaultAgentTimeout = 30 * time.Minute
	// DefaultReviewAgentTimeout is the stall budget for one review or
	// review-fix invocation. Every later invocation derives a fresh budget, so
	// a stalled agent is bounded without charging the next turn.
	DefaultReviewAgentTimeout = 30 * time.Minute
	// DefaultTestAgentTimeout is the stall budget for one Test-step agent
	// invocation, including the post-test evidence-gathering turn and a
	// Test-repair turn, so a silent agent cannot leave a run active forever.
	DefaultTestAgentTimeout = 30 * time.Minute
	// DefaultDaemonConnectTimeout bounds client IPC connection attempts to a
	// daemon socket that exists but is not accepting connections.
	DefaultDaemonConnectTimeout = 3 * time.Second
	// DefaultBranchSyncRemoteTimeout bounds each remote Git operation (ls-remote, fetch) in internal/branchsync. Global-config-only; a pushed branch cannot change it. Timeout still fails closed.
	DefaultBranchSyncRemoteTimeout = 60 * time.Second
	// DefaultGateReconcileInterval is how often a parked approval gate is
	// rechecked. Global-config-only; a pushed branch cannot change it.
	DefaultGateReconcileInterval = 2 * time.Minute
	// DefaultGateReconcileTimeout is the deadline for one approval-gate
	// reconciliation check (including host.Available / gh auth status).
	// Global-config-only; a pushed branch cannot change it.
	DefaultGateReconcileTimeout = 30 * time.Second
	// CITimeoutUnlimited is the sentinel meaning "monitor until the PR is
	// merged, closed, handed off, or aborted - never self-terminate".
	// Any non-positive ci_timeout, or the keywords "unlimited", "none",
	// "off", and "never", resolves to this.
	CITimeoutUnlimited = time.Duration(-1)
	// DefaultCIRerunTransient is the per-check rerun budget the CI step uses
	// when ci.rerun_transient is unset. It is 0 because GitHub's CANCELLED
	// conclusion does not carry a cause: the same value covers a provider
	// aborting its own infrastructure, a maintainer stopping a runaway or
	// unsafe job, and repository concurrency with cancel-in-progress. Until a
	// reliable cause signal exists, restarting on that ambiguity risks
	// re-running work a person deliberately stopped, so rerunning cancelled
	// checks is an explicit opt-in rather than a default.
	DefaultCIRerunTransient = 0
	// MaxCIRerunTransient caps ci.rerun_transient. Reruns are cheap compared
	// with an agent round, but they are not free: each one keeps the monitor
	// polling the same commit, so the budget stays small by construction.
	MaxCIRerunTransient = 5
	// DefaultCIRevalidateRepairs is the policy the CI step uses when
	// ci.revalidate_repairs is unset. It is false because restarting the whole
	// pipeline at Review for every CI repair is the single most expensive
	// thing the pipeline can do to a run: it replays Review, Test, Document,
	// Lint, Push, and PR against the repaired head, so one repair costs
	// another full agent pass over the whole change. VISION.md's cost
	// constraint makes that opt-in.
	//
	// False does not mean "always publish". It means "publish when it is
	// provably safe to": a repair is published only when its head is the run's
	// review-approved commit or a descendant of it, and any repair that cannot
	// show that - every merge-conflict repair, since a rebase rewrites the
	// head - revalidates from Review instead. See CI.RevalidateRepairs.
	DefaultCIRevalidateRepairs = false
	// CIReviewBotCommentsOnFailure reads a registered review bot's unresolved
	// comments only when that bot's check failed.
	CIReviewBotCommentsOnFailure = "on_failure"
	// CIReviewBotCommentsAlways also reads them when the bot's check completed
	// green on the current head, or has not registered on it yet once every
	// other check is green.
	CIReviewBotCommentsAlways = "always"
	// DefaultCIReviewBotComments is the policy the CI step uses when
	// ci.review_bot_comments is unset. It is "on_failure" because reading a
	// green check's comments makes an unresolved bot comment block
	// checks-passed, which is a new default no installation asked for; a
	// repository opts in with "always".
	DefaultCIReviewBotComments = CIReviewBotCommentsOnFailure
	// RebaseStrategyRebase replays the branch on top of the moved base. It is
	// the historical behavior and the default.
	RebaseStrategyRebase = "rebase"
	// RebaseStrategyMerge integrates the moved base with a merge commit whose
	// first parent is the branch head the pipeline reviewed.
	RebaseStrategyMerge = "merge"
	// DefaultRebaseStrategy is how the rebase step integrates a base branch
	// that moved under the gated branch when rebase.strategy is unset.
	//
	// It is "rebase" because that is what every existing installation already
	// does: the merge shape changes the commits a run publishes, so it is an
	// explicit opt-in rather than something a version bump turns on under a
	// repository that never asked for it. See Rebase.Strategy for what the
	// merge shape buys.
	DefaultRebaseStrategy = RebaseStrategyRebase
	// DefaultEvalMaxCases caps the auto-captured local eval corpus. Cases
	// share one object pool per repository, so the marginal cost of a case is
	// its JSON records plus the objects its commits actually introduced, not a
	// copy of the repository. The cap exists to bound that JSON and to keep
	// the corpus a recent, representative window rather than an archive.
	DefaultEvalMaxCases = 200
	// DefaultEvalDiversifiedSize caps the official gold-only eval set.
	// 0 means one gold case per stratum with no Hamilton bound.
	DefaultEvalDiversifiedSize = 32
	// DefaultEvidenceRetention is how long a run's on-disk evidence survives
	// before the daemon reaps it. It is comfortably longer than typical PR
	// review latency because a PR body references these artifacts by local path
	// whenever publishing is off or the provider has no derivable links. This
	// is no-mistakes' own budget: the point of owning it is that no OS temp
	// timer decides when a user's screenshots disappear.
	DefaultEvidenceRetention = 14 * 24 * time.Hour
	// DefaultEvidenceMaxRuns caps how many run directories survive regardless
	// of age, so a burst of parallel runs that all land inside the retention
	// window still cannot grow the directory without bound.
	DefaultEvidenceMaxRuns = 200
	// DefaultWorktreeRetention bounds how long a terminal run's leftover
	// worktree directory survives under the default <NM_HOME>/worktrees tree.
	// A run's worktree is already removed the moment its pipeline finishes
	// (see daemon.RunManager.removeRunWorktree); this budget only ever governs
	// the leftover a failed removal - or a protected-path refusal that later
	// became removable - left behind, so it is deliberately short: these
	// directories are often full toolchain checkouts (node_modules and the
	// like), not the small text artifacts test.evidence.retention bounds.
	DefaultWorktreeRetention = 24 * time.Hour
	// DefaultWorktreeMaxRuns caps how many leftover worktree directories
	// survive regardless of age, for the same reason DefaultEvidenceMaxRuns
	// does: a burst of failures inside the retention window must still not
	// grow the directory without bound.
	DefaultWorktreeMaxRuns = 20
	// DefaultQuotaExpectedRunLength is the runway floor a projected
	// exhaustion must clear for an agent to stay rankable: a subscription
	// projected to run out inside this window cannot be trusted to carry a
	// typical run, so the candidate drops below rankable ones. It is an
	// expectation, not a promise - no-mistakes never cancels a run for
	// exceeding it.
	DefaultQuotaExpectedRunLength = 90 * time.Minute
	// DefaultQuotaReadTimeout bounds one quota-axi read at run setup.
	// quota-axi may delegate an expired session's renewal to the vendor CLI
	// that owns it, so the default is generous but bounded: a slow read must
	// never delay a run's start by more than this.
	DefaultQuotaReadTimeout = 15 * time.Second
)

// GlobalConfig represents ~/.no-mistakes/config.yaml.
type GlobalConfig struct {
	SourceYAML           []byte              `yaml:"-"`
	Agent                types.AgentName     `yaml:"agent"`
	Agents               []types.AgentName   `yaml:"-"`
	ACPXPath             string              `yaml:"acpx_path"`
	ForgejoAXIPath       string              `yaml:"forgejo_axi_path"`
	ACPRegistryOverrides map[string]string   `yaml:"acp_registry_overrides"`
	AgentPathOverride    map[string]string   `yaml:"agent_path_override"`
	AgentArgsOverride    map[string][]string `yaml:"agent_args_override"`
	// AgentConfig is the harness-neutral per-agent tuning map (agent_config):
	// model and reasoning effort stated once in a common spelling, mapped down
	// to each harness's own mechanism by internal/agentcfg. It is additive to
	// agent_args_override, which still wins for any knob it already pins
	// natively, so every configuration written before this field keeps its exact
	// previous behavior. Global-only for the same reason as
	// agent_args_override: it describes this machine's agent setup and decides
	// which model runs with the operator's credentials, so no pushed branch may
	// set it.
	AgentConfig map[string]agentcfg.Profile `yaml:"agent_config"`
	// QuotaRouting is the opt-in, global-only quota-aware agent ordering: at
	// run setup the daemon reads one snapshot from the local quota-axi tool
	// and reorders the resolved agent list by quota evidence. See QuotaRouting
	// for the fields. Global-only because it decides which of this machine's
	// credential-bearing agents a run spends, so no pushed branch may enable
	// it, widen its budgets, or retarget its executable.
	QuotaRouting QuotaRouting `yaml:"-"`
	// QuotaProviders is the per-agent declared quota-axi provider id parsed
	// from agent_config entries (quota_provider). It rides agent_config
	// because it is per-agent machine tuning like model and effort, and it is
	// global-only for the same reason: it decides which credential pool a
	// run's quota evidence is read from.
	QuotaProviders map[string]string `yaml:"-"`
	// ReviewAgents selects independent review-loop harnesses and profiles.
	// Operator-only: a repository_overrides entry may replace roles for its
	// remote, but repository config can never select credential/model profiles.
	ReviewAgents map[string]ReviewAgent `yaml:"review_agents"`
	// WorktreeRoots places a repository's pipeline run worktrees under a
	// directory the operator chose instead of the default
	// <NM_HOME>/worktrees/<repoID>. Keys are registered checkout paths
	// (Repo.WorkingPath), values are absolute directories. It exists for
	// directory-scoped toolchain configuration (mise, direnv), which resolves
	// by path ancestry and therefore never reaches a worktree under NM_HOME.
	// Placement is resolved for every consumer in internal/worktrees.
	WorktreeRoots map[string]string `yaml:"worktree_roots"`
	// Worktree bounds how long a terminal run's leftover worktree directory
	// survives on this machine. Global-only for the same reason as Eval: it
	// describes local disk retention, never a repository policy, so no
	// pushed branch may set it.
	Worktree Worktree `yaml:"-"`
	// Daemon configures how this machine runs the background daemon.
	// Global-only: it decides whether a per-user service is installed on the
	// operator's machine, so no pushed branch may set it.
	Daemon            DaemonConfig  `yaml:"-"`
	CITimeout         time.Duration `yaml:"-"`
	StepQuietWarning  time.Duration `yaml:"-"`
	AgentTimeout      time.Duration `yaml:"-"`
	AgentCrashRetries int           `yaml:"-"`
	// RerunResume lets a rerun continue the branch's failed or superseded
	// run from its failed step when the same-SHA fence holds. Global-only
	// like AgentCrashRetries: it decides how much validation a run may
	// reuse, so no pushed branch may enable it.
	RerunResume bool `yaml:"-"`
	// MaxConcurrentRuns caps how many pipeline runs may execute at once on
	// this machine. A newly submitted run past the cap waits in the pending
	// queue in submission order until a running run finishes, fails, or is
	// cancelled. Zero (the default) means unlimited. Global-only: it admits
	// this machine's daemon-wide execution, so no pushed branch may set it.
	MaxConcurrentRuns         int           `yaml:"-"`
	AgentTimeoutsConfigured   bool          `yaml:"-"`
	ReviewAgentTimeout        time.Duration `yaml:"-"`
	TestAgentTimeout          time.Duration `yaml:"-"`
	AgentWorkingTimeout       time.Duration `yaml:"-"`
	ReviewAgentWorkingTimeout time.Duration `yaml:"-"`
	TestAgentWorkingTimeout   time.Duration `yaml:"-"`
	DaemonConnectTimeout      time.Duration `yaml:"-"`
	BranchSyncRemoteTimeout   time.Duration `yaml:"-"`
	// GateReconcileInterval / GateReconcileTimeout bound how often and how
	// long a parked approval gate is rechecked. They are machine-local
	// operator knobs (slow hosts, contended gh auth) and global-only so a
	// pushed branch cannot widen or shrink the reconcile budget.
	GateReconcileInterval time.Duration `yaml:"-"`
	GateReconcileTimeout  time.Duration `yaml:"-"`
	LogLevel              string        `yaml:"log_level"`
	// EvidenceDir is the global-only parent directory for new run evidence.
	// Empty keeps <NM_HOME>/evidence (or test.evidence.local_root). A missing
	// or unwritable value falls back to the app-root default at resolution
	// time; already-pinned runs are not moved. A repository cannot set it.
	EvidenceDir string `yaml:"evidence_dir"`
	// SessionReuse controls per-run agent session reuse in the review loop:
	// one durable fixer session across review-fix turns. Review turns always
	// run session-free so the rereview never resumes the session whose
	// findings prescribed the fixes it certifies. Default true; set
	// session_reuse: false to force every invocation cold.
	SessionReuse  bool          `yaml:"-"`
	ForgeProfiles ForgeProfiles `yaml:"forge_profiles"`
	// ProviderPlugins are operator-installed PR/CI provider executables keyed
	// by plugin name. Global-only: see ProviderPlugin.
	ProviderPlugins ProviderPlugins `yaml:"-"`
	// RepositoryOverrides scopes machine-local settings to canonicalized
	// remote host/owner/repository identities.
	RepositoryOverrides RepositoryOverrides `yaml:"repository_overrides"`
	AutoFix             AutoFixRaw
	// CI is the operator's own CI-step floor. It is the only place the rerun
	// budget can be set for a repository whose default branch this machine's
	// user does not control (the common case when contributing to someone
	// else's project), and a trusted repo value still wins over it.
	CI CIRaw
	// Rebase is the operator's own rebase-step default. A trusted repo
	// value still wins over it.
	Rebase RebaseRaw
	Commit GlobalCommitRaw
	PR     GlobalPRRaw
	Intent GlobalIntentRaw
	Test   TestRaw
	// Review carries the operator's own review guidance for every gated
	// repository. Only path_instructions exists here: like review_agents it
	// comes from this machine, never from a pushed branch, and it can only add
	// requirements to a review, so it sits outside the trusted-default-branch
	// boundary. Merge renders it alongside, never instead of, the repository's
	// trusted rules.
	Review OperatorReviewRaw
	// Eval is resolved at load time because it is global-only: it describes
	// this machine's local eval corpus (disk, retention, whether review rounds
	// record replay provenance), never a repository policy. Keeping it out of
	// RepoConfig means no pushed branch can enable, disable, or resize it.
	Eval      Eval
	Providers ProvidersRaw
}

// globalConfigRaw is the on-disk YAML representation with duration as string.
type globalConfigRaw struct {
	Agent                     agentList                  `yaml:"agent"`
	ACPXPath                  string                     `yaml:"acpx_path"`
	ForgejoAXIPath            string                     `yaml:"forgejo_axi_path"`
	ACPRegistryOverrides      map[string]string          `yaml:"acp_registry_overrides"`
	AgentPathOverride         map[string]string          `yaml:"agent_path_override"`
	AgentArgsOverride         map[string][]string        `yaml:"agent_args_override"`
	AgentConfig               map[string]agentProfileRaw `yaml:"agent_config"`
	QuotaRouting              QuotaRoutingRaw            `yaml:"quota_routing"`
	ReviewAgents              map[string]ReviewAgent     `yaml:"review_agents"`
	WorktreeRoots             map[string]string          `yaml:"worktree_roots"`
	Worktree                  WorktreeRaw                `yaml:"worktree"`
	Daemon                    DaemonConfigRaw            `yaml:"daemon"`
	CITimeout                 string                     `yaml:"ci_timeout"`
	DaemonConnectTimeout      string                     `yaml:"daemon_connect_timeout"`
	BranchSyncRemoteTimeout   string                     `yaml:"branch_sync_remote_timeout"`
	GateReconcileInterval     string                     `yaml:"gate_reconcile_interval"`
	GateReconcileTimeout      string                     `yaml:"gate_reconcile_timeout"`
	BabysitTimeout            string                     `yaml:"babysit_timeout"`
	StepQuietWarning          string                     `yaml:"step_quiet_warning"`
	AgentTimeout              string                     `yaml:"agent_timeout"`
	AgentCrashRetries         int                        `yaml:"agent_crash_retries"`
	RerunResume               bool                       `yaml:"rerun_resume"`
	MaxConcurrentRuns         int                        `yaml:"max_concurrent_runs"`
	ReviewAgentTimeout        string                     `yaml:"review_agent_timeout"`
	TestAgentTimeout          string                     `yaml:"test_agent_timeout"`
	AgentWorkingTimeout       string                     `yaml:"agent_working_timeout"`
	ReviewAgentWorkingTimeout string                     `yaml:"review_agent_working_timeout"`
	TestAgentWorkingTimeout   string                     `yaml:"test_agent_working_timeout"`
	LogLevel                  string                     `yaml:"log_level"`
	EvidenceDir               string                     `yaml:"evidence_dir"`
	SessionReuse              *bool                      `yaml:"session_reuse"`
	AutoFix                   AutoFixRaw                 `yaml:"auto_fix"`
	CI                        CIRaw                      `yaml:"ci"`
	Rebase                    RebaseRaw                  `yaml:"rebase"`
	Commit                    GlobalCommitRaw            `yaml:"commit"`
	PR                        GlobalPRRaw                `yaml:"pr"`
	Intent                    GlobalIntentRaw            `yaml:"intent"`
	Test                      TestRaw                    `yaml:"test"`
	Review                    OperatorReviewRaw          `yaml:"review"`
	Eval                      EvalRaw                    `yaml:"eval"`
	// Jev is the retired jev.review_assist pre-brief block. The feature was
	// removed after the offline trial showed its candidate listing cannot
	// reach the review findings it is meant to surface. The key stays in the
	// raw schema as a tombstone ONLY so a global config that still sets one of
	// the two retired subkeys keeps parsing: the strict decoder would
	// otherwise reject the whole document as an unknown field. Setting either
	// key is reported as deprecated at load and has no effect; the resolved
	// config has no Jev to configure.
	Jev                 retiredJev                   `yaml:"jev"`
	ForgeProfiles       ForgeProfiles                `yaml:"forge_profiles"`
	ProviderPlugins     map[string]providerPluginRaw `yaml:"provider_plugins"`
	RepositoryOverrides RepositoryOverrides          `yaml:"repository_overrides"`
	Providers           ProvidersRaw                 `yaml:"providers"`
}

// ForgeProfile selects one isolated provider CLI configuration directory, or
// one GitHub login already signed in to a gh configuration.
// ExpectedLogin optionally pins the account the profile must be signed in as;
// resolution fails closed when the profile's active login differs. GHUser
// selects an account signed in to the ambient gh configuration by name; its
// token is read once per run and never stored. Both carry an account name only, never credentials.
type ForgeProfile struct {
	GHConfigDir   string `yaml:"gh_config_dir"`
	GLabConfigDir string `yaml:"glab_config_dir"`
	ExpectedLogin string `yaml:"expected_login"`
	GHUser        string `yaml:"gh_user"`
}

// IsGitHub reports whether the profile routes through the gh CLI.
func (p ForgeProfile) IsGitHub() bool {
	return p.GHConfigDir != "" || p.GHUser != ""
}

// ForgeProfiles maps a remote host token, optionally scoped to one repository
// owner as "host/owner", to its machine-local provider profile.
type ForgeProfiles map[string]ForgeProfile

// SplitForgeProfileKey splits a forge_profiles key into its host token and
// optional repository owner. A plain host key returns an empty owner.
func SplitForgeProfileKey(key string) (host, owner string) {
	host, owner, _ = strings.Cut(key, "/")
	return host, owner
}

// RepositoryOverride contains machine-local settings for one normalized remote.
// Review, Document, and Test are additive guidance only: they are rendered
// alongside the repository's trusted rules and can never replace or remove them.
// ReviewAgents replaces the global review_agents entry for each role it names.
type RepositoryOverride struct {
	Commit       GlobalCommitRaw            `yaml:"commit"`
	PR           RepositoryPRRaw            `yaml:"pr"`
	Intent       RepositoryIntentRaw        `yaml:"intent"`
	Commands     map[string]CommandOverride `yaml:"commands"`
	Review       OperatorReviewRaw          `yaml:"review"`
	Document     DocumentRaw                `yaml:"document"`
	Test         RepositoryTestRaw          `yaml:"test"`
	ReviewAgents map[string]ReviewAgent     `yaml:"review_agents"`
}

// RepositoryTestRaw is the test block a repository_overrides entry may set:
// only the additive live-validation runbook, never a setting that steers
// evidence publication or the gate.
type RepositoryTestRaw struct {
	Instructions string `yaml:"instructions"`
}

// OperatorReviewRaw is the review block the operator's global config may set,
// globally or per repository. It deliberately has no conversation flag: that
// one parks the gate for a human and stays the repository's decision.
type OperatorReviewRaw struct {
	PathInstructions []PathInstruction `yaml:"path_instructions"`
}

// GlobalPRRaw contains machine-wide PR presentation defaults.
// Template and PublishIntent are deliberately not machine-wide settings.
type GlobalPRRaw struct {
	Appendix string `yaml:"appendix"`
}

// RepositoryPRRaw contains machine-local per-repository PR defaults.
type RepositoryPRRaw struct {
	TitleFormat *string `yaml:"title_format"`
	Template    string  `yaml:"template"`
	Appendix    string  `yaml:"appendix"`
	// UpdateText is keep or regenerate. Only a matching repository_overrides
	// entry can set it. Empty means regenerate.
	UpdateText string `yaml:"update_text"`
	// WarnMissingCloses makes `axi run` print a warning when the branch name or
	// the intent mentions an issue and --closes was not passed. It never adds a
	// closing reference. Default false.
	WarnMissingCloses bool `yaml:"warn_missing_closes"`
}

// RepositoryIntentRaw is the intent block a repository_overrides entry may set:
// only the tighten-only publication preference, scoped to one repository.
type RepositoryIntentRaw struct {
	// PublishIntent accepts only false, with the meaning of the global
	// intent.publish_intent: false. It cannot re-publish what the global default
	// or the repository's trusted pr.publish_intent withholds, so true is refused
	// rather than accepted and ignored.
	PublishIntent *bool `yaml:"publish_intent"`
}

// RepositoryOverrides maps remote URLs to machine-local per-repository settings.
type RepositoryOverrides map[string]RepositoryOverride

// RepoConfig represents .no-mistakes.yaml in a repo root.
type RepoConfig struct {
	Agent          types.AgentName   `yaml:"agent"`
	Agents         []types.AgentName `yaml:"-"`
	Commands       Commands          `yaml:"commands"`
	IgnorePatterns []string          `yaml:"ignore_patterns"`
	// TrustedIgnorePatterns preserves the default branch's authorized exclusions
	// when review instructions override exclusions from the pushed branch.
	TrustedIgnorePatterns []string `yaml:"-"`
	// UnknownTestKeys lists the keys under test: that this version does not
	// recognize, as dotted paths (test.path_instruction). Parsing stays lenient
	// so an existing config keeps working; the Test step reports them instead.
	// EffectiveRepoConfig replaces it with source-labeled warnings for both
	// copies.
	UnknownTestKeys []string `yaml:"-"`
	// ProtectedPaths prevents automatic staging of dirty matching paths. It is
	// trusted-only, regardless of allow_repo_commands, so a pushed branch cannot
	// remove the maintainer's protection from its own fixes.
	ProtectedPaths []string `yaml:"protected_paths"`
	// AllowRepoCommands opts in to honoring the code-executing selection
	// fields (commands.* and agent) from a contributor's
	// pushed branch instead of the trusted default-branch copy. It is read
	// ONLY from the trusted default-branch copy of .no-mistakes.yaml (never
	// the pushed SHA), so a contributor cannot self-enable. Default false:
	// the pushed branch controls nothing that executes.
	AllowRepoCommands bool `yaml:"allow_repo_commands"`
	// PR carries pull-request settings. BaseBranch controls where a PR lands,
	// Template, PublishIntent, and Appendix control trusted publication policy,
	// and TitleFormat controls repository title convention. EffectiveRepoConfig
	// keeps BaseBranch trusted-only unless the repository opts into pushed
	// settings, leaves TitleFormat on the pushed branch, and keeps Template,
	// PublishIntent, and Appendix trusted-only.
	AutoFix AutoFixRaw `yaml:"auto_fix"`
	CI      CIRaw      `yaml:"ci"`
	// Rebase is gate-control: EffectiveRepoConfig keeps it trusted-only so a
	// pushed branch cannot opt its own integration out of the shape the
	// maintainer chose.
	Rebase RebaseRaw `yaml:"rebase"`
	// Push reserves publication for an external publisher when declared paths
	// match. It is trusted-only, regardless of allow_repo_commands.
	Push   Push      `yaml:"push"`
	Commit CommitRaw `yaml:"commit"`
	Intent IntentRaw `yaml:"intent"`
	Test   TestRaw   `yaml:"test"`
	PR     PRRaw     `yaml:"pr"`
	// Providers carries provider-specific settings. Repo values overlay the
	// global ones field by field. Every field is opt-in and defaults false, and
	// none of them gates or weakens a pipeline step, so unlike the trusted-only
	// fields below they are read from the pushed branch.
	Providers ProvidersRaw `yaml:"providers"`
	// Document carries the repository's documentation placement policy. It
	// steers the document step's gate prompt, so it is honored ONLY from the
	// trusted default-branch copy of .no-mistakes.yaml (see
	// EffectiveRepoConfig): a contributor's pushed branch must not be able to
	// weaken documentation rules for its own review.
	Document DocumentRaw `yaml:"document"`
	// Review carries the repository's review-step settings. Its
	// path_instructions steer the review gate prompt and its conversation flag
	// decides whether that gate may park for a human answer, so the whole
	// block is honored ONLY from the trusted default-branch copy of
	// .no-mistakes.yaml (see EffectiveRepoConfig), regardless of
	// allow_repo_commands: a contributor's pushed branch must not be able to
	// inject or weaken the guidance that reviews it, nor to turn the
	// conversation on or off for its own review.
	Review ReviewRaw `yaml:"review"`
	// Gates are repository-declared extra checks that run immediately after
	// their anchor core step. They are additive only: a gate cannot skip,
	// reorder, or replace a core step, and a failing gate parks for an operator
	// decision.
	// A gate executes shell on the daemon host, so it is honored ONLY from the
	// trusted default-branch copy of .no-mistakes.yaml (see
	// EffectiveRepoConfig), regardless of
	// allow_repo_commands: unlike commands.*, which a
	// maintainer can opt into reading from a pushed branch because they only
	// re-run that branch's own suite, a gate defines what validating the branch
	// MEANS, and a contributor must not author the check that clears them.
	Gates []Gate `yaml:"gates"`
	// DisableProjectSettings opts the repository out of loading project-level
	// agent settings/instructions (AGENTS.md/CLAUDE.md and the equivalent
	// per-harness project settings) into gate agents. It exists for
	// agent-orchestration repos (e.g. firstmate) whose project instructions
	// would otherwise install a fleet-captain identity on a gate agent. It is a
	// SECURITY boundary honored ONLY from the trusted default-branch copy of
	// .no-mistakes.yaml (see EffectiveRepoConfig and the daemon's
	// assertGateTrustedConfigReadable): a contributor's pushed branch must not be
	// able to turn it off (or on). Default false; a plain bool so a missing key
	// or a YAML/JSON null is falsy and preserves current loading.
	DisableProjectSettings bool `yaml:"disable_project_settings"`
	// NoCI declares that this repository intentionally has no CI. When true and
	// the forge reports zero checks, the CI monitor treats that empty result as
	// all-checks-passed. It is a readiness boundary honored ONLY from the trusted
	// default-branch copy of .no-mistakes.yaml (see EffectiveRepoConfig): a
	// contributor's pushed branch must not self-declare no-CI and bypass checks.
	// Default false - absence means CI is expected, and an unproven empty check
	// list remains not-ready regardless of elapsed time. If checks still appear,
	// their actual states are processed normally; the declaration never waives a
	// registered pending or failing check. No inference from workflow files,
	// prior history, branch names, or grace-period expiry.
	NoCI bool `yaml:"no_ci"`
}

// DocumentRaw is the YAML representation of document-step settings.
type DocumentRaw struct {
	// Instructions augment (never replace) the built-in documentation
	// placement policy with the repository's ownership map or extra
	// placement rules.
	Instructions string `yaml:"instructions"`
}

// reviewFixRoundLimit rejects fractional YAML numbers instead of silently
// truncating them to an integer budget.
type reviewFixRoundLimit int

func (l *reviewFixRoundLimit) UnmarshalYAML(node *yaml.Node) error {
	if node.Tag != "!!int" {
		return fmt.Errorf("review.max_fix_rounds must be a non-negative integer")
	}
	var value int
	if err := node.Decode(&value); err != nil {
		return fmt.Errorf("review.max_fix_rounds: %w", err)
	}
	*l = reviewFixRoundLimit(value)
	return nil
}

// ReviewRaw is the YAML representation of review-step settings.
type ReviewRaw struct {
	// MaxFixRounds bounds all Review fix rounds, automatic and explicit.
	// Zero preserves the unbounded default. Trusted repository config only.
	MaxFixRounds reviewFixRoundLimit `yaml:"max_fix_rounds"`
	// Prepare runs commands.prepare before the first Review fix turn so the
	// fixer can verify its edits against installed dependencies. Trusted
	// repository config only, like test.prepare.
	Prepare bool `yaml:"prepare"`
	// Conversation turns the review conversation on: the reviewer may emit the
	// larger questions it cannot settle itself, keep reviewing while they are
	// open, and be resumed with the answers. Off (the default), the review step
	// is a monologue exactly as it was before the setting existed.
	//
	// Like the rest of this block it is honored ONLY from the trusted
	// default-branch copy, and for a stronger reason than path_instructions:
	// an open question PARKS the gate for a human, so a pushed branch must not
	// be able to make its own review wait on an answer - or, once a maintainer
	// has asked for the conversation, to turn it off for its own review.
	// A plain bool so a missing key or a YAML/JSON null is falsy and preserves
	// today's behavior, exactly like no_ci and disable_project_settings.
	Conversation bool `yaml:"conversation"`
	// PathInstructions scope extra review guidance to the paths a change
	// actually touches. The review step appends the blocks whose glob matches
	// at least one changed file; a run that touches nothing matching leaves
	// the review prompt exactly as it is without this setting.
	PathInstructions []PathInstruction `yaml:"path_instructions"`
	// AgentTimeout is an optional per-repository Review invocation stall
	// budget, a Go duration such as "10m". It can only tighten the global
	// review_agent_timeout: a longer value is ignored, so a repository cannot
	// weaken the machine's policy. Like the rest of this block it is honored
	// ONLY from the trusted default-branch copy, because the pushed branch is
	// the thing the timeout gates and must not be able to loosen, or choose,
	// the budget of its own review.
	AgentTimeout string `yaml:"agent_timeout"`
}

// PRIntentRaw configures the public presentation of the run's unchanged intent.
type PRIntentRaw struct {
	Format   string   `yaml:"format"`
	Sections []string `yaml:"sections"`
}

// PRIntent is the resolved public Intent presentation.
type PRIntent struct {
	Format   string
	Sections []string
}

// PRRaw is the YAML representation of pull-request settings.
type PRRaw struct {
	// BaseBranch selects the forge branch a PR targets. It is gate-control
	// configuration: the trusted default-branch copy wins unless the
	// repository explicitly opts into pushed-branch settings with
	// allow_repo_commands.
	BaseBranch string `yaml:"base_branch"`
	// Template, PublishIntent, Appendix, and Intent remain trusted-only even
	// when allow_repo_commands is enabled. An empty Appendix inherits
	// machine-local defaults, falling back to full.
	Template      string      `yaml:"template"`
	PublishIntent *bool       `yaml:"publish_intent"`
	Appendix      string      `yaml:"appendix"`
	Intent        PRIntentRaw `yaml:"intent"`
	// TitleFormat controls PR title rendering when set. It is a non-executing
	// repository convention and is therefore read from the pushed branch.
	TitleFormat *string `yaml:"title_format"`
	// TitleCheck is a shell command the PR step runs with the final title on
	// stdin before publishing it, and TitleCheckAttempts bounds the redrafts a
	// failing drafted title gets. Both are trusted-only even when
	// allow_repo_commands is enabled: the command executes, and the branch it
	// checks must not be able to change or disable it.
	TitleCheck         string `yaml:"title_check"`
	TitleCheckAttempts *int   `yaml:"title_check_attempts"`
}

// PathInstruction is one glob-scoped block of review guidance. Path follows the
// same match rules as ignore_patterns: no slash matches by basename, a trailing
// "/**" matches an entire subtree, and anything else is a full-path glob.
type PathInstruction struct {
	Path         string `yaml:"path"`
	Instructions string `yaml:"instructions"`
}

// Review-prompt block frame for review.path_instructions.
//
// The review step renders every matched entry as
//
//	path: <path>
//	matched files: <files>
//	instructions:
//	<instructions>
//
// so each rule travels with the scope it was selected for and no block can read
// as a global instruction. The labels live here rather than in the review step
// because the byte accounting below has to measure the real assembled section,
// not an estimate of it; internal/pipeline/steps builds its blocks from these
// same constants and TestReviewPathInstructionsSectionStaysWithinAccountedBytes
// is the drift check.
const (
	ReviewPathInstructionsHeading = "Repository review instructions for the changed paths (trusted, from the default branch). Each block below applies only to the files listed under its path, and adds to the requirements above:"
	// The operator headings name the operator's own config as the source so
	// the reviewer never reads a machine-local rule as the repository's.
	ReviewGlobalPathInstructionsHeading     = "Machine-local review instructions for the changed paths (from the operator's global no-mistakes config, applied to every repository; not from this repository). Each block below applies only to the files listed under its path, and adds to the requirements above:"
	ReviewRepositoryPathInstructionsHeading = "Machine-local review instructions for the changed paths (from the operator's global no-mistakes config, scoped to this repository; not from this repository). Each block below applies only to the files listed under its path, and adds to the requirements above:"
	ReviewPathInstructionsPathLabel         = "path: "
	ReviewPathInstructionsFilesLabel        = "matched files: "
	ReviewPathInstructionsRulesLabel        = "instructions:"
	// ReviewPathInstructionsMaxFilesBytes bounds the matched-file list a single
	// block may print. A broad glob can match hundreds of files, so the review
	// step truncates the list deterministically and states the remaining count;
	// the accounting charges every entry this full allowance so the cap holds
	// for any diff rather than only for small ones.
	ReviewPathInstructionsMaxFilesBytes = 192
)

// Bounds on review.path_instructions.
//
// The injected text lands in the review prompt, which is already the largest
// gate prompt no-mistakes builds, and an oversized prompt fails the agent
// invocation outright instead of degrading. The budget is therefore validated
// when the config is parsed - before a run starts - rather than truncated
// silently at review time.
//
// The caps bound the COMBINED set every source contributes to one review
// prompt (see Review.ValidatePathInstructionsBudget), because the prompt
// budget is the same however many configs the entries came from.
const (
	// MaxReviewPathInstructions is the largest number of path_instructions
	// entries a review prompt may carry.
	MaxReviewPathInstructions = 32
	// MaxReviewPathInstructionsBytes is the most review-prompt bytes the
	// path_instructions sections of every source may produce together, each
	// measured like ReviewPathInstructionsBytes.
	// It leaves room for the entry cap to be reached with a rule of ordinary
	// length, so neither cap makes the other unusable.
	MaxReviewPathInstructionsBytes = 16384
)

// ReviewPathInstructionsBytes returns the largest review-prompt section these
// entries can produce: the leading blank line, the heading, and for every entry
// its labels, its path, its instructions, its full matched-file allowance, and
// the separator before it. Instruction text can only shrink on its way into the
// prompt (conflict markers are removed and whitespace is collapsed), and the
// matched-file list is truncated to its allowance, so the result is an upper
// bound on the real section for any diff.
func ReviewPathInstructionsBytes(entries []PathInstruction) int {
	return pathInstructionsSectionBytes(ReviewPathInstructionsHeading, entries)
}

func pathInstructionsSectionBytes(heading string, entries []PathInstruction) int {
	if len(entries) == 0 {
		return 0
	}
	total := len("\n\n") + len(heading) + len("\n")
	for i, entry := range entries {
		if i > 0 {
			total += len("\n\n")
		}
		total += len(ReviewPathInstructionsPathLabel) + len(strings.TrimSpace(entry.Path)) + len("\n")
		total += len(ReviewPathInstructionsFilesLabel) + ReviewPathInstructionsMaxFilesBytes + len("\n")
		total += len(ReviewPathInstructionsRulesLabel) + len("\n")
		total += len(strings.TrimSpace(entry.Instructions))
	}
	return total
}

// promptConflictMarkers are the merge-conflict tokens the pipeline removes from
// maintainer-authored text before injecting it into an agent prompt
// (sanitizePromptMultilineText in internal/pipeline/steps owns the removal, and
// document.instructions goes through the same path). Validation applies the same
// removal so a value that would reach the reviewer as an empty block is rejected
// here instead of disappearing from the prompt without a word.
var promptConflictMarkers = strings.NewReplacer("<<<<<<<", " ", "=======", " ", ">>>>>>>", " ")

// RenderedInstructions is the emptiness-agreement helper for instruction text,
// not a second copy of the prompt renderer. The real renderer is
// sanitizePromptMultilineText in internal/pipeline/steps, which additionally
// normalizes CR and collapses each line's runs of whitespace; internal/config
// cannot import that package, which is why the conflict-marker replacer above is
// duplicated here at all. Two invariants tie the two together, and the rest of
// this feature silently depends on both:
//
//   - Emptiness agrees exactly. This returns "" for precisely the inputs the
//     prompt renderer reduces to "", so validation can reject a value that would
//     otherwise reach the reviewer as an empty block.
//   - The prompt renderer never lengthens text, so the rendered instructions are
//     no longer than strings.TrimSpace of the raw value and
//     ReviewPathInstructionsBytes stays an upper bound on the assembled section.
//
// A change to sanitizePromptMultilineText that can lengthen text (escaping,
// wrapping) or that strips a token this replacer keeps breaks one of them;
// TestPathInstructionRenderingAgreesWithConfigValidation is the drift check.
func RenderedInstructions(instructions string) string {
	return strings.TrimSpace(promptConflictMarkers.Replace(instructions))
}

func (c *RepoConfig) UnmarshalYAML(value *yaml.Node) error {
	type repoConfigRaw struct {
		Agent                  agentList    `yaml:"agent"`
		Commands               Commands     `yaml:"commands"`
		IgnorePatterns         []string     `yaml:"ignore_patterns"`
		ProtectedPaths         []string     `yaml:"protected_paths"`
		AllowRepoCommands      bool         `yaml:"allow_repo_commands"`
		AutoFix                AutoFixRaw   `yaml:"auto_fix"`
		CI                     CIRaw        `yaml:"ci"`
		Rebase                 RebaseRaw    `yaml:"rebase"`
		Push                   Push         `yaml:"push"`
		Commit                 CommitRaw    `yaml:"commit"`
		Intent                 IntentRaw    `yaml:"intent"`
		Test                   TestRaw      `yaml:"test"`
		PR                     PRRaw        `yaml:"pr"`
		Document               DocumentRaw  `yaml:"document"`
		Review                 ReviewRaw    `yaml:"review"`
		Gates                  []Gate       `yaml:"gates"`
		DisableProjectSettings bool         `yaml:"disable_project_settings"`
		NoCI                   bool         `yaml:"no_ci"`
		Providers              ProvidersRaw `yaml:"providers"`
	}
	var raw repoConfigRaw
	if err := value.Decode(&raw); err != nil {
		return err
	}
	c.Agent = firstAgent(raw.Agent)
	c.Agents = copyAgents(raw.Agent)
	c.Commands = raw.Commands
	c.IgnorePatterns = raw.IgnorePatterns
	c.ProtectedPaths = raw.ProtectedPaths
	c.AllowRepoCommands = raw.AllowRepoCommands
	c.AutoFix = raw.AutoFix
	c.CI = raw.CI
	c.Rebase = raw.Rebase
	c.Push = raw.Push
	c.Commit = raw.Commit
	c.Intent = raw.Intent
	c.Test = raw.Test
	c.PR = raw.PR
	c.Document = raw.Document
	c.Review = raw.Review
	c.Gates = raw.Gates
	c.DisableProjectSettings = raw.DisableProjectSettings
	c.NoCI = raw.NoCI
	c.Providers = raw.Providers
	return nil
}

// Commands holds optional per-repo command overrides.
type Commands struct {
	Prepare     string `yaml:"prepare"`
	Lint        string `yaml:"lint"`
	Test        string `yaml:"test"`
	Format      string `yaml:"format"`
	FormatFiles string `yaml:"format_files,omitempty" json:",omitempty"`
}

// AutoFixRaw is the YAML representation of auto-fix config.
// Pointer fields distinguish "not set" (nil) from "set to 0" (disabled).
type AutoFixRaw struct {
	Lint     *int          `yaml:"lint"`
	Test     *int          `yaml:"test"`
	Review   *int          `yaml:"review"`
	Document *int          `yaml:"document"`
	CI       *int          `yaml:"ci"`
	Babysit  *int          `yaml:"babysit"`
	Rebase   *int          `yaml:"rebase"`
	Gates    GateFixLimits `yaml:"gates"`
}

// CIRaw is the YAML representation of CI-step settings.
// Pointer fields distinguish "not set" (nil) from "set to 0" (disabled).
type CIRaw struct {
	RequiredReviews       []string                   `yaml:"required_reviews"`
	RequiredReviewAppID   *int64                     `yaml:"required_review_app_id"`
	RequiredReviewBotID   *string                    `yaml:"required_review_bot_id"`
	CopilotReviewRequests *copilotReviewRequestLimit `yaml:"copilot_review_requests,omitempty"`

	RerunTransient *int `yaml:"rerun_transient"`
	// RevalidateRepairs is a pointer so an explicit `false` in a repository's
	// config can override a global `true`, which a plain bool could not
	// express (it would be indistinguishable from "not set").
	RevalidateRepairs *bool `yaml:"revalidate_repairs"`
	// ReviewBotComments is "" when unset; see CI.ReviewBotComments.
	ReviewBotComments string `yaml:"review_bot_comments"`
	// ReviewBotCommentsEarly is a pointer for the same reason as
	// RevalidateRepairs: a repository must be able to opt back out.
	ReviewBotCommentsEarly *bool `yaml:"review_bot_comments_early"`
	// FailureDetails is a pointer for the same reason as RevalidateRepairs.
	FailureDetails *bool `yaml:"failure_details"`
	// RebaseBehind is a pointer for the same reason as RevalidateRepairs.
	RebaseBehind *bool `yaml:"rebase_behind"`
	// CarryReviewOnReplay is a pointer for the same reason as RevalidateRepairs.
	CarryReviewOnReplay *bool `yaml:"carry_review_on_replay"`
	// ReleaseAfterChecksPass is a pointer for the same reason as
	// RevalidateRepairs: a repository must be able to opt back out.
	ReleaseAfterChecksPass *bool `yaml:"release_after_checks_pass"`
	// RemoteOnlyVerification is a pointer so a trusted repository can
	// override the operator's default in either direction.
	RemoteOnlyVerification *bool `yaml:"remote_only_verification"`
	// Instructions is repository-only guidance for the CI fixer; see
	// CI.Instructions.
	Instructions string `yaml:"instructions"`
	// ReportOnlyChecks is repository-only; see CI.ReportOnlyChecks.
	ReportOnlyChecks []string `yaml:"report_only_checks"`
}

// CI holds the resolved CI-step settings.
type CI struct {
	// ReportOnlyChecks names checks, by exact check-run name or status
	// context, whose failure is reported and parks for a person without an
	// automatic fix round. It never covers a check the provider does not
	// positively report as optional (scm.Check.Optional).
	ReportOnlyChecks []string
	// RequiredReviews names external reviewers whose completion gates readiness.
	RequiredReviews []string
	// CopilotReviewRequests caps automatic requests per GitHub.com PR.
	CopilotReviewRequests int
	// RequiredReviewAppID pins the host-local CodeRabbit GitHub App identity (GHES only).
	RequiredReviewAppID int64
	// RequiredReviewBotID pins the CodeRabbit account identity on GitLab.
	RequiredReviewBotID string

	// RerunTransient is how many times the CI step may re-run a single check
	// the provider reported as cancelled - the one terminal outcome it
	// attributes to itself rather than to the job - before that check reaches
	// an approval gate. 0 disables reruns and restores the behavior of
	// escalating every failure on sight.
	RerunTransient int
	// RevalidateRepairs selects what happens after the CI step's fix agent
	// produces a real repair commit.
	//
	// One rule decides delivery on every CI-fix path, automatic and manual, CI
	// failure and merge conflict alike: a repair is published without
	// revalidating only when its continuity with the reviewed, published head
	// can be PROVEN - the repaired head is the run's review-approved commit or
	// a descendant of it - and revalidates from Review when it cannot.
	//
	// false (default): a provable repair is published through the same guarded
	// force-push path the Push step uses - review-approved-head continuity, the
	// force-with-lease anchor, remote verification, the gate mirror, and the
	// push binding all still apply, and none of it is recorded until all of it
	// succeeds - and the CI monitor keeps watching the same run for the new
	// head. The run's review approval stays valid because the repair descends
	// from the approved head. A repair whose continuity cannot be proven takes
	// the revalidating path below instead; a merge-conflict repair always does,
	// because a rebase makes its head a non-descendant and resolving a conflict
	// changes the commit's patch-id, so no content-based guard can tell a
	// resolved rebase from one that dropped the work.
	//
	// true: the repair is kept local, the run's review approval is revoked,
	// and the pipeline restarts at Review so the repaired head re-passes
	// Review, Test, Document, and Lint before Push republishes it. Safer, and
	// materially more expensive in wall-clock time and tokens - which is why
	// it is opt-in (see VISION.md).
	RevalidateRepairs bool
	// ReviewBotComments selects when the CI step reads a registered review
	// bot's (scm.ReviewBotsFor) unresolved review comments.
	//
	// "on_failure" (default): only when the bot's check failed, so a green
	// bot check never blocks checks-passed.
	//
	// "always": also when the bot's check completed green on the current
	// head, or has not registered on it yet once every other check is green.
	// Its unresolved comments then become the same ask-user findings a
	// red check produces, and the step parks for a decision instead of
	// reporting checks-passed. A review bot can conclude its check success
	// while leaving an unresolved comment, most often on the pipeline's own
	// CI repair commit, which no human has reviewed yet.
	ReviewBotComments string
	// ReviewBotCommentsEarly makes the CI step surface a review bot's
	// unresolved comments as soon as the bot's own check has completed on the
	// current head, instead of after every other check on the head has
	// completed too.
	//
	// false (default): the comments are read only once every check has
	// completed, as ReviewBotComments describes.
	//
	// true: while other checks are still running, the step reads the comments
	// of every registered bot whose check completed on the current head and
	// hands them to the same findings machinery at once. A bot that has not
	// registered a check on the head yet is never read early, because its
	// threads can belong to an earlier head. A later red check still gets its
	// own round once it completes. Opt-in because it changes when a round
	// starts and costs one more provider read per poll while checks run.
	ReviewBotCommentsEarly bool
	// FailureDetails adds the failing step's name and the first error line of
	// the job log to each failing-check finding. False (default) reports the
	// check's name, state, and link only. Opt-in because it reads the failed
	// job and its log from the provider before the gate opens.
	FailureDetails bool
	// RebaseBehind opts the CI monitor into rebasing a green GitHub PR that
	// reports mergeStateStatus BEHIND (its base requires branches to be up to
	// date) through the merge-conflict repair, which revalidates from Review.
	// Off by default: each base advance would then cost another full pass, so
	// a green BEHIND PR reports checks-passed and waits for a human to bring
	// it up to date (see VISION.md's cost rule).
	RebaseBehind bool
	// CarryReviewOnReplay opts a CI rebase repair that is a provable pure
	// replay into keeping the run's review approval: when the repaired head
	// is the reviewed commits replayed onto the resolved base tip - a linear
	// chain of the same length, each commit replaying onto its new parent with
	// no conflict to exactly its recorded tree, and each one patch-identical
	// (`git patch-id --verbatim`) to the reviewed commit it replaced - the
	// approval moves to the replayed head and validation restarts at Test
	// instead of Review. Anything that fails any part of that proof, or any
	// error while checking it, takes today's path and revalidates from Review.
	//
	// Off by default. It has no effect when RevalidateRepairs is true, which
	// keeps meaning "every repair re-passes Review", or when the run has a
	// review-anchored gate, which would otherwise be skipped for the new head.
	CarryReviewOnReplay bool

	// ReleaseAfterChecksPass makes the CI step finish the run at its checks
	// verdict instead of monitoring the pull request until it is merged, closed,
	// declined, or explicitly handed off.
	//
	// false (default): the step records readiness and keeps polling, which is
	// the behavior every run has had until now - a later base-branch advance or
	// conflict is repaired and the merge itself is observed, bounded by
	// ci_timeout, unless an operator explicitly hands off the green monitor.
	//
	// true: the green observation ends the step, and the run completes with the
	// checks_passed status, releasing its worktree and its lane while the merge
	// decision stays with a human. It is opt-in because it changes how long a
	// run lives and how much a caller may assume a still-active run is watching
	// (see VISION.md's cost and consent rules). A trusted repository config may
	// set it for its own workflow.
	ReleaseAfterChecksPass bool
	// RemoteOnlyVerification directs the CI fixer to leave verification to
	// CI and skip local tests and checks.
	RemoteOnlyVerification bool
	// Instructions is the trusted repository's guidance for the CI fixer,
	// added to every CI repair prompt. It is trusted-only with the rest of the
	// ci block, so a pushed branch cannot steer the agent repairing it.
	Instructions string
}

// RebaseRaw is the YAML representation of rebase-step settings.
type RebaseRaw struct {
	Strategy string `yaml:"strategy"`
	Signoff  *bool  `yaml:"signoff"`
}

// Rebase holds the resolved rebase-step settings.
type Rebase struct {
	// Strategy selects how the rebase step integrates a base branch that moved
	// under the gated branch.
	//
	// "rebase" (default): replay the branch's commits on top of the new base.
	// Every branch commit is rewritten, so the reviewed head no longer exists
	// on the branch, publication needs a force push that rewrites an open PR's
	// head, and the resolution of any conflict leaves no evidence behind - the
	// result is just commits, with nothing to compare the two sides against.
	//
	// "merge": integrate the base with a `git merge --no-ff` commit whose FIRST
	// parent is the head the pipeline reviewed. Three things follow. The
	// reviewed head stays an ancestor, so the CI step's continuity rule
	// (see CI.RevalidateRepairs) is satisfied by ancestry rather than by a
	// content guess. Publication is a fast-forward, so an open PR's head is
	// appended to rather than rewritten and a review attestation bound to an
	// exact SHA survives. And the merge commit keeps both parents, so whether a
	// conflict resolution deleted content one side introduced stays decidable
	// afterwards, by anything, from outside the pipeline. The conflict
	// resolver is told to resolve additively to match.
	//
	// The cost is a merge commit per integration. On a squash-merged default
	// branch they never reach it; on a merge-committed one they do.
	Strategy string
	// Signoff adds the submitting committer's DCO trailer to integration merge
	// commits. It is opt-in because it certifies the operator's sign-off.
	Signoff bool
}

// AutoFix holds resolved per-step auto-fix attempt limits.
// A value of 0 means auto-fix is disabled (requires manual approval).
type AutoFix struct {
	Lint     int
	Test     int
	Review   int
	Document int
	CI       int
	Rebase   int
	Gates    GateFixLimits
}

// Config is the merged result of global + per-repo configuration.
type Config struct {
	ReplayGlobalYAML      []byte
	ReplayRepoYAML        []byte
	TrustedConfigSHA      string
	CaptureEvalProvenance bool
	Agent                 types.AgentName
	Agents                []types.AgentName
	ACPXPath              string
	ForgejoAXIPath        string
	ACPRegistryOverrides  map[string]string
	AgentPathOverride     map[string]string
	AgentArgsOverride     map[string][]string
	AgentConfig           map[string]agentcfg.Profile
	// QuotaRouting and QuotaProviders are copied from global config only (see
	// GlobalConfig.QuotaRouting); no repository layer can set either.
	QuotaRouting              QuotaRouting
	QuotaProviders            map[string]string
	ReviewAgents              map[string]ReviewAgent
	CITimeout                 time.Duration
	StepQuietWarning          time.Duration
	AgentTimeout              time.Duration
	AgentCrashRetries         int
	RerunResume               bool
	AgentTimeoutsConfigured   bool
	ReviewAgentTimeout        time.Duration
	TestAgentTimeout          time.Duration
	AgentWorkingTimeout       time.Duration
	ReviewAgentWorkingTimeout time.Duration
	TestAgentWorkingTimeout   time.Duration
	GateReconcileInterval     time.Duration
	GateReconcileTimeout      time.Duration
	LogLevel                  string
	SessionReuse              bool
	Eval                      Eval
	Worktree                  Worktree
	Commands                  Commands
	CommandOverrides          map[string]CommandOverride
	// ReviewAgentTimeoutTightened is set when the trusted repository's
	// review.agent_timeout cut the Review budget below the global one. It is
	// kept apart from AgentTimeoutsConfigured because that flag is read for
	// every step: a repository that only shortens Review must not change the
	// crash-retry eligibility of Document, Lint, or Test, whose budgets it did
	// not touch. Read it through AgentTimeoutConfiguredFor.
	ReviewAgentTimeoutTightened bool
	// Gates are the repository's extra checks, already trusted-only by the
	// time they reach here (EffectiveRepoConfig sourced them from the trusted
	// default-branch copy).
	Gates          []Gate
	IgnorePatterns []string
	ProtectedPaths []string
	AutoFix        AutoFix
	CI             CI
	Rebase         Rebase
	Push           Push
	Commit         Commit
	Intent         Intent
	Test           Test
	Document       Document
	Review         Review
	PR             PR
	ForgeProfiles  ForgeProfiles
	// ProviderPlugins is copied from global config only (see ProviderPlugin);
	// no repository layer can add or change an entry.
	ProviderPlugins ProviderPlugins
	// DisableProjectSettings is the resolved, trusted-only opt-out (see the
	// RepoConfig field). When true, gate agents are launched with their
	// project-level settings/instructions suppressed; the daemon fails the run
	// closed if the resolved harness has no verified suppression knob.
	DisableProjectSettings bool
	// NoCI is the resolved, trusted-only declaration that this repository
	// intentionally has no CI (see the RepoConfig field). When true and the
	// forge reports zero checks, the CI monitor treats that as all-checks-passed.
	NoCI bool
	// Providers holds the resolved provider-specific settings.
	Providers Providers
	// TrustedIgnorePatterns is the default branch's authorized review exclusions.
	TrustedIgnorePatterns []string

	// rovoDevFallback is set by ResolveAgent when Rovo Dev resolved to the
	// Rovo CLI because no override is set and acli cannot run it, so that
	// AgentPathFor returns the binary resolution found.
	rovoDevFallback string
}

// ProvidersRaw is the YAML representation of provider-specific settings,
// keyed by provider name so new providers can be added without reshaping
// existing config.
type ProvidersRaw struct {
	GitHub      GitHubProviderRaw      `yaml:"github"`
	GitLab      GitLabProviderRaw      `yaml:"gitlab"`
	Bitbucket   BitbucketProviderRaw   `yaml:"bitbucket"`
	AzureDevOps AzureDevOpsProviderRaw `yaml:"azuredevops"`
	Origin      OriginProviderRaw      `yaml:"origin"`
}

// GitHubProviderRaw is the YAML representation of GitHub provider settings.
// Pointer fields distinguish "not set" (nil) from an explicit false.
type GitHubProviderRaw struct {
	DraftPullRequests *bool `yaml:"draft_pull_requests"`
}

// GitLabProviderRaw is the YAML representation of GitLab provider settings.
// Pointer fields distinguish "not set" (nil) from an explicit false.
type GitLabProviderRaw struct {
	DraftPullRequests *bool `yaml:"draft_pull_requests"`
}

// BitbucketProviderRaw is the YAML representation of Bitbucket provider settings.
// Pointer fields distinguish "not set" (nil) from an explicit false.
type BitbucketProviderRaw struct {
	DraftPullRequests *bool `yaml:"draft_pull_requests"`
}

// AzureDevOpsProviderRaw is the YAML representation of Azure DevOps provider
// settings. Pointer fields distinguish "not set" (nil) from an explicit false.
type AzureDevOpsProviderRaw struct {
	DraftPullRequests *bool `yaml:"draft_pull_requests"`
}

// OriginProviderRaw is the YAML representation of Cursor Origin provider
// settings. Pointer fields distinguish "not set" (nil) from an explicit false.
type OriginProviderRaw struct {
	DraftPullRequests *bool `yaml:"draft_pull_requests"`
}

// Providers holds resolved provider-specific settings.
type Providers struct {
	GitHub      GitHubProvider
	GitLab      GitLabProvider
	Bitbucket   BitbucketProvider
	AzureDevOps AzureDevOpsProvider
	Origin      OriginProvider
}

// GitHubProvider holds resolved GitHub provider settings.
type GitHubProvider struct {
	// DraftPullRequests opens created GitHub PRs as drafts
	// (gh pr create --draft). Default false.
	DraftPullRequests bool
}

// GitLabProvider holds resolved GitLab provider settings.
type GitLabProvider struct {
	// DraftPullRequests opens created GitLab MRs as drafts
	// (glab mr create --draft). Default false.
	DraftPullRequests bool
}

// BitbucketProvider holds resolved Bitbucket provider settings.
type BitbucketProvider struct {
	// DraftPullRequests opens created Bitbucket PRs as drafts
	// ("draft": true in the create-PR request body). Default false.
	DraftPullRequests bool
}

// AzureDevOpsProvider holds resolved Azure DevOps provider settings.
type AzureDevOpsProvider struct {
	// DraftPullRequests opens created Azure DevOps PRs as drafts
	// (az repos pr create --draft true). Default false.
	DraftPullRequests bool
}

// OriginProvider holds resolved Cursor Origin provider settings.
type OriginProvider struct {
	// DraftPullRequests opens created Origin PRs as drafts
	// (`origin pr create --status draft`). Default false, which passes
	// `--status open` because Origin's CLI otherwise defaults to draft.
	DraftPullRequests bool
}

// PR is the resolved pull-request configuration.
type PR struct {
	BaseBranch string
	Template   string
	Intent     PRIntent
	// Nil preserves the historical default: publish the extracted intent.
	PublishIntent *bool
	// Appendix is full, collapsed, or minimal. Empty preserves full.
	Appendix string
	// UpdateText is keep or regenerate. Empty means regenerate. It is set only
	// from a matching repository_overrides entry.
	UpdateText  string
	TitleFormat string
	// TitleCheck is the trusted command that must accept the final PR title
	// before publication. Empty leaves the check off.
	TitleCheck string
	// TitleCheckAttempts is how many times a drafted title that fails
	// TitleCheck is redrafted before the PR step fails.
	TitleCheckAttempts int
}

// Document is the resolved document-step config. Instructions come from the
// trusted default-branch repo config and augment the built-in placement
// policy in the document prompt.
type Document struct {
	Instructions string
	// RepositoryInstructions come from the repository_overrides entry matching
	// the repository's remote and are rendered before, never instead of,
	// Instructions.
	RepositoryInstructions string
}

// Review is the resolved review-step config. Conversation and PathInstructions
// come from the trusted default-branch repo config: PathInstructions scope extra
// review guidance to the changed paths each glob matches, and Conversation
// decides whether the reviewer may ask questions while it works. The two
// operator lists come from the global config and only ever add rules.
type Review struct {
	// MaxFixRounds is the opt-in total Review fix-round budget (0 = unlimited).
	MaxFixRounds int
	// Prepare is true when commands.prepare runs before the first Review fix
	// turn.
	Prepare bool
	// Conversation is true when the reviewer may ask the operator questions
	// mid-pass. It gates the whole protocol: the prompt section, the
	// conversation files, the question findings that park the gate, the
	// reviewer session a finalize turn resumes, and `no-mistakes axi answer`.
	Conversation     bool
	PathInstructions []PathInstruction
	// GlobalPathInstructions come from the global config's review block.
	GlobalPathInstructions []PathInstruction
	// RepositoryPathInstructions come from the repository_overrides entry
	// matching the repository's remote.
	RepositoryPathInstructions []PathInstruction
}

// PathInstructionSource is one provenance-labeled set of review path
// instructions. Each source renders as its own section under its own heading.
type PathInstructionSource struct {
	// Label names the source in step logs and budget errors.
	Label   string
	Heading string
	Entries []PathInstruction
}

// PathInstructionSources returns the configured sources in prompt order:
// global, then per-repository machine-local, then the repository's trusted
// rules. Sources without entries are omitted.
func (r Review) PathInstructionSources() []PathInstructionSource {
	all := []PathInstructionSource{
		{Label: "machine-local global", Heading: ReviewGlobalPathInstructionsHeading, Entries: r.GlobalPathInstructions},
		{Label: "machine-local per-repository", Heading: ReviewRepositoryPathInstructionsHeading, Entries: r.RepositoryPathInstructions},
		{Label: "trusted", Heading: ReviewPathInstructionsHeading, Entries: r.PathInstructions},
	}
	out := make([]PathInstructionSource, 0, len(all))
	for _, source := range all {
		if len(source.Entries) > 0 {
			out = append(out, source)
		}
	}
	return out
}

// ValidatePathInstructionsBudget checks the combined entries of every source
// against the review-prompt caps. Each config file is validated on its own when
// it is parsed, but the repository's trusted copy changes independently of the
// operator's config, so only the merged set can prove the combined prompt fits.
func (r Review) ValidatePathInstructionsBudget() error {
	return validatePathInstructionsBudget(r.PathInstructionSources())
}

// PathInstructionsPromptBytes is the upper bound on the review-prompt bytes
// every source's section can add together, measured like
// ReviewPathInstructionsBytes.
func (r Review) PathInstructionsPromptBytes() int {
	return pathInstructionSourcesBytes(r.PathInstructionSources())
}

func pathInstructionSourcesBytes(sources []PathInstructionSource) int {
	total := 0
	for _, source := range sources {
		total += pathInstructionsSectionBytes(source.Heading, source.Entries)
	}
	return total
}

func validatePathInstructionsBudget(sources []PathInstructionSource) error {
	entries, bytes := 0, pathInstructionSourcesBytes(sources)
	counts := make([]string, 0, len(sources))
	for _, source := range sources {
		entries += len(source.Entries)
		counts = append(counts, fmt.Sprintf("%d %s", len(source.Entries), source.Label))
	}
	if len(sources) < 2 {
		if entries > MaxReviewPathInstructions {
			return fmt.Errorf("review.path_instructions has %d entries, at most %d are allowed", entries, MaxReviewPathInstructions)
		}
		if bytes > MaxReviewPathInstructionsBytes {
			return fmt.Errorf("review.path_instructions would add up to %d bytes to the review prompt, at most %d are allowed so the prompt stays within budget", bytes, MaxReviewPathInstructionsBytes)
		}
		return nil
	}
	combined := strings.Join(counts, ", ")
	if entries > MaxReviewPathInstructions {
		return fmt.Errorf("review.path_instructions has %d entries combined (%s), at most %d are allowed; remove machine-local entries from the global config", entries, combined, MaxReviewPathInstructions)
	}
	if bytes > MaxReviewPathInstructionsBytes {
		return fmt.Errorf("review.path_instructions would add up to %d bytes to the review prompt combined (%s), at most %d are allowed so the prompt stays within budget; shorten or remove machine-local entries in the global config", bytes, combined, MaxReviewPathInstructionsBytes)
	}
	return nil
}

// TestRaw is the YAML representation of test-step settings.
type TestRaw struct {
	Evidence EvidenceRaw `yaml:"evidence"`
	// Prepare eagerly runs commands.prepare before agent-only Test, including
	// repair turns. Repository-only and trusted-only regardless of
	// allow_repo_commands; a pushed branch cannot authorize this trigger.
	Prepare bool `yaml:"prepare"`
	// BaseAttribution re-runs a failing commands.test on the run's base commit
	// and reports which failures the change introduced and which already
	// fail without it. Repository-only and trusted-only regardless of
	// allow_repo_commands: it spends a second suite run and executes
	// commands.prepare and commands.test on another checkout, so a pushed
	// branch cannot authorize it.
	BaseAttribution bool `yaml:"base_attribution"`
	// Instructions is the repository's live-validation runbook: how to stand
	// the product up in an isolated environment so the test step can drive
	// end-user scenarios against the real thing. It is injected into the test
	// gate's prompt, so like document.instructions it is honored ONLY from the
	// trusted default-branch copy of .no-mistakes.yaml (see
	// EffectiveRepoConfig): a contributor's pushed branch must not be able to
	// rewrite the runbook the agent that validates it follows.
	Instructions string `yaml:"instructions"`
	// InstructionsFile is the file-backed form of Instructions: a literal
	// repository-relative path the daemon reads as a tree entry of the pinned
	// trusted default-branch commit, never from the pushed worktree. It is
	// trusted-only like Instructions, and the two are mutually exclusive.
	InstructionsFile string `yaml:"instructions_file"`
	// PathInstructions scope extra live-validation guidance to the paths a
	// change touches, like review.path_instructions does for Review. Each
	// entry carries inline instructions or an instructions_file read from the
	// pinned trusted commit. Trusted-only like Instructions.
	PathInstructions []TestPathInstruction `yaml:"path_instructions"`
	// AllowApproveOverFailure is the recorded reason that opts this
	// repository into letting require-no-mistakes accept a Test step that
	// was approved over a failing configured commands.test. Empty (the default)
	// is off: an approved-over-failure test step is non-compliant. A non-empty
	// value is the opt-in and the reason the required check can see. It is
	// honored ONLY from the trusted default-branch copy of .no-mistakes.yaml
	// (see EffectiveRepoConfig): a contributor's pushed branch must not be able
	// to waive the configured-test gate that validates it.
	AllowApproveOverFailure string `yaml:"allow_approve_over_failure"`
	// AgentEnv gives the Test agent, and no other agent, the environment values
	// named here. It is global-only: it decides what an agent on this machine
	// may reach, so parseRepoConfig refuses the key in either repository copy.
	// omitempty keeps a recorded repository config readable after that refusal.
	AgentEnv AgentEnv `yaml:"agent_env,omitempty"`
}

// EvidenceRaw is the YAML representation of test-evidence settings.
// Pointer fields distinguish "not set" (nil) from explicit zero/false values.
type EvidenceRaw struct {
	StoreInRepo *bool `yaml:"store_in_repo"`
	// Compact controls PR testing-section presentation only; pushed-readable.
	Compact *bool `yaml:"compact"`
	// AttachMedia controls GitHub image and video uploads (on by default)
	// and GitLab image uploads (opt-in). Like StoreInRepo it is pushed-readable
	// and subject to the global Publish preference.
	AttachMedia *bool   `yaml:"attach_media"`
	Dir         *string `yaml:"dir"`
	// Branch selects the orphan evidence branch. It names a git ref the
	// daemon pushes to with the maintainer's credentials, so it is honored
	// ONLY from the trusted default-branch copy of .no-mistakes.yaml (see
	// EffectiveRepoConfig): a contributor's pushed branch must not be able to
	// aim evidence commits at another branch of the repository.
	Branch *string `yaml:"branch"`
	// CommitMessage templates the evidence-branch commit subject. Like
	// commit.fix_message it only shapes a message, so it is pushed-readable.
	CommitMessage *string `yaml:"commit_message"`
	// LocalRoot, Retention, and MaxRuns describe this MACHINE's evidence
	// storage: where the daemon writes artifacts on local disk and how long it
	// keeps them. They are global-only - Merge resolves them straight from
	// GlobalConfig and never from a repository, trusted copy included. A
	// repository does not get to name a filesystem path the daemon writes to,
	// nor to set the retention budget for a resource every other repository on
	// the machine shares. (Contrast Branch, which is trusted-repo-settable
	// because a branch genuinely is per-repository state.)
	//
	// LocalRoot must be absolute; see validateTestRaw.
	LocalRoot *string `yaml:"local_root"`
	Retention *string `yaml:"retention"`
	MaxRuns   *int    `yaml:"max_runs"`
	// LinkBaseURL links structured local evidence references for an operator
	// who serves their evidence parent
	// (evidence_dir or local_root) over HTTP themselves. Unset keeps today's
	// local-path rendering byte for byte. It is global-only for the same
	// reason as LocalRoot: a pushed branch must never choose where a PR's
	// evidence links point, so Merge resolves it from GlobalConfig alone and
	// a repository value is IGNORED, never refused at parse time: the round
	// provenance record serializes the effective RepoConfig and reads it back
	// through LoadRepoFromBytes, so an earlier draft that refused the key by
	// name broke eval capture for every run.
	LinkBaseURL *string `yaml:"link_base_url"`
	// Publish is the operator's tighten-only consent for evidence leaving this
	// machine, the evidence counterpart of intent.publish_intent. Only an
	// explicit false has an effect, whatever the repository opted in to. It is
	// global-only and ignored from a repository for the same reasons as
	// LinkBaseURL.
	Publish *bool `yaml:"publish,omitempty"`
}

// Test is the resolved test-step config. Prepare, BaseAttribution,
// Instructions and AllowApproveOverFailure come from the trusted
// default-branch repo config only (see TestRaw).
type Test struct {
	Prepare                 bool
	BaseAttribution         bool
	Evidence                Evidence
	Instructions            string
	AllowApproveOverFailure string
	// RepositoryInstructions come from the repository_overrides entry matching
	// the repository's remote and are rendered before, never instead of,
	// Instructions.
	RepositoryInstructions string
	// InstructionsFile and PathInstructions come from the trusted
	// default-branch repo config only. The Test step reads every
	// instructions_file from the pinned trusted commit (TrustedConfigSHA).
	InstructionsFile string
	PathInstructions []TestPathInstruction
	// UnknownKeys names keys under test: that no-mistakes does not recognize,
	// in either copy of .no-mistakes.yaml. They have no effect; the Test step
	// logs them so a misspelled or unsupported key does not go unnoticed.
	UnknownKeys []string
	// AgentEnv comes from the global config only (see TestRaw.AgentEnv).
	// omitempty keeps the validation digest of a run that does not use it.
	AgentEnv AgentEnv `json:",omitempty"`
}

// Evidence is the resolved test-evidence config. Local collection and
// retention are independent of publication. Check PublishDisabled before
// using the configured publication settings, which survive an opt-out.
type Evidence struct {
	// Compact defaults true; false opts into inline PR evidence previews.
	Compact     bool
	StoreInRepo bool
	AttachMedia bool

	// GitLabAttachMedia resolves the same attach_media setting, defaulting off
	// for GitLab so uploading real-data screenshots requires explicit opt-in.
	GitLabAttachMedia bool

	Dir    string
	Branch string
	// CommitMessage is the configured subject template; empty keeps the
	// built-in subject (see RenderCommitMessage).
	CommitMessage string
	// LocalRoot overrides the app-root default for on-disk evidence; empty
	// means paths.EvidenceDir(). Retention and MaxRuns bound how much of it
	// survives: no-mistakes reaps its own evidence rather than leaving that to
	// an OS temp-directory timer. Zero disables the corresponding bound.
	LocalRoot string
	Retention time.Duration
	MaxRuns   int
	// LinkBaseURL is the normalized test.evidence.link_base_url (trimmed, no
	// trailing slash). Its presence alone does not authorize linking.
	LinkBaseURL string
	// PublishDisabled records a global test.evidence.publish: false. It
	// overrides StoreInRepo, both attach settings, and LinkBaseURL, which keep
	// their configured values so the PR step can log what it skipped.
	PublishDisabled bool `json:",omitempty"`
}

// EvalRaw is the YAML representation of local evaluation-corpus settings.
// Pointer fields distinguish "not set" (nil) from explicit zero/false values.
type EvalRaw struct {
	CaptureProvenance *bool `yaml:"capture_provenance"`
	AutoCapture       *bool `yaml:"auto_capture"`
	MaxCases          *int  `yaml:"max_cases"`
	DiversifiedSize   *int  `yaml:"diversified_size"`
}

// Eval is the resolved local evaluation-corpus config. It is deliberately a
// first-class configuration key rather than an environment variable: the
// daemon is a long-lived launchd/systemd service whose unit file is re-rendered
// on install and update, and only proxy variables survive that re-render, so an
// environment-gated corpus would silently stop collecting after an update.
//
// CaptureProvenance is the upstream half: it makes every review round record
// the exact commit and configuration inputs a replay needs. A round written
// with it off can never be captured afterwards, because the pinned global
// configuration is a point-in-time snapshot that no longer exists anywhere.
//
// AutoCapture is the downstream half: it freezes each finished run's review
// passes into the local corpus without anyone running a command and labels
// repaired CI findings as false-negative gold. It has no effect while
// CaptureProvenance is off, since there is nothing to freeze.
type Eval struct {
	CaptureProvenance bool
	AutoCapture       bool
	// MaxCases caps the auto-captured corpus. 0 keeps every case. Pruning is
	// oldest-first and never removes a case that already has recorded
	// candidate replays, so a corpus you have spent tokens on is never
	// silently reclaimed underneath a comparison.
	MaxCases int
	// DiversifiedSize caps the official gold-only eval set. 0 means one gold
	// case per stratum (no Hamilton bound). Unlabeled cases never fill it.
	DiversifiedSize int
}

// WorktreeRaw is the YAML representation of local run-worktree retention
// settings (worktree.retention, worktree.max_runs). Pointer fields distinguish
// "not set" (nil) from explicit zero values, matching EvidenceRaw.
type WorktreeRaw struct {
	Retention        *string `yaml:"retention"`
	MaxRuns          *int    `yaml:"max_runs"`
	AwaitingAgentTTL *string `yaml:"awaiting_agent_ttl"`
}

// Worktree is the resolved local run-worktree retention config. A run's own
// worktree is already removed the instant its pipeline finishes (see
// daemon.RunManager.removeRunWorktree); this bounds what a failed removal -
// or a protected-path refusal that later became removable - leaves behind, on
// a long-lived daemon that may not restart for weeks (see
// daemon.cleanupOrphanWorktrees for the crash-recovery counterpart, which
// runs only at startup). Zero Retention disables age-based reaping and zero
// MaxRuns disables the count ceiling, matching Evidence.
type Worktree struct {
	Retention time.Duration
	MaxRuns   int
	// AwaitingAgentTTL is the opt-in idle limit for a run parked at a gate
	// awaiting the driving agent (issue #1867): past it, the daemon cancels the
	// run so its worktree is released. Zero, the default, never cancels.
	AwaitingAgentTTL time.Duration
}

// QuotaRoutingRaw is the on-disk YAML shape of the quota_routing block.
type QuotaRoutingRaw struct {
	Enabled           *bool  `yaml:"enabled"`
	ExpectedRunLength string `yaml:"expected_run_length"`
	ReadTimeout       string `yaml:"read_timeout"`
	QuotaAXIPath      string `yaml:"quota_axi_path"`
}

// QuotaRouting is the resolved, opt-in, global-only quota-aware agent
// ordering. When Enabled, the daemon reads ONE snapshot from the local
// quota-axi tool at run setup and reorders the resolved agent list by quota
// evidence (see internal/quotarouting); a missing, slow, or unreadable
// snapshot keeps today's configured order and never blocks a run. Each agent
// keeps its own agent_config model and effort - only the ORDER changes.
// Global-only because it decides which of this machine's credential-bearing
// agents a run spends: no pushed branch may enable it, widen its budgets, or
// retarget its executable.
type QuotaRouting struct {
	// Enabled is the opt-in switch; off is today's behavior exactly.
	Enabled bool
	// ExpectedRunLength is the runway floor a projected_exhaustion must clear
	// for the agent to stay rankable (default 90m).
	ExpectedRunLength time.Duration
	// ReadTimeout bounds one quota-axi read (default 15s).
	ReadTimeout time.Duration
	// QuotaAXIPath names the executable; empty means "quota-axi" on PATH.
	QuotaAXIPath string
}

// QuotaProviderFor returns the agent's declared quota-axi provider id from
// its agent_config entry, "" when none.
func (c *GlobalConfig) QuotaProviderFor(agent types.AgentName) string {
	return agentSettingFor(c.QuotaProviders, agent)
}

// QuotaProviderFor is the effective-config accessor for the same map (see
// GlobalConfig.QuotaProviderFor).
func (c *Config) QuotaProviderFor(agent types.AgentName) string {
	return agentSettingFor(c.QuotaProviders, agent)
}

// retiredJev names exactly the two retired jev subkeys so a global config
// that still sets one keeps parsing under the strict known-fields rule. Both
// are pointers so a set key is distinguishable from an absent one and can be
// reported as deprecated at load time; neither configures anything. Any other
// subkey under jev: is rejected like any unknown field. Do not repurpose the
// jev key. The pre-brief was retired because its candidate generator excluded
// changed files by construction while nearly every finding lands in one;
// records and method notes stay in benchmarks/issue-1055 and issue-1125.
type retiredJev struct {
	ReviewAssist          *bool `yaml:"review_assist"`
	CandidateExcerptBytes *int  `yaml:"candidate_excerpt_bytes"`
}

// warnRetiredJev reports each set retired jev key once at load time.
func warnRetiredJev(raw retiredJev) {
	if raw.ReviewAssist != nil {
		slog.Warn("jev.review_assist is deprecated: the jev review pre-brief was removed and this setting has no effect")
	}
	if raw.CandidateExcerptBytes != nil {
		slog.Warn("jev.candidate_excerpt_bytes is deprecated: the jev review pre-brief was removed and this setting has no effect")
	}
}

// IntentRaw is the YAML representation of user-intent extraction settings.
// Pointer fields distinguish "not set" (nil) from explicit zero/false values.
type IntentRaw struct {
	Enabled         *bool          `yaml:"enabled"`
	Threshold       *float64       `yaml:"threshold"`
	SlackDays       *int           `yaml:"slack_days"`
	DisabledReaders []string       `yaml:"disabled_readers"`
	Check           IntentCheckRaw `yaml:"check"`
}

// GlobalIntentRaw is the global config's `intent:` block. It extends the
// repo-level IntentRaw with the caller-side publication control, which a
// repository config deliberately cannot express: publication policy lives in
// the trusted `pr.publish_intent`, and the caller-side control below is owned
// by the operator of the machine that runs the gate.
type GlobalIntentRaw struct {
	IntentRaw `yaml:",inline"`
	// PublishIntent is the contributor-side, tighten-only publication
	// preference for the generated public Intent section. `false` omits that
	// section for runs started on this machine; it can never publish intent
	// on a repository whose trusted `pr.publish_intent` disabled it. The full
	// intent still reaches every step prompt except the PR-drafting turns,
	// which then see no intent text at all. Default nil, which publishes when
	// the repository permits it.
	PublishIntent *bool `yaml:"publish_intent"`
}

// PublishesIntentByDefault reports whether runs started on this machine
// publish the generated Intent section when the repository's trusted policy
// allows it. It makes no promise about model prose.
func (g GlobalIntentRaw) PublishesIntentByDefault() bool {
	return g.PublishIntent == nil || *g.PublishIntent
}

// Intent is the resolved user-intent extraction config.
type Intent struct {
	Enabled         bool
	Threshold       float64
	SlackDays       int
	DisabledReaders map[string]bool
	Check           IntentCheck
}

type agentList []types.AgentName

func (a *agentList) UnmarshalYAML(value *yaml.Node) error {
	switch value.Kind {
	case yaml.ScalarNode:
		name := strings.TrimSpace(value.Value)
		if name == "" {
			*a = nil
			return nil
		}
		*a = []types.AgentName{types.AgentName(name)}
		return nil
	case yaml.SequenceNode:
		names := make([]types.AgentName, 0, len(value.Content))
		for i, item := range value.Content {
			if item.Kind != yaml.ScalarNode {
				return fmt.Errorf("agent[%d] must be a string", i)
			}
			name := strings.TrimSpace(item.Value)
			if name == "" {
				return fmt.Errorf("agent[%d] must not be empty", i)
			}
			names = append(names, types.AgentName(name))
		}
		*a = names
		return nil
	default:
		return fmt.Errorf("agent must be a string or a list of strings")
	}
}

func firstAgent(names []types.AgentName) types.AgentName {
	if len(names) == 0 {
		return ""
	}
	return names[0]
}

func copyAgents(names []types.AgentName) []types.AgentName {
	if len(names) == 0 {
		return nil
	}
	out := make([]types.AgentName, len(names))
	copy(out, names)
	return out
}

// resolvePathInstructions trims every entry and drops the ones left without a
// path or without instruction text that survives prompt rendering, so the
// resolved config never carries an entry the review step would have to skip.
// Parsing already rejects those, but Merge also runs on configs built in code.
func resolvePathInstructions(entries []PathInstruction) []PathInstruction {
	if len(entries) == 0 {
		return nil
	}
	out := make([]PathInstruction, 0, len(entries))
	for _, entry := range entries {
		trimmed := PathInstruction{
			Path:         strings.TrimSpace(entry.Path),
			Instructions: strings.TrimSpace(entry.Instructions),
		}
		if trimmed.Path == "" || RenderedInstructions(trimmed.Instructions) == "" {
			continue
		}
		out = append(out, trimmed)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// defaultConfigYAML is the template written when no global config file exists.
const defaultConfigYAML = `# no-mistakes global configuration

# Agent to use for code generation. This may also be an ordered fallback list,
# for example: agent: [codex, grok]
# Options: auto, claude, codex, grok, rovodev, opencode, pi, copilot, cursor, devin, acp:<target>
# "auto" detects the first available native agent or ACP alias on your system
# "cursor" is an ACP alias for acp:cursor using cursor-agent acp via acpx
# "acp:cursor" also uses that Cursor default command
# "devin" is an ACP alias for acp:devin using devin acp via acpx
# "acp:devin" also uses that Devin default command
# Use acp:<target> to run an optional user-installed acpx target, for example acp:gemini
agent: auto

# Optional path to the user-installed acpx binary for acp:<target> agents and ACP aliases
# acpx_path: acpx

# forgejo-axi executable used for Forgejo provider operations
forgejo_axi_path: forgejo-axi

# Optional ACP target command overrides for acp:<target> agents and ACP aliases
# acp_registry_overrides:
#   local-gemini: node /opt/mock-acp-agent.mjs
#   cursor: cursor-agent acp
#   devin: devin acp

# Idle timeout for the CI monitor: the wait for checks to finish and the merge
# watch it keeps afterwards. Each base-branch advance re-arms this timer.
# Set to "unlimited", "none", "off", "never", or any non-positive duration
# to disable the timeout. By default the monitor keeps watching after checks
# are green; ci.release_after_checks_pass ends the run at readiness, and
# no-mistakes axi handoff ends it explicitly for human review.
# See docs/src/content/docs/reference/global-config.md#ci_timeout.
ci_timeout: "168h"

# AXI status marks a running/fixing step as quiet when no step log or native
# agent lifecycle activity has appeared for this long. This is observability
# only; it never cancels work.
step_quiet_warning: "10m"

# Silent-kill budget for one pipeline agent invocation that does not install a
# more specific deadline (document, lint, rebase, PR, CI-fix, and auto-fix).
# A turn with no output and no live child stops here. A still-working turn
# continues past it only when agent_working_timeout is set.
agent_timeout: "30m"

# Additional attempts for an agent-crashed validation step (0-3, opt-in).
# Requires unchanged head, base, config, clean worktree and evidence.
agent_crash_retries: 0

# Let rerun continue a failed or superseded run from its failed step (opt-in).
# Requires unchanged head, base, config and evidence; else full validation.
rerun_resume: false

# Optional cap on how many pipeline runs execute at once on this machine.
# Past the cap, newly submitted runs wait in submission order (pending)
# until a running run finishes, fails, or is cancelled. 0 means unlimited.
# max_concurrent_runs: 1

# Optional cap for a turn that is still producing output or waiting on a live
# child. Unset means no extension past agent_timeout. Must be at least
# agent_timeout. The 10-minute quiet stop still ends a turn that goes idle.
# agent_working_timeout: "1h"

# Silent-kill budget for one Review agent invocation. Each optional fixer and
# each fresh independent rereviewer receives a new full budget. A still-working
# review continues past it only when review_agent_working_timeout is set.
review_agent_timeout: "30m"

# Optional still-working cap for Review. Unset means no extension past
# review_agent_timeout. Must be at least review_agent_timeout.
# review_agent_working_timeout: "1h"

# Silent-kill budget for one Test-step agent invocation, including the post-test
# evidence-gathering turn. A silent test agent parks for a decision instead of
# leaving the run active. A still-working one continues past it only when
# test_agent_working_timeout is set.
test_agent_timeout: "30m"

# Optional still-working cap for Test. Unset means no extension past
# test_agent_timeout. Must be at least test_agent_timeout.
# test_agent_working_timeout: "1h"

# Maximum time a CLI client waits for an existing daemon socket to accept a
# connection before failing instead of hanging.
daemon_connect_timeout: "3s"

# Whether the daemon may run as a per-user service (systemd, launchd, or Task
# Scheduler). "auto" (default) installs the service and falls back to a detached
# process. "never" always starts a detached process and installs no service, for
# example inside a distrobox/toolbox container whose systemctl --user reaches
# the host. Global-only.
# daemon:
#   service_manager: never

# Maximum time guarded branch synchronization waits for one remote Git operation
# (ls-remote or fetch) before treating the target as offline. Global-only.
branch_sync_remote_timeout: "60s"

# How often a parked approval gate is rechecked, and the deadline for each
# check (including gh auth status). Raise gate_reconcile_timeout on a slow or
# contended machine so a transient auth-status delay is not cancelled mid-call.
# Global-only.
gate_reconcile_interval: "2m"
gate_reconcile_timeout: "30s"

# Reuse one durable fixer session per run across review-fix turns. Review turns
# always run session-free so a rereview never resumes the session that prescribed
# its fixes. Supported for claude, codex, grok, and pi; other agents run cold.
# Set false to force every agent invocation cold.
session_reuse: true

# Quota-aware agent routing (optional, global only, off by default). When
# enabled, no-mistakes reads one snapshot from the local quota-axi tool at the
# start of each run and reorders the resolved agent list by quota evidence:
# agents whose subscription is exhausted now or at 0% move to the back, an
# agent projected to run out of quota inside expected_run_length is treated the
# same, and otherwise agents rank by quota-axi's own spendPriority (ties keep
# your configured order). Each agent keeps its agent_config model and effort -
# only the order changes. A missing, slow, or unreadable quota-axi keeps your
# configured order, logs why, and never blocks a run. Mid-run, a recognised
# quota error moves the run once to the next agent in the chosen order with a
# fresh session. claude and codex map to their quota-axi providers
# automatically. Other agents can declare quota_provider under agent_config.
# An unmapped pi disables routing for the run with one warning; other unmapped
# agents rank as unknown quota below agents with known headroom.
# quota_routing:
#   enabled: true
#   # Runway floor: an agent projected to run out inside this window is not
#   # chosen first. Default 90m.
#   expected_run_length: 90m
#   # Bound on one quota-axi read at run start. Default 15s.
#   read_timeout: 15s
#   # Executable to run. Default: quota-axi on PATH.
#   quota_axi_path: quota-axi

# Log level for daemon output
# Options: debug, info, warn, error
log_level: info

# Override native agent binary paths (optional)
# agent_path_override:
#   claude: /usr/local/bin/claude
#   codex: /opt/codex
#   grok: /Users/you/.grok/bin/grok

# Model and reasoning effort per agent, in one common spelling (optional, global
# only). no-mistakes maps these down to whatever the harness actually uses:
# --model/--effort for claude and copilot, -m plus -c model_reasoning_effort for
# codex, --model/--reasoning-effort for grok, --model/--thinking for pi, the
# session-message body for opencode (its model needs the provider/model form),
# acpx --model for cursor, devin, and acp:<target>, and agy --model for
# antigravity (model only). Effort is one of
# minimal, low, medium, high, xhigh, max; a harness rejects any level it does not
# implement. rovodev exposes no mechanism no-mistakes can set, and antigravity
# has none for effort, so agent_config is refused for them; agent_args_override
# remains an escape hatch only if your installed CLI build accepts a suitable flag.
# agent_config:
#   codex:
#     model: gpt-5.4
#     effort: low
#   claude:
#     model: sonnet
#     effort: high
#   claude:
#     model: sonnet
#     effort: high
#   opencode:
#     model: openai/gpt-5
#   # quota_provider names the quota-axi provider id quota-aware routing reads
#   # this agent's evidence from (only read when quota_routing is enabled).
#   # claude and codex never need it; pi always requires an explicit provider,
#   # including when its model names a Codex account.
#   pi:
#     quota_provider: codex
#
# Extra native agent CLI flags (optional, global only)
# Codex service_tier controls speed/priority; model_reasoning_effort controls reasoning depth.
# A flag here always wins over the same knob in agent_config, so an existing
# override keeps its exact behavior.
# agent_args_override:
#   codex:
#     - -m
#     - gpt-5.4
#     - -c
#     - service_tier="priority"
#     - -c
#     - model_reasoning_effort="low"
#
# Where a repository's pipeline run worktrees are created (optional). By
# default they live under <NM_HOME>/worktrees/<repo id>, which inherits no
# directory-scoped toolchain configuration. Point a checkout at a directory of
# your own and its runs are created there instead, one directory per run, so
# mise/direnv settings on that directory reach every run. Keys are the checkout
# paths you ran "no-mistakes init" in, values must be absolute directories.
# Only the directories no-mistakes' own run records name are ever created,
# cleaned up, or removed there; everything else, including a directory that
# merely looks like a run worktree, is left alone. Each checkout needs its own
# root, and it must be outside NM_HOME and outside every checkout.
# worktree_roots:
#   /Users/you/src/my-repo: /Users/you/work/my-repo-runs

# A run's own worktree is already removed the instant its pipeline finishes.
# This bounds what a rare failed removal - or a protected-path refusal that
# later became removable - leaves behind, the same way test.evidence.retention
# bounds evidence: retention ages leftover directories out (default 24 hours)
# and max_runs caps how many survive regardless of age (default 20). Set
# retention to "unlimited", or either to 0, to disable that bound. Global-only,
# like test.evidence's retention settings. awaiting_agent_ttl (off unless set)
# cancels a run parked at a gate with no response for longer than the limit,
# so its worktree is released; a worktree with uncommitted changes is kept.
# worktree:
#   retention: 24h
#   max_runs: 20
#   awaiting_agent_ttl: 168h

# Maximum follow-up auto-fix attempts per step (0 = disabled after the initial pass)
# Document fixes are attempted during the initial document pass.
auto_fix:
  rebase: 3
  lint: 3
  test: 3
  review: 0
  document: 3
  ci: 3

# How many times the CI step may re-run a single check the provider reported as
# cancelled before that check reaches an approval gate instead of the fix agent.
# Defaults to 0: a cancelled conclusion does not identify who cancelled, so a
# rerun can restart a job a maintainer or a concurrency rule stopped on purpose.
# Raise this only for repositories whose cancellations are known to be
# provider-side. Each rerun is another workflow run billed to the repository
# being contributed to. A repository that sets ci.rerun_transient on its own
# default branch overrides this value.
ci:
  rerun_transient: 0
  copilot_review_requests: 0
  # Optional external review completion gate; repository reference owns support.
  required_reviews: []
  # Whether EVERY CI repair must re-pass the whole pipeline before it is
  # published, or only the ones whose continuity with the reviewed head cannot
  # be proven. Defaults to false: a repair that descends from the reviewed head
  # is published through the same guarded push path the Push step uses and
  # CI keeps monitoring, so one repair costs one agent round. A repair that
  # cannot show that ancestry revalidates from Review anyway - a merge-conflict
  # repair always does, because rebasing rewrites the head. Set true to restart
  # validation at Review for every repair - safer, and it pays for another full
  # pipeline pass in wall clock and tokens every time CI is repaired. A
  # repository that sets ci.revalidate_repairs on its own default branch
  # overrides this value.
  revalidate_repairs: false
  # Leave CI repair verification to the pipeline's CI rerun.
  remote_only_verification: false
  # When the CI step reads a registered review bot's (Greptile's) unresolved
  # review comments. "on_failure" (default) reads them only when the bot's
  # check failed. "always" also reads them when the bot's check completed green
  # on the current head, or has not registered on it yet once every other check
  # is green, so an unresolved bot comment parks the step for a decision
  # instead of reporting checks-passed. A repository that sets
  # ci.review_bot_comments on its own default branch overrides this value.
  review_bot_comments: on_failure
  # Whether the CI step surfaces a registered review bot's unresolved comments
  # as soon as the bot's own check has completed on the current head, instead
  # of waiting for every other check to complete. Defaults to false. A later
  # red check still gets its own round. A repository that sets
  # ci.review_bot_comments_early on its own default branch overrides this
  # value.
  review_bot_comments_early: false
  # Whether a failing CI check's finding also names the failing step (GitHub
  # Actions) and quotes the first error line of the job log. Defaults to false.
  # Set true to pay for one job read per workflow run and one failed-log
  # retrieval each time failing checks reach a gate. The idle-timeout gate lists
  # names only. A repository that sets ci.failure_details on its own default
  # branch overrides this value.
  failure_details: false
  # Whether the CI monitor rebases a green GitHub PR that GitHub reports BEHIND
  # because its base requires branches to be up to date. Defaults to false: the
  # PR reports checks-passed and waits for a human to bring it up to date. Set
  # true to have the monitor rebase it once the base holds still for one poll;
  # each such rebase revalidates from Review, so it costs another full pipeline
  # pass. A repository that sets ci.rebase_behind on its own default branch
  # overrides this value.
  rebase_behind: false
  # Whether a CI rebase repair that only replayed the reviewed commits keeps
  # its review approval. Defaults to false: every rebase repair revalidates
  # from Review. Set true to restart at Test instead when the rebase is a
  # provable pure replay - every reviewed commit replayed without a conflict
  # and patch-identical to the one it replaced. Anything else still
  # revalidates from Review. No effect when revalidate_repairs is true. A
  # repository that sets ci.carry_review_on_replay on its own default branch
  # overrides this value.
  carry_review_on_replay: false

  # Whether the CI step finishes the run as soon as every check is green
  # instead of monitoring the pull request until it is merged, closed, or
  # explicitly handed off. Defaults to false, which is what the step has
  # always done: the run stays open, keeps watching the PR, and can still
  # auto-rebase it if the base branch later conflicts. Set true to record the
  # checks-passed verdict and release the run there (outcome: checks-passed,
  # run status: checks_passed), so the run's worktree and lane are not held for
  # a human merge decision - the recorded CI duration then measures CI only.
  # CI readiness is still recorded either way; a repository that sets
  # ci.release_after_checks_pass on its own default branch overrides this value.
  release_after_checks_pass: false

# Auto-fix commit subject template. Available variables: {{.Step}}, {{.Summary}}, and {{.Branch}}.
# When set to anything but the default, it also renders the Push step's
# catch-all commit (step "push", summary "apply agent fixes").
# {{.Branch}} is the normalized branch name, or the only capture group from
# branch_pattern when configured. A branch pattern with no match fails safely.
# Global-only branch_replacement can add literal text around that group with ${1}.
# Repo config may override fix_message and branch_pattern.
# commit:
#   branch_pattern: '^PROJ/([0-9]+)$'
#   branch_replacement: 'PROJ-${1}'
#   fix_message: "no-mistakes({{.Step}}): {{.Summary}}"
# To use the captured identifier in the subject, replace fix_message with:
#   fix_message: "{{.Branch}}: {{.Summary}}"
# Trailers appended to commits made from one agent invocation's changes.
# Available variables: {{.Agent}} (the agent that actually ran) and
# {{.Model}} (the model it reported, or "unknown"). Repo config may replace
# the list.
#   trailers:
#     - "Assisted-by: no-mistakes:{{.Agent}}:{{.Model}}"

# User-intent extraction. When you push a branch, no-mistakes can read recent
# transcripts from your local agent (Claude Code, Codex, OpenCode, Rovo Dev, Pi,
# Copilot CLI), pick the session that produced the change, summarize the user
# intent, and feed it to review, test, document, lint, and PR agents so they
# understand what you were trying to do - not just the diff.
intent:
  enabled: true
  threshold: 0.2
  slack_days: 3
  # disabled_readers: [codex]

# Test-step evidence artifacts (screenshots, recordings, logs the test step
# gathers to demonstrate the change works). By default they are kept on local
# disk under <NM_HOME>/evidence. attach_media (default true) uploads image and
# video artifacts to GitHub user-attachments when the PR is rendered so remote
# reviewers can open them; text artifacts stay inlined. Uploads need the raw
# GitHub token from "gh auth token", read once per PR render; if your gh sits
# behind a credential vault that prompts before it releases the token, note
# that a repository can override attach_media: false. See publish below.
# Opt in to store_in_repo to also publish the full directory to an orphan
# evidence branch in the same repository and link it from the PR body. The
# evidence branch shares no history with your code branches, so artifacts never
# enter the pushed branch or the default branch. When both are on, the PR body
# carries both the attachment and the commit-pinned link.
#
# no-mistakes reaps its own evidence rather than leaving that to an OS temp
# directory timer: retention ages run directories out (default 14 days) and
# max_runs caps how many survive regardless of age (default 200). Set retention
# to "unlimited", or either to 0, to disable that bound. local_root moves the
# directory to another disk and must be an absolute path. evidence_dir is the
# other way to move it: a ~/path is expanded, and a missing or unwritable
# directory falls back to <NM_HOME>/evidence with a warning. A run keeps the
# directory it started with. These settings are global-only - a repository's
# .no-mistakes.yaml cannot change where this machine writes evidence or how
# long it keeps it.
# link_base_url is for an operator who serves that evidence parent over HTTP
# themselves (a synced folder behind a web server, say). See Evidence links
# in docs/src/content/docs/reference/global-config.md for the linked surfaces
# and precedence. On GitLab, with uploads off, the Evidence section lists
# the run's images as links without uploading them. Unset
# leaves PR bodies unchanged. Global-only like local_root; a repository value
# is ignored. Hosting and access control of the served copy are yours.
# publish: false keeps local evidence files on this machine even if a
# repository enables publication. Agent-written text can still quote output
# or name local paths. See "Keeping evidence on this machine" in
# docs/src/content/docs/reference/global-config.md.
# evidence_dir: ~/Dropbox/no-mistakes-evidence
# commit_message templates the evidence-branch commit subject with
# {{.Branch}} and {{.RunID}}; it follows commit.fix_message's template rules.
# test:
#   evidence:
#     store_in_repo: true
#     attach_media: true
#     dir: .no-mistakes/evidence
#     branch: no-mistakes/evidence
#     commit_message: "no-mistakes: evidence for {{.Branch}} (run {{.RunID}})"
#     local_root: /var/lib/no-mistakes/evidence
#     retention: 720h
#     max_runs: 50
#     link_base_url: https://evidence.example.com/no-mistakes
#     publish: false

# Local review evaluation corpus, used by "no-mistakes eval" to compare
# agent candidates, pinned to an explicit model and reasoning effort, against
# review passes your own pipeline already made.
# capture_provenance records, on every review round, the exact commits and
# configuration a replay needs; it cannot be added afterwards, so a round
# recorded without it is never replayable. auto_capture freezes each finished
# run's review passes into the corpus so it fills without anyone remembering to
# collect it, including labeling repaired ci-check and ci-review-bot findings as
# Review false negatives. Cases of the same repository share one local object
# pool, so a case costs its own records plus the objects its commits introduced
# - not a copy of the repository. max_cases bounds the corpus: the oldest cases are
# dropped first, and a case that already has recorded replays is never dropped.
# Set max_cases to 0 to keep every case. diversified_size caps the official
# gold-only eval set (default 32); 0 means one gold case per stratum. Unlabeled
# cases never fill it. Everything stays under <NM_HOME>/eval and is never
# uploaded anywhere.
eval:
  capture_provenance: true
  auto_capture: true
  max_cases: 200
  diversified_size: 32

# Provider-specific settings. Opt in to opening created PRs/MRs as drafts.
# providers:
#   github:
#     draft_pull_requests: true
#   gitlab:
#     draft_pull_requests: true
#   bitbucket:
#     draft_pull_requests: true
#   azuredevops:
#     draft_pull_requests: true
`

// defaultBinary maps agent names to their default binary names.
var defaultBinary = map[types.AgentName]string{
	types.AgentClaude:      "claude",
	types.AgentCodex:       "codex",
	types.AgentGrok:        "grok",
	types.AgentRovoDev:     "acli",
	types.AgentOpenCode:    "opencode",
	types.AgentPi:          "pi",
	types.AgentCopilot:     "copilot",
	types.AgentAntigravity: "agy",
}

var nativeAgentProbeOrder = []types.AgentName{
	types.AgentClaude,
	types.AgentCodex,
	types.AgentGrok,
	types.AgentOpenCode,
	types.AgentRovoDev,
	types.AgentPi,
	types.AgentCopilot,
	types.AgentAntigravity,
}

func isACPAgent(name types.AgentName) bool {
	_, ok := types.ACPTargetFor(name)
	return ok
}

var probeRovoDevSupport = func(ctx context.Context, bin string) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, bin, "rovodev", "--help")
	winproc.Harden(cmd)
	output, err := cmd.CombinedOutput()
	if err == nil {
		return true, nil
	}
	if errors.Is(err, exec.ErrNotFound) || errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return false, fmt.Errorf("probe rovodev support via %q timed out", bin)
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		text := strings.ToLower(string(output))
		if strings.Contains(text, "unknown command") ||
			strings.Contains(text, "unknown subcommand") ||
			strings.Contains(text, "unrecognized command") ||
			strings.Contains(text, "no help topic for") {
			return false, nil
		}
		return false, fmt.Errorf("probe rovodev support via %q: %w", bin, err)
	}
	return false, fmt.Errorf("probe rovodev support via %q: %w", bin, err)
}

// ResolveAgent resolves configured agent names to available agents. A single
// explicit agent must be runnable; auto probes native agents, then ACP aliases;
// an ordered list is filtered to available agents, deduplicated by resolved
// identity, and kept as fallbacks. The lookPath function should behave like
// exec.LookPath.
func (c *Config) ResolveAgent(ctx context.Context, lookPath func(string) (string, error)) error {
	c.rovoDevFallback = ""
	candidates := c.configuredAgents()
	if len(candidates) <= 1 {
		c.Agent = firstAgent(candidates)
		c.Agents = copyAgents(candidates)
		if c.Agent == types.AgentAuto {
			name, err := c.resolveAutoAgent(ctx, lookPath)
			if err != nil {
				return err
			}
			c.Agent = name
			c.Agents = []types.AgentName{name}
			return nil
		}
		name, ok, probe, err := c.resolveConfiguredAgent(ctx, c.Agent, lookPath)
		if err != nil {
			return err
		}
		if !ok {
			return noRunnableAgentError([]types.AgentName{c.Agent}, []string{probe})
		}
		c.Agent = name
		c.Agents = []types.AgentName{name}
		return nil
	}

	resolved, err := c.resolveAgentList(ctx, candidates, lookPath)
	if err != nil {
		return err
	}
	c.Agent = resolved[0]
	c.Agents = resolved
	return nil
}

func (c *Config) configuredAgents() []types.AgentName {
	if len(c.Agents) > 0 {
		return copyAgents(c.Agents)
	}
	if c.Agent != "" {
		return []types.AgentName{c.Agent}
	}
	return []types.AgentName{types.AgentAuto}
}

func (c *Config) resolveAutoAgent(ctx context.Context, lookPath func(string) (string, error)) (types.AgentName, error) {
	probed := make([]string, 0, len(nativeAgentProbeOrder)+len(types.ACPAliases())+1)
	for _, name := range nativeAgentProbeOrder {
		if name == types.AgentRovoDev {
			ok, bins, err := c.resolveRovoDev(ctx, lookPath)
			probed = append(probed, bins...)
			if err != nil {
				return "", err
			}
			if ok {
				return name, nil
			}
			continue
		}
		bin := string(name)
		if b, ok := defaultBinary[name]; ok {
			bin = b
		}
		if c.AgentPathOverride != nil {
			if p, ok := c.AgentPathOverride[string(name)]; ok {
				bin = p
			}
		}
		probed = append(probed, bin)
		_, err := lookPath(bin)
		if err == nil {
			return name, nil
		} else if !errors.Is(err, exec.ErrNotFound) && !errors.Is(err, fs.ErrNotExist) {
			return "", fmt.Errorf("resolve %s agent from %q: %w", name, bin, err)
		}
	}
	for _, alias := range types.ACPAliases() {
		available, bins, err := c.acpAvailable(alias.Name, lookPath)
		probed = append(probed, bins...)
		if err != nil {
			return "", err
		}
		if available {
			return alias.Name, nil
		}
	}
	return "", noRunnableAgentError([]types.AgentName{types.AgentAuto}, probed)
}

func (c *Config) resolveAgentList(ctx context.Context, candidates []types.AgentName, lookPath func(string) (string, error)) ([]types.AgentName, error) {
	resolved := make([]types.AgentName, 0, len(candidates))
	seen := map[types.AgentName]bool{}
	probed := make([]string, 0, len(candidates))
	for _, candidate := range candidates {
		name, ok, probe, err := c.resolveConfiguredAgent(ctx, candidate, lookPath)
		if probe != "" {
			probed = append(probed, probe)
		}
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		identity := types.CanonicalAgentName(name)
		if seen[identity] {
			continue
		}
		seen[identity] = true
		resolved = append(resolved, name)
	}
	if len(resolved) == 0 {
		return nil, noRunnableAgentError(candidates, probed)
	}
	return resolved, nil
}

func noRunnableAgentError(configured []types.AgentName, probed []string) error {
	names := make([]string, 0, len(configured))
	for _, name := range configured {
		names = append(names, string(name))
	}
	return fmt.Errorf(
		"no runnable agent found for configured agent %s (looked for: %s); the gate cannot validate without an agent; install a supported native agent, choose an available agent in ~/.no-mistakes/config.yaml, or configure agent: acp:<target> with acpx installed",
		strings.Join(names, ", "),
		strings.Join(probed, ", "),
	)
}

func (c *Config) resolveConfiguredAgent(ctx context.Context, name types.AgentName, lookPath func(string) (string, error)) (types.AgentName, bool, string, error) {
	if name == types.AgentAuto {
		resolved, err := c.resolveAutoAgent(ctx, lookPath)
		if err != nil && strings.HasPrefix(err.Error(), "no runnable agent found") {
			return "", false, "auto", nil
		}
		return resolved, err == nil, "auto", err
	}
	if _, ok := defaultBinary[name]; !ok && !isACPAgent(name) {
		return "", false, string(name), fmt.Errorf("unknown agent %q; valid options: auto, claude, codex, grok, rovodev, opencode, pi, copilot, cursor, devin, antigravity, acp:<target> (set 'agent' in ~/.no-mistakes/config.yaml)", name)
	}
	if isACPAgent(name) {
		available, bins, err := c.acpAvailable(name, lookPath)
		probe := strings.Join(bins, ", ")
		if err != nil {
			return "", false, probe, err
		}
		return name, available, probe, nil
	}
	if name == types.AgentRovoDev {
		ok, bins, err := c.resolveRovoDev(ctx, lookPath)
		probe := strings.Join(bins, ", ")
		if err != nil || !ok {
			return "", false, probe, err
		}
		return name, true, probe, nil
	}
	bin := c.AgentPathFor(name)
	if _, err := lookPath(bin); err != nil {
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, fs.ErrNotExist) {
			return "", false, bin, nil
		}
		return "", false, bin, fmt.Errorf("resolve %s agent from %q: %w", name, bin, err)
	}
	return name, true, bin, nil
}

// resolveRovoDev reports whether Rovo Dev is runnable and returns the binaries
// it looked for. An agent_path_override is the only candidate. Otherwise acli
// is used when it has the rovodev subcommand, and the Rovo CLI, which replaces
// acli rovodev, when acli is missing or has no such subcommand.
func (c *Config) resolveRovoDev(ctx context.Context, lookPath func(string) (string, error)) (bool, []string, error) {
	bin, overridden := c.AgentPathOverride[string(types.AgentRovoDev)]
	bins := []string{bin}
	if !overridden {
		bins = []string{defaultBinary[types.AgentRovoDev], types.RovoCLIBinary}
	}
	for i, bin := range bins {
		resolvedBin, err := lookPath(bin)
		if err != nil {
			if errors.Is(err, exec.ErrNotFound) || errors.Is(err, fs.ErrNotExist) {
				continue
			}
			return false, bins, fmt.Errorf("resolve %s agent from %q: %w", types.AgentRovoDev, bin, err)
		}
		if i > 0 {
			c.rovoDevFallback = bin
			return true, bins, nil
		}
		if !types.IsRovoCLIBinary(resolvedBin) {
			ok, err := probeRovoDevSupport(ctx, resolvedBin)
			if err != nil {
				return false, bins, err
			}
			if !ok {
				continue
			}
		}
		return true, bins, nil
	}
	return false, bins, nil
}

// AgentPath returns the binary path for the configured agent.
// ACP agents and ACP aliases use acpx_path if set, otherwise acpx.
// Native agents use agent_path_override if set, otherwise the default binary
// name, except that rovodev uses the Rovo CLI when ResolveAgent fell back to it.
func (c *Config) AgentPath() string {
	return c.AgentPathFor(c.Agent)
}

func (c *Config) AgentPathFor(name types.AgentName) string {
	if isACPAgent(name) {
		if c.ACPXPath != "" {
			return c.ACPXPath
		}
		return "acpx"
	}
	if c.AgentPathOverride != nil {
		if p, ok := c.AgentPathOverride[string(name)]; ok {
			return p
		}
	}
	if name == types.AgentRovoDev && c.rovoDevFallback != "" {
		return c.rovoDevFallback
	}
	if b, ok := defaultBinary[name]; ok {
		return b
	}
	return string(name)
}

// acpAvailable reports whether the acpx shim and any probeable raw-command
// executable can be resolved. Only bare command names and clean absolute paths
// are probeable; relative, quoted, or escaped raw commands are left for acpx to
// execute from the worktree. It returns the binaries it considered for diagnostics.
func (c *Config) acpAvailable(name types.AgentName, lookPath func(string) (string, error)) (bool, []string, error) {
	bins := c.acpBinaries(name)
	for _, bin := range bins {
		if _, err := lookPath(bin); err != nil {
			if errors.Is(err, exec.ErrNotFound) || errors.Is(err, fs.ErrNotExist) {
				return false, bins, nil
			}
			return false, bins, fmt.Errorf("resolve %s agent from %q: %w", name, bin, err)
		}
	}
	return true, bins, nil
}

func (c *Config) acpBinaries(name types.AgentName) []string {
	bins := make([]string, 0, 2)
	if target, ok := types.ACPTargetFor(name); ok {
		if bin, probeable := acpCommandBinaryForProbe(types.ACPRawCommand(target, c.ACPRegistryOverrides)); probeable {
			bins = append(bins, bin)
		}
	}
	return append(bins, c.AgentPathFor(name))
}

func acpCommandBinaryForProbe(command string) (string, bool) {
	return acpCommandBinaryForProbeForOS(command, runtime.GOOS)
}

func acpCommandBinaryForProbeForOS(command, goos string) (string, bool) {
	if strings.ContainsAny(command, `"'`) {
		return "", false
	}
	if goos != "windows" && strings.ContainsRune(command, '\\') {
		return "", false
	}
	fields := strings.Fields(command)
	if len(fields) == 0 {
		return "", false
	}
	bin := fields[0]
	if isAbsolutePathForProbe(bin, goos) {
		return bin, true
	}
	if containsPathSeparatorForProbe(bin, goos) {
		return "", false
	}
	return bin, true
}

func isAbsolutePathForProbe(path, goos string) bool {
	if goos == runtime.GOOS {
		return filepath.IsAbs(path)
	}
	if goos == "windows" {
		return isWindowsAbsolutePath(path)
	}
	return strings.HasPrefix(path, "/")
}

func isWindowsAbsolutePath(path string) bool {
	if len(path) >= 3 && isASCIILetter(path[0]) && path[1] == ':' && isWindowsPathSeparator(path[2]) {
		return true
	}
	return len(path) >= 3 && isWindowsPathSeparator(path[0]) && isWindowsPathSeparator(path[1])
}

func isASCIILetter(value byte) bool {
	return value >= 'A' && value <= 'Z' || value >= 'a' && value <= 'z'
}

func isWindowsPathSeparator(value byte) bool {
	return value == '\\' || value == '/'
}

func containsPathSeparatorForProbe(path, goos string) bool {
	if goos == "windows" {
		return strings.ContainsAny(path, `/\`)
	}
	return strings.ContainsRune(path, '/')
}

// AgentArgs returns extra CLI args for the configured native agent, as declared in
// agent_args_override. Returns nil when no override is set for this agent.
func (c *Config) AgentArgs() []string {
	return c.AgentArgsFor(c.Agent)
}

func (c *Config) AgentArgsFor(name types.AgentName) []string {
	if c.AgentArgsOverride == nil {
		return nil
	}
	return c.AgentArgsOverride[string(name)]
}

// AgentProfile returns the harness-neutral model/effort selection for the
// configured agent, as declared in agent_config. The zero Profile means the
// harness keeps its own defaults.
func (c *Config) AgentProfile() agentcfg.Profile {
	return c.AgentProfileFor(c.Agent)
}

func (c *Config) AgentProfileFor(name types.AgentName) agentcfg.Profile {
	return agentSettingFor(c.AgentConfig, name)
}

func agentSettingFor[T any](settings map[string]T, name types.AgentName) T {
	if value, ok := settings[string(name)]; ok {
		return value
	}
	if alias, ok := types.ACPAliasFor(name); ok {
		return settings["acp:"+alias.Target]
	}
	if target, ok := types.ACPTargetFor(name); ok {
		if alias, ok := types.ACPAliasForTarget(target); ok {
			return settings[string(alias.Name)]
		}
	}
	var zero T
	return zero
}

// agentProfileRaw is the on-disk YAML shape of one agent_config entry. Effort
// is a string here so an invalid level is reported as a config error naming the
// valid vocabulary rather than decoding into a value no harness accepts.
// QuotaProvider is the optional quota-axi provider id the quota-aware routing
// reads this agent's evidence from; it is routing input, never a harness knob,
// so agentcfg.Profile stays harness-only.
type agentProfileRaw struct {
	Model         string `yaml:"model"`
	Effort        string `yaml:"effort"`
	QuotaProvider string `yaml:"quota_provider"`
}

// parseAgentConfig validates the agent_config map and resolves it to
// harness-neutral profiles plus the per-agent quota_provider routing map.
// Every knob is checked against what the named harness can actually express, so
// an unmappable request fails at load rather than being silently dropped at
// run time.
func parseAgentConfig(raw map[string]agentProfileRaw) (map[string]agentcfg.Profile, map[string]string, error) {
	profiles := make(map[string]agentcfg.Profile, len(raw))
	providers := make(map[string]string, len(raw))
	for name, entry := range raw {
		agentName := types.AgentName(name)
		if !agentcfg.Known(agentName) {
			return nil, nil, fmt.Errorf("invalid agent name in agent_config: %q (valid: %s, cursor, devin, acp:<target>)", name, strings.Join(agentNamesText(agentcfg.Agents()), ", "))
		}
		effort, err := agentcfg.ParseEffort(entry.Effort)
		if err != nil {
			return nil, nil, fmt.Errorf("invalid agent_config.%s: %w", name, err)
		}
		profile := agentcfg.Profile{Model: strings.TrimSpace(entry.Model), Effort: effort}
		if err := agentcfg.Validate(agentName, profile); err != nil {
			return nil, nil, fmt.Errorf("invalid agent_config.%s: %w", name, err)
		}
		if provider := strings.TrimSpace(entry.QuotaProvider); provider != "" {
			providers[name] = provider
		} else if entry.QuotaProvider != "" {
			return nil, nil, fmt.Errorf("invalid agent_config.%s: quota_provider must not be blank", name)
		}
		if profile.IsZero() {
			continue
		}
		profiles[name] = profile
	}
	if len(providers) == 0 {
		providers = nil
	}
	if len(profiles) == 0 {
		return nil, providers, nil
	}
	return profiles, providers, nil
}

func agentNamesText(names []types.AgentName) []string {
	out := make([]string, 0, len(names))
	for _, name := range names {
		out = append(out, string(name))
	}
	return out
}

// agentArgsOverrideAgents lists native agent names accepted as keys in
// agent_args_override.
var agentArgsOverrideAgents = map[string]bool{
	string(types.AgentClaude):      true,
	string(types.AgentCodex):       true,
	string(types.AgentGrok):        true,
	string(types.AgentRovoDev):     true,
	string(types.AgentOpenCode):    true,
	string(types.AgentPi):          true,
	string(types.AgentCopilot):     true,
	string(types.AgentAntigravity): true,
}

// reservedAgentArgs lists flags that no-mistakes manages internally and that
// users cannot override through agent_args_override. A flag is matched by its
// bare form (e.g. "--color") as well as the "--color=value" form.
var reservedAgentArgs = map[string]map[string]bool{
	string(types.AgentAntigravity): {
		"--dangerously-skip-permissions": true,
		"--print":                        true,
		"--json-schema":                  true,
		"--output-format":                true,
		"--conversation":                 true,
		"-c":                             true,
		"--continue":                     true,
	},
	string(types.AgentClaude): {
		"-p":              true,
		"--print":         true,
		"--verbose":       true,
		"--output-format": true,
		"--json-schema":   true,
		"-r":              true,
		"--resume":        true,
		"--session-id":    true,
		"-c":              true,
		"--continue":      true,
		"--fork-session":  true,
	},
	string(types.AgentCodex): {
		"exec":         true,
		"resume":       true,
		"--resume":     true,
		"--session":    true,
		"--session-id": true,
		"--thread":     true,
		"--thread-id":  true,
		"--last":       true,
		"--json":       true,
		"--color":      true,
	},
	string(types.AgentGrok): {
		"-p":                       true,
		"--single":                 true,
		"--prompt-file":            true,
		"--prompt-json":            true,
		"--output-format":          true,
		"--json-schema":            true,
		"-r":                       true,
		"--resume":                 true,
		"-c":                       true,
		"--continue":               true,
		"--fork-session":           true,
		"--session-id":             true,
		"--system-prompt-override": true,
		"--system-prompt":          true,
		"--rules":                  true,
		"--append-system-prompt":   true,
		"--agent":                  true,
		"--agents":                 true,
		"--verbatim":               true,
		"--no-subagents":           true,
		"--no-auto-update":         true,
		"--cwd":                    true,
		"--restore-code":           true,
		"--worktree":               true,
		"--worktree-ref":           true,
	},
	string(types.AgentRovoDev): {
		"rovodev":                 true,
		"serve":                   true,
		"--disable-session-token": true,
	},
	string(types.AgentOpenCode): {
		"serve":        true,
		"--hostname":   true,
		"--port":       true,
		"--print-logs": true,
	},
	string(types.AgentPi): {
		"--mode":       true,
		"--no-session": true,
		"-c":           true,
		"--continue":   true,
		"-r":           true,
		"--resume":     true,
		"--session":    true,
		"--session-id": true,
		"--fork":       true,
	},
	string(types.AgentCopilot): {
		"-p":              true,
		"--prompt":        true,
		"--output-format": true,
		"--no-color":      true,
	},
}

// validateAgentArgsOverride ensures each agent key is a known agent name and
// that no reserved flag appears. Empty args are rejected to catch trivially
// broken YAML.
func validateAgentArgsOverride(override map[string][]string) error {
	for name, args := range override {
		if !agentArgsOverrideAgents[name] {
			return fmt.Errorf("invalid agent name in agent_args_override: %q (valid: claude, codex, grok, rovodev, opencode, pi, copilot, antigravity)", name)
		}
		reserved := reservedAgentArgs[name]
		for i, arg := range args {
			if strings.TrimSpace(arg) == "" {
				return fmt.Errorf("invalid agent_args_override.%s[%d]: empty arg", name, i)
			}
			base := arg
			if idx := strings.Index(arg, "="); idx > 0 {
				base = arg[:idx]
			}
			if reserved[base] {
				return fmt.Errorf("invalid agent_args_override.%s[%d]: %q is managed by no-mistakes and cannot be overridden", name, i, arg)
			}
		}
	}
	return nil
}

// ValidateWorktreeRoots checks a worktree_roots map before any placement is
// derived from it. Every entry must name an absolute checkout path and an
// absolute directory: a relative path would be interpreted against whatever
// working directory the daemon happens to have, so run worktrees would land
// somewhere different depending on who started it - the opposite of the
// deterministic placement the setting exists to provide.
//
// Two entries may not name the same root, and two keys may not name the same
// checkout once canonicalized (a symlink and its target, "/x" and "/x/").
// Both are rejected rather than resolved because the consequences are
// destructive, not cosmetic: cleanup and eject identify a run worktree by its
// position in a root, so two repositories sharing a root would delete each
// other's runs, and a duplicate key would pick an arbitrary winner. A root
// equal to its own checkout is rejected for the same reason - it would place
// run worktrees inside the repository they are validating.
func ValidateWorktreeRoots(roots map[string]string) error {
	owners := make(map[string]string, len(roots))
	checkouts := make(map[string]string, len(roots))
	for _, checkout := range sortedKeys(roots) {
		root := roots[checkout]
		if strings.TrimSpace(checkout) == "" {
			return fmt.Errorf("invalid worktree_roots: empty checkout path")
		}
		if !filepath.IsAbs(checkout) {
			return fmt.Errorf("invalid worktree_roots: checkout path %q is not absolute", checkout)
		}
		if strings.TrimSpace(root) == "" {
			return fmt.Errorf("invalid worktree_roots[%q]: empty worktree root", checkout)
		}
		if !filepath.IsAbs(root) {
			return fmt.Errorf("invalid worktree_roots[%q]: %q is not an absolute path", checkout, root)
		}
		canonicalCheckout := worktrees.Canonical(checkout)
		if first, dup := checkouts[canonicalCheckout]; dup {
			return fmt.Errorf("invalid worktree_roots[%q]: %q already names the same checkout", checkout, first)
		}
		checkouts[canonicalCheckout] = checkout
		canonicalRoot := worktrees.Canonical(root)
		if first, dup := owners[canonicalRoot]; dup {
			return fmt.Errorf("invalid worktree_roots[%q]: worktree root %q is already used by %q; each checkout needs its own root", checkout, root, first)
		}
		owners[canonicalRoot] = checkout
		if canonicalRoot == canonicalCheckout {
			return fmt.Errorf("invalid worktree_roots[%q]: worktree root must not be the checkout itself", checkout)
		}
	}
	return nil
}

// sortedKeys keeps validation errors deterministic: map iteration order would
// otherwise decide which of several bad entries is reported.
func sortedKeys(roots map[string]string) []string {
	keys := make([]string, 0, len(roots))
	for key := range roots {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// EnsureDefaultGlobalConfig writes the default config file at path if it does
// not already exist. Failures are logged at debug level and silently ignored.
func EnsureDefaultGlobalConfig(path string) {
	if _, err := os.Stat(path); err == nil {
		return
	} else if !errors.Is(err, fs.ErrNotExist) {
		slog.Debug("failed to stat config path", "path", path, "error", err)
		return
	}
	if mkErr := os.MkdirAll(filepath.Dir(path), 0o755); mkErr != nil {
		slog.Debug("failed to create config directory", "path", filepath.Dir(path), "error", mkErr)
		return
	}
	if wErr := os.WriteFile(path, []byte(defaultConfigYAML), 0o644); wErr != nil {
		slog.Debug("failed to write default config", "path", path, "error", wErr)
	}
}

// DefaultGlobalConfig returns the built-in global defaults.
func DefaultGlobalConfig() *GlobalConfig {
	return &GlobalConfig{
		Agent:                   types.AgentAuto,
		Agents:                  []types.AgentName{types.AgentAuto},
		ForgejoAXIPath:          "forgejo-axi",
		CITimeout:               DefaultCITimeout,
		StepQuietWarning:        DefaultStepQuietWarning,
		AgentTimeout:            DefaultAgentTimeout,
		ReviewAgentTimeout:      DefaultReviewAgentTimeout,
		TestAgentTimeout:        DefaultTestAgentTimeout,
		DaemonConnectTimeout:    DefaultDaemonConnectTimeout,
		BranchSyncRemoteTimeout: DefaultBranchSyncRemoteTimeout,
		GateReconcileInterval:   DefaultGateReconcileInterval,
		GateReconcileTimeout:    DefaultGateReconcileTimeout,
		LogLevel:                "info",
		SessionReuse:            true,
		QuotaRouting: QuotaRouting{
			ExpectedRunLength: DefaultQuotaExpectedRunLength,
			ReadTimeout:       DefaultQuotaReadTimeout,
		},
		Eval:     evalDefaults(),
		Worktree: worktreeDefaults(),
		Daemon:   DaemonConfig{ServiceManager: DaemonServiceManagerAuto},
	}
}

// GlobalConfigMappingEntry is one entry of a top-level mapping, spelled the way
// the document spells it.
type GlobalConfigMappingEntry struct {
	Key   string
	Value string
}

// GlobalConfigMapping describes how a top-level mapping key is written in the
// global config document. It is what decides which edit an operator can be told
// to make, and every field answers a question the parsed configuration cannot.
//
// Presence: `key:` with nothing after it and `key: {}` both decode to a map of
// length zero, exactly like an absent key, so anything that must not duplicate a
// top-level key has to ask the document. YAML rejects a duplicate top-level key
// outright, leaving a configuration that no longer loads.
//
// Shape: an entry line can be added under a key only when its value is a BLOCK
// mapping. After `key: {}` or `key: {a: b}` an indented entry line is not a
// continuation of the mapping at all - YAML rejects the document with "did not
// find expected key" - and after a valueless `key:` the safe edit is the same
// replacement, so both are reported as not appendable.
//
// Indentation: siblings of a block mapping all sit at the same column, so an
// entry line added at a different one is rejected the same way. The document is
// hand-maintained, so its indentation is whatever its operator chose.
type GlobalConfigMapping struct {
	// Present reports that the key is in the document, whatever its value.
	Present bool

	// AppendableBlock reports that one more indented entry line under the key is
	// a valid edit.
	AppendableBlock bool

	// EntryIndent is the column the key's entries start at, counted from zero, so
	// an added or replaced entry line matches its siblings. Zero when the key has
	// no entries to match.
	EntryIndent int

	// Line is the document line that spells the key, as written, so guidance can
	// name the line to replace. Empty when the key's value spans further lines.
	Line string

	// Entries are the key's entries in document order, so a replacement can
	// carry the ones the operator already has.
	Entries []GlobalConfigMappingEntry
}

// InspectGlobalConfigMapping describes the top-level key in the global config
// document at path.
//
// It never fails: a missing or unreadable file has no key, and a file this
// package cannot parse is scanned for the key written at the start of a line,
// which is where a top-level key is - reported as present but not appendable, so
// guidance falls back to naming the whole replacement. Callers that must not
// write a second top-level key are the reason presence is still answered for a
// document nothing could parse; every caller in this repository refuses such a
// configuration before it asks.
func InspectGlobalConfigMapping(path, key string) GlobalConfigMapping {
	data, err := os.ReadFile(path)
	if err != nil {
		return GlobalConfigMapping{}
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return GlobalConfigMapping{Present: hasTopLevelKeyLine(data, key)}
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 {
		return GlobalConfigMapping{}
	}
	mapping := doc.Content[0]
	if mapping.Kind != yaml.MappingNode {
		return GlobalConfigMapping{}
	}
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		keyNode, value := mapping.Content[i], mapping.Content[i+1]
		if keyNode.Value != key {
			continue
		}
		found := GlobalConfigMapping{Present: true}
		if value.Kind == yaml.MappingNode {
			found.AppendableBlock = value.Style&yaml.FlowStyle == 0
			for j := 0; j+1 < len(value.Content); j += 2 {
				found.Entries = append(found.Entries, GlobalConfigMappingEntry{
					Key:   value.Content[j].Value,
					Value: value.Content[j+1].Value,
				})
			}
			if found.AppendableBlock && len(value.Content) > 0 && value.Content[0].Column > 1 {
				found.EntryIndent = value.Content[0].Column - 1
			}
		}
		if !found.AppendableBlock {
			found.Line = documentLine(data, keyNode, value)
		}
		return found
	}
	return GlobalConfigMapping{}
}

// documentLine returns the single line that holds the key and its whole value,
// empty when the value continues past it and no one line can be named.
func documentLine(data []byte, keyNode, value *yaml.Node) string {
	if lastNodeLine(value) != keyNode.Line {
		return ""
	}
	lines := strings.Split(string(data), "\n")
	if keyNode.Line < 1 || keyNode.Line > len(lines) {
		return ""
	}
	return strings.TrimRight(lines[keyNode.Line-1], " \t\r")
}

func lastNodeLine(n *yaml.Node) int {
	last := n.Line
	for _, child := range n.Content {
		if line := lastNodeLine(child); line > last {
			last = line
		}
	}
	return last
}

// hasTopLevelKeyLine is the fallback for a document YAML cannot parse: a
// top-level key starts its line, so an indented or commented occurrence is not
// one.
func hasTopLevelKeyLine(data []byte, key string) bool {
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, key+":") {
			return true
		}
	}
	return false
}

// LoadGlobal reads global config from path. Returns defaults if file doesn't exist.
func LoadGlobal(path string) (*GlobalConfig, error) {
	cfg := DefaultGlobalConfig()
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			cfg.SourceYAML = []byte("{}\n")
			return cfg, nil
		}
		return nil, fmt.Errorf("read global config: %w", err)
	}
	return LoadGlobalFromBytes(data)
}

func LoadGlobalFromBytes(data []byte) (*GlobalConfig, error) {
	cfg := DefaultGlobalConfig()
	cfg.SourceYAML = append([]byte(nil), data...)
	var raw globalConfigRaw
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&raw); err != nil {
		return nil, fmt.Errorf("parse global config: %w", err)
	}
	var repoOnly struct {
		AutoFix struct {
			Gates yaml.Node `yaml:"gates"`
		} `yaml:"auto_fix"`
	}
	if err := yaml.Unmarshal(data, &repoOnly); err != nil {
		return nil, fmt.Errorf("parse global config: %w", err)
	}
	if !repoOnly.AutoFix.Gates.IsZero() {
		return nil, fmt.Errorf("auto_fix.gates is repository-only; configure it on the trusted default branch")
	}
	if strings.TrimSpace(raw.CI.Instructions) != "" {
		return nil, fmt.Errorf("ci.instructions is repository-only; configure it on the trusted default branch")
	}
	if len(raw.CI.ReportOnlyChecks) > 0 {
		return nil, fmt.Errorf("ci.report_only_checks is repository-only; configure it on the trusted default branch")
	}
	if raw.Test.InstructionsFile != "" {
		return nil, fmt.Errorf("test.instructions_file is repository-only; configure it on the trusted default branch")
	}
	if len(raw.Test.PathInstructions) > 0 {
		return nil, fmt.Errorf("test.path_instructions is repository-only; configure it on the trusted default branch")
	}
	if err := validatePRAppendix(raw.PR.Appendix); err != nil {
		return nil, fmt.Errorf("parse global config: %w", err)
	}
	if err := validateIntentCheck(&raw.Intent.Check); err != nil {
		return nil, fmt.Errorf("parse global config: %w", err)
	}
	if err := validateGlobalCommitRaw(raw.Commit); err != nil {
		return nil, fmt.Errorf("parse global config: %w", err)
	}
	if err := validateTestRaw(raw.Test); err != nil {
		return nil, fmt.Errorf("parse global config: %w", err)
	}
	if err := validateEvalRaw(raw.Eval); err != nil {
		return nil, fmt.Errorf("parse global config: %w", err)
	}
	if err := validateWorktreeRaw(raw.Worktree); err != nil {
		return nil, fmt.Errorf("parse global config: %w", err)
	}
	daemonCfg, err := resolveDaemonConfig(raw.Daemon)
	if err != nil {
		return nil, fmt.Errorf("parse global config: %w", err)
	}
	cfg.Daemon = daemonCfg
	if err := validateRequiredReviews(raw.CI.RequiredReviews); err != nil {
		return nil, fmt.Errorf("parse global config: %w", err)
	}
	if err := validateRequiredReviewAppID(raw.CI.RequiredReviewAppID); err != nil {
		return nil, fmt.Errorf("parse global config: %w", err)
	}
	if err := validateRequiredReviewBotID(raw.CI.RequiredReviewBotID); err != nil {
		return nil, fmt.Errorf("parse global config: %w", err)
	}
	if err := validateRebaseRaw(raw.Rebase); err != nil {
		return nil, fmt.Errorf("parse global config: %w", err)
	}
	if err := validateCIRaw(raw.CI); err != nil {
		return nil, fmt.Errorf("parse global config: %w", err)
	}
	warnRetiredJev(raw.Jev)

	if len(raw.Agent) > 0 {
		cfg.Agents = copyAgents(raw.Agent)
		cfg.Agent = firstAgent(cfg.Agents)
	}
	if raw.ACPXPath != "" {
		cfg.ACPXPath = raw.ACPXPath
	}
	if raw.ForgejoAXIPath != "" {
		cfg.ForgejoAXIPath = raw.ForgejoAXIPath
	}
	if raw.ACPRegistryOverrides != nil {
		cfg.ACPRegistryOverrides = raw.ACPRegistryOverrides
	}
	if raw.AgentPathOverride != nil {
		cfg.AgentPathOverride = raw.AgentPathOverride
	}
	if raw.AgentArgsOverride != nil {
		if err := validateAgentArgsOverride(raw.AgentArgsOverride); err != nil {
			return nil, err
		}
		cfg.AgentArgsOverride = raw.AgentArgsOverride
	}
	if raw.AgentConfig != nil {
		profiles, providers, err := parseAgentConfig(raw.AgentConfig)
		if err != nil {
			return nil, err
		}
		cfg.AgentConfig = profiles
		cfg.QuotaProviders = providers
	}
	if err := validateReviewAgents(raw.ReviewAgents); err != nil {
		return nil, err
	}
	cfg.ReviewAgents = raw.ReviewAgents
	if raw.WorktreeRoots != nil {
		if err := ValidateWorktreeRoots(raw.WorktreeRoots); err != nil {
			return nil, err
		}
		cfg.WorktreeRoots = raw.WorktreeRoots
	}
	timeoutValue := raw.CITimeout
	if timeoutValue == "" {
		timeoutValue = raw.BabysitTimeout
	}
	if timeoutValue != "" {
		d, err := parseCITimeout(timeoutValue)
		if err != nil {
			return nil, err
		}
		cfg.CITimeout = d
	}
	if raw.StepQuietWarning != "" {
		d, err := time.ParseDuration(raw.StepQuietWarning)
		if err != nil {
			return nil, fmt.Errorf("parse step_quiet_warning %q: %w", raw.StepQuietWarning, err)
		}
		if d > 0 {
			cfg.StepQuietWarning = d
		}
	}
	if raw.AgentCrashRetries < 0 || raw.AgentCrashRetries > 3 {
		return nil, fmt.Errorf("agent_crash_retries must be between 0 and 3")
	}
	cfg.AgentCrashRetries = raw.AgentCrashRetries
	cfg.RerunResume = raw.RerunResume
	if raw.MaxConcurrentRuns < 0 {
		return nil, fmt.Errorf("max_concurrent_runs must be 0 or greater (0 means unlimited)")
	}
	cfg.MaxConcurrentRuns = raw.MaxConcurrentRuns
	configuredTimeout := false
	if raw.AgentTimeout != "" {
		d, err := parsePositiveDuration("agent_timeout", raw.AgentTimeout)
		if err != nil {
			return nil, err
		}
		cfg.AgentTimeout = d
		configuredTimeout = d != DefaultAgentTimeout
	}
	if raw.ReviewAgentTimeout != "" {
		d, err := parsePositiveDuration("review_agent_timeout", raw.ReviewAgentTimeout)
		if err != nil {
			return nil, err
		}
		cfg.ReviewAgentTimeout = d
		configuredTimeout = configuredTimeout || d != DefaultReviewAgentTimeout
	}
	if raw.TestAgentTimeout != "" {
		d, err := parsePositiveDuration("test_agent_timeout", raw.TestAgentTimeout)
		if err != nil {
			return nil, err
		}
		cfg.TestAgentTimeout = d
		configuredTimeout = configuredTimeout || d != DefaultTestAgentTimeout
	}
	if raw.AgentWorkingTimeout != "" {
		d, err := parsePositiveDuration("agent_working_timeout", raw.AgentWorkingTimeout)
		if err != nil {
			return nil, err
		}
		cfg.AgentWorkingTimeout = d
		configuredTimeout = true
	}
	if raw.ReviewAgentWorkingTimeout != "" {
		d, err := parsePositiveDuration("review_agent_working_timeout", raw.ReviewAgentWorkingTimeout)
		if err != nil {
			return nil, err
		}
		cfg.ReviewAgentWorkingTimeout = d
		configuredTimeout = true
	}
	if raw.TestAgentWorkingTimeout != "" {
		d, err := parsePositiveDuration("test_agent_working_timeout", raw.TestAgentWorkingTimeout)
		if err != nil {
			return nil, err
		}
		cfg.TestAgentWorkingTimeout = d
		configuredTimeout = true
	}
	cfg.AgentTimeoutsConfigured = configuredTimeout
	if err := validateWorkingCap("agent_working_timeout", "agent_timeout", cfg.AgentWorkingTimeout, cfg.AgentTimeout); err != nil {
		return nil, err
	}
	if err := validateWorkingCap("review_agent_working_timeout", "review_agent_timeout", cfg.ReviewAgentWorkingTimeout, cfg.ReviewAgentTimeout); err != nil {
		return nil, err
	}
	if err := validateWorkingCap("test_agent_working_timeout", "test_agent_timeout", cfg.TestAgentWorkingTimeout, cfg.TestAgentTimeout); err != nil {
		return nil, err
	}
	if raw.DaemonConnectTimeout != "" {
		d, err := parsePositiveDuration("daemon_connect_timeout", raw.DaemonConnectTimeout)
		if err != nil {
			return nil, err
		}
		cfg.DaemonConnectTimeout = d
	}
	if raw.BranchSyncRemoteTimeout != "" {
		d, err := parsePositiveDuration("branch_sync_remote_timeout", raw.BranchSyncRemoteTimeout)
		if err != nil {
			return nil, err
		}
		cfg.BranchSyncRemoteTimeout = d
	}
	if raw.GateReconcileInterval != "" {
		d, err := parsePositiveDuration("gate_reconcile_interval", raw.GateReconcileInterval)
		if err != nil {
			return nil, err
		}
		cfg.GateReconcileInterval = d
	}
	if raw.GateReconcileTimeout != "" {
		d, err := parsePositiveDuration("gate_reconcile_timeout", raw.GateReconcileTimeout)
		if err != nil {
			return nil, err
		}
		cfg.GateReconcileTimeout = d
	}
	if raw.LogLevel != "" {
		cfg.LogLevel = raw.LogLevel
	}
	cfg.EvidenceDir = strings.TrimSpace(raw.EvidenceDir)
	if raw.SessionReuse != nil {
		cfg.SessionReuse = *raw.SessionReuse
	}
	if err := applyQuotaRoutingOverrides(&cfg.QuotaRouting, raw.QuotaRouting); err != nil {
		return nil, err
	}
	if raw.ForgeProfiles != nil {
		profiles, err := normalizeForgeProfiles(raw.ForgeProfiles)
		if err != nil {
			return nil, err
		}
		cfg.ForgeProfiles = profiles
	}
	plugins, err := normalizeProviderPlugins(raw.ProviderPlugins)
	if err != nil {
		return nil, err
	}
	if err := validateProviderPluginsAgainstForgeProfiles(plugins, cfg.ForgeProfiles); err != nil {
		return nil, err
	}
	cfg.ProviderPlugins = plugins
	if raw.RepositoryOverrides != nil {
		overrides, err := normalizeRepositoryOverrides(raw.RepositoryOverrides)
		if err != nil {
			return nil, err
		}
		cfg.RepositoryOverrides = overrides
	}
	if err := validateOperatorReview(raw.Review, cfg.RepositoryOverrides); err != nil {
		return nil, err
	}
	cfg.Review = raw.Review
	if raw.AutoFix.CI == nil {
		raw.AutoFix.CI = raw.AutoFix.Babysit
	}
	cfg.AutoFix = raw.AutoFix
	cfg.CI = raw.CI
	cfg.Rebase = raw.Rebase
	cfg.Commit = raw.Commit
	cfg.PR = raw.PR
	cfg.Intent = raw.Intent
	cfg.Test = raw.Test
	cfg.Providers = raw.Providers
	applyEvalOverrides(&cfg.Eval, &raw.Eval)
	applyWorktreeOverrides(&cfg.Worktree, &raw.Worktree)

	return cfg, nil
}

func normalizeForgeProfiles(raw ForgeProfiles) (ForgeProfiles, error) {
	profiles := make(ForgeProfiles, len(raw))
	for host, profile := range raw {
		host = strings.ToLower(strings.TrimSpace(host))
		if host == "" {
			return nil, fmt.Errorf("invalid forge_profiles: host must not be empty")
		}
		if _, exists := profiles[host]; exists {
			return nil, fmt.Errorf("invalid forge_profiles: duplicate host %q after case normalization", host)
		}
		hostToken, owner := SplitForgeProfileKey(host)
		if hostToken == "" {
			return nil, fmt.Errorf("invalid forge_profiles.%s: host must not be empty", host)
		}
		if strings.Contains(host, "/") && (owner == "" || strings.ContainsAny(owner, "/ \t")) {
			return nil, fmt.Errorf("invalid forge_profiles.%s: an owner-scoped key must be host/owner with a single owner segment", host)
		}
		ghDir := strings.TrimSpace(profile.GHConfigDir)
		glabDir := strings.TrimSpace(profile.GLabConfigDir)
		profile.GHUser = strings.TrimSpace(profile.GHUser)
		profile.ExpectedLogin = strings.TrimSpace(profile.ExpectedLogin)
		if profile.GHUser != "" {
			if glabDir != "" {
				return nil, fmt.Errorf("invalid forge_profiles.%s: gh_user selects a GitHub account and cannot be combined with glab_config_dir", host)
			}
			if ghDir != "" {
				return nil, fmt.Errorf("invalid forge_profiles.%s: gh_user selects a login in the ambient gh configuration and cannot be combined with gh_config_dir", host)
			}
			if profile.ExpectedLogin != "" {
				return nil, fmt.Errorf("invalid forge_profiles.%s: gh_user already selects the login; remove expected_login", host)
			}
			if !validGitHubLogin(profile.GHUser) {
				return nil, fmt.Errorf("invalid forge_profiles.%s.gh_user: %q is not a GitHub login", host, profile.GHUser)
			}
		} else if (ghDir == "") == (glabDir == "") {
			return nil, fmt.Errorf("invalid forge_profiles.%s: exactly one of gh_config_dir or glab_config_dir is required", host)
		}
		if owner != "" && profile.GHUser == "" {
			return nil, fmt.Errorf("invalid forge_profiles.%s: owner-scoped keys are supported only for gh_user profiles", host)
		}
		profile.GHConfigDir = ghDir
		profile.GLabConfigDir = glabDir
		if ghDir != "" {
			normalized, err := normalizeForgeProfilePath(ghDir)
			if err != nil {
				return nil, fmt.Errorf("invalid forge_profiles.%s.gh_config_dir: %w", host, err)
			}
			profile.GHConfigDir = normalized
		} else if glabDir != "" {
			normalized, err := normalizeForgeProfilePath(glabDir)
			if err != nil {
				return nil, fmt.Errorf("invalid forge_profiles.%s.glab_config_dir: %w", host, err)
			}
			profile.GLabConfigDir = normalized
		}
		profiles[host] = profile
	}
	return profiles, nil
}

// validGitHubLogin accepts the characters GitHub and GitHub Enterprise logins
// use (managed-user logins add "_"). It refuses a leading "-" so the value can
// never read as a flag when it is handed to gh.
func validGitHubLogin(login string) bool {
	if login == "" || strings.HasPrefix(login, "-") {
		return false
	}
	for _, r := range login {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.') {
			return false
		}
	}
	return true
}

func normalizeForgeProfilePath(value string) (string, error) {
	if strings.HasPrefix(value, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("resolve home directory: %w", err)
		}
		if home == "" {
			return "", fmt.Errorf("resolve home directory: empty path")
		}
		return filepath.Clean(filepath.Join(home, filepath.FromSlash(strings.TrimPrefix(value, "~/")))), nil
	}
	if !filepath.IsAbs(value) {
		return "", fmt.Errorf("path must be absolute or start with ~/")
	}
	return filepath.Clean(value), nil
}

// parseCITimeout interprets the ci_timeout config value. The keyword
// "unlimited" (also "none"/"off"/"never"), or any non-positive duration,
// resolves to CITimeoutUnlimited so the monitor never self-terminates;
// otherwise the value is parsed as a Go duration.
func parseCITimeout(value string) (time.Duration, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "unlimited", "none", "off", "never":
		return CITimeoutUnlimited, nil
	}
	d, err := time.ParseDuration(value)
	if err != nil {
		return 0, fmt.Errorf("parse ci_timeout %q: %w", value, err)
	}
	if d <= 0 {
		return CITimeoutUnlimited, nil
	}
	return d, nil
}

func parsePositiveDuration(name, value string) (time.Duration, error) {
	d, err := time.ParseDuration(value)
	if err != nil {
		return 0, fmt.Errorf("parse %s %q: %w", name, value, err)
	}
	if d <= 0 {
		return 0, fmt.Errorf("parse %s %q: duration must be positive", name, value)
	}
	return d, nil
}

// validateWorkingCap rejects a still-working cap shorter than its silent budget.
// An unset cap (zero) is the opt-out: the turn stops at the silent budget.
func validateWorkingCap(capName, silentName string, cap, silent time.Duration) error {
	if cap <= 0 || cap >= silent {
		return nil
	}
	return fmt.Errorf("%s (%s) must be at least %s (%s)", capName, cap, silentName, silent)
}

// LoadRepo reads per-repo config from dir/.no-mistakes.yaml.
// Returns zero-value config if file doesn't exist.
func LoadRepo(dir string) (*RepoConfig, error) {
	cfg := &RepoConfig{}

	path := filepath.Join(dir, ".no-mistakes.yaml")
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return cfg, nil
		}
		return nil, fmt.Errorf("read repo config: %w", err)
	}

	return parseRepoConfig(data)
}

// LoadRepoFromBytes parses per-repo config from raw YAML bytes. It is the
// trusted-config entry point: callers that read .no-mistakes.yaml from a
// specific git ref (e.g. the default branch) use this to avoid honoring a
// contributor's checked-out copy.
func LoadRepoFromBytes(data []byte) (*RepoConfig, error) {
	return parseRepoConfig(data)
}

func parseRepoConfig(data []byte) (*RepoConfig, error) {
	// quota_routing is global-only: it decides which of this machine's
	// credential-bearing agents a run spends, so a pushed branch must never
	// be able to set it. Repo parsing is otherwise lenient about unknown
	// keys, so the key is probed by name and refused here - the same shape
	// LoadGlobalFromBytes uses to refuse the repository-only auto_fix.gates.
	var globalOnly struct {
		QuotaRouting yaml.Node `yaml:"quota_routing"`
		EvidenceDir  yaml.Node `yaml:"evidence_dir"`
		Test         struct {
			AgentEnv yaml.Node `yaml:"agent_env"`
		} `yaml:"test"`
	}
	if err := yaml.Unmarshal(data, &globalOnly); err != nil {
		return nil, fmt.Errorf("parse repo config: %w", err)
	}
	if !globalOnly.QuotaRouting.IsZero() {
		return nil, fmt.Errorf("quota_routing is global-only; configure it in ~/.no-mistakes/config.yaml on this machine")
	}
	if !globalOnly.EvidenceDir.IsZero() {
		return nil, fmt.Errorf("evidence_dir is global-only; configure it in ~/.no-mistakes/config.yaml on this machine")
	}
	if !globalOnly.Test.AgentEnv.IsZero() {
		return nil, fmt.Errorf("test.agent_env is global-only; configure it in ~/.no-mistakes/config.yaml on this machine")
	}
	cfg := &RepoConfig{}
	if err := yaml.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("parse repo config: %w", err)
	}
	unknownTest, err := unknownTestKeys(data)
	if err != nil {
		return nil, fmt.Errorf("parse repo config: %w", err)
	}
	cfg.UnknownTestKeys = unknownTest
	if err := validateCommitRaw(cfg.Commit); err != nil {
		return nil, fmt.Errorf("parse repo config: %w", err)
	}
	if err := validateReviewRaw(cfg.Review); err != nil {
		return nil, fmt.Errorf("parse repo config: %w", err)
	}
	for i, pattern := range cfg.ProtectedPaths {
		pattern = strings.TrimSpace(pattern)
		if pattern == "" {
			return nil, fmt.Errorf("protected_paths[%d] must not be empty", i)
		}
		if err := validatePathInstructionGlob(pattern); err != nil {
			return nil, fmt.Errorf("protected_paths[%d] %q is not a valid glob: %w", i, pattern, err)
		}
		cfg.ProtectedPaths[i] = pattern
	}
	if err := validateTestRaw(cfg.Test); err != nil {
		return nil, fmt.Errorf("parse repo config: %w", err)
	}
	if err := validateTestGuidance(cfg.Test); err != nil {
		return nil, fmt.Errorf("parse repo config: %w", err)
	}
	if err := validateIntentCheck(&cfg.Intent.Check); err != nil {
		return nil, fmt.Errorf("parse repo config: %w", err)
	}
	if err := validateGates(cfg.Gates); err != nil {
		return nil, fmt.Errorf("parse repo config: %w", err)
	}
	if err := validateGateFixLimits(cfg.AutoFix.Gates, cfg.Gates); err != nil {
		return nil, fmt.Errorf("parse repo config: %w", err)
	}
	if err := validateRequiredReviews(cfg.CI.RequiredReviews); err != nil {
		return nil, fmt.Errorf("parse repo config: %w", err)
	}
	if err := validateRequiredReviewAppID(cfg.CI.RequiredReviewAppID); err != nil {
		return nil, fmt.Errorf("parse repo config: %w", err)
	}
	if err := validateRequiredReviewBotID(cfg.CI.RequiredReviewBotID); err != nil {
		return nil, fmt.Errorf("parse repo config: %w", err)
	}
	if err := validateRebaseRaw(cfg.Rebase); err != nil {
		return nil, fmt.Errorf("parse repo config: %w", err)
	}
	if err := validateCIRaw(cfg.CI); err != nil {
		return nil, fmt.Errorf("parse repo config: %w", err)
	}
	cfg.PR.BaseBranch = strings.TrimSpace(cfg.PR.BaseBranch)
	if err := validatePRRaw(cfg.PR); err != nil {
		return nil, fmt.Errorf("parse repo config: %w", err)
	}
	if cfg.AutoFix.CI == nil {
		cfg.AutoFix.CI = cfg.AutoFix.Babysit
	}

	return cfg, nil
}

// validatePRRaw fails the config closed on a pr.base_branch value Git would
// reject as a branch name, the same convention validateTestRaw already
// applies to test.evidence.branch. An empty value is valid: it means "fall
// back to the repository's forge default branch" and is intentionally not
// normalized to any particular name here.
func validatePRRaw(pr PRRaw) error {
	if pr.BaseBranch != "" {
		if _, err := evidence.NormalizeBranch(pr.BaseBranch); err != nil {
			return fmt.Errorf("pr.base_branch: %w", err)
		}
	}
	if err := ValidatePRTemplatePath(pr.Template); err != nil {
		return err
	}
	if pr.TitleFormat != nil {
		if err := validatePRTitleFormat(*pr.TitleFormat); err != nil {
			return err
		}
	}
	if err := validatePRAppendix(pr.Appendix); err != nil {
		return err
	}
	if err := validatePRIntent(pr.Intent); err != nil {
		return err
	}
	if err := validatePRTitleCheck(pr.TitleCheck, pr.TitleCheckAttempts); err != nil {
		return err
	}
	return nil
}

func validatePRIntent(intent PRIntentRaw) error {
	format := strings.ToLower(strings.TrimSpace(intent.Format))
	if format != "" && format != "raw" && format != "brief" {
		return fmt.Errorf("pr.intent.format must be raw or brief")
	}
	seen := make(map[string]bool, len(intent.Sections))
	for i, section := range intent.Sections {
		section = strings.ToLower(strings.TrimSpace(section))
		switch section {
		case "why", "scope", "out_of_scope":
		default:
			return fmt.Errorf("pr.intent.sections[%d] must be why, scope, or out_of_scope", i)
		}
		if seen[section] {
			return fmt.Errorf("pr.intent.sections[%d] duplicates %q", i, section)
		}
		seen[section] = true
	}
	return nil
}

// validateReviewRaw fails the config closed on a review.path_instructions list
// the review step could not honor deterministically: a missing path or
// instructions value, a glob the matcher cannot compile, or a list that would
// overrun the review prompt budget. Rejecting the config aborts the run before
// an agent starts, which is preferable to silently dropping guidance the
// maintainer expects the reviewer to apply.
//
// This deliberately also runs on the PUSHED copy, even though EffectiveRepoConfig
// discards a pushed review block: the trusted-copy read
// (assertGateTrustedConfigReadable in internal/daemon) aborts EVERY run whose
// default-branch .no-mistakes.yaml fails these checks, so a branch carrying an
// invalid block has to fail here, before it merges, rather than brick the
// repository's pipeline afterwards. Do not scope this to the trusted copy.
func validateReviewRaw(review ReviewRaw) error {
	if review.MaxFixRounds < 0 {
		return fmt.Errorf("review.max_fix_rounds must be non-negative (0 means unlimited)")
	}
	if review.AgentTimeout != "" {
		if _, err := parsePositiveDuration("review.agent_timeout", review.AgentTimeout); err != nil {
			return err
		}
	}
	if err := validatePathInstructionEntries(review.PathInstructions); err != nil {
		return err
	}
	return validatePathInstructionsBudget([]PathInstructionSource{{Heading: ReviewPathInstructionsHeading, Entries: review.PathInstructions}})
}

// trustedReviewAgentTimeout returns the repository's review.agent_timeout, or 0
// when it is unset. LoadRepoFromBytes already rejected an unparsable or
// non-positive value, so a hand-built RepoConfig carrying one is treated as
// unset: the global budget then stands, which can never loosen the policy.
func trustedReviewAgentTimeout(review ReviewRaw) time.Duration {
	if review.AgentTimeout == "" {
		return 0
	}
	d, err := parsePositiveDuration("review.agent_timeout", review.AgentTimeout)
	if err != nil {
		return 0
	}
	return d
}

func validatePathInstructionEntries(entries []PathInstruction) error {
	if len(entries) > MaxReviewPathInstructions {
		return fmt.Errorf("review.path_instructions has %d entries, at most %d are allowed", len(entries), MaxReviewPathInstructions)
	}
	for i, entry := range entries {
		path := strings.TrimSpace(entry.Path)
		if path == "" {
			return fmt.Errorf("review.path_instructions[%d].path must not be empty", i)
		}
		if strings.TrimSpace(entry.Instructions) == "" {
			return fmt.Errorf("review.path_instructions[%d].instructions must not be empty (path %q)", i, path)
		}
		if RenderedInstructions(entry.Instructions) == "" {
			return fmt.Errorf("review.path_instructions[%d].instructions for path %q is left empty once merge-conflict markers are removed; write the rule without <<<<<<<, =======, or >>>>>>>", i, path)
		}
		if err := validatePathInstructionGlob(path); err != nil {
			return fmt.Errorf("review.path_instructions[%d].path %q is not a valid glob: %w", i, path, err)
		}
	}
	return nil
}

// validateOperatorReview checks the operator's global review block on its own
// and together with every repository_overrides review block, so a global
// config that could never fit the prompt fails when it loads rather than at
// the first matching run.
func validateOperatorReview(global OperatorReviewRaw, overrides RepositoryOverrides) error {
	if err := validatePathInstructionEntries(global.PathInstructions); err != nil {
		return err
	}
	globalSource := PathInstructionSource{Label: "machine-local global", Heading: ReviewGlobalPathInstructionsHeading, Entries: global.PathInstructions}
	if err := validatePathInstructionsBudget([]PathInstructionSource{globalSource}); err != nil {
		return err
	}
	for key, override := range overrides {
		if err := validatePathInstructionEntries(override.Review.PathInstructions); err != nil {
			return fmt.Errorf("invalid repository_overrides.%s: %w", key, err)
		}
		sources := Review{
			GlobalPathInstructions:     global.PathInstructions,
			RepositoryPathInstructions: override.Review.PathInstructions,
		}.PathInstructionSources()
		if err := validatePathInstructionsBudget(sources); err != nil {
			return fmt.Errorf("invalid repository_overrides.%s: %w", key, err)
		}
	}
	return nil
}

// validatePathInstructionGlob mirrors how ignore_patterns are matched: a
// trailing "/**" is a literal subtree prefix rather than a glob, and everything
// else goes through path.Match, so only patterns Match can compile are accepted.
// It must stay path.Match rather than filepath.Match for the same reason the
// matcher does (matchIgnorePattern in internal/pipeline/steps): filepath.Match
// is separator-dependent, so on Windows the validator would accept patterns the
// matcher rejects and read a "\" as a path separator instead of an escape.
func validatePathInstructionGlob(pattern string) error {
	if prefix, ok := strings.CutSuffix(pattern, "/**"); ok {
		if prefix == "" {
			return errors.New("subtree pattern needs a directory before /**")
		}
		return nil
	}
	if _, err := path.Match(pattern, "a"); err != nil {
		return err
	}
	return nil
}

// EffectiveRepoConfig returns the repo config that should drive the pipeline
// given a pushed-branch copy and the trusted default-branch copy.
//
// The code-executing selection fields - Commands (run on the daemon host)
// and Agent/Agents (select which processes launch with the
// maintainer's credentials, including fallback lists and acp: targets) - are
// taken only from the trusted copy when it is present, so a contributor's
// pushed branch cannot inject shell or pick an agent. Document (the
// documentation placement policy injected into the document gate prompt) is
// trusted-only for the same reason: a pushed branch must not weaken the
// documentation rules that gate itself. Review (the path-scoped guidance
// injected into the review gate prompt) is trusted-only for the same reason: a
// pushed branch must not steer the reviewer that gates it. Gates (extra
// repository-declared shell checks) and AutoFix.Gates are trusted-only for the
// same reason.
// DisableProjectSettings
// is also trusted-only so a pushed branch cannot enable or defeat the gate-agent
// project-instruction boundary. NoCI is trusted-only so a pushed branch cannot
// self-declare no-CI and bypass its own checks, and CI (the transient-rerun
// budget) is trusted-only because every rerun it authorizes is another
// provider-side workflow run billed to the repository. These gate-control
// fields ignore allowRepoCommands, as do pr.template, pr.publish_intent,
// pr.appendix, pr.intent, and intent.check.
// PR.BaseBranch is the explicit exception: the
// allowRepoCommands opt-in also permits a pushed PR target because it controls
// where a maintainer-authorized PR lands, not code execution.
// When allowRepoCommands is
// true the maintainer has explicitly opted in (via allow_repo_commands on the
// TRUSTED default-branch copy) to honoring the pushed branch's commands and
// agent selection.
// When there is no trusted copy and the maintainer has not opted in, both
// fields are forced empty (Agent "" and nil Agents inherit the global agent;
// Commands{} yields built-in defaults) rather than falling back to the pushed
// branch - this blocks the supply-chain vector for repos that ship
// .no-mistakes.yaml only on feature branches.
//
// Non-executing fields (ignore patterns, core-step auto-fix, commit, most
// intent and test settings, PR title format, and providers) are always taken
// from the pushed copy, matching prior behavior, since they cannot run
// arbitrary shell, select a process, or spend the maintainer's CI minutes.
// intent.check and pr.intent are exceptions: they control admission and public
// rendering, so they come only from the trusted default-branch copy.
// The exceptions inside test are prepare, which eagerly runs setup before an
// agent-only Test, base_attribution, which re-runs a failing commands.test on
// the base commit, evidence.branch, which names a git ref the daemon pushes
// to, instructions, instructions_file, and path_instructions, which steer the
// gate that validates the pushed branch, and allow_approve_over_failure, which
// waives the required check for an approved-over-failure commands.test. All
// of them are trusted-only.
func EffectiveRepoConfig(pushed, trusted *RepoConfig, allowRepoCommands bool) *RepoConfig {
	if pushed == nil {
		pushed = &RepoConfig{}
	}
	effective := *pushed
	effective.TrustedIgnorePatterns = nil
	effective.UnknownTestKeys = labeledUnknownTestKeys(pushed, trusted)
	if trusted != nil {
		effective.TrustedIgnorePatterns = append([]string(nil), trusted.IgnorePatterns...)
		effective.Document = trusted.Document
		effective.ProtectedPaths = append([]string(nil), trusted.ProtectedPaths...)
		// review.path_instructions steers the gate agent that reviews the pushed
		// branch, so it is trusted-only exactly like document.instructions and
		// regardless of allow_repo_commands: a contributor must not be able to
		// inject rules into their own review, and enabling the commands opt-in
		// must not silently drop the maintainer's review rules when the pushed
		// branch happens to carry no review block. review.conversation rides
		// the same whole-block assignment and needs it at least as much: an
		// open question parks the gate for a human, so a pushed branch must
		// not be able to make its own review wait on an answer, or to decline
		// the conversation a maintainer asked for.
		effective.Review = trusted.Review
		// gates define what validating the pushed branch means - they execute
		// shell on the daemon host - so they are
		// trusted-only for exactly the reason review.path_instructions is, and
		// likewise regardless of allow_repo_commands: that opt-in covers a
		// branch re-running its own suite, never a branch authoring the extra
		// check that clears it.
		effective.Gates = copyGates(trusted.Gates)
		effective.AutoFix.Gates = maps.Clone(trusted.AutoFix.Gates)
		// disable_project_settings is a security boundary: honor it ONLY from the
		// trusted default-branch copy so a pushed branch cannot turn the opt-out
		// off (and re-enable its own AGENTS.md) or on. A nil trusted copy here
		// means the trusted config was legitimately absent (the daemon aborts
		// separately when it could not be READ at all), so falsy is correct.
		effective.DisableProjectSettings = trusted.DisableProjectSettings
		// no_ci is a readiness boundary: honor it ONLY from the trusted
		// default-branch copy so a pushed branch cannot self-declare no-CI and
		// bypass checks that the default branch still expects.
		effective.NoCI = trusted.NoCI
		// The whole ci block is trusted-only. ci.rerun_transient spends the
		// maintainer's resources rather than the contributor's: every rerun is
		// another provider-side workflow run billed to the repository, so a
		// pushed branch must not be able to raise its own rerun budget to the
		// cap. ci.revalidate_repairs is a validation boundary in the same
		// sense: it decides whether a CI repair commit must re-pass Review
		// before it is published, so a pushed branch must not be able to turn
		// the maintainer's revalidation requirement off for its own repairs.
		// ci.review_bot_comments decides whether a green review-bot check
		// can still block checks-passed, so a pushed branch must not be able
		// to silence the bot's unresolved comments on itself.
		// ci.carry_review_on_replay decides whether a rebased head may skip
		// Review, so a pushed branch must not be able to opt its own rebases
		// out of the maintainer's review.
		effective.CI = trusted.CI
		// rebase.strategy and rebase.signoff are gate-control settings. They
		// decide the integration shape and whether the operator signs the
		// resulting merge commit. A pushed branch must not control either
		// setting, in either direction, regardless of allow_repo_commands.
		effective.Rebase = trusted.Rebase
		effective.Push = copyPush(trusted.Push)
		// test.evidence.branch names the git ref evidence commits are pushed
		// to with the maintainer's credentials. It is trusted-only so a pushed
		// branch cannot aim them at another branch of the repository; the rest
		// of test.evidence (store_in_repo, attach_media, dir, commit_message) stays
		// pushed-readable because it only picks how artifacts are published.
		// The publisher independently refuses any branch without its marker
		// file, and the upload client refuses Actions/App installation tokens,
		// so this is defense in depth.
		effective.Test.Evidence.Branch = trusted.Test.Evidence.Branch
		// test.instructions is the runbook injected into the test gate's own
		// prompt, so it is trusted-only for exactly the reasons
		// document.instructions and review.path_instructions are: a contributor
		// must not be able to rewrite or weaken the guidance that steers the
		// gate validating their own branch.
		effective.Test.Instructions = trusted.Test.Instructions
		// test.instructions_file and test.path_instructions are more of the
		// same runbook, so they are trusted-only for the same reason. The
		// files they name are read from the pinned trusted commit too.
		effective.Test.InstructionsFile = trusted.Test.InstructionsFile
		effective.Test.PathInstructions = copyTestPathInstructions(trusted.Test.PathInstructions)
		// The eager setup trigger is trusted-only even when executable command
		// values may come from the pushed branch.
		effective.Test.Prepare = trusted.Test.Prepare
		// Base attribution spends a second suite run and executes commands on
		// another checkout, so it is trusted-only like the prepare trigger.
		effective.Test.BaseAttribution = trusted.Test.BaseAttribution
		// test.allow_approve_over_failure opts the required check into
		// accepting a Test step approved over a failing commands.test. It is
		// trusted-only for the same reason no_ci is: a pushed branch must not
		// waive the gate that certifies it.
		effective.Test.AllowApproveOverFailure = trusted.Test.AllowApproveOverFailure
		// pr.base_branch controls where the contributor's PR lands, so it is
		// trusted-only unless the repository explicitly opts into pushed
		// settings alongside commands and agent selection. TitleFormat is a
		// non-executing convention and remains sourced from the pushed copy.
		// pr.template, pr.publish_intent, and pr.appendix control public
		// narrative policy, so they remain trusted-only regardless of the
		// commands opt-in.
		if !allowRepoCommands {
			effective.PR.BaseBranch = trusted.PR.BaseBranch
		}
		effective.PR.Template = trusted.PR.Template
		effective.PR.PublishIntent = trusted.PR.PublishIntent
		effective.PR.Appendix = trusted.PR.Appendix
		effective.PR.Intent = trusted.PR.Intent
		// pr.title_check executes, and pr.title_check_attempts spends agent
		// turns on redrafts; the branch whose title is checked must not be
		// able to change, disable, or widen either, so both stay trusted-only
		// regardless of the commands opt-in.
		effective.PR.TitleCheck = trusted.PR.TitleCheck
		effective.PR.TitleCheckAttempts = trusted.PR.TitleCheckAttempts
		effective.Intent.Check = trusted.Intent.Check
	} else {
		effective.Document = DocumentRaw{}
		effective.ProtectedPaths = nil
		effective.Review = ReviewRaw{}
		effective.Gates = nil
		effective.AutoFix.Gates = nil
		effective.DisableProjectSettings = false
		effective.NoCI = false
		effective.CI = CIRaw{}
		effective.Rebase = RebaseRaw{}
		effective.Push = Push{}
		effective.Test.Evidence.Branch = nil
		effective.Test.Instructions = ""
		effective.Test.InstructionsFile = ""
		effective.Test.PathInstructions = nil
		effective.Test.Prepare = false
		effective.Test.BaseAttribution = false
		effective.Test.AllowApproveOverFailure = ""
		if !allowRepoCommands {
			effective.PR.BaseBranch = ""
		}
		effective.PR.Template = ""
		effective.PR.PublishIntent = nil
		effective.PR.Appendix = ""
		effective.PR.Intent = PRIntentRaw{}
		effective.PR.TitleCheck = ""
		effective.PR.TitleCheckAttempts = nil
		effective.Intent.Check = IntentCheckRaw{}
	}
	if allowRepoCommands {
		return &effective
	}
	if trusted != nil {
		effective.Commands = trusted.Commands
		effective.Agent = trusted.Agent
		effective.Agents = copyAgents(trusted.Agents)
	} else {
		effective.Commands = Commands{}
		effective.Agent = ""
		effective.Agents = nil
	}
	return &effective
}

// ParseLogLevel converts a log level string to slog.Level.
// Accepted values: "debug", "info", "warn", "error". Defaults to slog.LevelInfo.
func ParseLogLevel(level string) slog.Level {
	switch level {
	case "debug":
		return slog.LevelDebug
	case "info":
		return slog.LevelInfo
	case "warn":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}

// intentDefaults returns the default user-intent extraction settings.
// Default-on with a moderate file-overlap threshold and a 3-day slack window
// to handle "agent generated change Monday, user pushed Wednesday" cases.
func intentDefaults() Intent {
	return Intent{
		Enabled:         true,
		Threshold:       0.2,
		SlackDays:       3,
		DisabledReaders: map[string]bool{},
		Check:           IntentCheck{Mode: IntentCheckOff},
	}
}

// applyIntentOverrides applies non-nil raw values onto resolved defaults.
func applyIntentOverrides(dst *Intent, src *IntentRaw) {
	if src.Enabled != nil {
		dst.Enabled = *src.Enabled
	}
	if src.Threshold != nil {
		dst.Threshold = *src.Threshold
	}
	if src.SlackDays != nil {
		dst.SlackDays = *src.SlackDays
	}
	if len(src.DisabledReaders) > 0 {
		if dst.DisabledReaders == nil {
			dst.DisabledReaders = map[string]bool{}
		}
		for _, name := range src.DisabledReaders {
			dst.DisabledReaders[strings.ToLower(strings.TrimSpace(name))] = true
		}
	}
}

// testDefaults returns the default test-step settings. Orphan-branch evidence
// publication is opt-in (off by default). GitHub image/video attachments at PR
// render time are on by default so remote reviewers can open screenshots
// without that branch.
func testDefaults() Test {
	return Test{
		Evidence: Evidence{
			StoreInRepo: false,
			Compact:     true,
			AttachMedia: true,
			Dir:         ".no-mistakes/evidence",
			Branch:      evidence.DefaultBranch,
			LocalRoot:   "",
			Retention:   DefaultEvidenceRetention,
			MaxRuns:     DefaultEvidenceMaxRuns,
		},
	}
}

// applyTestOverrides applies non-nil raw values onto resolved defaults.
// The branch name is validated at config parse time (validateTestRaw), so an
// unusable value never reaches here.
//
// It deliberately covers only the repository-relevant half of test.evidence.
// The local-storage half is applied separately by applyEvidenceStorageOverrides
// so a repository config can never reach it (see EvidenceRaw.LocalRoot).
func applyTestOverrides(dst *Test, src *TestRaw) {
	if src.Evidence.Compact != nil {
		dst.Evidence.Compact = *src.Evidence.Compact
	}
	if src.Evidence.StoreInRepo != nil {
		dst.Evidence.StoreInRepo = *src.Evidence.StoreInRepo
	}
	if src.Evidence.AttachMedia != nil {
		dst.Evidence.AttachMedia = *src.Evidence.AttachMedia
		dst.Evidence.GitLabAttachMedia = *src.Evidence.AttachMedia
	}
	if src.Evidence.Dir != nil && strings.TrimSpace(*src.Evidence.Dir) != "" {
		dst.Evidence.Dir = strings.TrimSpace(*src.Evidence.Dir)
	}
	if src.Evidence.Branch != nil && strings.TrimSpace(*src.Evidence.Branch) != "" {
		if branch, err := evidence.NormalizeBranch(*src.Evidence.Branch); err == nil {
			dst.Evidence.Branch = branch
		}
	}
	if src.Evidence.CommitMessage != nil {
		dst.Evidence.CommitMessage = *src.Evidence.CommitMessage
	}
}

// applyEvidenceStorageOverrides applies the global-only half of test.evidence:
// local storage, plus the operator's say over what leaves this machine. Merge
// calls it with the GlobalConfig copy and nothing else, so neither a pushed nor
// a trusted repository config can move the daemon's evidence directory, change
// its retention budget, or lift a publication opt-out. Values are validated at
// config parse time (validateTestRaw), so an unusable value never reaches here.
func applyEvidenceStorageOverrides(dst *Evidence, src *EvidenceRaw) {
	if src.LocalRoot != nil && strings.TrimSpace(*src.LocalRoot) != "" {
		dst.LocalRoot = strings.TrimSpace(*src.LocalRoot)
	}
	if src.Retention != nil {
		if d, err := parseEvidenceRetention(*src.Retention); err == nil {
			dst.Retention = d
		}
	}
	if src.MaxRuns != nil && *src.MaxRuns >= 0 {
		dst.MaxRuns = *src.MaxRuns
	}
	if src.LinkBaseURL != nil {
		if base, err := normalizeEvidenceLinkBaseURL(*src.LinkBaseURL); err == nil {
			dst.LinkBaseURL = base
		}
	}
	if src.Publish != nil && !*src.Publish {
		dst.PublishDisabled = true
	}
}

// parseEvidenceRetention interprets test.evidence.retention. The keyword
// "unlimited" (also "none"/"off"/"never"), or any non-positive duration,
// disables age-based reaping and resolves to 0, which keeps every run's
// evidence until the max_runs ceiling removes it.
func parseEvidenceRetention(value string) (time.Duration, error) {
	trimmed := strings.ToLower(strings.TrimSpace(value))
	switch trimmed {
	case "":
		return DefaultEvidenceRetention, nil
	case "unlimited", "none", "off", "never":
		return 0, nil
	}
	d, err := time.ParseDuration(trimmed)
	if err != nil {
		return 0, fmt.Errorf("test.evidence.retention: parse %q: %w", value, err)
	}
	if d <= 0 {
		return 0, nil
	}
	return d, nil
}

// worktreeDefaults returns the default run-worktree retention settings.
func worktreeDefaults() Worktree {
	return Worktree{Retention: DefaultWorktreeRetention, MaxRuns: DefaultWorktreeMaxRuns}
}

// applyQuotaRoutingOverrides applies the quota_routing block over the built-in
// defaults. The knob vocabulary mirrors the other global-only durations:
// unset keeps the default, and a set value must parse positive.
func applyQuotaRoutingOverrides(dst *QuotaRouting, raw QuotaRoutingRaw) error {
	if raw.Enabled != nil {
		dst.Enabled = *raw.Enabled
	}
	if raw.ExpectedRunLength != "" {
		d, err := parsePositiveDuration("quota_routing.expected_run_length", raw.ExpectedRunLength)
		if err != nil {
			return err
		}
		dst.ExpectedRunLength = d
	}
	if raw.ReadTimeout != "" {
		d, err := parsePositiveDuration("quota_routing.read_timeout", raw.ReadTimeout)
		if err != nil {
			return err
		}
		dst.ReadTimeout = d
	}
	if path := strings.TrimSpace(raw.QuotaAXIPath); path != "" {
		dst.QuotaAXIPath = path
	} else if raw.QuotaAXIPath != "" {
		return fmt.Errorf("quota_routing.quota_axi_path must not be blank")
	}
	return nil
}

// applyWorktreeOverrides applies non-nil raw values onto resolved defaults.
// The retention value is validated at config parse time (validateWorktreeRaw).
func applyWorktreeOverrides(dst *Worktree, src *WorktreeRaw) {
	if src.Retention != nil {
		if d, err := parseWorktreeRetention(*src.Retention); err == nil {
			dst.Retention = d
		}
	}
	if src.MaxRuns != nil && *src.MaxRuns >= 0 {
		dst.MaxRuns = *src.MaxRuns
	}
	if src.AwaitingAgentTTL != nil {
		if d, err := parseAwaitingAgentTTL(*src.AwaitingAgentTTL); err == nil {
			dst.AwaitingAgentTTL = d
		}
	}
}

// parseAwaitingAgentTTL interprets worktree.awaiting_agent_ttl. Empty, the
// keywords "off"/"none"/"never"/"unlimited", or a non-positive duration
// resolve to 0, which leaves parked runs waiting indefinitely (today's
// behavior).
func parseAwaitingAgentTTL(value string) (time.Duration, error) {
	trimmed := strings.ToLower(strings.TrimSpace(value))
	switch trimmed {
	case "", "unlimited", "none", "off", "never":
		return 0, nil
	}
	d, err := time.ParseDuration(trimmed)
	if err != nil {
		return 0, fmt.Errorf("worktree.awaiting_agent_ttl: parse %q: %w", value, err)
	}
	return max(d, 0), nil
}

// parseWorktreeRetention interprets worktree.retention with the same keyword
// set as test.evidence.retention (see parseEvidenceRetention): "unlimited"
// (also "none"/"off"/"never"), or any non-positive duration, disables
// age-based reaping and resolves to 0, which keeps every leftover worktree
// until the max_runs ceiling removes it.
func parseWorktreeRetention(value string) (time.Duration, error) {
	trimmed := strings.ToLower(strings.TrimSpace(value))
	switch trimmed {
	case "":
		return DefaultWorktreeRetention, nil
	case "unlimited", "none", "off", "never":
		return 0, nil
	}
	d, err := time.ParseDuration(trimmed)
	if err != nil {
		return 0, fmt.Errorf("worktree.retention: parse %q: %w", value, err)
	}
	if d <= 0 {
		return 0, nil
	}
	return d, nil
}

// validateWorktreeRaw fails the config closed on an unparseable
// worktree.retention or a negative worktree.max_runs, matching
// validateTestRaw/validateEvalRaw: surfacing the typo here beats a daemon
// that silently falls back to the default budget.
func validateWorktreeRaw(raw WorktreeRaw) error {
	if raw.Retention != nil {
		if _, err := parseWorktreeRetention(*raw.Retention); err != nil {
			return err
		}
	}
	if raw.MaxRuns != nil && *raw.MaxRuns < 0 {
		return fmt.Errorf("worktree.max_runs must be 0 (keep every leftover) or greater, got %d", *raw.MaxRuns)
	}
	if raw.AwaitingAgentTTL != nil {
		if _, err := parseAwaitingAgentTTL(*raw.AwaitingAgentTTL); err != nil {
			return err
		}
	}
	return nil
}

// evalDefaults returns the default local evaluation-corpus settings. Both
// halves are on by default: provenance is unrecoverable if it was not recorded
// at review time, and a corpus nobody has to remember to collect is the only
// kind that exists when a comparison is finally needed. The default cap keeps
// the corpus a rolling window rather than an unbounded archive.
func evalDefaults() Eval {
	return Eval{CaptureProvenance: true, AutoCapture: true, MaxCases: DefaultEvalMaxCases, DiversifiedSize: DefaultEvalDiversifiedSize}
}

// applyEvalOverrides applies non-nil raw values onto resolved defaults. The
// max_cases value is validated at config parse time (validateEvalRaw).
func applyEvalOverrides(dst *Eval, src *EvalRaw) {
	if src.CaptureProvenance != nil {
		dst.CaptureProvenance = *src.CaptureProvenance
	}
	if src.AutoCapture != nil {
		dst.AutoCapture = *src.AutoCapture
	}
	if src.MaxCases != nil && *src.MaxCases >= 0 {
		dst.MaxCases = *src.MaxCases
	}
	if src.DiversifiedSize != nil && *src.DiversifiedSize >= 0 {
		dst.DiversifiedSize = *src.DiversifiedSize
	}
}

// validateEvalRaw fails the config closed on a negative eval.max_cases. A
// negative cap has no defensible meaning here - it is neither "keep everything"
// (0) nor a bound - so surfacing the typo beats guessing which one was meant.
func validateEvalRaw(raw EvalRaw) error {
	if raw.MaxCases != nil && *raw.MaxCases < 0 {
		return fmt.Errorf("eval.max_cases must be 0 (keep every case) or greater, got %d", *raw.MaxCases)
	}
	if raw.DiversifiedSize != nil && *raw.DiversifiedSize < 0 {
		return fmt.Errorf("eval.diversified_size must be 0 (one gold case per stratum) or greater, got %d", *raw.DiversifiedSize)
	}
	return nil
}

// validateTestRaw fails the config closed on a test.evidence.branch value Git
// would reject as a branch name. Rejecting the config surfaces the typo where
// the user can fix it, rather than letting a run reach the push and fail there.
//
// Like validateReviewRaw this deliberately also runs on the PUSHED copy even
// though EffectiveRepoConfig only honors the trusted branch name: a branch
// carrying an invalid value has to fail before it merges.
func validateTestRaw(test TestRaw) error {
	if test.Evidence.Branch != nil {
		if _, err := evidence.NormalizeBranch(*test.Evidence.Branch); err != nil {
			return fmt.Errorf("test.evidence.branch: %w", err)
		}
	}
	if test.Evidence.CommitMessage != nil {
		if _, err := renderEvidenceMessage(*test.Evidence.CommitMessage, "branch", "run"); err != nil {
			return err
		}
	}
	// local_root must be absolute. The daemon's working directory is a bare
	// gate repository, so a relative path would resolve somewhere the operator
	// never named - and evidence would silently scatter instead of landing
	// where they asked. Surface the mistake in the config rather than at run
	// time. Like branch, this also validates the PUSHED copy even though the
	// value is honored only from the global config: a branch carrying an
	// invalid value has to fail before it merges.
	if test.Evidence.LocalRoot != nil {
		root := strings.TrimSpace(*test.Evidence.LocalRoot)
		if root != "" && !filepath.IsAbs(root) {
			return fmt.Errorf("test.evidence.local_root must be an absolute path, got %q", root)
		}
	}
	if test.Evidence.Retention != nil {
		if _, err := parseEvidenceRetention(*test.Evidence.Retention); err != nil {
			return err
		}
	}
	if test.Evidence.MaxRuns != nil && *test.Evidence.MaxRuns < 0 {
		return fmt.Errorf("test.evidence.max_runs must be 0 (keep every run) or greater, got %d", *test.Evidence.MaxRuns)
	}
	if test.Evidence.LinkBaseURL != nil {
		if _, err := normalizeEvidenceLinkBaseURL(*test.Evidence.LinkBaseURL); err != nil {
			return err
		}
	}
	return nil
}

// normalizeEvidenceLinkBaseURL validates test.evidence.link_base_url and
// returns it trimmed with no trailing slash, so <base>/<run-id>/<file> joins
// cleanly. Only an absolute http(s) URL with a host is accepted: the value is
// published verbatim in every PR body, so a scheme a browser will not follow,
// embedded credentials, or a query or fragment the run path would land after
// are refused when the config loads instead of surfacing as dead links. Empty
// is the off state.
func normalizeEvidenceLinkBaseURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	if strings.ContainsAny(raw, " \t\r\n") {
		return "", fmt.Errorf("test.evidence.link_base_url must not contain whitespace, got %q", raw)
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return "", fmt.Errorf("test.evidence.link_base_url must be an absolute http or https URL, got %q", raw)
	}
	if parsed.User != nil {
		return "", fmt.Errorf("test.evidence.link_base_url must not carry credentials, got %q", raw)
	}
	if strings.ContainsAny(raw, "?#") {
		return "", fmt.Errorf("test.evidence.link_base_url must not carry a query or fragment, got %q", raw)
	}
	return strings.TrimRight(raw, "/"), nil
}

// applyProvidersOverrides applies non-nil raw values onto resolved defaults.
func applyProvidersOverrides(dst *Providers, src *ProvidersRaw) {
	if src.GitHub.DraftPullRequests != nil {
		dst.GitHub.DraftPullRequests = *src.GitHub.DraftPullRequests
	}
	if src.GitLab.DraftPullRequests != nil {
		dst.GitLab.DraftPullRequests = *src.GitLab.DraftPullRequests
	}
	if src.Bitbucket.DraftPullRequests != nil {
		dst.Bitbucket.DraftPullRequests = *src.Bitbucket.DraftPullRequests
	}
	if src.AzureDevOps.DraftPullRequests != nil {
		dst.AzureDevOps.DraftPullRequests = *src.AzureDevOps.DraftPullRequests
	}
	if src.Origin.DraftPullRequests != nil {
		dst.Origin.DraftPullRequests = *src.Origin.DraftPullRequests
	}
}

// autoFixDefaults returns the default auto-fix configuration.
func autoFixDefaults() AutoFix {
	return AutoFix{
		Lint:     3,
		Test:     3,
		Review:   0,
		Document: 3,
		CI:       3,
		Rebase:   3,
	}
}

// ciDefaults returns the default CI-step settings. Rerunning cancelled checks
// is off by default: a CANCELLED conclusion does not say who cancelled, so the
// safe baseline is to escalate rather than risk restarting a job a maintainer
// or a concurrency rule deliberately stopped. Repositories that know their
// cancellations are provider-side opt in via ci.rerun_transient.
// Post-repair revalidation is off for the reason recorded on
// DefaultCIRevalidateRepairs: it is the pipeline's most expensive single
// behavior, so it is opted into rather than paid for by default.
func ciDefaults() CI {
	return CI{
		CopilotReviewRequests: 0,
		RerunTransient:        DefaultCIRerunTransient,
		RevalidateRepairs:     DefaultCIRevalidateRepairs,
		ReviewBotComments:     DefaultCIReviewBotComments,
	}
}

// rebaseDefaults returns the default rebase-step settings.
func rebaseDefaults() Rebase {
	return Rebase{Strategy: DefaultRebaseStrategy}
}

// applyRebaseOverrides applies raw rebase settings onto resolved defaults.
// Strategy is validated at parse time; a nil Signoff leaves the inherited
// value unchanged, while an explicit boolean overrides it.
func applyRebaseOverrides(dst *Rebase, src *RebaseRaw) {
	if v := strings.TrimSpace(src.Strategy); v != "" {
		dst.Strategy = v
	}
	if src.Signoff != nil {
		dst.Signoff = *src.Signoff
	}
}

// validateRebaseRaw fails the config closed on an unrecognized rebase.strategy.
// The YAML decoder also enforces that rebase.signoff is a boolean when set.
func validateRebaseRaw(r RebaseRaw) error {
	switch strings.TrimSpace(r.Strategy) {
	case "", RebaseStrategyRebase, RebaseStrategyMerge:
		return nil
	}
	return fmt.Errorf("rebase.strategy: %q is not a valid strategy (want %q or %q)", r.Strategy, RebaseStrategyRebase, RebaseStrategyMerge)
}

// applyCIOverrides applies non-nil raw values onto resolved defaults, clamping
// the rerun budget into range: a negative value disables reruns rather than
// inverting the bound, and anything above MaxCIRerunTransient is capped so a
// typo cannot keep a run polling one commit indefinitely.
func applyCIOverrides(dst *CI, src *CIRaw) {
	if src.RequiredReviews != nil {
		dst.RequiredReviews = append([]string{}, src.RequiredReviews...)
	}
	if src.CopilotReviewRequests != nil {
		dst.CopilotReviewRequests = int(*src.CopilotReviewRequests)
	}
	if src.RequiredReviewAppID != nil {
		dst.RequiredReviewAppID = *src.RequiredReviewAppID
	}
	if src.RequiredReviewBotID != nil {
		dst.RequiredReviewBotID = *src.RequiredReviewBotID
	}

	if src.RerunTransient != nil {
		dst.RerunTransient = min(max(*src.RerunTransient, 0), MaxCIRerunTransient)
	}
	// Applied independently of the rerun budget so a config that sets only one
	// of the two keys does not silently discard the other, and so an explicit
	// `revalidate_repairs: false` in the later (repository) source overrides an
	// earlier `true` rather than reading as "unset".
	if src.RevalidateRepairs != nil {
		dst.RevalidateRepairs = *src.RevalidateRepairs
	}
	if v := strings.TrimSpace(src.ReviewBotComments); v != "" {
		dst.ReviewBotComments = v
	}
	if src.ReviewBotCommentsEarly != nil {
		dst.ReviewBotCommentsEarly = *src.ReviewBotCommentsEarly
	}
	if src.FailureDetails != nil {
		dst.FailureDetails = *src.FailureDetails
	}
	if src.RebaseBehind != nil {
		dst.RebaseBehind = *src.RebaseBehind
	}
	if src.CarryReviewOnReplay != nil {
		dst.CarryReviewOnReplay = *src.CarryReviewOnReplay
	}
	if src.ReleaseAfterChecksPass != nil {
		dst.ReleaseAfterChecksPass = *src.ReleaseAfterChecksPass
	}
	if src.RemoteOnlyVerification != nil {
		dst.RemoteOnlyVerification = *src.RemoteOnlyVerification
	}
}

// validateCIRaw fails the config closed on an unrecognized
// ci.review_bot_comments. Falling back to the default would let a typo
// ("allways") quietly keep reporting green over comments a maintainer asked
// to see.
func validateCIRaw(c CIRaw) error {
	switch strings.TrimSpace(c.ReviewBotComments) {
	case "", CIReviewBotCommentsOnFailure, CIReviewBotCommentsAlways:
		return nil
	}
	return fmt.Errorf("ci.review_bot_comments: %q is not a valid policy (want %q or %q)", c.ReviewBotComments, CIReviewBotCommentsOnFailure, CIReviewBotCommentsAlways)
}

// applyAutoFixOverrides applies non-nil raw values onto resolved defaults.
func applyAutoFixOverrides(dst *AutoFix, src *AutoFixRaw) {
	if src.Lint != nil {
		dst.Lint = *src.Lint
	}
	if src.Test != nil {
		dst.Test = *src.Test
	}
	if src.Review != nil {
		dst.Review = *src.Review
	}
	if src.Document != nil {
		dst.Document = *src.Document
	}
	if src.CI != nil {
		dst.CI = *src.CI
	}
	if src.Rebase != nil {
		dst.Rebase = *src.Rebase
	}
}

// AutoFixLimit returns the max auto-fix attempts for a given step.
// Steps without auto-fix support return 0.
func (c *Config) AutoFixLimit(step types.StepName) int {
	if step.IsCustomGate() {
		return c.AutoFix.Gates[step.CustomGateLabel()]
	}
	switch step {
	case types.StepLint:
		return c.AutoFix.Lint
	case types.StepTest:
		return c.AutoFix.Test
	case types.StepReview:
		return c.AutoFix.Review
	case types.StepDocument:
		return c.AutoFix.Document
	case types.StepCI:
		return c.AutoFix.CI
	case types.StepRebase:
		return c.AutoFix.Rebase
	default:
		return 0
	}
}

// AgentTimeoutConfiguredFor reports whether a timeout the operator configured
// governs step, which makes a budget cut on it deliberate rather than a crash
// worth a crash retry. The global timeouts apply to every step; a repository's
// tightened review.agent_timeout applies to Review only.
func (c *Config) AgentTimeoutConfiguredFor(step types.StepName) bool {
	return c.AgentTimeoutsConfigured || (step == types.StepReview && c.ReviewAgentTimeoutTightened)
}

// Merge combines global and per-repo config. Per-repo agent values, including
// ordered fallback lists, override global agent values when non-empty. Commands
// and ignore patterns come from repo config only.
func Merge(global *GlobalConfig, repo *RepoConfig) *Config {
	return merge(global, repo, nil)
}

// MergeForRemote combines global and per-repo config. Matching machine-local
// formats sit between global defaults and repo formats; command execution
// settings supplement the repository commands without replacing them.
func MergeForRemote(global *GlobalConfig, repo *RepoConfig, remote string) *Config {
	var override *RepositoryOverride
	if found, ok := global.RepositoryOverrideFor(remote); ok {
		override = &found
	}
	return merge(global, repo, override)
}

func merge(global *GlobalConfig, repo *RepoConfig, override *RepositoryOverride) *Config {
	af := autoFixDefaults()
	applyAutoFixOverrides(&af, &global.AutoFix)
	applyAutoFixOverrides(&af, &repo.AutoFix)
	// Gate budgets are repository-only, unlike the core step budgets.
	af.Gates = maps.Clone(repo.AutoFix.Gates)

	ci := ciDefaults()
	// The operator's global value is a machine-wide floor they can always set;
	// the repo value is trusted-only (EffectiveRepoConfig sourced it from the
	// default branch), so the maintainer of the repository still has the last
	// word on how many workflow runs their project is billed for.
	applyCIOverrides(&ci, &global.CI)
	applyCIOverrides(&ci, &repo.CI)
	// Like test.instructions, the guidance describes one repository, so it is
	// never taken from global config; repo is already trusted-only here.
	ci.Instructions = strings.TrimSpace(repo.CI.Instructions)
	// Check names belong to one repository, so this is never global either.
	for _, name := range repo.CI.ReportOnlyChecks {
		if name = strings.TrimSpace(name); name != "" {
			ci.ReportOnlyChecks = append(ci.ReportOnlyChecks, name)
		}
	}

	// The repo value is trusted-only (EffectiveRepoConfig sourced it from the
	// default branch), so a maintainer's chosen integration shape and sign-off
	// policy survive a pushed branch and override the operator's defaults.
	rebase := rebaseDefaults()
	applyRebaseOverrides(&rebase, &global.Rebase)
	applyRebaseOverrides(&rebase, &repo.Rebase)

	intent := intentDefaults()
	applyIntentOverrides(&intent, &global.Intent.IntentRaw)
	applyIntentOverrides(&intent, &repo.Intent)
	intent.Check = MergeIntentChecks(global.Intent.Check, repo.Intent.Check)

	test := testDefaults()
	applyTestOverrides(&test, &global.Test)
	applyTestOverrides(&test, &repo.Test)
	// Applied last and from the global config only: where the daemon writes
	// evidence on this machine, and how long it keeps it, is never a
	// repository's decision (see EvidenceRaw.LocalRoot).
	applyEvidenceStorageOverrides(&test.Evidence, &global.Test.Evidence)
	test.AgentEnv = maps.Clone(global.Test.AgentEnv)
	// The runbook describes ONE repository's product, so it is resolved from
	// the repository only - never from top-level global config, which has no
	// repository to describe (a matching repository_overrides entry adds its
	// own as Test.RepositoryInstructions below). repo here is the
	// EffectiveRepoConfig result, so this value is already trusted-only.
	test.Prepare = repo.Test.Prepare
	test.BaseAttribution = repo.Test.BaseAttribution
	test.Instructions = strings.TrimSpace(repo.Test.Instructions)
	test.InstructionsFile = strings.TrimSpace(repo.Test.InstructionsFile)
	test.PathInstructions = resolveTestPathInstructions(repo.Test.PathInstructions)
	test.UnknownKeys = append([]string(nil), repo.UnknownTestKeys...)
	test.AllowApproveOverFailure = strings.TrimSpace(repo.Test.AllowApproveOverFailure)

	commit := Commit{FixMessage: DefaultFixMessageTemplate}
	if global.Commit.FixMessage != nil {
		commit.FixMessage = *global.Commit.FixMessage
	}
	if global.Commit.BranchPattern != nil {
		commit.BranchPattern = *global.Commit.BranchPattern
	}
	if global.Commit.BranchReplacement != nil {
		commit.BranchReplacement = *global.Commit.BranchReplacement
	}
	if override != nil {
		if override.Commit.FixMessage != nil {
			commit.FixMessage = *override.Commit.FixMessage
		}
		if override.Commit.BranchPattern != nil {
			commit.BranchPattern = *override.Commit.BranchPattern
			commit.BranchReplacement = ""
		}
		if override.Commit.BranchReplacement != nil {
			commit.BranchReplacement = *override.Commit.BranchReplacement
		}
	}
	if repo.Commit.FixMessage != nil {
		commit.FixMessage = *repo.Commit.FixMessage
	}
	if repo.Commit.BranchPattern != nil {
		commit.BranchPattern = *repo.Commit.BranchPattern
		commit.BranchReplacement = ""
	}
	// Each layer replaces the list rather than extending it, and an explicit
	// empty list clears trailers set by a lower layer.
	trailerLayers := []*[]string{global.Commit.Trailers, nil, repo.Commit.Trailers}
	if override != nil {
		trailerLayers[1] = override.Commit.Trailers
	}
	for _, trailers := range trailerLayers {
		if trailers != nil {
			commit.Trailers = append([]string{}, (*trailers)...)
		}
	}

	providers := Providers{}
	applyProvidersOverrides(&providers, &global.Providers)
	applyProvidersOverrides(&providers, &repo.Providers)

	pr := PR{
		BaseBranch:    strings.TrimSpace(repo.PR.BaseBranch),
		Template:      repo.PR.Template,
		Intent:        PRIntent{Format: repo.PR.Intent.Format, Sections: append([]string(nil), repo.PR.Intent.Sections...)},
		PublishIntent: repo.PR.PublishIntent,
		Appendix:      repo.PR.Appendix,
	}
	if override != nil {
		if override.PR.TitleFormat != nil {
			pr.TitleFormat = *override.PR.TitleFormat
		}
		if pr.Template == "" {
			pr.Template = override.PR.Template
		}
		if pr.Appendix == "" {
			pr.Appendix = override.PR.Appendix
		}
		pr.UpdateText = override.PR.UpdateText
	}
	if pr.Appendix == "" {
		pr.Appendix = global.PR.Appendix
	}
	if repo.PR.TitleFormat != nil {
		pr.TitleFormat = *repo.PR.TitleFormat
	}
	pr.TitleCheck = strings.TrimSpace(repo.PR.TitleCheck)
	pr.TitleCheckAttempts = DefaultPRTitleCheckAttempts
	if repo.PR.TitleCheckAttempts != nil {
		pr.TitleCheckAttempts = *repo.PR.TitleCheckAttempts
	}

	cfg := &Config{
		Agent:                     global.Agent,
		Agents:                    copyAgents(global.Agents),
		ACPXPath:                  global.ACPXPath,
		ForgejoAXIPath:            global.ForgejoAXIPath,
		ACPRegistryOverrides:      global.ACPRegistryOverrides,
		AgentPathOverride:         global.AgentPathOverride,
		AgentArgsOverride:         global.AgentArgsOverride,
		AgentConfig:               global.AgentConfig,
		QuotaRouting:              global.QuotaRouting,
		QuotaProviders:            global.QuotaProviders,
		ReviewAgents:              global.ReviewAgents,
		CITimeout:                 global.CITimeout,
		StepQuietWarning:          global.StepQuietWarning,
		AgentTimeout:              global.AgentTimeout,
		AgentCrashRetries:         global.AgentCrashRetries,
		RerunResume:               global.RerunResume,
		AgentTimeoutsConfigured:   global.AgentTimeoutsConfigured,
		ReviewAgentTimeout:        global.ReviewAgentTimeout,
		TestAgentTimeout:          global.TestAgentTimeout,
		AgentWorkingTimeout:       global.AgentWorkingTimeout,
		ReviewAgentWorkingTimeout: global.ReviewAgentWorkingTimeout,
		TestAgentWorkingTimeout:   global.TestAgentWorkingTimeout,
		GateReconcileInterval:     global.GateReconcileInterval,
		GateReconcileTimeout:      global.GateReconcileTimeout,
		LogLevel:                  global.LogLevel,
		SessionReuse:              global.SessionReuse,
		// Eval is global-only by design (see GlobalConfig.Eval), so it is
		// copied straight through with no repository override step. Worktree
		// is global-only for the same reason (see GlobalConfig.Worktree).
		Eval:           global.Eval,
		Worktree:       global.Worktree,
		Commands:       repo.Commands,
		Gates:          copyGates(repo.Gates),
		IgnorePatterns: repo.IgnorePatterns,
		ProtectedPaths: repo.ProtectedPaths,
		AutoFix:        af,
		CI:             ci,
		Rebase:         rebase,
		Push:           copyPush(repo.Push),
		Commit:         commit,
		Intent:         intent,
		Test:           test,
		Document:       Document{Instructions: strings.TrimSpace(repo.Document.Instructions)},
		// repo is the EffectiveRepoConfig result, so both repository values are
		// already trusted-only. The operator's path instructions are added as
		// separate sources rather than overlaid: they can only add rules, never
		// replace or remove the repository's.
		Review: Review{
			MaxFixRounds:           int(repo.Review.MaxFixRounds),
			Prepare:                repo.Review.Prepare,
			Conversation:           repo.Review.Conversation,
			PathInstructions:       resolvePathInstructions(repo.Review.PathInstructions),
			GlobalPathInstructions: resolvePathInstructions(global.Review.PathInstructions),
		},
		PR:              pr,
		ForgeProfiles:   global.ForgeProfiles,
		ProviderPlugins: global.ProviderPlugins,
		Providers:       providers,
		// repo is the EffectiveRepoConfig result, so this value is already
		// trusted-only (EffectiveRepoConfig sourced it from the trusted copy).
		DisableProjectSettings: repo.DisableProjectSettings,
		NoCI:                   repo.NoCI,
		TrustedIgnorePatterns:  append([]string(nil), repo.TrustedIgnorePatterns...),
	}

	// repo.Review is trusted-only (EffectiveRepoConfig). The repository value
	// only ever tightens the global budget, and a tightened budget counts as a
	// configured timeout for crash-retry purposes, like any other configured
	// one, but only for the Review step whose budget it changed.
	if repoTimeout := trustedReviewAgentTimeout(repo.Review); repoTimeout > 0 && repoTimeout < cfg.ReviewAgentTimeout {
		cfg.ReviewAgentTimeout = repoTimeout
		cfg.ReviewAgentTimeoutTightened = true
	}

	if override != nil {
		cfg.CommandOverrides = copyCommandOverrides(override.Commands)
		cfg.Review.RepositoryPathInstructions = resolvePathInstructions(override.Review.PathInstructions)
		cfg.Document.RepositoryInstructions = strings.TrimSpace(override.Document.Instructions)
		cfg.Test.RepositoryInstructions = strings.TrimSpace(override.Test.Instructions)
		if len(override.ReviewAgents) > 0 {
			// Per role: a named role replaces the global entry, the rest keep it.
			roles := make(map[string]ReviewAgent, len(global.ReviewAgents)+len(override.ReviewAgents))
			maps.Copy(roles, global.ReviewAgents)
			maps.Copy(roles, override.ReviewAgents)
			cfg.ReviewAgents = roles
		}
	}

	if repo.Agent != "" {
		cfg.Agent = repo.Agent
		cfg.Agents = copyAgents(repo.Agents)
		if len(cfg.Agents) == 0 {
			cfg.Agents = []types.AgentName{repo.Agent}
		}
	}

	return cfg
}

// EnableEvalProvenance pins the exact configuration this run reviews under so
// a later replay grades a candidate against identical conditions. The caller
// decides whether to call it (see Eval.CaptureProvenance); this is the single
// owner of what "exact provenance" contains.
func (c *Config) EnableEvalProvenance(global *GlobalConfig, repo *RepoConfig) error {
	if c == nil || global == nil || repo == nil {
		return fmt.Errorf("eval provenance requires merged, global, and repository configuration")
	}
	repoYAML, err := yaml.Marshal(repo)
	if err != nil {
		return fmt.Errorf("serialize eval repository configuration: %w", err)
	}
	c.ReplayGlobalYAML = append([]byte(nil), global.SourceYAML...)
	c.ReplayRepoYAML = repoYAML
	c.CaptureEvalProvenance = true
	return nil
}
