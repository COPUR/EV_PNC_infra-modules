package reviewer

import (
	"bytes"
	"errors"
	"net/http"
	"strings"
	"testing"
)

func TestCachedVerdictSkipsModelAndKeepsExitCode(t *testing.T) {
	for _, tc := range []struct {
		state string
		rc    int
	}{{"approve", 0}, {"request_changes", 1}, {"needs_human", 1}} {
		pr := basePR()
		ev := writeEvent(t, pr)
		calls := 0
		deps := okDeps("approve")
		deps.AskModel = func(string, string, map[string]any, string) (ModelResult, error) {
			calls++
			return ModelResult{Verdict: "approve"}, nil
		}
		deps.ListReviews = func(string) ([]map[string]any, int, error) {
			return []map[string]any{{"state": "COMMENTED", "commit_id": pr.Head.SHA, "user": map[string]any{"login": "github-actions[bot]"}, "body": "x" + verdictMarker(pr.Head.SHA, pr.Title, tc.state)}}, 200, nil
		}
		var out, errB bytes.Buffer
		if rc := RunCLI([]string{"--event", ev, "--repo", "COPUR/x"}, deps, &out, &errB); rc != tc.rc || calls != 0 {
			t.Fatalf("%s: rc=%d calls=%d out=%s", tc.state, rc, calls, out.String())
		}
	}
}

func TestCacheIgnoresOtherShaTitleDismissedAndForeignAuthor(t *testing.T) {
	pr := basePR()
	bot := map[string]any{"login": "github-actions[bot]"}
	for _, rev := range []map[string]any{
		{"state": "APPROVED", "commit_id": "0000000", "body": verdictMarker("0000000", pr.Title, "approve")},
		{"state": "APPROVED", "commit_id": pr.Head.SHA, "body": verdictMarker(pr.Head.SHA, "old title", "approve")},
		{"state": "DISMISSED", "commit_id": pr.Head.SHA, "user": bot, "body": verdictMarker(pr.Head.SHA, pr.Title, "approve")},
		{"state": "APPROVED", "commit_id": pr.Head.SHA, "user": map[string]any{"login": "someone"}, "body": verdictMarker(pr.Head.SHA, pr.Title, "approve")},
	} {
		deps := okDeps("approve")
		deps.ListReviews = func(string) ([]map[string]any, int, error) { return []map[string]any{rev}, 200, nil }
		if _, ok := cachedVerdict(deps, "COPUR/x", pr); ok {
			t.Fatalf("must not cache %v", rev)
		}
	}
}

func TestUnavailableModelIsInfraBlockedNotRequestChanges(t *testing.T) {
	ev := writeEvent(t, basePR())
	deps := okDeps("approve")
	deps.AskModel = func(string, string, map[string]any, string) (ModelResult, error) {
		return ModelResult{}, &unavailableError{errors.New("429 RESOURCE_EXHAUSTED")}
	}
	var posted []string
	deps.GitHubReq = func(method, path string, payload any) (map[string]any, int, error) {
		if method != http.MethodGet {
			posted = append(posted, method+" "+path)
		}
		return nil, 200, nil
	}
	var out, errB bytes.Buffer
	rc := RunCLI([]string{"--event", ev, "--repo", "COPUR/x"}, deps, &out, &errB)
	if rc != ExitInfraBlocked {
		t.Fatalf("rc=%d out=%s", rc, out.String())
	}
	joined := strings.Join(posted, ";")
	if strings.Contains(joined, "/reviews") || !strings.Contains(joined, "/labels") {
		t.Fatalf("posted %v", posted)
	}
}
