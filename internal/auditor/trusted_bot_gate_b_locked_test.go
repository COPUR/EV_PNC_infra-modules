package auditor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/COPUR/EV_PNC_infra-modules/internal/reviewer"
)

func TestLockedTrustedBotAndGateBWorkflowApproval(t *testing.T) {
	pol := DefaultPolicy()
	hasCopur, hasBot := false, false
	for _, a := range pol.TrustedAuthors {
		if a == "COPUR" {
			hasCopur = true
		}
		if a == "linux-agent-host-pilot[bot]" {
			hasBot = true
		}
	}
	if !hasCopur || !hasBot {
		t.Fatalf("DefaultPolicy().TrustedAuthors must include COPUR and linux-agent-host-pilot[bot], got %v", pol.TrustedAuthors)
	}

	wfBytes, err := os.ReadFile(filepath.Join("..", "..", ".github", "workflows", "ci-approver.yml"))
	if err != nil {
		t.Fatalf("read ci-approver.yml: %v", err)
	}
	wf := string(wfBytes)
	if !strings.Contains(wf, "linux-agent-host-pilot[bot]") || !strings.Contains(wf, "COPUR") {
		t.Fatalf("ci-approver.yml default trusted-authors must include COPUR and linux-agent-host-pilot[bot]")
	}

	// Clean workflow edit is NOT held for human review (Gate B approves instead)
	cleanPatch := "@@ -1,2 +1,3 @@\n+      - run: pytest -q\n"
	hold, block := InspectFiles([]PRFile{{Filename: ".github/workflows/ci.yml", Status: "modified", Additions: 1, Patch: &cleanPatch}}, pol)
	if len(hold) != 0 || len(block) != 0 {
		t.Fatalf("clean ci.yml change should not be held/blocked for human review: hold=%v block=%v", hold, block)
	}

	// Workflow edit that weakens a gate MUST be blocked
	weakPatch := "@@ -1,2 +1,2 @@\n-      - run: pytest --cov-fail-under=85\n+      - run: pytest --ignore=tests/unit/test_a.py\n"
	_, blockWeak := InspectFiles([]PRFile{{Filename: ".github/workflows/ci.yml", Status: "modified", Additions: 1, Deletions: 1, Patch: &weakPatch}}, pol)
	if len(blockWeak) == 0 {
		t.Fatalf("workflow change weakening a gate must be blocked")
	}

	// reviewer.DefaultProtected must not hold .github/** for human review
	for _, p := range reviewer.DefaultProtected {
		if p == ".github/**" {
			t.Fatalf("reviewer.DefaultProtected must not hold .github/** for human review")
		}
	}
}
