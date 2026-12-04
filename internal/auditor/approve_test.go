package auditor

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func strPtr(s string) *string { return &s }

func docFile(name, patch, status string, add, del int) PRFile {
	if name == "" {
		name = "docs/readme.md"
	}
	if status == "" {
		status = "modified"
	}
	return PRFile{Filename: name, Status: status, Additions: add, Deletions: del, Patch: strPtr(patch)}
}

func greenChecks() []CheckRun {
	return []CheckRun{
		{Name: "audit / gitleaks", Status: "completed", Conclusion: "success"},
		{Name: "audit / repository audit", Status: "completed", Conclusion: "success"},
	}
}

func baseFacts() Facts {
	return Facts{
		State: "open", BaseRef: "main", DefaultBranch: "main",
		HeadRepo: "COPUR/x", BaseRepo: "COPUR/x", Author: "COPUR",
		MergeableState: "clean", Checks: greenChecks(),
		Files: []PRFile{docFile("", "+hello", "", 1, 0)},
	}
}

func TestApproveDecide(t *testing.T) {
	pol := DefaultPolicy()

	t.Run("clean approved", func(t *testing.T) {
		if d := Decide(baseFacts(), pol); d.Verdict != "approve" {
			t.Fatalf("got %+v", d)
		}
	})
	t.Run("draft held", func(t *testing.T) {
		f := baseFacts()
		f.Draft = true
		d := Decide(f, pol)
		if d.Verdict != "hold" || !strings.Contains(d.Reasons[0], "draft") {
			t.Fatalf("got %+v", d)
		}
	})
	t.Run("sensitive paths held", func(t *testing.T) {
		for _, p := range []string{".github/workflows/ci.yml", ".gitleaks.toml", ".auditor-allow", "infra/main.tf", "svc/Dockerfile", "Dockerfile.prod", ".github/CODEOWNERS", "auditor/audit.go"} {
			f := baseFacts()
			f.Files = []PRFile{docFile(p, "+x", "", 1, 0)}
			if d := Decide(f, pol); d.Verdict != "hold" {
				t.Fatalf("%s expected hold, got %+v", p, d)
			}
		}
	})
	t.Run("failed/running/empty checks", func(t *testing.T) {
		f := baseFacts()
		f.Checks = append(f.Checks, CheckRun{Name: "validate", Status: "completed", Conclusion: "failure"})
		if d := Decide(f, pol); d.Verdict != "block" {
			t.Fatalf("expected block, got %+v", d)
		}
		f = baseFacts()
		f.Checks = append(f.Checks, CheckRun{Name: "validate", Status: "in_progress"})
		if d := Decide(f, pol); d.Verdict != "wait" {
			t.Fatalf("expected wait, got %+v", d)
		}
		f = baseFacts()
		f.Checks = nil
		if d := Decide(f, pol); d.Verdict != "wait" {
			t.Fatalf("expected wait on no checks, got %+v", d)
		}
	})
	t.Run("conflict/private key/test skip", func(t *testing.T) {
		f := baseFacts()
		f.Files = []PRFile{docFile("", "+<<<<<<< HEAD", "", 1, 0)}
		if d := Decide(f, pol); d.Verdict != "block" {
			t.Fatalf("expected block on conflict, got %+v", d)
		}
		f = baseFacts()
		f.Files = []PRFile{docFile("", "+-----BEGIN PRIVATE KEY-----", "", 1, 0)}
		if d := Decide(f, pol); d.Verdict != "block" {
			t.Fatalf("expected block on key, got %+v", d)
		}
		f = baseFacts()
		f.Files = []PRFile{docFile("tests/foo_test.go", "+t.Skip(\"later\")", "", 1, 0)}
		if d := Decide(f, pol); d.Verdict != "hold" {
			t.Fatalf("expected hold on skipped test, got %+v", d)
		}
	})
	t.Run("big diff and large patch", func(t *testing.T) {
		f := baseFacts()
		many := make([]PRFile, 101)
		for i := range many {
			many[i] = docFile(fmt.Sprintf("docs/%d.md", i), "+x", "", 1, 0)
		}
		f.Files = many
		if d := Decide(f, pol); d.Verdict != "hold" {
			t.Fatalf("expected hold on 101 files, got %+v", d)
		}
		f = baseFacts()
		f.Files = []PRFile{{Filename: "big.txt", Additions: 10, Patch: nil}}
		if d := Decide(f, pol); d.Verdict != "hold" {
			t.Fatalf("expected hold on uninspectable diff, got %+v", d)
		}
		f = baseFacts()
		f.Files = []PRFile{{Filename: "img/a.png", Additions: 10, Patch: nil}}
		if d := Decide(f, pol); d.Verdict != "approve" {
			t.Fatalf("expected approve on binary image, got %+v", d)
		}
	})
}

func TestHelpersAndMergeRetry(t *testing.T) {
	items, err := ParseStream(`{"a":1}` + "\n" + `{"a":2}` + "\n{\n \"a\": 3\n}\n")
	if err != nil || len(items) != 3 {
		t.Fatalf("got %d, err=%v", len(items), err)
	}
	revs := LatestReviewStates([]ReviewItem{
		{User: struct {
			Login string `json:"login"`
		}{"a"}, State: "CHANGES_REQUESTED", SubmittedAt: "2026-01-01T00:00:00Z"},
		{User: struct {
			Login string `json:"login"`
		}{"a"}, State: "APPROVED", SubmittedAt: "2026-01-02T00:00:00Z"},
		{User: struct {
			Login string `json:"login"`
		}{"b"}, State: "CHANGES_REQUESTED", SubmittedAt: "2026-01-01T00:00:00Z"},
		{User: struct {
			Login string `json:"login"`
		}{"b"}, State: "DISMISSED", SubmittedAt: "2026-01-02T00:00:00Z"},
	})
	if revs["a"] != "APPROVED" || revs["b"] != "" {
		t.Fatalf("unexpected review states %v", revs)
	}

	calls := 0
	sleeps := 0
	ok, sha := MergePR("COPUR/x", 1, "abc", "squash", 5, time.Second, func(args ...string) (int, string, string) {
		calls++
		if calls < 3 {
			return 1, `{"message":"Required status check"}`, "gh: HTTP 405"
		}
		return 0, `{"sha":"m2"}`, ""
	}, func(time.Duration) { sleeps++ })
	if !ok || sha != "m2" || calls != 3 || sleeps != 2 {
		t.Fatalf("unexpected merge outcome ok=%v sha=%q calls=%d sleeps=%d", ok, sha, calls, sleeps)
	}
}

func TestRequiredChecksFiltering(t *testing.T) {
	t.Run("filters out non-required failing, pending, and skipped check-runs and statuses", func(t *testing.T) {
		pol := DefaultPolicy()
		pol.RequiredChecks = []string{"audit / gitleaks", "review / verdict"}

		f := baseFacts()
		f.Checks = []CheckRun{
			{ID: 1, Name: "audit / gitleaks", Status: "completed", Conclusion: "success"},
			{ID: 2, Name: "review / verdict", Status: "completed", Conclusion: "success"},
			{ID: 3, Name: "optional / lint", Status: "completed", Conclusion: "failure"},
			{ID: 4, Name: "optional / slow", Status: "in_progress"},
			{ID: 5, Name: "optional / docs", Status: "completed", Conclusion: "skipped"},
		}
		f.Statuses = []CommitStatus{
			{Context: StatusContext, State: "pending"},
			{Context: "optional/status", State: "failure"},
		}
		d := Decide(f, pol)
		if d.Verdict != "approve" {
			t.Fatalf("expected approve when all required checks pass and only non-required checks fail/run/skip, got %+v", d)
		}
	})

	t.Run("waits when a required check has not reported yet or is in progress", func(t *testing.T) {
		pol := DefaultPolicy()
		pol.RequiredChecks = []string{"audit / gitleaks", "review / verdict"}

		f := baseFacts()
		f.Checks = []CheckRun{
			{ID: 1, Name: "audit / gitleaks", Status: "completed", Conclusion: "success"},
		}
		d := Decide(f, pol)
		if d.Verdict != "wait" || !strings.Contains(strings.Join(d.Reasons, "; "), "review / verdict") {
			t.Fatalf("expected wait for missing required check, got %+v", d)
		}

		f.Checks = nil
		d = Decide(f, pol)
		if d.Verdict != "wait" {
			t.Fatalf("expected wait when no checks reported for required list, got %+v", d)
		}

		f.Checks = []CheckRun{
			{ID: 1, Name: "audit / gitleaks", Status: "completed", Conclusion: "success"},
			{ID: 2, Name: "review / verdict", Status: "in_progress"},
		}
		d = Decide(f, pol)
		if d.Verdict != "wait" || !strings.Contains(d.Reasons[0], "review / verdict") {
			t.Fatalf("expected wait for in-progress required check, got %+v", d)
		}
	})

	t.Run("allows skipped and neutral conclusions for required and unfiltered checks", func(t *testing.T) {
		pol := DefaultPolicy()
		pol.RequiredChecks = []string{"audit / gitleaks", "review / verdict", "codeql / analyze"}

		f := baseFacts()
		f.Checks = []CheckRun{
			{ID: 1, Name: "audit / gitleaks", Status: "completed", Conclusion: "success"},
			{ID: 2, Name: "review / verdict", Status: "completed", Conclusion: "neutral"},
			{ID: 3, Name: "codeql / analyze", Status: "completed", Conclusion: "skipped"},
		}
		if d := Decide(f, pol); d.Verdict != "approve" {
			t.Fatalf("expected approve when required checks are success/neutral/skipped, got %+v", d)
		}

		// Empty required checks preserves all-checks mode and still permits skipped/neutral.
		pol.RequiredChecks = nil
		if d := Decide(f, pol); d.Verdict != "approve" {
			t.Fatalf("expected approve in unfiltered mode with skipped/neutral, got %+v", d)
		}
	})

	t.Run("blocks on required check failure and holds on action_required", func(t *testing.T) {
		pol := DefaultPolicy()
		pol.RequiredChecks = []string{"audit / gitleaks", "review / verdict"}

		f := baseFacts()
		f.Checks = []CheckRun{
			{ID: 1, Name: "audit / gitleaks", Status: "completed", Conclusion: "success"},
			{ID: 2, Name: "review / verdict", Status: "completed", Conclusion: "failure"},
		}
		d := Decide(f, pol)
		if d.Verdict != "block" || !strings.Contains(d.Reasons[0], "review / verdict") {
			t.Fatalf("expected block on required failure, got %+v", d)
		}

		f.Checks[1].Conclusion = "action_required"
		d = Decide(f, pol)
		if d.Verdict != "hold" || !strings.Contains(d.Reasons[0], "needs approval") {
			t.Fatalf("expected hold on action_required, got %+v", d)
		}
	})

	t.Run("only latest check run by ID counts for a check name", func(t *testing.T) {
		pol := DefaultPolicy()
		pol.RequiredChecks = []string{"review / verdict"}

		f := baseFacts()
		f.Checks = []CheckRun{
			{ID: 10, Name: "review / verdict", Status: "completed", Conclusion: "cancelled"},
			{ID: 20, Name: "review / verdict", Status: "completed", Conclusion: "success"},
		}
		if d := Decide(f, pol); d.Verdict != "approve" {
			t.Fatalf("expected approve when newer run succeeded, got %+v", d)
		}

		// Order-independent by ID: older failure after newer success in slice must still approve.
		f.Checks = []CheckRun{
			{ID: 20, Name: "review / verdict", Status: "completed", Conclusion: "success"},
			{ID: 10, Name: "review / verdict", Status: "completed", Conclusion: "failure"},
		}
		if d := Decide(f, pol); d.Verdict != "approve" {
			t.Fatalf("expected approve when highest ID succeeded, got %+v", d)
		}

		// Newer failed re-run must block even if older run succeeded.
		f.Checks = append(f.Checks, CheckRun{ID: 30, Name: "review / verdict", Status: "completed", Conclusion: "failure"})
		if d := Decide(f, pol); d.Verdict != "block" {
			t.Fatalf("expected block when highest ID failed, got %+v", d)
		}
	})

	t.Run("supports required check satisfied via commit status", func(t *testing.T) {
		pol := DefaultPolicy()
		pol.RequiredChecks = []string{"external/gate"}

		f := baseFacts()
		f.Checks = nil
		f.Statuses = []CommitStatus{{Context: "external/gate", State: "success"}}
		if d := Decide(f, pol); d.Verdict != "approve" {
			t.Fatalf("expected approve via matching commit status, got %+v", d)
		}

		f.Statuses = []CommitStatus{{Context: "external/gate", State: "pending"}}
		if d := Decide(f, pol); d.Verdict != "wait" {
			t.Fatalf("expected wait on pending required commit status, got %+v", d)
		}

		f.Statuses = []CommitStatus{{Context: "external/gate", State: "failure"}}
		if d := Decide(f, pol); d.Verdict != "block" {
			t.Fatalf("expected block on failing required commit status, got %+v", d)
		}
	})

	t.Run("parseCommaList preserves spaces inside check names and deduplicates", func(t *testing.T) {
		got := parseCommaList(" audit / gitleaks , , review / verdict , audit / gitleaks ,  ")
		want := []string{"audit / gitleaks", "review / verdict"}
		if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
			t.Fatalf("got %#v, want %#v", got, want)
		}
		if empty := parseCommaList(" , , "); len(empty) != 0 {
			t.Fatalf("expected empty slice, got %#v", empty)
		}
	})
}

func TestRunApproveCLIWith(t *testing.T) {
	makeRunner := func(headSHA, checksJSON, statusesJSON string, mergeRC int) (CmdRunner, *[]string) {
		var calls []string
		return func(args ...string) (int, string, string) {
			calls = append(calls, strings.Join(args, " "))
			if len(args) >= 3 && args[0] == "api" && args[1] == "-X" && args[2] == "PUT" {
				if mergeRC == 0 {
					return 0, `{"sha":"merged123"}`, ""
				}
				return mergeRC, `{"message":"merge refused"}`, "gh: HTTP 422"
			}
			if len(args) >= 3 && args[0] == "api" && args[1] == "-X" && args[2] == "POST" {
				return 0, `{}`, ""
			}
			if len(args) >= 2 && args[0] == "api" && args[1] == "graphql" {
				return 0, `{"data":{"repository":{"pullRequest":{"reviewThreads":{"nodes":[]}}}}}`, ""
			}
			for _, a := range args {
				switch {
				case a == "repos/COPUR/x/pulls/7":
					return 0, fmt.Sprintf(`{"state":"open","merged":false,"draft":false,"head":{"sha":%q,"repo":{"full_name":"COPUR/x"}},"base":{"ref":"main","repo":{"full_name":"COPUR/x"}},"user":{"login":"COPUR"},"labels":[],"mergeable_state":"clean"}`, headSHA), ""
				case a == "repos/COPUR/x":
					return 0, `{"default_branch":"main"}`, ""
				case strings.Contains(a, "/pulls/7/files"):
					return 0, `{"filename":"docs/a.md","status":"modified","additions":1,"deletions":0,"patch":"+ok"}` + "\n", ""
				case strings.Contains(a, "/pulls/7/reviews"):
					return 0, "", ""
				case strings.Contains(a, "/check-runs"):
					return 0, checksJSON, ""
				case strings.Contains(a, "/status"):
					return 0, statusesJSON, ""
				}
			}
			return 1, "", "unexpected gh call"
		}, &calls
	}

	t.Run("flag validation errors", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		if rc := runApproveCLIWith([]string{"--bad-flag"}, &out, &errBuf, nil, nil); rc != 2 {
			t.Fatalf("expected exit 2 on bad flag, got %d", rc)
		}
		if rc := runApproveCLIWith([]string{"--repo", "COPUR/x"}, &out, &errBuf, nil, nil); rc != 2 {
			t.Fatalf("expected exit 2 on missing required args, got %d", rc)
		}
	})

	t.Run("CLI honors --required-checks and ignores non-required failure and own running check", func(t *testing.T) {
		checks := strings.Join([]string{
			`{"id":1,"name":"audit / gitleaks","status":"completed","conclusion":"success","details_url":"https://example/actions/runs/1/job/1"}`,
			`{"id":2,"name":"review / verdict","status":"completed","conclusion":"success","details_url":"https://example/actions/runs/2/job/1"}`,
			`{"id":3,"name":"optional / lint","status":"completed","conclusion":"failure","details_url":"https://example/actions/runs/3/job/1"}`,
			`{"id":4,"name":"ci-approver","status":"in_progress","conclusion":"","details_url":"https://example/actions/runs/999/job/1"}`,
		}, "\n")
		runner, calls := makeRunner("deadbeef", checks, `{"statuses":[]}`, 0)

		summaryFile := filepath.Join(t.TempDir(), "summary.md")
		t.Setenv("GITHUB_STEP_SUMMARY", summaryFile)

		var out, errBuf bytes.Buffer
		rc := runApproveCLIWith([]string{
			"--repo", "COPUR/x",
			"--pr", "7",
			"--sha", "deadbeef",
			"--run-id", "999",
			"--required-checks", "audit / gitleaks, review / verdict",
			"--merge", "true",
			"--target-url", "https://example/runs/999",
		}, &out, &errBuf, runner, func(time.Duration) {})
		if rc != 0 {
			t.Fatalf("expected rc=0, got %d; out=%s err=%s", rc, out.String(), errBuf.String())
		}
		if !strings.Contains(out.String(), "### ci-approver: APPROVE") || !strings.Contains(out.String(), "Merged as `merged123`") {
			t.Fatalf("unexpected stdout: %s", out.String())
		}
		summaryBytes, err := os.ReadFile(summaryFile)
		if err != nil || !strings.Contains(string(summaryBytes), "### ci-approver: APPROVE") {
			t.Fatalf("expected summary written, err=%v content=%q", err, string(summaryBytes))
		}
		_ = calls
	})

	t.Run("CLI blocks when required check fails", func(t *testing.T) {
		checks := strings.Join([]string{
			`{"id":1,"name":"audit / gitleaks","status":"completed","conclusion":"success","details_url":""}`,
			`{"id":2,"name":"review / verdict","status":"completed","conclusion":"failure","details_url":""}`,
		}, "\n")
		runner, _ := makeRunner("deadbeef", checks, `{"statuses":[]}`, 0)
		var out, errBuf bytes.Buffer
		rc := runApproveCLIWith([]string{
			"--repo", "COPUR/x",
			"--pr", "7",
			"--sha", "deadbeef",
			"--required-checks", "audit / gitleaks, review / verdict",
		}, &out, &errBuf, runner, func(time.Duration) {})
		if rc != 1 || !strings.Contains(out.String(), "### ci-approver: BLOCK") {
			t.Fatalf("expected rc=1 BLOCK, got rc=%d out=%s", rc, out.String())
		}
	})

	t.Run("CLI times out waiting for missing required check when wait-minutes=0", func(t *testing.T) {
		checks := `{"id":1,"name":"audit / gitleaks","status":"completed","conclusion":"success","details_url":""}`
		runner, _ := makeRunner("deadbeef", checks, `{"statuses":[]}`, 0)
		var out, errBuf bytes.Buffer
		rc := runApproveCLIWith([]string{
			"--repo", "COPUR/x",
			"--pr", "7",
			"--sha", "deadbeef",
			"--wait-minutes", "0",
			"--required-checks", "audit / gitleaks, review / verdict",
		}, &out, &errBuf, runner, func(time.Duration) {})
		if rc != 0 || !strings.Contains(out.String(), "timed out waiting") || !strings.Contains(out.String(), "review / verdict") {
			t.Fatalf("expected hold timeout for missing required check, got rc=%d out=%s", rc, out.String())
		}
	})

	t.Run("CLI holds when head commit moved or merge=false or merge refused", func(t *testing.T) {
		checks := `{"id":1,"name":"audit / gitleaks","status":"completed","conclusion":"success","details_url":""}`

		runnerMoved, _ := makeRunner("other-sha", checks, `{"statuses":[]}`, 0)
		var out, errBuf bytes.Buffer
		rc := runApproveCLIWith([]string{"--repo", "COPUR/x", "--pr", "7", "--sha", "deadbeef"}, &out, &errBuf, runnerMoved, func(time.Duration) {})
		if rc != 0 || !strings.Contains(out.String(), "head commit moved") {
			t.Fatalf("expected head commit moved hold, got rc=%d out=%s", rc, out.String())
		}

		runnerNoMerge, _ := makeRunner("deadbeef", checks, `{"statuses":[]}`, 0)
		out.Reset()
		rc = runApproveCLIWith([]string{"--repo", "COPUR/x", "--pr", "7", "--sha", "deadbeef", "--merge", "false"}, &out, &errBuf, runnerNoMerge, func(time.Duration) {})
		if rc != 0 || !strings.Contains(out.String(), "Merging is switched off") {
			t.Fatalf("expected merge=false note, got rc=%d out=%s", rc, out.String())
		}

		runnerRefused, _ := makeRunner("deadbeef", checks, `{"statuses":[]}`, 1)
		out.Reset()
		rc = runApproveCLIWith([]string{"--repo", "COPUR/x", "--pr", "7", "--sha", "deadbeef", "--merge", "true"}, &out, &errBuf, runnerRefused, func(time.Duration) {})
		if rc != 0 || !strings.Contains(out.String(), "GitHub refused the merge") {
			t.Fatalf("expected merge refused hold, got rc=%d out=%s", rc, out.String())
		}
	})

	t.Run("CLI polls while required check pending then approves on second poll", func(t *testing.T) {
		pollCount := 0
		var slept []time.Duration
		runner := func(args ...string) (int, string, string) {
			if len(args) >= 3 && args[0] == "api" && args[1] == "-X" && args[2] == "POST" {
				return 0, `{}`, ""
			}
			if len(args) >= 2 && args[0] == "api" && args[1] == "graphql" {
				return 0, `{"data":{"repository":{"pullRequest":{"reviewThreads":{"nodes":[{"isResolved":false,"isOutdated":true}]}}}}}`, ""
			}
			for _, a := range args {
				switch {
				case a == "repos/COPUR/x/pulls/7":
					return 0, `{"state":"open","merged":false,"draft":false,"head":{"sha":"deadbeef","repo":{"full_name":"COPUR/x"}},"base":{"ref":"main","repo":{"full_name":"COPUR/x"}},"user":{"login":"COPUR"},"labels":[],"mergeable_state":"clean"}`, ""
				case a == "repos/COPUR/x":
					return 0, `{"default_branch":"main"}`, ""
				case strings.Contains(a, "/pulls/7/files"):
					return 0, `{"filename":"docs/a.md","status":"modified","additions":1,"deletions":0,"patch":"+ok"}` + "\n", ""
				case strings.Contains(a, "/pulls/7/reviews"):
					return 0, "", ""
				case strings.Contains(a, "/check-runs"):
					pollCount++
					if pollCount == 1 {
						return 0, `{"id":1,"name":"review / verdict","status":"in_progress","conclusion":"","details_url":""}`, ""
					}
					return 0, `{"id":1,"name":"review / verdict","status":"completed","conclusion":"success","details_url":""}`, ""
				case strings.Contains(a, "/status"):
					return 0, `{"statuses":[]}`, ""
				}
			}
			return 1, "", "unexpected"
		}
		var out, errBuf bytes.Buffer
		rc := runApproveCLIWith([]string{
			"--repo", "COPUR/x",
			"--pr", "7",
			"--sha", "deadbeef",
			"--wait-minutes", "25",
			"--merge", "false",
			"--required-checks", "review / verdict",
		}, &out, &errBuf, runner, func(d time.Duration) { slept = append(slept, d) })
		if rc != 0 || pollCount != 2 || len(slept) != 1 || !strings.Contains(out.String(), "### ci-approver: APPROVE") {
			t.Fatalf("expected 1 sleep then approve, rc=%d poll=%d slept=%v out=%s", rc, pollCount, slept, out.String())
		}
	})

	t.Run("CLI returns 1 when gather fails and setStatusWith handles long desc and errors", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		failRunner := func(args ...string) (int, string, string) {
			return 1, "", "api down"
		}
		if rc := runApproveCLIWith([]string{"--repo", "COPUR/x", "--pr", "7", "--sha", "deadbeef"}, &out, &errBuf, failRunner, func(time.Duration) {}); rc != 1 {
			t.Fatalf("expected rc=1 on gather error, got %d", rc)
		}
		if !strings.Contains(out.String(), "::warning::could not set the ci-approver status") {
			t.Fatalf("expected setStatus warning, got %s", out.String())
		}

		longDesc := strings.Repeat("a", 180)
		var postedDesc string
		captureRunner := func(args ...string) (int, string, string) {
			for _, a := range args {
				if strings.HasPrefix(a, "description=") {
					postedDesc = strings.TrimPrefix(a, "description=")
				}
			}
			return 0, `{}`, ""
		}
		out.Reset()
		setStatusWith("COPUR/x", "deadbeef", "pending", longDesc, "", &out, captureRunner)
		if len(postedDesc) != 140 {
			t.Fatalf("expected description truncated to 140 chars, got %d", len(postedDesc))
		}
	})
}

func TestApprovePolicyAndGatherEdgeCases(t *testing.T) {
	pol := DefaultPolicy()

	t.Run("non-open, stacked, fork, untrusted, labels, threads, mergeable, review states", func(t *testing.T) {
		f := baseFacts()
		f.State = "closed"
		if d := Decide(f, pol); d.Verdict != "hold" {
			t.Fatalf("expected hold on closed PR, got %+v", d)
		}

		f = baseFacts()
		f.BaseRef = "release/v1"
		if d := Decide(f, pol); d.Verdict != "hold" || !strings.Contains(d.Reasons[0], "stacked") {
			t.Fatalf("expected hold on stacked PR, got %+v", d)
		}

		f = baseFacts()
		f.HeadRepo = "fork/x"
		if d := Decide(f, pol); d.Verdict != "hold" || !strings.Contains(d.Reasons[0], "fork") {
			t.Fatalf("expected hold on fork PR, got %+v", d)
		}

		f = baseFacts()
		f.Author = "stranger"
		if d := Decide(f, pol); d.Verdict != "hold" || !strings.Contains(d.Reasons[0], "trusted") {
			t.Fatalf("expected hold on untrusted author, got %+v", d)
		}

		f = baseFacts()
		f.Labels = []string{"hold"}
		if d := Decide(f, pol); d.Verdict != "hold" || !strings.Contains(d.Reasons[0], "label") {
			t.Fatalf("expected hold on hold label, got %+v", d)
		}

		f = baseFacts()
		f.UnresolvedThreads = 2
		if d := Decide(f, pol); d.Verdict != "hold" || !strings.Contains(d.Reasons[0], "unresolved") {
			t.Fatalf("expected hold on unresolved threads, got %+v", d)
		}

		f = baseFacts()
		f.ReviewStates = map[string]string{"alice": "CHANGES_REQUESTED"}
		if d := Decide(f, pol); d.Verdict != "block" || !strings.Contains(d.Reasons[0], "changes requested") {
			t.Fatalf("expected block on changes requested, got %+v", d)
		}

		f = baseFacts()
		f.MergeableState = "dirty"
		if d := Decide(f, pol); d.Verdict != "block" || !strings.Contains(d.Reasons[0], "merge conflict") {
			t.Fatalf("expected block on dirty mergeable, got %+v", d)
		}

		f = baseFacts()
		f.MergeableState = "unknown"
		if d := Decide(f, pol); d.Verdict != "wait" || !strings.Contains(d.Reasons[0], "mergeability") {
			t.Fatalf("expected wait on unknown mergeable, got %+v", d)
		}
	})

	t.Run("unfiltered action_required and commit statuses", func(t *testing.T) {
		f := baseFacts()
		f.Checks = []CheckRun{{Name: "gate", Status: "completed", Conclusion: "action_required"}}
		if d := Decide(f, pol); d.Verdict != "hold" {
			t.Fatalf("expected hold on action_required, got %+v", d)
		}

		f = baseFacts()
		f.Statuses = []CommitStatus{{Context: "ci/ext", State: "failure"}}
		if d := Decide(f, pol); d.Verdict != "block" {
			t.Fatalf("expected block on failing status, got %+v", d)
		}

		f = baseFacts()
		f.Statuses = []CommitStatus{{Context: "ci/ext", State: "pending"}}
		if d := Decide(f, pol); d.Verdict != "wait" {
			t.Fatalf("expected wait on pending status, got %+v", d)
		}
	})

	t.Run("InspectFiles truncation, max lines, and removed test", func(t *testing.T) {
		f := baseFacts()
		f.Files = []PRFile{
			docFile(".github/workflows/1.yml", "+x", "", 1, 0),
			docFile(".github/workflows/2.yml", "+x", "", 1, 0),
			docFile(".github/workflows/3.yml", "+x", "", 1, 0),
			docFile(".github/workflows/4.yml", "+x", "", 1, 0),
			docFile(".github/workflows/5.yml", "+x", "", 1, 0),
			docFile(".github/workflows/6.yml", "+x", "", 1, 0),
			docFile("tests/gone_test.go", "", "removed", 0, 3005),
		}
		d := Decide(f, pol)
		joined := strings.Join(d.Reasons, "; ")
		if d.Verdict != "hold" || !strings.Contains(joined, "and 1 more") || !strings.Contains(joined, "lines changed") || !strings.Contains(joined, "removes test file") {
			t.Fatalf("unexpected InspectFiles reasons: %+v", d)
		}
	})

	t.Run("gatherWith error branches and unresolved thread counting", func(t *testing.T) {
		endpoints := []string{
			"repos/COPUR/x/pulls/7",
			"repos/COPUR/x",
			"/pulls/7/files",
			"/pulls/7/reviews",
			"/check-runs",
			"/status",
			"graphql",
		}
		for _, failOn := range endpoints {
			runner := func(args ...string) (int, string, string) {
				joined := strings.Join(args, " ")
				if strings.Contains(joined, failOn) && !(failOn == "repos/COPUR/x" && strings.Contains(joined, "pulls/7")) {
					return 1, "", "boom"
				}
				switch {
				case strings.Contains(joined, "repos/COPUR/x/pulls/7 "):
					return 0, `{"state":"open","head":{"sha":"abc"},"base":{"ref":"main","repo":{"full_name":"COPUR/x"}},"user":{"login":"COPUR"}}`, ""
				case joined == "api repos/COPUR/x":
					return 0, `{"default_branch":"main"}`, ""
				case strings.Contains(joined, "/pulls/7/files"):
					return 0, "", ""
				case strings.Contains(joined, "/pulls/7/reviews"):
					return 0, "", ""
				case strings.Contains(joined, "/check-runs"):
					return 0, "", ""
				case strings.Contains(joined, "/status"):
					return 0, `{"statuses":[]}`, ""
				case strings.Contains(joined, "graphql"):
					return 0, `{"data":{"repository":{"pullRequest":{"reviewThreads":{"nodes":[{"isResolved":false,"isOutdated":false}]}}}}}`, ""
				}
				return 0, `{"state":"open","head":{"sha":"abc"},"base":{"ref":"main","repo":{"full_name":"COPUR/x"}},"user":{"login":"COPUR"}}`, ""
			}
			if _, err := gatherWith("COPUR/x", 7, "", runner); err == nil {
				t.Fatalf("expected gatherWith to fail on %s", failOn)
			}
		}

		// Happy path verifies unresolved thread count and mergeable fallback to unknown.
		okRunner := func(args ...string) (int, string, string) {
			joined := strings.Join(args, " ")
			switch {
			case joined == "api repos/COPUR/x/pulls/7":
				return 0, `{"state":"open","head":{"sha":"abc"},"base":{"ref":"main","repo":{"full_name":"COPUR/x"}},"user":{"login":"COPUR"}}`, ""
			case joined == "api repos/COPUR/x":
				return 0, `{"default_branch":"main"}`, ""
			case strings.Contains(joined, "/pulls/7/reviews"):
				return 0, `{"user":{"login":"rev"},"state":"APPROVED","submitted_at":"2026-01-01T00:00:00Z"}` + "\n", ""
			case strings.Contains(joined, "/status"):
				return 0, `{"statuses":[]}`, ""
			case strings.Contains(joined, "graphql"):
				return 0, `{"data":{"repository":{"pullRequest":{"reviewThreads":{"nodes":[{"isResolved":false,"isOutdated":false},{"isResolved":true,"isOutdated":false}]}}}}}`, ""
			default:
				return 0, "", ""
			}
		}
		facts, err := gatherWith("COPUR/x", 7, "", okRunner)
		if err != nil || facts.UnresolvedThreads != 1 || facts.MergeableState != "unknown" || facts.ReviewStates["rev"] != "APPROVED" {
			t.Fatalf("unexpected facts=%+v err=%v", facts, err)
		}
	})
}

func TestDefaultRunnerAndRunApproveCLI(t *testing.T) {
	binDir := t.TempDir()
	ghPath := filepath.Join(binDir, "gh")
	script := `#!/bin/sh
echo "fake-gh:$*"
exit 1
`
	if err := os.WriteFile(ghPath, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	rc, outStr, _ := defaultRunner("version")
	if rc != 1 || !strings.Contains(outStr, "fake-gh:version") {
		t.Fatalf("expected defaultRunner to execute fake gh, rc=%d out=%q", rc, outStr)
	}

	var out, errBuf bytes.Buffer
	if exitCode := RunApproveCLI([]string{"--repo", "COPUR/x", "--pr", "7", "--sha", "abc"}, &out, &errBuf); exitCode != 1 {
		t.Fatalf("expected RunApproveCLI exit 1 with failing gh, got %d", exitCode)
	}
}

func TestStaleCommitReviewsIgnoredAndLatestEvaluated(t *testing.T) {
	rev := func(id int64, login, state, commitID, ts string) ReviewItem {
		var r ReviewItem
		r.ID = id
		r.User.Login = login
		r.State = state
		r.CommitID = commitID
		r.SubmittedAt = ts
		return r
	}

	t.Run("ignores older commit CHANGES_REQUESTED and keeps latest on headSHA", func(t *testing.T) {
		reviews := []ReviewItem{
			rev(1, "github-actions[bot]", "CHANGES_REQUESTED", "oldsha1", "2026-01-01T00:00:00Z"),
			rev(2, "github-actions[bot]", "APPROVED", "newsha", "2026-01-02T00:00:00Z"),
			rev(3, "other-bot[bot]", "CHANGES_REQUESTED", "oldsha0", "2026-01-01T00:00:00Z"),
			// Equal timestamp on headSHA: higher ID wins.
			rev(10, "alice", "CHANGES_REQUESTED", "newsha", "2026-01-02T01:00:00Z"),
			rev(11, "alice", "APPROVED", "newsha", "2026-01-02T01:00:00Z"),
			// COMMENTED on same commit must NOT erase CHANGES_REQUESTED.
			rev(12, "bob", "CHANGES_REQUESTED", "newsha", "2026-01-02T02:00:00Z"),
			rev(13, "bob", "COMMENTED", "newsha", "2026-01-02T03:00:00Z"),
		}
		states := LatestReviewStatesForHead(reviews, "newsha")
		if states["github-actions[bot]"] != "APPROVED" {
			t.Fatalf("expected github-actions[bot] APPROVED, got %v", states)
		}
		if _, exists := states["other-bot[bot]"]; exists {
			t.Fatalf("expected old-commit review from other-bot[bot] ignored, got %v", states)
		}
		if states["alice"] != "APPROVED" {
			t.Fatalf("expected alice APPROVED by latest ID, got %v", states)
		}
		if states["bob"] != "CHANGES_REQUESTED" {
			t.Fatalf("expected bob CHANGES_REQUESTED preserved across COMMENTED, got %v", states)
		}
	})

	t.Run("Decide uses Facts.Reviews filtered by HeadSHA", func(t *testing.T) {
		pol := DefaultPolicy()
		f := baseFacts()
		f.HeadSHA = "newsha"
		f.ReviewStates = nil
		f.Reviews = []ReviewItem{
			rev(1, "github-actions[bot]", "CHANGES_REQUESTED", "oldsha", "2026-01-01T00:00:00Z"),
			rev(2, "github-actions[bot]", "APPROVED", "newsha", "2026-01-02T00:00:00Z"),
		}
		if d := Decide(f, pol); d.Verdict != "approve" {
			t.Fatalf("expected approve when old CHANGES_REQUESTED superseded on newsha, got %+v", d)
		}

		f.Reviews = append(f.Reviews, rev(3, "alice", "CHANGES_REQUESTED", "oldsha", "2026-01-03T00:00:00Z"))
		if d := Decide(f, pol); d.Verdict != "block" || !strings.Contains(d.Reasons[0], "alice") {
			t.Fatalf("expected fail-closed block when human CHANGES_REQUESTED on older commit is not dismissed/approved, got %+v", d)
		}

		// When the same human later approves on newsha, only the latest review per reviewer counts.
		f.Reviews = append(f.Reviews, rev(4, "alice", "APPROVED", "newsha", "2026-01-04T00:00:00Z"))
		if d := Decide(f, pol); d.Verdict != "approve" {
			t.Fatalf("expected approve after human later approved on newsha, got %+v", d)
		}
	})

	t.Run("gatherWith filters out older commit reviews while blocking on headSHA reviews", func(t *testing.T) {
		runner := func(args ...string) (int, string, string) {
			joined := strings.Join(args, " ")
			switch {
			case joined == "api repos/COPUR/x/pulls/7":
				return 0, `{"state":"open","head":{"sha":"headnew","repo":{"full_name":"COPUR/x"}},"base":{"ref":"main","repo":{"full_name":"COPUR/x"}},"user":{"login":"COPUR"},"mergeable_state":"clean"}`, ""
			case joined == "api repos/COPUR/x":
				return 0, `{"default_branch":"main"}`, ""
			case strings.Contains(joined, "/pulls/7/reviews"):
				if !strings.Contains(joined, "commit_id") {
					return 1, "", "expected commit_id in jq projection"
				}
				return 0, strings.Join([]string{
					`{"id":10,"user":{"login":"github-actions[bot]"},"state":"CHANGES_REQUESTED","commit_id":"headold","submitted_at":"2026-01-01T00:00:00Z"}`,
					`{"id":11,"user":{"login":"github-actions[bot]"},"state":"COMMENTED","commit_id":"headnew","submitted_at":"2026-01-02T00:00:00Z"}`,
				}, "\n"), ""
			case strings.Contains(joined, "/status"):
				return 0, `{"statuses":[]}`, ""
			case strings.Contains(joined, "graphql"):
				return 0, `{"data":{"repository":{"pullRequest":{"reviewThreads":{"nodes":[]}}}}}`, ""
			default:
				return 0, "", ""
			}
		}
		facts, err := gatherWith("COPUR/x", 7, "", runner)
		if err != nil {
			t.Fatalf("gatherWith failed: %v", err)
		}
		if facts.ReviewStates["github-actions[bot]"] == "CHANGES_REQUESTED" {
			t.Fatalf("expected stale headold CHANGES_REQUESTED ignored, got %v", facts.ReviewStates)
		}
		facts.Checks = []CheckRun{{ID: 1, Name: "review / verdict", Status: "completed", Conclusion: "success"}}
		pol := DefaultPolicy()
		pol.RequiredChecks = []string{"review / verdict"}
		if d := Decide(facts, pol); d.Verdict != "approve" {
			t.Fatalf("expected approve with required checks green and stale old-commit review ignored, got %+v", d)
		}
	})
}
