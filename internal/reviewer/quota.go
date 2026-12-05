package reviewer

// Review-bot quota protection (proposal t99u). Cuts Gemini requests without weakening the required check:
//   - one model verdict per head SHA: a rerun, an `edited` (body) event or a `reopened` event on an already
//     reviewed SHA re-emits the recorded verdict (same exit code) without calling the model;
//   - quota exhaustion (429/5xx after all retries and fallbacks) no longer posts REQUEST_CHANGES: the PR gets
//     the `infra-blocked` label and the CLI exits with ExitInfraBlocked so the workflow can end the run as
//     cancelled (not success, so branch protection still blocks the merge) and a sweeper re-runs it after reset.

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
)

// ExitInfraBlocked is returned when the model stayed unavailable (quota or outage). It is never a pass.
const ExitInfraBlocked = 3

// InfraBlockedLabel marks PRs whose review waits for model quota.
const InfraBlockedLabel = "infra-blocked"

var markerRE = regexp.MustCompile(`<!-- pnc-verdict sha=([0-9A-Za-z]{7,64}) title=([0-9a-f]{12}) state=([a-z_]+) -->`)

func titleHash(title string) string {
	h := sha256.Sum256([]byte(strings.TrimSpace(title)))
	return hex.EncodeToString(h[:])[:12]
}

// verdictMarker is appended to every posted review so the next run on the same SHA can reuse it.
func verdictMarker(headSHA, title, state string) string {
	return fmt.Sprintf("\n<!-- pnc-verdict sha=%s title=%s state=%s -->", headSHA, titleHash(title), state)
}

// cachedVerdict returns the verdict already recorded for this head SHA and title, if any.
// A changed title is not cached because the requirement-ID title check must run again.
func cachedVerdict(deps Deps, repo string, pr PRPayload) (string, bool) {
	if deps.ListReviews == nil || pr.Head.SHA == "" {
		return "", false
	}
	revs, _, err := deps.ListReviews(fmt.Sprintf("/repos/%s/pulls/%d/reviews?per_page=100", repo, pr.Number))
	if err != nil {
		return "", false
	}
	state, found := "", false
	for _, r := range revs { // oldest first: keep the latest matching marker
		body, _ := r["body"].(string)
		commit, _ := r["commit_id"].(string)
		m := markerRE.FindStringSubmatch(body)
		if m == nil || commit != pr.Head.SHA || m[1] != pr.Head.SHA || m[2] != titleHash(pr.Title) {
			continue
		}
		if r["state"] == "DISMISSED" {
			continue
		}
		// only the reviewer's own reviews count: a marker pasted by a person must never approve
		user, _ := r["user"].(map[string]any)
		if login, _ := user["login"].(string); login != "github-actions[bot]" {
			continue
		}
		state, found = m[3], true
	}
	return state, found
}

func isUnavailable(err error) bool {
	var u *unavailableError
	return errors.As(err, &u)
}

func setInfraBlocked(deps Deps, repo string, number int, on bool) {
	if deps.GitHubReq == nil {
		return
	}
	if on {
		_, _, _ = deps.GitHubReq(http.MethodPost, fmt.Sprintf("/repos/%s/issues/%d/labels", repo, number), map[string]any{"labels": []string{InfraBlockedLabel}})
		return
	}
	_, _, _ = deps.GitHubReq(http.MethodDelete, fmt.Sprintf("/repos/%s/issues/%d/labels/%s", repo, number, InfraBlockedLabel), nil)
}

func hasLabel(pr PRPayload, name string) bool {
	for _, l := range pr.Labels {
		if l.Name == name {
			return true
		}
	}
	return false
}
