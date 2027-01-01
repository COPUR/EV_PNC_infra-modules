// Package walkingskeleton validates the PLT-9 walking skeleton, CI guardrails,
// single-committer main ruleset, README ownership/run/test docs, and DORA metrics
// (UC-PLT-17 / PLT-FS-07 / PLT-F19).
package walkingskeleton

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// MergeEvent represents a merged PR used to compute DORA lead time and deployment frequency.
type MergeEvent struct {
	PRNumber int       `json:"pr_number"`
	CommitAt time.Time `json:"commit_at"`
	MergedAt time.Time `json:"merged_at"`
}

// DORAMetrics captures lead time (seconds) and deployment frequency (merges per day).
type DORAMetrics struct {
	Merges                    int     `json:"merges"`
	MeanLeadTimeSeconds       float64 `json:"mean_lead_time_seconds"`
	DeploymentFrequencyPerDay float64 `json:"deployment_frequency_per_day"`
}

// ComputeDORA computes mean lead time and deployment frequency over the given merge events and windowDays.
func ComputeDORA(events []MergeEvent, windowDays float64) (DORAMetrics, error) {
	if windowDays <= 0 {
		return DORAMetrics{}, fmt.Errorf("windowDays must be > 0, got %v", windowDays)
	}
	if len(events) == 0 {
		return DORAMetrics{}, nil
	}
	var totalLead float64
	for _, ev := range events {
		if ev.MergedAt.Before(ev.CommitAt) {
			return DORAMetrics{}, fmt.Errorf("PR #%d merged_at before commit_at", ev.PRNumber)
		}
		totalLead += ev.MergedAt.Sub(ev.CommitAt).Seconds()
	}
	return DORAMetrics{
		Merges:                    len(events),
		MeanLeadTimeSeconds:       totalLead / float64(len(events)),
		DeploymentFrequencyPerDay: float64(len(events)) / windowDays,
	}, nil
}

// ValidateRuleset checks governance/main-branch-ruleset.json enforces single-committer main protection.
func ValidateRuleset(root string) []string {
	p := filepath.Join(root, "governance", "main-branch-ruleset.json")
	raw, err := os.ReadFile(p)
	if err != nil {
		return []string{fmt.Sprintf("unreadable ruleset %s: %v", p, err)}
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return []string{fmt.Sprintf("invalid JSON in %s: %v", p, err)}
	}
	text := string(raw)
	required := []string{"refs/heads/main", "ci-cd-agent", "non_fast_forward", "pull_request", "deletion"}
	var errs []string
	for _, tok := range required {
		if !strings.Contains(text, tok) {
			errs = append(errs, fmt.Sprintf("ruleset missing %q", tok))
		}
	}
	return errs
}

// ValidatePRWorkflow checks governance/workflows/pr-walking-skeleton.yml runs lint, tests, secrets scan, and smoke test.
func ValidatePRWorkflow(root string) []string {
	p := filepath.Join(root, "governance", "workflows", "pr-walking-skeleton.yml")
	raw, err := os.ReadFile(p)
	if err != nil {
		return []string{fmt.Sprintf("unreadable workflow %s: %v", p, err)}
	}
	text := string(raw)
	required := []string{"pull_request", "go vet ./...", "go test -race", "run-gitleaks.sh", "scripts/smoke-test.sh"}
	var errs []string
	for _, tok := range required {
		if !strings.Contains(text, tok) {
			errs = append(errs, fmt.Sprintf("workflow missing %q", tok))
		}
	}
	return errs
}

// ValidateReadme checks README.md documents owning squad, how to run, and how to test.
func ValidateReadme(root string) []string {
	p := filepath.Join(root, "README.md")
	raw, err := os.ReadFile(p)
	if err != nil {
		return []string{fmt.Sprintf("unreadable README %s: %v", p, err)}
	}
	text := string(raw)
	required := []string{"platform squad", "## How to Run", "## How to Test"}
	var errs []string
	for _, tok := range required {
		if !strings.Contains(text, tok) {
			errs = append(errs, fmt.Sprintf("README missing %q", tok))
		}
	}
	return errs
}
