package reviewer

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

// DefaultGeminiBase is the Gemini API root; GEMINI_API_BASE overrides it (tests, proxies).
const DefaultGeminiBase = "https://generativelanguage.googleapis.com/v1beta"

// DefaultModel pins the Gemini model used when the caller does not override it.
// Retired gemini-2.5-* models and floating/preview aliases (*-latest, *-preview) are rejected.
const DefaultModel = "gemini-3.8-flash"

// GeminiClient asks a Gemini model for a structured review verdict. The API key travels only in
// the x-goog-api-key header: never in the URL, an error message or a log line.
type GeminiClient struct {
	BaseURL string
	APIKey  string
	HTTP    *http.Client
	Sleep   func(time.Duration) // nil: time.Sleep; tests replace it
}

// GeminiAttempts is how often a transient failure (429, 5xx, connection error) is tried in total.
const GeminiAttempts = 4

func transient(code int) bool { return code == 429 || code >= 500 }

// NewGeminiClientFromEnv reads GEMINI_API_KEY (required) and GEMINI_API_BASE (optional).
func NewGeminiClientFromEnv() (*GeminiClient, error) {
	key := strings.TrimSpace(os.Getenv("GEMINI_API_KEY"))
	if key == "" {
		return nil, fmt.Errorf("GEMINI_API_KEY is not set")
	}
	base := strings.TrimRight(strings.TrimSpace(os.Getenv("GEMINI_API_BASE")), "/")
	if base == "" {
		base = DefaultGeminiBase
	}
	return &GeminiClient{BaseURL: base, APIKey: key, HTTP: &http.Client{Timeout: 300 * time.Second}}, nil
}

// askGeminiHTTP reviews with the first model in the comma-separated list that is available.
func askGeminiHTTP(models, effort string, meta map[string]any, diff string) (ModelResult, error) {
	parsed, err := ValidateModels(models)
	if err != nil {
		return ModelResult{}, err
	}
	c, err := NewGeminiClientFromEnv()
	if err != nil {
		return ModelResult{}, err
	}
	return c.ReviewWithFallback(parsed, effort, meta, diff)
}

// unavailableError marks a model that stayed busy or out of quota (429, 5xx, no connection).
type unavailableError struct{ err error }

func (e *unavailableError) Error() string { return e.err.Error() }
func (e *unavailableError) Unwrap() error { return e.err }

// SplitModels turns "a, b,,c" into [a b c].
func SplitModels(list string) []string {
	var out []string
	for _, m := range strings.Split(list, ",") {
		if m = strings.TrimSpace(m); m != "" {
			out = append(out, m)
		}
	}
	return out
}

// ValidateModel rejects empty, retired (gemini-2.5-*), and floating/preview
// (*-latest, *-preview) Gemini model identifiers.
func ValidateModel(model string) error {
	m := strings.TrimSpace(model)
	if m == "" {
		return fmt.Errorf("no Gemini model configured")
	}
	if strings.ContainsAny(m, " \t\r\n/?#") {
		return fmt.Errorf("invalid Gemini model identifier %q", m)
	}
	lower := strings.ToLower(m)
	if lower == "gemini-2.5" || strings.HasPrefix(lower, "gemini-2.5-") {
		return fmt.Errorf("retired Gemini model %q is not allowed", m)
	}
	if strings.HasSuffix(lower, "-latest") || strings.HasSuffix(lower, "-preview") {
		return fmt.Errorf("floating or preview Gemini model alias %q is not allowed", m)
	}
	return nil
}

// ValidateModels splits a comma-separated model list and validates every entry.
func ValidateModels(list string) ([]string, error) {
	models := SplitModels(list)
	if len(models) == 0 {
		return nil, fmt.Errorf("no Gemini model configured")
	}
	for _, m := range models {
		if err := ValidateModel(m); err != nil {
			return nil, err
		}
	}
	return models, nil
}

// ReviewWithFallback tries each model in order and moves on only when a model is unavailable;
// any other failure (bad request, unparsable answer) stops the review, which then fails closed.
func (c *GeminiClient) ReviewWithFallback(models []string, effort string, meta map[string]any, diff string) (ModelResult, error) {
	if len(models) == 0 {
		return ModelResult{}, fmt.Errorf("no Gemini model configured")
	}
	for _, m := range models {
		if err := ValidateModel(m); err != nil {
			return ModelResult{}, err
		}
	}
	var busy []string
	for _, m := range models {
		m = strings.TrimSpace(m)
		res, err := c.Review(m, effort, meta, diff)
		if err == nil {
			res.Model = m
			return res, nil
		}
		var ue *unavailableError
		if !errors.As(err, &ue) {
			return ModelResult{}, err
		}
		busy = append(busy, err.Error())
	}
	return ModelResult{}, fmt.Errorf("every Gemini model was unavailable: %s", strings.Join(busy, "; "))
}

// ThinkingLevel maps the reviewer's effort input onto Gemini's thinking levels.
func ThinkingLevel(effort string) string {
	switch strings.ToLower(strings.TrimSpace(effort)) {
	case "minimal", "low":
		return "low"
	case "medium":
		return "medium"
	default: // high, xhigh, max or unknown: review carefully
		return "high"
	}
}

// ReviewSchema is the response schema (Gemini OpenAPI subset) the model must fill.
func ReviewSchema() map[string]any {
	str := func() map[string]any { return map[string]any{"type": "STRING"} }
	return map[string]any{
		"type": "OBJECT",
		"properties": map[string]any{
			"verdict": map[string]any{"type": "STRING", "enum": []string{"approve", "request_changes"}},
			"summary": str(),
			"findings": map[string]any{
				"type": "ARRAY",
				"items": map[string]any{
					"type": "OBJECT",
					"properties": map[string]any{
						"severity": map[string]any{"type": "STRING", "enum": []string{"blocker", "major", "minor", "nit"}},
						"path":     str(),
						"line":     map[string]any{"type": "INTEGER", "nullable": true},
						"title":    str(),
						"evidence": str(),
						"fix":      str(),
					},
					"required": []string{"severity", "path", "line", "title", "evidence", "fix"},
				},
			},
		},
		"required": []string{"verdict", "summary", "findings"},
	}
}

// Review sends the pull request to Gemini and returns the parsed verdict. Every failure is an
// error, so the caller fails closed (request_changes) instead of approving.
func (c *GeminiClient) Review(model, effort string, meta map[string]any, diff string) (ModelResult, error) {
	if err := ValidateModel(model); err != nil {
		return ModelResult{}, err
	}
	payload := map[string]any{
		"systemInstruction": map[string]any{"parts": []any{map[string]any{"text": SystemPrompt}}},
		"contents": []any{map[string]any{
			"role":  "user",
			"parts": []any{map[string]any{"text": BuildUserMessage(meta, diff)}},
		}},
		"generationConfig": map[string]any{
			"responseMimeType": "application/json",
			"responseSchema":   ReviewSchema(),
			"maxOutputTokens":  32768,
			"thinkingConfig":   map[string]any{"thinkingLevel": ThinkingLevel(effort)},
		},
	}
	b, _ := json.Marshal(payload)
	sleep := c.Sleep
	if sleep == nil {
		sleep = time.Sleep
	}
	var body []byte
	for attempt := 1; ; attempt++ {
		req, err := http.NewRequest(http.MethodPost, c.BaseURL+"/models/"+model+":generateContent", bytes.NewReader(b))
		if err != nil {
			return ModelResult{}, err
		}
		req.Header.Set("x-goog-api-key", c.APIKey)
		req.Header.Set("Content-Type", "application/json")
		code, raw, err := doRequest(c.HTTP, req)
		if err == nil && !transient(code) {
			if code >= 300 {
				return ModelResult{}, fmt.Errorf("gemini HTTP %d: %s", code, strings.TrimSpace(string(raw)))
			}
			body = raw
			break
		}
		if attempt >= GeminiAttempts {
			if err != nil {
				return ModelResult{}, &unavailableError{fmt.Errorf("%s: %w", model, err)}
			}
			return ModelResult{}, &unavailableError{fmt.Errorf("%s: gemini HTTP %d after %d attempts: %s", model, code, attempt, strings.TrimSpace(string(raw)))}
		}
		sleep(time.Duration(attempt*attempt) * 5 * time.Second)
	}
	var gr struct {
		PromptFeedback struct {
			BlockReason string `json:"blockReason"`
		} `json:"promptFeedback"`
		Candidates []struct {
			FinishReason string `json:"finishReason"`
			Content      struct {
				Parts []struct {
					Text    string `json:"text"`
					Thought bool   `json:"thought"`
				} `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
	}
	if err := json.Unmarshal(body, &gr); err != nil {
		return ModelResult{}, err
	}
	if gr.PromptFeedback.BlockReason != "" {
		return ModelResult{}, fmt.Errorf("gemini blocked the prompt: %s", gr.PromptFeedback.BlockReason)
	}
	if len(gr.Candidates) == 0 {
		return ModelResult{}, fmt.Errorf("gemini returned no candidate")
	}
	cand := gr.Candidates[0]
	switch cand.FinishReason {
	case "MAX_TOKENS":
		return ModelResult{}, fmt.Errorf("the review hit MAX_TOKENS before finishing")
	case "SAFETY", "RECITATION", "BLOCKLIST", "PROHIBITED_CONTENT", "SPII":
		return ModelResult{}, fmt.Errorf("the model declined to review this change (%s)", cand.FinishReason)
	}
	var text strings.Builder
	for _, p := range cand.Content.Parts {
		if !p.Thought {
			text.WriteString(p.Text)
		}
	}
	if strings.TrimSpace(text.String()) == "" {
		return ModelResult{}, fmt.Errorf("no text in model response")
	}
	var res ModelResult
	if err := json.Unmarshal([]byte(text.String()), &res); err != nil {
		return ModelResult{}, err
	}
	if res.Verdict != "approve" && res.Verdict != "request_changes" {
		return ModelResult{}, fmt.Errorf("unknown verdict %q from the model", res.Verdict)
	}
	return res, nil
}

func doRequest(client *http.Client, req *http.Request) (int, []byte, error) {
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	return resp.StatusCode, raw, err
}
