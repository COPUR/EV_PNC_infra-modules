package auditor

import (
	"fmt"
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
