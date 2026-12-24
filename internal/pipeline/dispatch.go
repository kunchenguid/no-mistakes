package pipeline

import (
	"context"
	"slices"

	"github.com/kunchenguid/no-mistakes/internal/types"
)

// Withheld is what a DispatchResolver keeps out of a repair.
type Withheld struct {
	// IDs names the findings that must not reach the fixer.
	IDs []string
	// Pending restates the withheld findings that stay open. One left out is
	// left to the next observation.
	Pending []types.Finding
	// Decided says the resolver judged the selected checks against a current
	// read, so the repair must not judge them a second time.
	Decided bool
}

// DispatchResolver is a step that can refuse part of a repair no person chose.
// The executor asks it once, before the repair is recorded or charged, so the
// recorded selection is what was dispatched. A person's selection is never put
// to it.
type DispatchResolver interface {
	ResolveDispatch(sctx *StepContext, selectedFindingsJSON string) (Withheld, error)
}

// dispatchResolver binds step's DispatchResolver to sctx, bounded like the
// gate's other live reads, or returns nil when the step has none.
func (e *Executor) dispatchResolver(step Step, sctx *StepContext) func(string) (Withheld, error) {
	resolver, ok := step.(DispatchResolver)
	if !ok {
		return nil
	}
	return func(selected string) (Withheld, error) {
		timeout := e.gateReconcileTimeout
		if timeout <= 0 {
			timeout = defaultGateReconcileTimeout
		}
		resolveCtx, cancel := context.WithTimeout(sctx.Ctx, timeout)
		defer cancel()
		copyCtx := *sctx
		copyCtx.Ctx = resolveCtx
		return resolver.ResolveDispatch(&copyCtx, selected)
	}
}

// deferred returns the findings left behind by a repair, with the withheld ones
// restated or dropped.
func (w Withheld) deferred(deferredJSON string) string {
	if len(w.IDs) == 0 {
		return deferredJSON
	}
	var findings types.Findings
	if deferredJSON != "" {
		parsed, err := types.ParseFindingsJSON(deferredJSON)
		if err != nil {
			return deferredJSON
		}
		findings = parsed
	}
	findings.Items = slices.DeleteFunc(findings.Items, func(item types.Finding) bool { return slices.Contains(w.IDs, item.ID) })
	findings.Items = append(findings.Items, w.Pending...)
	if len(findings.Items) == 0 {
		return ""
	}
	encoded, err := types.MarshalFindingsJSON(findings)
	if err != nil {
		return deferredJSON
	}
	return encoded
}
