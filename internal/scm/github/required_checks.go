package github

import (
	"encoding/json"
	"errors"
	"strings"
)

type requiredCheck struct {
	Context       string `json:"context"`
	IntegrationID int64  `json:"integrationId"`
}

type checkBaseRef struct {
	// An explicit null means no classic protection. An omitted field is
	// an incomplete response and must not certify an empty set.
	RefUpdateRule json.RawMessage `json:"refUpdateRule"`
	Rules         struct {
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

func (base checkBaseRef) requiredChecks() ([]requiredCheck, string, error) {
	var protection *struct {
		Contexts []string `json:"requiredStatusCheckContexts"`
	}
	if err := json.Unmarshal(base.RefUpdateRule, &protection); err != nil || protection != nil && protection.Contexts == nil {
		return nil, "", errors.New("cannot read required checks from GitHub base branch protection")
	}
	var required []requiredCheck
	if protection != nil {
		for _, context := range protection.Contexts {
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
