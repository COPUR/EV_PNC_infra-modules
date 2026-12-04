package reviewer

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(cmd.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.invalid",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.invalid")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// The CI job runs `go -C .reviewer-src run ...`, so the process starts inside the reviewer
// checkout, not the pull request checkout. Git must still run in GITHUB_WORKSPACE, where the
// base and head commits exist; otherwise every review fails with "exit status 128".
func TestGitCommandsRunInGitHubWorkspaceNotProcessDir(t *testing.T) {
	pr := t.TempDir()
	runGit(t, pr, "init", "-q", "-b", "main")
	runGit(t, pr, "commit", "-q", "--allow-empty", "-m", "base")
	base := runGit(t, pr, "rev-parse", "HEAD")
	runGit(t, pr, "commit", "-q", "--allow-empty", "-m", "feat(x): head")
	head := runGit(t, pr, "rev-parse", "HEAD")

	other := t.TempDir()
	runGit(t, other, "init", "-q", "-b", "main")

	t.Chdir(other)
	t.Setenv("GITHUB_WORKSPACE", pr)

	subjects, err := gitCommitSubjects(base, head)
	if err != nil {
		t.Fatalf("git ran outside GITHUB_WORKSPACE: %v", err)
	}
	if len(subjects) != 1 || subjects[0] != "feat(x): head" {
		t.Fatalf("subjects = %q", subjects)
	}
	if _, err := gitChangedPaths(base, head); err != nil {
		t.Fatalf("changed paths: %v", err)
	}
}

func TestGitCommandsUseProcessDirWhenWorkspaceUnset(t *testing.T) {
	pr := t.TempDir()
	runGit(t, pr, "init", "-q", "-b", "main")
	runGit(t, pr, "commit", "-q", "--allow-empty", "-m", "base")
	t.Chdir(pr)
	t.Setenv("GITHUB_WORKSPACE", "")
	if _, err := gitChangedPaths("HEAD", "HEAD"); err != nil {
		t.Fatalf("local run without GITHUB_WORKSPACE: %v", err)
	}
}

func TestGitDiffTextAndErrors(t *testing.T) {
	pr := t.TempDir()
	runGit(t, pr, "init", "-q", "-b", "main")
	runGit(t, pr, "commit", "-q", "--allow-empty", "-m", "base")
	base := runGit(t, pr, "rev-parse", "HEAD")
	t.Setenv("GITHUB_WORKSPACE", pr)
	if _, err := gitDiffText(base, base); err != nil {
		t.Fatalf("diff: %v", err)
	}
	if _, err := gitChangedPaths("nope1", "nope2"); err == nil {
		t.Fatal("expected error for unknown revisions")
	}
	if _, err := gitCommitSubjects("nope1", "nope2"); err == nil {
		t.Fatal("expected error for unknown revisions")
	}
}

func setupDivergedOriginAndHeadOnlyClone(t *testing.T, allowSHA1InWant string) (origin, pr, base, head string) {
	t.Helper()
	origin = t.TempDir()
	runGit(t, origin, "init", "-q", "--bare", "-b", "main")
	if allowSHA1InWant != "" {
		runGit(t, origin, "config", "uploadpack.allowReachableSHA1InWant", allowSHA1InWant)
	}

	work := t.TempDir()
	runGit(t, work, "clone", "-q", origin, ".")
	runGit(t, work, "checkout", "-q", "-B", "main")
	if err := os.WriteFile(filepath.Join(work, "a.txt"), []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, work, "add", "a.txt")
	runGit(t, work, "commit", "-q", "-m", "chore: base")
	runGit(t, work, "push", "-q", "origin", "main")

	runGit(t, work, "checkout", "-q", "-b", "feat")
	if err := os.WriteFile(filepath.Join(work, "b.txt"), []byte("two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, work, "add", "b.txt")
	runGit(t, work, "commit", "-q", "-m", "feat(x): add b")
	head = runGit(t, work, "rev-parse", "HEAD")
	runGit(t, work, "push", "-q", "origin", "feat")

	// Advance main so base is no longer an ancestor of head (mirrors main moving after PR creation).
	runGit(t, work, "checkout", "-q", "main")
	if err := os.WriteFile(filepath.Join(work, "c.txt"), []byte("three\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, work, "add", "c.txt")
	runGit(t, work, "commit", "-q", "-m", "chore: advance main")
	base = runGit(t, work, "rev-parse", "HEAD")
	runGit(t, work, "push", "-q", "origin", "main")

	// Simulate actions/checkout with ref: pr.Head.SHA (base is absent locally).
	pr = t.TempDir()
	runGit(t, pr, "init", "-q", "-b", "main")
	runGit(t, pr, "remote", "add", "origin", origin)
	runGit(t, pr, "fetch", "-q", "--no-tags", "origin", head)
	runGit(t, pr, "checkout", "-q", head)
	return origin, pr, base, head
}

func TestGitCommandsFetchMissingBaseCommitFromOrigin(t *testing.T) {
	_, pr, base, head := setupDivergedOriginAndHeadOnlyClone(t, "true")
	t.Setenv("GITHUB_WORKSPACE", pr)
	t.Setenv("GITHUB_TOKEN", "")

	paths, err := gitChangedPaths(base, head)
	if err != nil {
		t.Fatalf("gitChangedPaths failed with missing base commit: %v", err)
	}
	if len(paths) != 1 || paths[0] != "b.txt" {
		t.Fatalf("paths = %q, want [b.txt]", paths)
	}
	diff, err := gitDiffText(base, head)
	if err != nil || !strings.Contains(diff, "b.txt") {
		t.Fatalf("gitDiffText err=%v diff=%q", err, diff)
	}
	subjects, err := gitCommitSubjects(base, head)
	if err != nil || len(subjects) != 1 || subjects[0] != "feat(x): add b" {
		t.Fatalf("gitCommitSubjects err=%v subjects=%q", err, subjects)
	}
}

func TestGitCommandsFetchFallbackAndTokenEnv(t *testing.T) {
	_, pr, base, head := setupDivergedOriginAndHeadOnlyClone(t, "false")
	t.Setenv("GITHUB_WORKSPACE", pr)
	t.Setenv("GITHUB_TOKEN", "test-token")

	paths, err := gitChangedPaths(base, head)
	if err != nil {
		t.Fatalf("fallback fetch failed: %v", err)
	}
	if len(paths) != 1 || paths[0] != "b.txt" {
		t.Fatalf("paths = %q, want [b.txt]", paths)
	}
	if _, err := gitDiffText("missing-base", head); err == nil {
		t.Fatal("expected error for missing base")
	}
	if _, err := gitChangedPaths(base, "missing-head"); err == nil {
		t.Fatal("expected error for missing head")
	}
	if _, err := gitCommitSubjects("missing-base", head); err == nil {
		t.Fatal("expected error for missing base in commit subjects")
	}
	if err := gitEnsureCommit(""); err != nil {
		t.Fatalf("empty rev should be no-op, got %v", err)
	}
	if err := gitEnsureCommit("--upload-pack=bad"); err == nil {
		t.Fatal("expected flag-like revision to be rejected")
	}
}
