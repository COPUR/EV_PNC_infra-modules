package reviewer

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func basePR() PRPayload {
	var p PRPayload
	p.Number = 3
	p.Title = "docs(architecture): add Kafka ADRs"
	p.Base.SHA = strings.Repeat("b", 40)
	p.Head.SHA = strings.Repeat("h", 40)
	return p
}

func baseCfg() Config {
	return Config{Repo: "COPUR/EV_PNC_docs", Model: "claude-opus-5-5", Effort: "high", MaxDiffChars: 400000}
}

func TestReviewerDeterministicGates(t *testing.T) {
	for _, good := range []string{"docs: add ADR-0008", "feat(registry)!: drop v1 grants", "ci(review): add agent", "fix(decision,audit): RC-12 keep hash chain"} {
		if probs := CheckTitle(good, ""); len(probs) != 0 {
			t.Fatalf("%s unexpectedly failed: %v", good, probs)
		}
	}
	if probs := CheckTitle("Add Kafka backend principles", ""); len(probs) != 1 {
		t.Fatalf("expected plain title rejection, got %v", probs)
	}
	if probs := CheckTitle("feat(registry): RC-12 revoke grant", `RC-[0-9]+`); len(probs) != 0 {
		t.Fatalf("expected RC match pass, got %v", probs)
	}
	if probs := CheckTitle("feat(registry): revoke grant", `RC-[0-9]+`); len(probs) != 1 {
		t.Fatalf("expected RC mismatch fail, got %v", probs)
	}

	paths := []string{".github/workflows/review.yml", "docs/adr/0008.md", "CODEOWNERS", ".gitleaks.toml", "reviewer/review.go", "auditor/audit.go", "docs/CODEOWNERS"}
	got := ProtectedChanges(paths, DefaultProtected)
	if len(got) != 6 {
		t.Fatalf("expected 6 protected files, got %v", got)
	}
	if EnforcePolicy("approve", []ReviewFinding{{Severity: "major"}}) != "request_changes" {
		t.Fatal("model must not approve over major finding")
	}
	if EnforcePolicy("approve", []ReviewFinding{{Severity: "minor"}}) != "approve" {
		t.Fatal("minor finding should allow approve")
	}
}

func TestDecideAndCLI(t *testing.T) {
	calledClaude := false
	stubDeps := Deps{
		ChangedPaths:   func(_, _ string) ([]string, error) { return []string{"docs/a.md"}, nil },
		DiffText:       func(_, _ string) (string, error) { return "diff", nil },
		CommitSubjects: func(_, _ string) ([]string, error) { return []string{"docs: a"}, nil },
		AskClaude: func(_, _ string, _ map[string]any, _ string) (ModelResult, error) {
			calledClaude = true
			return ModelResult{Verdict: "approve", Summary: "ok"}, nil
		},
	}

	p := basePR()
	p.Draft = true
	v, _, _ := Decide(baseCfg(), p, stubDeps)
	if v.State != "pending" || calledClaude {
		t.Fatalf("draft should not invoke Claude: %+v", v)
	}

	p = basePR()
	p.Title = "Add stuff"
	v, _, _ = Decide(baseCfg(), p, stubDeps)
	if v.State != "request_changes" || calledClaude {
		t.Fatalf("bad title should not invoke Claude: %+v", v)
	}

	depsGate := stubDeps
	depsGate.ChangedPaths = func(_, _ string) ([]string, error) { return []string{".github/workflows/x.yml"}, nil }
	v, _, _ = Decide(baseCfg(), basePR(), depsGate)
	if v.State != "needs_human" || calledClaude {
		t.Fatalf("protected file should not invoke Claude: %+v", v)
	}

	v, m, _ := Decide(baseCfg(), basePR(), stubDeps)
	if !v.Approved() || !calledClaude || m != "claude-opus-5-5" {
		t.Fatalf("clean review failed: %+v model=%s", v, m)
	}

	// CLI fail-closed test
	d := t.TempDir()
	evFile := filepath.Join(d, "event.json")
	b, _ := json.Marshal(map[string]any{"pull_request": basePR()})
	_ = os.WriteFile(evFile, b, 0o644)
	depsErr := stubDeps
	depsErr.ChangedPaths = func(_, _ string) ([]string, error) { return nil, errors.New("boom") }
	var out, errB bytes.Buffer
	if rc := RunCLI([]string{"--event", evFile, "--repo", "COPUR/x", "--no-post"}, depsErr, &out, &errB); rc != 1 {
		t.Fatalf("expected fail-closed rc=1, got %d", rc)
	}

	// CLI approval post test
	var postedEvent string
	depsPost := stubDeps
	depsPost.GitHubReq = func(method, path string, payload any) (map[string]any, int, error) {
		if method == "POST" {
			if m, ok := payload.(map[string]any); ok {
				postedEvent, _ = m["event"].(string)
			}
		}
		return map[string]any{
			"number": 3, "draft": false, "title": "docs(architecture): add Kafka ADRs",
			"base": map[string]any{"sha": strings.Repeat("b", 40)},
			"head": map[string]any{"sha": strings.Repeat("h", 40)},
		}, 200, nil
	}
	out.Reset()
	if rc := RunCLI([]string{"--event", evFile, "--repo", "COPUR/x"}, depsPost, &out, &errB); rc != 0 || postedEvent != "APPROVE" {
		t.Fatalf("expected rc=0 APPROVAL post, got rc=%d event=%q (%s)", rc, postedEvent, out.String())
	}
	_ = strings.TrimSpace(out.String())
}
