package steps

import (
	"fmt"
	"strings"

	"github.com/kunchenguid/no-mistakes/internal/config"
	"github.com/kunchenguid/no-mistakes/internal/pipeline"
)

func runRepositoryCommand(sctx *pipeline.StepContext, name, command string) (string, int, error) {
	declareCommandOverrides(sctx, name)
	return executeRepositoryCommand(sctx, name, command)
}

func declareCommandOverrides(sctx *pipeline.StepContext, name string) {
	if declaration := commandOverrideDeclaration(name, sctx.Config.CommandOverrides[name]); declaration != "" {
		sctx.Log(declaration)
	}
}

// declareStepCommandOverrides declares a Test or Lint step's overrides once per
// step: a fix round re-executes the step into the same step log.
func declareStepCommandOverrides(sctx *pipeline.StepContext, name string) {
	if !sctx.Fixing {
		declareCommandOverrides(sctx, name)
	}
}

func executeRepositoryCommand(sctx *pipeline.StepContext, name, command string) (string, int, error) {
	result, err := executeRepositoryCommandResult(sctx, name, command)
	return result.Output, result.ExitCode, err
}

func executeRepositoryCommandResult(sctx *pipeline.StepContext, name, command string) (shellCommandResult, error) {
	return runShellCommandResult(sctx.Ctx, sctx.WorkDir, configuredCommandEnvironment(sctx), command, sctx.Config.CommandOverrides[name].Nice, nil)
}

// commandOverrideDeclaration states every machine-local override applied to a
// command so a result produced under one is never presented as a plain run.
func commandOverrideDeclaration(name string, override config.CommandOverride) string {
	var parts []string
	if override.Nice != 0 {
		parts = append(parts, fmt.Sprintf("nice %d", override.Nice))
	}
	if len(override.Additional) != 0 {
		checks := make([]string, len(override.Additional))
		for i, command := range override.Additional {
			checks[i] = fmt.Sprintf("%q", command)
		}
		parts = append(parts, "additional checks "+strings.Join(checks, ", "))
	}
	if len(parts) == 0 {
		return ""
	}
	return fmt.Sprintf("machine-local overrides applied to commands.%s: %s", name, strings.Join(parts, "; "))
}

// checkResult is one configured check's own outcome, so a machine-local
// check's failure is never attributed to the repository's command.
type checkResult struct {
	Command  string
	Local    bool
	ExitCode int
	Output   string
	// Signal names the OS signal that ended the check, or is empty.
	Signal string
}

// killedError reports a check an OS signal ended. Its validation did not
// complete, so the step fails instead of starting a fix round.
func (r checkResult) killedError(name string) error {
	const consequence = "validation did not complete, so no further fix round will start; re-run once the command can finish"
	if r.Local {
		return fmt.Errorf("machine-local %s check killed by %s (%s): %s", name, r.Signal, consequence, r.Command)
	}
	return fmt.Errorf("%s command killed by %s (%s): %s", name, r.Signal, consequence, r.Command)
}

func (r checkResult) description(name string) string {
	if r.Local {
		return fmt.Sprintf("machine-local %s check failed with exit code %d: %s", name, r.ExitCode, r.Command)
	}
	return fmt.Sprintf("configured %s command failed with exit code %d", name, r.ExitCode)
}

func failedChecks(results []checkResult) []checkResult {
	var failed []checkResult
	for _, result := range results {
		if result.ExitCode != 0 {
			failed = append(failed, result)
		}
	}
	return failed
}

// runConfiguredChecks runs the repository command (when nonempty) followed by
// the operator's machine-local additional checks for name.
func runConfiguredChecks(sctx *pipeline.StepContext, name, command string) (string, []checkResult, error) {
	return runConfiguredChecksUntil(sctx, name, command, false)
}

// runConfiguredChecksUntil is runConfiguredChecks that, with stopOnSignal,
// returns as soon as a check is ended by an OS signal, so a later check can
// neither delay nor mask that failure.
func runConfiguredChecksUntil(sctx *pipeline.StepContext, name, command string, stopOnSignal bool) (string, []checkResult, error) {
	override := sctx.Config.CommandOverrides[name]
	checks := []checkResult{}
	if command != "" {
		checks = append(checks, checkResult{Command: command})
	}
	for _, additional := range override.Additional {
		checks = append(checks, checkResult{Command: additional, Local: true})
	}
	var output strings.Builder
	for i := range checks {
		if err := sctx.Ctx.Err(); err != nil {
			return output.String(), checks[:i], err
		}
		if checks[i].Local {
			sctx.Log(fmt.Sprintf("running machine-local %s check: %s", name, checks[i].Command))
			fmt.Fprintf(&output, "\nmachine-local %s check: %s\n", name, checks[i].Command)
		} else if len(override.Additional) > 0 {
			fmt.Fprintf(&output, "\nconfigured %s command: %s\n", name, checks[i].Command)
		}
		result, err := executeRepositoryCommandResult(sctx, name, checks[i].Command)
		output.WriteString(result.Output)
		if err != nil {
			return output.String(), checks[:i], err
		}
		checks[i].ExitCode = result.ExitCode
		checks[i].Output = result.Output
		checks[i].Signal = result.Signal
		if len(override.Additional) > 0 {
			fmt.Fprintf(&output, "\nexit code: %d\n", result.ExitCode)
		}
		if stopOnSignal && result.Signal != "" {
			return output.String(), checks[:i+1], nil
		}
	}
	return output.String(), checks, nil
}
