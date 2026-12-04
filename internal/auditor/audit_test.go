package auditor

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const cleanWorkflow = `name: x
on: push
permissions:
  contents: read
jobs:
  a:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@d23441a48e516b6c34aea4fa41551a30e30af803 # v6.1.0
      - run: echo hi
`

func baseFiles() map[string]string {
	return map[string]string{
		"README.md":          "x",
		"LICENSE":            "x",
		".gitignore":         "x",
		".github/CODEOWNERS": "* @COPUR",
		".gitleaks.toml":     "[extend]\nuseDefault = true\n",
	}
}

func makeTempRepo(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	if err := exec.Command("git", "init", "-q", root).Run(); err != nil {
		t.Fatal(err)
	}
	for rel, txt := range files {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(txt), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := exec.Command("git", "-C", root, "add", "-f", "-A").Run(); err != nil {
		t.Fatal(err)
	}
	return root
}

type key struct{ level, check string }

func runAuditSet(t *testing.T, files map[string]string, public, strict, forbidPy bool) map[key]bool {
	t.Helper()
	root := makeTempRepo(t, files)
	tracked, err := GitFiles(root)
	if err != nil {
		t.Fatal(err)
	}
	allow := LoadAllow(root)
	var out []Finding
	CheckRequired(tracked, public, &out)
	CheckGitleaksConfig(tracked, root, &out)
	CheckForbidden(tracked, root, allow, &out)
	CheckBuildArtifacts(tracked, allow, &out)
	if forbidPy {
		CheckZeroPython(tracked, allow, &out)
	}
	CheckRedisPaymentGuard(tracked, root, allow, &out)
	CheckWorkflows(tracked, root, strict, allow, &out)
	CheckDockerfiles(tracked, root, &out)
	got := map[key]bool{}
	for _, f := range out {
		got[key{f.Level, f.Check}] = true
	}
	return got
}

func TestAuditSuite(t *testing.T) {
	t.Run("clean repo", func(t *testing.T) {
		f := baseFiles()
		f[".github/workflows/x.yml"] = cleanWorkflow
		if got := runAuditSet(t, f, true, false, true); len(got) != 0 {
			t.Fatalf("expected empty findings, got %v", got)
		}
	})

	t.Run("missing required files", func(t *testing.T) {
		got := runAuditSet(t, map[string]string{"README.md": "x"}, true, false, false)
		if !got[key{"error", "required-files"}] {
			t.Fatalf("expected required-files error, got %v", got)
		}
	})

	t.Run("private repo needs no license", func(t *testing.T) {
		f := baseFiles()
		delete(f, "LICENSE")
		if got := runAuditSet(t, f, false, false, false); len(got) != 0 {
			t.Fatalf("unexpected findings for private repo: %v", got)
		}
		if got := runAuditSet(t, f, true, false, false); !got[key{"error", "required-files"}] {
			t.Fatalf("expected missing LICENSE error for public repo, got %v", got)
		}
	})

	t.Run("forbidden files", func(t *testing.T) {
		f := baseFiles()
		f[".env"] = "A=1"
		f["infra/terraform.tfstate"] = "{}"
		f["keys/x.pem"] = "-----BEGIN PRIVATE KEY-----\n"
		got := runAuditSet(t, f, true, false, false)
		if len(got) != 1 || !got[key{"error", "forbidden-file"}] {
			t.Fatalf("unexpected findings: %v", got)
		}
	})

	t.Run("templates and public certs pass", func(t *testing.T) {
		f := baseFiles()
		f[".env.example"] = "A="
		f["certs/root.pem"] = "-----BEGIN CERTIFICATE-----\n"
		if got := runAuditSet(t, f, true, false, false); len(got) != 0 {
			t.Fatalf("expected pass, got %v", got)
		}
	})

	t.Run("allow file silences path", func(t *testing.T) {
		f := baseFiles()
		f["fixtures/dev.p12"] = "x"
		f[".auditor-allow"] = "fixtures/*\n"
		if got := runAuditSet(t, f, true, false, false); len(got) != 0 {
			t.Fatalf("expected pass, got %v", got)
		}
	})

	t.Run("weak gitleaks config", func(t *testing.T) {
		f := baseFiles()
		f[".gitleaks.toml"] = "[[allowlists]]\npaths = ['''.*''']\n"
		got := runAuditSet(t, f, true, false, false)
		if !got[key{"error", "gitleaks-config"}] {
			t.Fatalf("expected gitleaks-config error, got %v", got)
		}
	})

	t.Run("workflow findings & injection counts", func(t *testing.T) {
		wf := `name: x
on:
  pull_request_target:
jobs:
  a:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
      - run: echo "${{ github.event.pull_request.title }}"
      - run: |
          echo ok
          echo "${{ github.head_ref }}"
      - name: safe
        env:
          T: ${{ github.event.pull_request.title }}
        run: echo "$T"
`
		f := baseFiles()
		f[".github/workflows/x.yml"] = wf
		got := runAuditSet(t, f, true, false, false)
		for _, want := range []key{
			{"error", "workflow-permissions"},
			{"error", "workflow-pull-request-target"},
			{"warning", "workflow-unpinned-action"},
			{"error", "workflow-script-injection"},
		} {
			if !got[want] {
				t.Fatalf("missing %v in %v", want, got)
			}
		}
	})

	t.Run("strict pinning & first party", func(t *testing.T) {
		wf := `name: x
on: push
permissions:
  contents: read
jobs:
  a:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
  b:
    uses: COPUR/EV_PNC_infra-modules/.github/workflows/ci-auditor.yml@v1
`
		f := baseFiles()
		f[".github/workflows/x.yml"] = wf
		got := runAuditSet(t, f, true, true, false)
		if len(got) != 1 || !got[key{"error", "workflow-unpinned-action"}] {
			t.Fatalf("expected only strict unpinned action error, got %v", got)
		}
	})

	t.Run("dockerfile checks", func(t *testing.T) {
		f := baseFiles()
		f["Dockerfile"] = "FROM node\nRUN true\n"
		got := runAuditSet(t, f, true, false, false)
		if !got[key{"warning", "dockerfile-latest"}] || !got[key{"warning", "dockerfile-root"}] {
			t.Fatalf("expected dockerfile warnings, got %v", got)
		}
		f["Dockerfile"] = "FROM node:22-alpine AS b\nFROM scratch\nUSER 10001\n"
		if ok := runAuditSet(t, f, true, false, false); len(ok) != 0 {
			t.Fatalf("expected clean dockerfile, got %v", ok)
		}
	})

	t.Run("build artifacts & zero-python & redis payment guard", func(t *testing.T) {
		f := baseFiles()
		f["build/classes/java/main/App.class"] = "x"
		f["pkg/__pycache__/mod.cpython-313.pyc"] = "x"
		f[".DS_Store"] = "x"
		f["gradle/wrapper/gradle-wrapper.jar"] = "ok"
		f["tools/old.py"] = "print(1)\n"
		f["src/payments/webhook.go"] = "func send() { rdb.Publish(ctx, \"ch\", msg) }\n"
		got := runAuditSet(t, f, true, false, true)
		if !got[key{"error", "build-artifact"}] || !got[key{"error", "zero-python-stack"}] || !got[key{"warning", "redis-pubsub-payment-guard"}] {
			t.Fatalf("expected artifact/zero-python/redis findings, got %v", got)
		}
	})
}

func TestAuditCLISizeTerraformAndReports(t *testing.T) {
	f := baseFiles()
	f["infra/sg.tf"] = "resource \"aws_security_group\" \"s\" {\n  ingress {\n    cidr_blocks = [\"0.0.0.0/0\"]\n  }\n}\n"
	f["big.bin"] = strings.Repeat("x", 2048)
	root := makeTempRepo(t, f)

	jsonOut := filepath.Join(t.TempDir(), "report.json")
	summaryOut := filepath.Join(t.TempDir(), "summary.md")
	t.Setenv("GITHUB_STEP_SUMMARY", summaryOut)

	var out, errBuf bytes.Buffer
	rc := RunAuditCLI([]string{
		"--root", root,
		"--public", "true",
		"--forbid-python", "true",
		"--max-file-mb", "0.001",
		"--json", jsonOut,
	}, &out, &errBuf)
	if rc != 1 {
		t.Fatalf("expected rc=1 with large-file error, got %d; out=%s err=%s", rc, out.String(), errBuf.String())
	}
	if !strings.Contains(out.String(), "terraform-open-ingress") || !strings.Contains(out.String(), "large-file") {
		t.Fatalf("expected terraform and large-file findings, got %s", out.String())
	}

	// Clean repo returns rc=0 with No findings.
	cleanRoot := makeTempRepo(t, baseFiles())
	out.Reset()
	errBuf.Reset()
	if rcClean := RunAuditCLI([]string{"--root", cleanRoot, "--json", filepath.Join(t.TempDir(), "clean.json")}, &out, &errBuf); rcClean != 0 || !strings.Contains(out.String(), "No findings.") {
		t.Fatalf("expected clean repo rc=0, got %d out=%s err=%s", rcClean, out.String(), errBuf.String())
	}

	// Missing repo root triggers exit 2.
	out.Reset()
	errBuf.Reset()
	if rc2 := RunAuditCLI([]string{"--root", filepath.Join(t.TempDir(), "missing")}, &out, &errBuf); rc2 != 2 {
		t.Fatalf("expected exit 2 on invalid root, got %d", rc2)
	}
}
