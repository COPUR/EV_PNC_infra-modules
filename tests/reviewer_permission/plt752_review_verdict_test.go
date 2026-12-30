package reviewer_permission_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/COPUR/EV_PNC_infra-modules/internal/auditor"
	"github.com/COPUR/EV_PNC_infra-modules/internal/reviewer"
)

const stalePreGateBReviewerSHA = "36e19a311ccfc7b4b09befa247e1b9a1ea86e251"

func TestPLT752GherkinSpecPresentAndTraceable(t *testing.T) {
	root, _, _ := loadReviewerWorkflow(t)
	featurePath := filepath.Join(root, "features", "ci_reviewer_least_privilege.feature")
	raw, err := os.ReadFile(featurePath)
	if err != nil {
		t.Fatalf("read Gherkin spec %s: %v", featurePath, err)
	}
	text := string(raw)
	for _, want := range []string{
		"@PLT-752",
		"@UC-PLT-752",
		"@PLT-FS-752",
		"@PLT-F-752",
		"Scenario: Least-privilege caller passes review verdict",
		"Scenario: INFRA-BLOCKED remains fail-closed",
		"Scenario: PR #33 updated in place",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("features/ci_reviewer_least_privilege.feature missing %q", want)
		}
	}
}

// TestPLT752ReviewCallerPinsGateBEnabledReviewer verifies that .github/workflows/review.yml
// does not pin the stale pre-Gate-B SHA (36e19a31...) which treated .github/** as
// protected and failed review / verdict with needs_human on PR #33.
func TestPLT752ReviewCallerPinsGateBEnabledReviewer(t *testing.T) {
	root, _, _ := loadReviewerWorkflow(t)
	reviewPath := filepath.Join(root, ".github", "workflows", "review.yml")
	raw, err := os.ReadFile(reviewPath)
	if err != nil {
		t.Fatalf("read review.yml: %v", err)
	}
	text := string(raw)
	if strings.Contains(text, stalePreGateBReviewerSHA) {
		t.Fatalf("review.yml still pins stale pre-Gate-B SHA %s, which rejects .github/workflows/ci-reviewer.yml as needs_human", stalePreGateBReviewerSHA)
	}
	if !strings.Contains(text, "gemini-3.8-flash") {
		t.Fatalf("review.yml must configure an approved Gemini model (gemini-3.8-flash)")
	}
}

// TestPLT752ReviewerApprovesCIReviewerWorkflowChange exercises reviewer.Decide on a PR
// modifying .github/workflows/ci-reviewer.yml to verify Gate B evaluates it rather than
// short-circuiting to needs_human.
func TestPLT752ReviewerApprovesCIReviewerWorkflowChange(t *testing.T) {
	var pr reviewer.PRPayload
	pr.Number = 33
	pr.Title = "fix(ci-reviewer): drop actions:write for least-privilege callers, keep INFRA-BLOCKED fail-closed"
	pr.Base.SHA = "b9869aa64b958791b02b8bd5b449d4e1fdb5c6fd"
	pr.Head.SHA = "d186d8f0c64fd3395df8309cd0c882dc2bcec641"

	calledModel := false
	deps := reviewer.Deps{
		ChangedPaths: func(base, head string) ([]string, error) {
			return []string{
				".github/workflows/ci-reviewer.yml",
				"features/ci_reviewer_least_privilege.feature",
				"tests/reviewer_permission/reviewer_permission_locked_test.go",
			}, nil
		},
		DiffText: func(base, head string) (string, error) {
			return "diff --git a/.github/workflows/ci-reviewer.yml b/.github/workflows/ci-reviewer.yml", nil
		},
		CommitSubjects: func(base, head string) ([]string, error) {
			return []string{pr.Title}, nil
		},
		AskModel: func(model, effort string, meta map[string]any, diff string) (reviewer.ModelResult, error) {
			calledModel = true
			return reviewer.ModelResult{
				Verdict: "approve",
				Summary: "Least-privilege permissions and fail-closed INFRA-BLOCKED verified.",
				Model:   "gemini-3.8-flash",
			}, nil
		},
	}

	cfg := reviewer.Config{
		Repo:         "COPUR/EV_PNC_infra-modules",
		Model:        "gemini-3.8-flash",
		Effort:       "high",
		MaxDiffChars: 400000,
	}
	v, used, err := reviewer.Decide(cfg, pr, deps)
	if err != nil {
		t.Fatalf("Decide returned unexpected error: %v", err)
	}
	if !calledModel {
		t.Fatalf("expected Gate B model review to run for .github/workflows/ci-reviewer.yml, got verdict=%q summary=%q", v.State, v.Summary)
	}
	if !v.Approved() || used != "gemini-3.8-flash" {
		t.Fatalf("expected approve by gemini-3.8-flash, got verdict=%q model=%q", v.State, used)
	}
}

// TestPLT752InfraBlockedExitsFailClosedAndLabelsPR verifies the end-to-end CLI path
// for INFRA-BLOCKED returns exit code 3 (ExitInfraBlocked), never approves, and
// applies the infra-blocked label.
func TestPLT752InfraBlockedExitsFailClosedAndLabelsPR(t *testing.T) {
	tmp := t.TempDir()
	eventFile := filepath.Join(tmp, "event.json")
	payload := map[string]any{
		"pull_request": map[string]any{
			"number": 33,
			"title":  "fix(ci-reviewer): drop actions:write for least-privilege callers, keep INFRA-BLOCKED fail-closed",
			"base":   map[string]any{"sha": "b9869aa64b958791b02b8bd5b449d4e1fdb5c6fd"},
			"head":   map[string]any{"sha": "d186d8f0c64fd3395df8309cd0c882dc2bcec641"},
		},
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal event: %v", err)
	}
	if err := os.WriteFile(eventFile, raw, 0o600); err != nil {
		t.Fatalf("write event: %v", err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error":{"code":429,"status":"RESOURCE_EXHAUSTED"}}`))
	}))
	defer srv.Close()
	geminiClient := &reviewer.GeminiClient{
		BaseURL: srv.URL,
		APIKey:  "test-key",
		HTTP:    srv.Client(),
		Sleep:   func(time.Duration) {},
	}

	labeled := false
	deps := reviewer.Deps{
		ChangedPaths: func(base, head string) ([]string, error) {
			return []string{".github/workflows/ci-reviewer.yml"}, nil
		},
		DiffText: func(base, head string) (string, error) {
			return "diff --git a/.github/workflows/ci-reviewer.yml b/.github/workflows/ci-reviewer.yml", nil
		},
		CommitSubjects: func(base, head string) ([]string, error) {
			return []string{"fix(ci-reviewer): least privilege"}, nil
		},
		AskModel: geminiClient.Review,
		GitHubReq: func(method, path string, body any) (map[string]any, int, error) {
			if method == http.MethodPost && strings.HasSuffix(path, "/labels") {
				labeled = true
			}
			return map[string]any{}, 200, nil
		},
		GitHubList: func(path string) ([]map[string]any, int, error) {
			return nil, 200, nil
		},
	}

	var stdout, stderr bytes.Buffer
	rc := reviewer.RunCLI([]string{
		"--repo", "COPUR/EV_PNC_infra-modules",
		"--event", eventFile,
		"--model", "gemini-3.8-flash",
		"--effort", "high",
	}, deps, &stdout, &stderr)

	if rc != reviewer.ExitInfraBlocked {
		t.Fatalf("expected ExitInfraBlocked (%d), got %d (stdout=%q stderr=%q)", reviewer.ExitInfraBlocked, rc, stdout.String(), stderr.String())
	}
	if !strings.Contains(stdout.String(), "INFRA-BLOCKED") {
		t.Fatalf("expected INFRA-BLOCKED in stdout, got %q", stdout.String())
	}
	if !labeled {
		t.Fatalf("expected infra-blocked label to be posted on PR")
	}
}

// TestPLT752WorkflowsPassStrictAuditor checks that ci-reviewer.yml and review.yml
// have zero auditor findings under strict pinning.
func TestPLT752WorkflowsPassStrictAuditor(t *testing.T) {
	root, _, _ := loadReviewerWorkflow(t)
	var findings []auditor.Finding
	auditor.CheckWorkflows(
		[]string{".github/workflows/ci-reviewer.yml", ".github/workflows/review.yml"},
		root,
		true,
		nil,
		&findings,
	)
	if len(findings) != 0 {
		t.Fatalf("expected zero workflow audit findings, got %+v", findings)
	}
}
