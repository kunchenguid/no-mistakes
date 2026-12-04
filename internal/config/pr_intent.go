package config

import "strings"

// PublishesIntent controls only the public Intent section, never the input
// available to review or PR drafting. It makes no promise about model prose.
func (p PR) PublishesIntent() bool {
	return p.PublishIntent == nil || *p.PublishIntent
}

// RendersIntentBrief reports whether a published Intent section is the
// structured brief drafted from the final change. That is the default: only
// an explicit pr.intent.format: raw publishes the cleaned intent text.
func (p PR) RendersIntentBrief() bool {
	return !strings.EqualFold(strings.TrimSpace(p.Intent.Format), "raw")
}

// RequiresIntentBrief reports whether the brief was configured explicitly.
// Only then does a brief that cannot be drafted fail the PR step; the default
// omits the section instead.
func (p PR) RequiresIntentBrief() bool {
	return strings.EqualFold(strings.TrimSpace(p.Intent.Format), "brief")
}
