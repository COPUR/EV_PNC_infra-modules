package reviewer

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func geminiReply(t *testing.T, w http.ResponseWriter, text, finish string) {
	t.Helper()
	_ = json.NewEncoder(w).Encode(map[string]any{
		"candidates": []any{map[string]any{
			"finishReason": finish,
			"content":      map[string]any{"role": "model", "parts": []any{map[string]any{"text": text}}},
		}},
	})
}

func TestGeminiReviewSendsSchemaKeyAndPrompt(t *testing.T) {
	var gotPath, gotKey string
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotKey = r.URL.Path, r.Header.Get("x-goog-api-key")
		if r.URL.RawQuery != "" {
			t.Errorf("the key must not travel in the URL: %q", r.URL.RawQuery)
		}
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &got)
		geminiReply(t, w, `{"verdict":"approve","summary":"ok","findings":[{"severity":"minor","path":"a.go","line":3,"title":"t","evidence":"e","fix":"f"}]}`, "STOP")
	}))
	defer srv.Close()

	c := &GeminiClient{BaseURL: srv.URL, APIKey: "test-key", HTTP: srv.Client()}
	res, err := c.Review("gemini-3.8-flash", "high", map[string]any{"repo": "COPUR/x", "title": "fix: a", "commits": []string{"fix: a"}}, "DIFF-BODY")
	if err != nil {
		t.Fatal(err)
	}
	if gotPath != "/models/gemini-3.8-flash:generateContent" || gotKey != "test-key" {
		t.Fatalf("path=%q key=%q", gotPath, gotKey)
	}
	if res.Verdict != "approve" || len(res.Findings) != 1 || *res.Findings[0].Line != 3 {
		t.Fatalf("parsed %+v", res)
	}
	raw, _ := json.Marshal(got)
	s := string(raw)
	for _, want := range []string{"independent CI reviewer", "DIFF-BODY", `"responseMimeType":"application/json"`, `"responseSchema"`, `"thinkingLevel":"high"`} {
		if !strings.Contains(s, want) {
			t.Fatalf("request lacks %s: %s", want, s)
		}
	}
}

func TestGeminiReviewFailsClosed(t *testing.T) {
	cases := map[string]struct {
		status int
		body   string
		want   string
	}{
		"http error":   {400, `{"error":{"message":"API key not valid"}}`, "gemini HTTP 400"},
		"blocked":      {200, `{"promptFeedback":{"blockReason":"SAFETY"}}`, "blocked the prompt: SAFETY"},
		"no candidate": {200, `{"candidates":[]}`, "no candidate"},
		"max tokens":   {200, `{"candidates":[{"finishReason":"MAX_TOKENS","content":{"parts":[{"text":"{"}]}}]}`, "MAX_TOKENS"},
		"safety stop":  {200, `{"candidates":[{"finishReason":"SAFETY","content":{"parts":[]}}]}`, "declined"},
		"no text":      {200, `{"candidates":[{"finishReason":"STOP","content":{"parts":[]}}]}`, "no text"},
		"bad json":     {200, `{"candidates":[{"finishReason":"STOP","content":{"parts":[{"text":"not json"}]}}]}`, "invalid character"},
		"bad envelope": {200, `[`, "unexpected end"},
		"bad verdict":  {200, `{"candidates":[{"finishReason":"STOP","content":{"parts":[{"text":"{\"verdict\":\"maybe\",\"summary\":\"x\",\"findings\":[]}"}]}}]}`, "unknown verdict"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer srv.Close()
			c := &GeminiClient{BaseURL: srv.URL, APIKey: "k", HTTP: srv.Client()}
			_, err := c.Review("m", "low", map[string]any{}, "d")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want error containing %q, got %v", tc.want, err)
			}
			if strings.Contains(err.Error(), "k\"") {
				t.Fatalf("error leaks key: %v", err)
			}
		})
	}
}

func TestGeminiReviewUnreachableAndMissingKey(t *testing.T) {
	c := &GeminiClient{BaseURL: "http://127.0.0.1:1", APIKey: "k", HTTP: http.DefaultClient, Sleep: func(time.Duration) {}}
	if _, err := c.Review("m", "low", nil, "d"); err == nil {
		t.Fatal("expected connection error")
	}
	c = &GeminiClient{BaseURL: "::bad-url", APIKey: "k", HTTP: http.DefaultClient}
	if _, err := c.Review("m", "low", nil, "d"); err == nil {
		t.Fatal("expected request build error")
	}
	t.Setenv("GEMINI_API_KEY", "")
	if _, err := askGeminiHTTP("m", "low", nil, "d"); err == nil || !strings.Contains(err.Error(), "GEMINI_API_KEY is not set") {
		t.Fatalf("missing key: %v", err)
	}
}

func TestNewGeminiClientFromEnv(t *testing.T) {
	t.Setenv("GEMINI_API_KEY", " k1 \n")
	t.Setenv("GEMINI_API_BASE", "")
	c, err := NewGeminiClientFromEnv()
	if err != nil || c.APIKey != "k1" || c.BaseURL != DefaultGeminiBase || c.HTTP == nil {
		t.Fatalf("client %+v err %v", c, err)
	}
	t.Setenv("GEMINI_API_BASE", "http://example.invalid/v1beta/")
	c, _ = NewGeminiClientFromEnv()
	if c.BaseURL != "http://example.invalid/v1beta" {
		t.Fatalf("base %q", c.BaseURL)
	}
}

func TestAskGeminiHTTPUsesEnvironment(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-goog-api-key") != "env-key" {
			w.WriteHeader(401)
			return
		}
		geminiReply(t, w, `{"verdict":"request_changes","summary":"no","findings":[]}`, "STOP")
	}))
	defer srv.Close()
	t.Setenv("GEMINI_API_KEY", "env-key")
	t.Setenv("GEMINI_API_BASE", srv.URL)
	res, err := askGeminiHTTP("m", "medium", map[string]any{}, "d")
	if err != nil || res.Verdict != "request_changes" {
		t.Fatalf("res %+v err %v", res, err)
	}
}

func TestThinkingLevel(t *testing.T) {
	for in, want := range map[string]string{"low": "low", "medium": "medium", "high": "high", "xhigh": "high", "max": "high", "": "high", "odd": "high", "minimal": "low"} {
		if got := ThinkingLevel(in); got != want {
			t.Fatalf("ThinkingLevel(%q)=%q want %q", in, got, want)
		}
	}
}

func TestGeminiReviewRetriesTransientErrors(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		if calls < 3 {
			w.WriteHeader(503)
			_, _ = io.WriteString(w, `{"error":{"status":"UNAVAILABLE"}}`)
			return
		}
		geminiReply(t, w, `{"verdict":"approve","summary":"ok","findings":[]}`, "STOP")
	}))
	defer srv.Close()
	var waits []time.Duration
	c := &GeminiClient{BaseURL: srv.URL, APIKey: "k", HTTP: srv.Client(), Sleep: func(d time.Duration) { waits = append(waits, d) }}
	res, err := c.Review("m", "low", nil, "d")
	if err != nil || res.Verdict != "approve" || calls != 3 || len(waits) != 2 {
		t.Fatalf("res=%+v err=%v calls=%d waits=%v", res, err, calls, waits)
	}

	calls = 0
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		w.WriteHeader(429)
	}))
	defer srv2.Close()
	c = &GeminiClient{BaseURL: srv2.URL, APIKey: "k", HTTP: srv2.Client(), Sleep: func(time.Duration) {}}
	if _, err := c.Review("m", "low", nil, "d"); err == nil || !strings.Contains(err.Error(), "429") || calls != GeminiAttempts {
		t.Fatalf("err=%v calls=%d", err, calls)
	}
}

func TestAskGeminiFallsBackToNextModel(t *testing.T) {
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.URL.Path)
		if strings.Contains(r.URL.Path, "busy-model") {
			w.WriteHeader(429)
			return
		}
		geminiReply(t, w, `{"verdict":"approve","summary":"ok","findings":[]}`, "STOP")
	}))
	defer srv.Close()
	c := &GeminiClient{BaseURL: srv.URL, APIKey: "k", HTTP: srv.Client(), Sleep: func(time.Duration) {}}
	res, err := c.ReviewWithFallback([]string{"busy-model", " good-model "}, "low", nil, "d")
	if err != nil || res.Model != "good-model" || len(seen) != GeminiAttempts+1 {
		t.Fatalf("res=%+v err=%v seen=%v", res, err, seen)
	}
	if _, err := c.ReviewWithFallback([]string{"busy-model"}, "low", nil, "d"); err == nil || !strings.Contains(err.Error(), "busy-model") {
		t.Fatalf("all busy: %v", err)
	}
	if _, err := c.ReviewWithFallback(nil, "low", nil, "d"); err == nil {
		t.Fatal("no model must fail")
	}
	// a non-transient error (bad request) does not fall through to another model
	seen = nil
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.URL.Path)
		w.WriteHeader(400)
	}))
	defer srv2.Close()
	c.BaseURL = srv2.URL
	c.HTTP = srv2.Client()
	if _, err := c.ReviewWithFallback([]string{"a", "b"}, "low", nil, "d"); err == nil || len(seen) != 1 {
		t.Fatalf("bad request err=%v seen=%v", err, seen)
	}
	if got := SplitModels("a, b,,c "); strings.Join(got, "|") != "a|b|c" {
		t.Fatalf("SplitModels %v", got)
	}
}

func TestDecideReportsModelThatAnswered(t *testing.T) {
	d := okDeps("approve")
	d.AskModel = func(_, _ string, _ map[string]any, _ string) (ModelResult, error) {
		return ModelResult{Verdict: "approve", Summary: "ok", Model: "fallback-model"}, nil
	}
	if _, m, _ := Decide(baseCfg(), basePR(), d); m != "fallback-model" {
		t.Fatalf("model %q", m)
	}
}

func TestDefaultModelPinnedAndValidationRejectsRetiredAndFloatingAliases(t *testing.T) {
	want := []string{"gemini-3.8-flash"}
	if DefaultModel != "gemini-3.8-flash" {
		t.Fatalf("DefaultModel = %q, want %q", DefaultModel, "gemini-3.8-flash")
	}
	if got := SplitModels(DefaultModel); !reflect.DeepEqual(got, want) {
		t.Fatalf("SplitModels(DefaultModel) = %v, want %v", got, want)
	}
	validated, err := ValidateModels(DefaultModel)
	if err != nil || !reflect.DeepEqual(validated, want) {
		t.Fatalf("ValidateModels(DefaultModel) = (%v, %v), want (%v, nil)", validated, err, want)
	}

	// Verify ci-reviewer.yml default model matches the single pinned model with no banned aliases.
	wfRaw, err := os.ReadFile(filepath.Join("..", "..", ".github", "workflows", "ci-reviewer.yml"))
	if err != nil {
		t.Fatalf("read ci-reviewer.yml: %v", err)
	}
	wfText := string(wfRaw)
	if !strings.Contains(wfText, "default: gemini-3.8-flash") {
		t.Fatalf("ci-reviewer.yml must default model to gemini-3.8-flash")
	}
	for _, banned := range []string{"gemini-2.5-flash", "gemini-flash-latest", "gemini-3-flash-preview"} {
		if strings.Contains(wfText, banned) {
			t.Fatalf("ci-reviewer.yml still contains banned model %q", banned)
		}
	}

	rejected := []string{
		"",
		" , ",
		"gemini-2.5-flash",
		"gemini-2.5-pro",
		"gemini-2.5-flash-lite",
		"gemini-flash-latest",
		"gemini-pro-latest",
		"gemini-3-flash-preview",
		"gemini-3.8-flash-preview",
		"gemini-3.8-flash,gemini-2.5-flash",
		"gemini-3.8-flash,gemini-flash-latest",
	}
	httpCalled := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		httpCalled = true
		w.WriteHeader(200)
	}))
	defer srv.Close()
	t.Setenv("GEMINI_API_KEY", "test-key")
	t.Setenv("GEMINI_API_BASE", srv.URL)

	c := &GeminiClient{BaseURL: srv.URL, APIKey: "k", HTTP: srv.Client(), Sleep: func(time.Duration) {}}
	for _, m := range rejected {
		if _, err := ValidateModels(m); err == nil {
			t.Fatalf("ValidateModels(%q) unexpectedly succeeded", m)
		}
		if _, err := c.ReviewWithFallback(SplitModels(m), "high", nil, "d"); err == nil {
			t.Fatalf("ReviewWithFallback(%q) unexpectedly succeeded", m)
		}
		if _, err := askGeminiHTTP(m, "high", nil, "d"); err == nil {
			t.Fatalf("askGeminiHTTP(%q) unexpectedly succeeded", m)
		}
		if m != "" && strings.TrimSpace(strings.Trim(m, ",")) != "" && !strings.Contains(m, ",") {
			if _, err := c.Review(m, "high", nil, "d"); err == nil {
				t.Fatalf("Review(%q) unexpectedly succeeded", m)
			}
		}
		cfg := baseCfg()
		cfg.Model = m
		if _, _, err := Decide(cfg, basePR(), okDeps("approve")); m != "" && err == nil {
			t.Fatalf("Decide with model %q unexpectedly succeeded", m)
		}
	}
	if httpCalled {
		t.Fatal("rejected model triggered an HTTP request instead of failing before transport")
	}
}
