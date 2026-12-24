package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/kunchenguid/no-mistakes/internal/scm"
)

type requiredCheck struct {
	Context       string `json:"context"`
	IntegrationID int64  `json:"integrationId"`
}

type checkBaseRef struct {
	Name string `json:"name"`
	// An explicit null means no classic protection. An omitted field is
	// an incomplete response and must not certify an empty set.
	RefUpdateRule        json.RawMessage `json:"refUpdateRule"`
	BranchProtectionRule json.RawMessage `json:"branchProtectionRule"`
	Rules                struct {
		Nodes []struct {
			Type       string `json:"type"`
			Parameters struct {
				RequiredStatusChecks []requiredCheck `json:"requiredStatusChecks"`
			} `json:"parameters"`
		} `json:"nodes"`
		PageInfo struct {
			HasNextPage *bool  `json:"hasNextPage"`
			EndCursor   string `json:"endCursor"`
		} `json:"pageInfo"`
	} `json:"rules"`
}

func (base checkBaseRef) requiredChecks(branchProtectionDenied bool, readBranchContexts func(string) ([]string, error)) ([]requiredCheck, string, error) {
	var required []requiredCheck
	protectionRules := []json.RawMessage{base.RefUpdateRule}
	if !branchProtectionDenied {
		protectionRules = append(protectionRules, base.BranchProtectionRule)
	}
	for _, rule := range protectionRules {
		var protection *struct {
			Contexts json.RawMessage `json:"requiredStatusCheckContexts"`
		}
		if err := json.Unmarshal(rule, &protection); err != nil {
			return nil, "", errors.New("cannot read required checks from GitHub base branch protection")
		}
		if protection == nil {
			continue
		}
		var contexts []string
		if err := json.Unmarshal(protection.Contexts, &contexts); err != nil {
			return nil, "", errors.New("cannot read required checks from GitHub base branch protection")
		}
		if branchProtectionDenied && len(contexts) == 0 {
			var err error
			contexts, err = readBranchContexts(base.Name)
			if err != nil {
				return nil, "", fmt.Errorf("cannot read required checks: GitHub denied branchProtectionRule and refUpdateRule lists no contexts: %w", err)
			}
		}
		for _, context := range contexts {
			required = append(required, requiredCheck{Context: context})
		}
	}
	info := base.Rules.PageInfo
	if base.Rules.Nodes == nil || info.HasNextPage == nil || *info.HasNextPage && info.EndCursor == "" {
		return nil, "", errors.New("cannot read required checks from GitHub base branch rulesets")
	}
	for _, rule := range base.Rules.Nodes {
		if rule.Type == "" || rule.Type == "REQUIRED_STATUS_CHECKS" && rule.Parameters.RequiredStatusChecks == nil {
			return nil, "", errors.New("incomplete GitHub rule while reading required checks")
		}
		required = append(required, rule.Parameters.RequiredStatusChecks...)
	}
	for _, check := range required {
		if strings.TrimSpace(check.Context) == "" {
			return nil, "", errors.New("GitHub returned a required check without a context")
		}
	}
	if *info.HasNextPage {
		return required, info.EndCursor, nil
	}
	return required, "", nil
}

func (h *Host) getBranchRequiredContexts(ctx context.Context, repo, branch string) ([]string, error) {
	if branch == "" {
		return nil, errors.New("GitHub omitted the pull request's base branch name")
	}
	args := []string{"api"}
	if h.host != "" {
		args = append(args, "--hostname", h.host)
	}
	args = append(args, "--method", "GET", "repos/"+repo+"/branches/"+url.PathEscape(branch))
	out, detail, err := stdoutOnly(h.cmd(ctx, "gh", args...))
	if err != nil {
		return nil, fmt.Errorf("gh api base branch protection: %s: %w", detail, err)
	}
	var response struct {
		Name       string `json:"name"`
		Protection struct {
			RequiredStatusChecks struct {
				Contexts []string `json:"contexts"`
			} `json:"required_status_checks"`
		} `json:"protection"`
	}
	if err := json.Unmarshal(out, &response); err != nil {
		return nil, fmt.Errorf("parse GitHub base branch protection: %w", err)
	}
	if response.Name != branch || response.Protection.RequiredStatusChecks.Contexts == nil {
		return nil, errors.New("GitHub base branch response did not identify the requested branch and its required status checks")
	}
	return response.Protection.RequiredStatusChecks.Contexts, nil
}

func appendMissingRequiredChecks(checks []scm.Check, required []requiredCheck, registered map[string]map[int64]bool, headSHA string) []scm.Check {
	pinnedApps := make(map[string]map[int64]bool)
	for _, want := range required {
		if want.IntegrationID == 0 {
			continue
		}
		if pinnedApps[want.Context] == nil {
			pinnedApps[want.Context] = make(map[int64]bool)
		}
		pinnedApps[want.Context][want.IntegrationID] = true
	}

	missing := make(map[requiredCheck]bool)
	for _, want := range required {
		apps := registered[want.Context]
		if apps[want.IntegrationID] || want.IntegrationID == 0 && len(apps) > 0 || apps[0] && len(pinnedApps[want.Context]) == 1 {
			continue
		}
		if !missing[want] {
			checks = append(checks, scm.Check{
				Name: want.Context, HeadSHA: headSHA, State: "EXPECTED",
				Bucket: scm.CheckBucketPending, Kind: scm.CheckKindUnregistered,
			})
			missing[want] = true
		}
	}
	return checks
}
