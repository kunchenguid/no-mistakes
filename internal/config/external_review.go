package config

import (
	"fmt"
	"strconv"

	"gopkg.in/yaml.v3"
)

type copilotReviewRequestLimit int

func (l *copilotReviewRequestLimit) UnmarshalYAML(node *yaml.Node) error {
	var value int
	if node.Tag != "!!int" || node.Decode(&value) != nil || value < 0 {
		return fmt.Errorf("ci.copilot_review_requests must be a non-negative integer")
	}
	*l = copilotReviewRequestLimit(value)
	return nil
}

func validateRequiredReviewBotID(botID *string) error {
	if botID != nil {
		id, err := strconv.ParseInt(*botID, 10, 64)
		if err != nil || id <= 0 {
			return fmt.Errorf("ci.required_review_bot_id must be a positive decimal account ID")
		}
	}
	return nil
}

func validateRequiredReviewAppID(appID *int64) error {
	if appID != nil && *appID <= 0 {
		return fmt.Errorf("ci.required_review_app_id must be a positive GitHub App ID")
	}
	return nil
}

func validateRequiredReviews(reviewers []string) error {
	seen := map[string]bool{}
	for _, reviewer := range reviewers {
		if reviewer != "coderabbit" && reviewer != "copilot" {
			return fmt.Errorf("ci.required_reviews: unsupported reviewer %q (supported: coderabbit, copilot)", reviewer)
		}
		if seen[reviewer] {
			return fmt.Errorf("ci.required_reviews: duplicate reviewer %q", reviewer)
		}
		seen[reviewer] = true
	}
	return nil
}
