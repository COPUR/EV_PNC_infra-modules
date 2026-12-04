package reviewer

import (
	"os/exec"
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
