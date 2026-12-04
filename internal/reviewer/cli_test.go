package reviewer

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeEvent(t *testing.T, pr PRPayload) string {
	t.Helper()
	f := filepath.Join(t.TempDir(), "event.json")
	b, _ := json.Marshal(map[string]any{"pull_request": pr})
	if err := os.WriteFile(f, b, 0o644); err != nil {
		t.Fatal(err)
	}
	return f
}

func okDeps(verdict string) Deps {
	return Deps{
		ChangedPaths:   func(_, _ string) ([]string, error) { return []string{"docs/a.md"}, nil },
		DiffText:       func(_, _ string) (string, error) { return "diff", nil },
		CommitSubjects: func(_, _ string) ([]string, error) { return []string{"docs: a"}, nil },
		AskModel: func(_, _ string, _ map[string]any, _ string) (ModelResult, error) {
			return ModelResult{Verdict: verdict, Summary: "s"}, nil
		},
		GitHubReq: func(string, string, any) (map[string]any, int, error) { return nil, 404, errors.New("not found") },
	}
}

func TestRunCLIArgumentAndEventErrors(t *testing.T) {
	var out, errB bytes.Buffer
	if rc := RunCLI([]string{"--nope"}, okDeps("approve"), &out, &errB); rc != 2 {
		t.Fatalf("bad flag rc=%d", rc)
	}
	if rc := RunCLI([]string{"--event", filepath.Join(t.TempDir(), "missing.json")}, okDeps("approve"), &out, &errB); rc != 2 {
		t.Fatalf("missing event rc=%d", rc)
	}
	bad := filepath.Join(t.TempDir(), "bad.json")
	_ = os.WriteFile(bad, []byte("{"), 0o644)
	if rc := RunCLI([]string{"--event", bad}, okDeps("approve"), &out, &errB); rc != 2 {
		t.Fatalf("bad json rc=%d", rc)
	}
}

func TestRunCLIRequestChangesFallsBackToComment(t *testing.T) {
	ev := writeEvent(t, basePR())
	var events []string
	deps := okDeps("request_changes")
	deps.GitHubReq = func(method, _ string, payload any) (map[string]any, int, error) {
		if method == http.MethodGet {
			return nil, 500, errors.New("down")
		}
		e, _ := payload.(map[string]any)["event"].(string)
		events = append(events, e)
		if e == "REQUEST_CHANGES" {
			return nil, 422, errors.New("cannot request changes on own PR")
		}
		return nil, 200, nil
	}
	summary := filepath.Join(t.TempDir(), "summary.md")
	t.Setenv("GITHUB_STEP_SUMMARY", summary)
	var out, errB bytes.Buffer
	if rc := RunCLI([]string{"--event", ev, "--repo", "COPUR/x", "--model", "gemini-test"}, deps, &out, &errB); rc != 1 {
		t.Fatalf("rc=%d", rc)
	}
	if strings.Join(events, ",") != "REQUEST_CHANGES,COMMENT" {
		t.Fatalf("events %v", events)
	}
	if !strings.Contains(out.String(), "posting the verdict as a comment") {
		t.Fatalf("out %s", out.String())
	}
	if b, _ := os.ReadFile(summary); !strings.Contains(string(b), "gemini-test") {
		t.Fatalf("summary %s", b)
	}
}

func TestRunCLIDraftPostsNothingAndNeedsHumanComments(t *testing.T) {
	p := basePR()
	p.Draft = true
	posted := 0
	deps := okDeps("approve")
	deps.GitHubReq = func(method, _ string, _ any) (map[string]any, int, error) {
		if method == http.MethodPost {
			posted++
		}
		return nil, 404, errors.New("x")
	}
	var out, errB bytes.Buffer
	if rc := RunCLI([]string{"--event", writeEvent(t, p), "--repo", "COPUR/x"}, deps, &out, &errB); rc != 1 || posted != 0 {
		t.Fatalf("draft rc=%d posted=%d", rc, posted)
	}
	var evName string
	deps.ChangedPaths = func(_, _ string) ([]string, error) { return []string{".github/workflows/review.yml"}, nil }
	deps.GitHubReq = func(method, _ string, payload any) (map[string]any, int, error) {
		if method == http.MethodPost {
			evName, _ = payload.(map[string]any)["event"].(string)
		}
		return nil, 200, nil
	}
	if rc := RunCLI([]string{"--event", writeEvent(t, basePR()), "--repo", "COPUR/x"}, deps, &out, &errB); rc != 1 || evName != "COMMENT" {
		t.Fatalf("needs_human rc=%d event=%q", rc, evName)
	}
}

func TestDecideErrorsAndLimits(t *testing.T) {
	cfg := baseCfg()
	for name, mut := range map[string]func(*Deps){
		"diff": func(d *Deps) { d.DiffText = func(_, _ string) (string, error) { return "", errors.New("diff") } },
		"commits": func(d *Deps) {
			d.CommitSubjects = func(_, _ string) ([]string, error) { return nil, errors.New("log") }
		},
		"model": func(d *Deps) {
			d.AskModel = func(_, _ string, _ map[string]any, _ string) (ModelResult, error) {
				return ModelResult{}, errors.New("model")
			}
		},
	} {
		d := okDeps("approve")
		mut(&d)
		if _, _, err := Decide(cfg, basePR(), d); err == nil {
			t.Fatalf("%s: expected error", name)
		}
	}
	cfg.MaxDiffChars = 2
	if v, _, _ := Decide(cfg, basePR(), okDeps("approve")); v.State != "needs_human" {
		t.Fatalf("oversized diff: %+v", v)
	}
	cfg = baseCfg()
	cfg.ProtectedPaths = "docs/**"
	if v, _, _ := Decide(cfg, basePR(), okDeps("approve")); v.State != "needs_human" {
		t.Fatalf("extra protected path: %+v", v)
	}
}

func TestRenderFindingsAndDefaults(t *testing.T) {
	line := 7
	body := Render(Verdict{State: "request_changes", Summary: "sum", Findings: []ReviewFinding{
		{Severity: "major", Path: "a.go", Line: &line, Title: "t", Evidence: "ev", Fix: "fx"},
		{Severity: "nit", Path: "b.go", Title: "u"},
	}}, "abc", "")
	for _, want := range []string{"`a.go:7`", "Evidence: ev", "Fix: fx", "`b.go`", "deterministic checks only", "`abc`"} {
		if !strings.Contains(body, want) {
			t.Fatalf("render lacks %q:\n%s", want, body)
		}
	}
	if DefaultDeps().AskModel == nil || DefaultDeps().GitHubReq == nil {
		t.Fatal("default deps incomplete")
	}
}

func TestGitHubHTTP(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok" {
			w.WriteHeader(401)
			return
		}
		switch r.URL.Path {
		case "/repos/o/r/pulls/1":
			_, _ = io.WriteString(w, `{"number":1}`)
		case "/repos/o/r/pulls/1/reviews":
			b, _ := io.ReadAll(r.Body)
			if r.Header.Get("Content-Type") != "application/json" || !bytes.Contains(b, []byte("APPROVE")) {
				w.WriteHeader(400)
				return
			}
			w.WriteHeader(204)
		default:
			w.WriteHeader(404)
			_, _ = io.WriteString(w, `{"message":"Not Found"}`)
		}
	}))
	defer srv.Close()
	t.Setenv("GITHUB_API_URL", srv.URL)
	t.Setenv("GITHUB_TOKEN", "tok")
	if m, code, err := githubHTTP(http.MethodGet, "/repos/o/r/pulls/1", nil); err != nil || code != 200 || m["number"].(float64) != 1 {
		t.Fatalf("get m=%v code=%d err=%v", m, code, err)
	}
	if m, code, err := githubHTTP(http.MethodPost, "/repos/o/r/pulls/1/reviews", map[string]any{"event": "APPROVE"}); err != nil || code != 204 || m != nil {
		t.Fatalf("post m=%v code=%d err=%v", m, code, err)
	}
	if _, code, err := githubHTTP(http.MethodGet, "/nope", nil); err == nil || code != 404 {
		t.Fatalf("404 code=%d err=%v", code, err)
	}
	if _, _, err := githubHTTP("BAD METHOD", "/x", nil); err == nil {
		t.Fatal("expected invalid method error")
	}
	t.Setenv("GITHUB_API_URL", "http://127.0.0.1:1")
	if _, _, err := githubHTTP(http.MethodGet, "/x", nil); err == nil {
		t.Fatal("expected connection error")
	}
	t.Setenv("GITHUB_API_URL", "")
	if defaultGitHubAPI() != "https://api.github.com" {
		t.Fatal("default API URL")
	}
}

func TestRunCLIFailsClosedOnBannedModelAlias(t *testing.T) {
	ev := writeEvent(t, basePR())
	for _, banned := range []string{"gemini-2.5-flash", "gemini-flash-latest", "gemini-3-flash-preview"} {
		calledModel := false
		deps := okDeps("approve")
		deps.AskModel = func(_, _ string, _ map[string]any, _ string) (ModelResult, error) {
			calledModel = true
			return ModelResult{Verdict: "approve", Summary: "ok"}, nil
		}
		var out, errB bytes.Buffer
		rc := RunCLI([]string{"--event", ev, "--repo", "COPUR/x", "--no-post", "--model", banned}, deps, &out, &errB)
		if rc != 1 || calledModel || !strings.Contains(out.String(), "verdict: request_changes") {
			t.Fatalf("banned model %q expected fail-closed rc=1 without AskModel call, got rc=%d called=%v out=%s", banned, rc, calledModel, out.String())
		}
	}
}
