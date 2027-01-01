package walkingskeleton

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func repoRoot(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	return filepath.Clean(filepath.Join(wd, "..", ".."))
}

func TestWalkingSkeletonGuardrailsAndDocs(t *testing.T) {
	root := repoRoot(t)
	if errs := ValidateRuleset(root); len(errs) > 0 {
		t.Fatalf("ruleset validation failed: %v", errs)
	}
	if errs := ValidatePRWorkflow(root); len(errs) > 0 {
		t.Fatalf("PR workflow validation failed: %v", errs)
	}
	if errs := ValidateReadme(root); len(errs) > 0 {
		t.Fatalf("README validation failed: %v", errs)
	}
}

func TestComputeDORA(t *testing.T) {
	t0 := time.Date(2026, 12, 25, 8, 0, 0, 0, time.UTC)
	events := []MergeEvent{
		{PRNumber: 1, CommitAt: t0, MergedAt: t0.Add(30 * time.Minute)},
		{PRNumber: 2, CommitAt: t0.Add(1 * time.Hour), MergedAt: t0.Add(2 * time.Hour)},
	}
	m, err := ComputeDORA(events, 2.0)
	if err != nil {
		t.Fatalf("ComputeDORA error: %v", err)
	}
	if m.Merges != 2 || m.MeanLeadTimeSeconds != 2700 || m.DeploymentFrequencyPerDay != 1.0 {
		t.Fatalf("unexpected DORA metrics: %+v", m)
	}

	empty, err := ComputeDORA(nil, 1.0)
	if err != nil || empty.Merges != 0 {
		t.Fatalf("expected zero metrics on empty events: %+v %v", empty, err)
	}
	if _, err := ComputeDORA(events, 0); err == nil {
		t.Fatalf("expected error for windowDays=0")
	}
	if _, err := ComputeDORA([]MergeEvent{{PRNumber: 3, CommitAt: t0.Add(time.Hour), MergedAt: t0}}, 1.0); err == nil {
		t.Fatalf("expected error when merged_at < commit_at")
	}
}

func TestValidatorsFailClosedOnMissingFiles(t *testing.T) {
	empty := t.TempDir()
	if len(ValidateRuleset(empty)) == 0 {
		t.Fatalf("expected error on missing ruleset")
	}
	if len(ValidatePRWorkflow(empty)) == 0 {
		t.Fatalf("expected error on missing workflow")
	}
	if len(ValidateReadme(empty)) == 0 {
		t.Fatalf("expected error on missing README")
	}
}
