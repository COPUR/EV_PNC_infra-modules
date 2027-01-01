package reusableci_test

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/COPUR/EV_PNC_infra-modules/internal/reusableci"
)

const sampleInfraSHA = "ce37c01d912ebbb2d2073f356e0bb1cf8c7da615"

func repoRoot(t *testing.T) string {
	t.Helper()
	return filepath.Clean(filepath.Join("..", ".."))
}

func TestGherkinSpecsExistAndContainNoBoilerplate(t *testing.T) {
	root := repoRoot(t)
	for _, rel := range []string{
		filepath.Join("features", "backlog", "plt_32.feature"),
		filepath.Join("features", "plt", "41_reusable_ci_workflows.feature"),
	} {
		raw, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatalf("missing %s: %v", rel, err)
		}
		text := string(raw)
		for _, forbidden := range []string{"is implemented as described", "handles that input"} {
			if strings.Contains(text, forbidden) {
				t.Fatalf("%s contains forbidden boilerplate %q", rel, forbidden)
			}
		}
		for _, want := range []string{"@PLT-32", "@UC-PLT-33", "@PLT-FS-07", "@PLT-F41", "OIDC", "packaging_check.py --strict"} {
			if !strings.Contains(text, want) {
				t.Fatalf("%s missing required token %q", rel, want)
			}
		}
	}
}

func TestReusableServiceCIWorkflowContractInRepo(t *testing.T) {
	root := repoRoot(t)
	wfPath := filepath.Join(root, ".github", "workflows", "reusable-service-ci.yml")
	raw, err := os.ReadFile(wfPath)
	if err != nil {
		t.Fatalf("missing .github/workflows/reusable-service-ci.yml: %v", err)
	}
	if err := reusableci.VerifyReusableWorkflow(string(raw)); err != nil {
		t.Fatalf("VerifyReusableWorkflow failed on reusable-service-ci.yml: %v", err)
	}

	text := string(raw)
	for _, want := range []string{
		"workflow_call:",
		"tools/packaging_check.py",
		"--strict",
		"pnc-packaging check packaging/components.csv --strict",
		"id-token: write",
		"sbom.cdx.json",
		"actions/setup-java@",
		"actions/setup-go@",
		"actions/setup-python@",
		"docker build",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("reusable-service-ci.yml missing %q", want)
		}
	}
}

func TestVerifyReusableWorkflowRejectsViolationsFailClosed(t *testing.T) {
	root := repoRoot(t)
	validBytes, err := os.ReadFile(filepath.Join(root, ".github", "workflows", "reusable-service-ci.yml"))
	if err != nil {
		t.Fatalf("read reusable-service-ci.yml: %v", err)
	}
	valid := string(validBytes)

	cases := []struct {
		name    string
		mutated string
		wantErr string
	}{
		{
			name:    "missing workflow_call",
			mutated: strings.Replace(valid, "workflow_call:", "workflow_dispatch:", 1),
			wantErr: "workflow_call",
		},
		{
			name:    "missing id-token write OIDC permission",
			mutated: strings.ReplaceAll(valid, "id-token: write", "id-token: none"),
			wantErr: "id-token: write",
		},
		{
			name:    "missing strict packaging check",
			mutated: strings.ReplaceAll(strings.ReplaceAll(valid, "--strict", ""), "packaging_check.py", "other.txt"),
			wantErr: "packaging",
		},
		{
			name:    "unpinned third-party action",
			mutated: strings.Replace(valid, "actions/checkout@d23441a48e516b6c34aea4fa41551a30e30af803", "actions/checkout@v4", 1),
			wantErr: "40-character commit SHA",
		},
		{
			name:    "long-lived static AWS key",
			mutated: valid + "\n# leaked secret ref ${{ secrets.AWS_SECRET_ACCESS_KEY }}\n",
			wantErr: "long-lived",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := reusableci.VerifyReusableWorkflow(tc.mutated)
			if err == nil || !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(tc.wantErr)) {
				t.Fatalf("expected error containing %q, got %v", tc.wantErr, err)
			}
		})
	}
}

func TestGenerateCycloneDXSBOMForJavaGoAndPythonIsDeterministic(t *testing.T) {
	dir := t.TempDir()

	// Go manifest
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(`module github.com/COPUR/sample

go 1.24.0

require (
	github.com/google/uuid v1.6.0
	golang.org/x/sync v0.11.0
)
`), 0o644); err != nil {
		t.Fatal(err)
	}

	// Java Maven pom.xml + Gradle build.gradle.kts
	if err := os.WriteFile(filepath.Join(dir, "pom.xml"), []byte(`<project>
  <dependencies>
    <dependency>
      <groupId>org.springframework.boot</groupId>
      <artifactId>spring-boot-starter-web</artifactId>
      <version>3.5.0</version>
    </dependency>
  </dependencies>
</project>`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "build.gradle.kts"), []byte(`dependencies {
    implementation("io.micrometer:micrometer-registry-otlp:1.14.2")
}`), 0o644); err != nil {
		t.Fatal(err)
	}

	// Python requirements.txt + pyproject.toml
	if err := os.WriteFile(filepath.Join(dir, "requirements.txt"), []byte("fastapi==0.115.6\npydantic==2.10.4\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "pyproject.toml"), []byte(`[project]
name = "sample-py"
dependencies = [
  "httpx==0.28.1",
]
`), 0o644); err != nil {
		t.Fatal(err)
	}

	out1 := filepath.Join(dir, "sbom1.cdx.json")
	out2 := filepath.Join(dir, "sbom2.cdx.json")

	doc1, err := reusableci.GenerateSBOM(dir, out1)
	if err != nil {
		t.Fatalf("GenerateSBOM 1 failed: %v", err)
	}
	doc2, err := reusableci.GenerateSBOM(dir, out2)
	if err != nil {
		t.Fatalf("GenerateSBOM 2 failed: %v", err)
	}

	if doc1.BOMFormat != "CycloneDX" || doc1.SpecVersion != "1.5" {
		t.Fatalf("unexpected BOM header: %+v", doc1)
	}
	if len(doc1.Components) != 7 || len(doc2.Components) != 7 {
		t.Fatalf("expected 7 multi-language components, got %d", len(doc1.Components))
	}

	b1, err := os.ReadFile(out1)
	if err != nil {
		t.Fatal(err)
	}
	b2, err := os.ReadFile(out2)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(b1, b2) {
		t.Fatalf("GenerateSBOM must be deterministic across repeated runs")
	}

	raw := string(b1)
	for _, wantPurl := range []string{
		"pkg:golang/github.com/google/uuid@v1.6.0",
		"pkg:golang/golang.org/x/sync@v0.11.0",
		"pkg:maven/org.springframework.boot/spring-boot-starter-web@3.5.0",
		"pkg:maven/io.micrometer/micrometer-registry-otlp@1.14.2",
		"pkg:pypi/fastapi@0.115.6",
		"pkg:pypi/pydantic@2.10.4",
		"pkg:pypi/httpx@0.28.1",
	} {
		if !strings.Contains(raw, wantPurl) {
			t.Fatalf("SBOM missing purl %q:\n%s", wantPurl, raw)
		}
	}
}

func TestConsentInfraAndServiceRepoCatalogConsumptionAndIdempotency(t *testing.T) {
	root := repoRoot(t)

	// 1. Verify CatalogServiceRepos covers every repo in packaging/components.csv + EV_PnC_Consent_infra
	repos, err := reusableci.CatalogServiceRepos(filepath.Join(root, "packaging", "components.csv"))
	if err != nil {
		t.Fatalf("CatalogServiceRepos failed: %v", err)
	}
	if len(repos) < 19 {
		t.Fatalf("expected >= 19 repositories in catalog, got %d", len(repos))
	}
	foundConsentInfra := false
	foundOcpiEmsp := false
	for _, r := range repos {
		if r == "EV_PnC_Consent_infra" {
			foundConsentInfra = true
		}
		if r == "EV_PNC_ocpi-emsp" {
			foundOcpiEmsp = true
		}
	}
	if !foundConsentInfra || !foundOcpiEmsp {
		t.Fatalf("catalog must include EV_PnC_Consent_infra and EV_PNC_ocpi-emsp: %v", repos)
	}

	// 2. Verify committed EV_PnC_Consent_infra consumer workflow artifact in repo
	committedConsumer := filepath.Join(root, "reusable-ci", "consumers", "EV_PnC_Consent_infra", "ci.yml")
	consumerBytes, err := os.ReadFile(committedConsumer)
	if err != nil {
		t.Fatalf("missing committed EV_PnC_Consent_infra consumer workflow: %v", err)
	}
	if !strings.Contains(string(consumerBytes), "go run ./cmd/consent-infra-check") ||
		!strings.Contains(string(consumerBytes), "reusable-service-ci.yml@") ||
		!strings.Contains(string(consumerBytes), "id-token: write") {
		t.Fatalf("committed EV_PnC_Consent_infra consumer ci.yml missing required fields:\n%s", string(consumerBytes))
	}

	// 3. Sync into a simulated EV_PnC_Consent_infra directory twice -> idempotent + passes VerifyCallerRepo
	consentDir := t.TempDir()
	cfg := reusableci.CallerConfig{
		RepoName:        "EV_PnC_Consent_infra",
		InfraRef:        sampleInfraSHA,
		Language:        "go",
		PostTestCommand: "go run ./cmd/consent-infra-check",
		BuildContainer:  false,
		OIDCRoleARN:     "arn:aws:iam::123456789012:role/ev-pnc-consent-infra-ci-oidc",
	}

	changed1, err := reusableci.SyncConsumerDir(consentDir, cfg)
	if err != nil || !changed1 {
		t.Fatalf("first SyncConsumerDir expected changed=true err=nil, got changed=%v err=%v", changed1, err)
	}
	if err := reusableci.VerifyCallerRepo(consentDir); err != nil {
		t.Fatalf("VerifyCallerRepo failed on synced EV_PnC_Consent_infra: %v", err)
	}

	changed2, err := reusableci.SyncConsumerDir(consentDir, cfg)
	if err != nil || changed2 {
		t.Fatalf("second SyncConsumerDir expected idempotent changed=false err=nil, got changed=%v err=%v", changed2, err)
	}
}

func TestVerifyCallerContainerAndCLIFailClosedOnViolations(t *testing.T) {
	// Invalid CallerConfig cases
	badConfigs := []reusableci.CallerConfig{
		{RepoName: "", InfraRef: sampleInfraSHA, Language: "go"},
		{RepoName: "EV_PnC_Consent_infra", InfraRef: "main", Language: "go"},
		{RepoName: "EV_PnC_Consent_infra", InfraRef: sampleInfraSHA, Language: "ruby"},
		{RepoName: "EV_PnC_Consent_infra", InfraRef: sampleInfraSHA, Language: "go", OIDCRoleARN: "akia-static-secret"},
	}
	for _, bc := range badConfigs {
		if _, err := reusableci.RenderCallerWorkflow(bc); err == nil {
			t.Fatalf("expected RenderCallerWorkflow to reject invalid config %+v", bc)
		}
	}

	// VerifyCallerRepo rejects static long-lived keys and unpinned workflow refs
	badRepo := t.TempDir()
	wfDir := filepath.Join(badRepo, ".github", "workflows")
	if err := os.MkdirAll(wfDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wfDir, "ci.yml"), []byte(`name: ci
on: [push]
permissions:
  contents: read
jobs:
  ci:
    uses: COPUR/EV_PNC_infra-modules/.github/workflows/reusable-service-ci.yml@ce37c01d912ebbb2d2073f356e0bb1cf8c7da615
    env:
      AWS_SECRET_ACCESS_KEY: ${{ secrets.AWS_SECRET_ACCESS_KEY }}
`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := reusableci.VerifyCallerRepo(badRepo); err == nil {
		t.Fatalf("expected VerifyCallerRepo to reject long-lived AWS_SECRET_ACCESS_KEY")
	}

	// Unpinned reusable-service-ci.yml ref and missing id-token: write also fail closed
	if err := os.WriteFile(filepath.Join(wfDir, "ci.yml"), []byte(`name: ci
on: [push]
jobs:
  ci:
    uses: COPUR/EV_PNC_infra-modules/.github/workflows/reusable-service-ci.yml@main
`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := reusableci.VerifyCallerRepo(badRepo); err == nil {
		t.Fatalf("expected VerifyCallerRepo to reject unpinned @main ref")
	}
	if err := os.WriteFile(filepath.Join(wfDir, "ci.yml"), []byte(`name: ci
on: [push]
jobs:
  ci:
    permissions:
      contents: read
    uses: COPUR/EV_PNC_infra-modules/.github/workflows/reusable-service-ci.yml@ce37c01d912ebbb2d2073f356e0bb1cf8c7da615
`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := reusableci.VerifyCallerRepo(badRepo); err == nil {
		t.Fatalf("expected VerifyCallerRepo to reject missing id-token: write")
	}
	// Empty repo without .github/workflows is a clean no-op
	if err := reusableci.VerifyCallerRepo(t.TempDir()); err != nil {
		t.Fatalf("expected empty dir to pass VerifyCallerRepo, got %v", err)
	}

	// VerifyContainerFile checks pinned image + non-root USER
	cDir := t.TempDir()
	goodContainer := filepath.Join(cDir, "Containerfile")
	if err := os.WriteFile(goodContainer, []byte("FROM eclipse-temurin:25.0.2_10-jre-alpine\nUSER 65532:65532\nENTRYPOINT [\"java\"]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := reusableci.VerifyContainerFile(goodContainer); err != nil {
		t.Fatalf("expected good Containerfile to pass, got %v", err)
	}

	for _, badContent := range []string{
		"ENTRYPOINT [\"java\"]\n",
		"FROM eclipse-temurin:latest\nUSER 65532\n",
		"FROM eclipse-temurin\nUSER 65532\n",
		"FROM eclipse-temurin:25.0.2_10-jre-alpine\nUSER root\n",
		"FROM eclipse-temurin:25.0.2_10-jre-alpine\nENTRYPOINT [\"java\"]\n",
	} {
		badFile := filepath.Join(cDir, "bad.container")
		if err := os.WriteFile(badFile, []byte(badContent), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := reusableci.VerifyContainerFile(badFile); err == nil {
			t.Fatalf("expected VerifyContainerFile to reject:\n%s", badContent)
		}
	}

	// RunCLI end-to-end coverage across all subcommands
	root := repoRoot(t)
	var out, errBuf bytes.Buffer
	if code := reusableci.RunCLI(nil, &out, &errBuf); code == 0 {
		t.Fatalf("expected non-zero exit code for empty args")
	}

	sbomOut := filepath.Join(cDir, "cli-sbom.json")
	if err := os.WriteFile(filepath.Join(cDir, "go.mod"), []byte("module example.com/m\n\ngo 1.24\nrequire github.com/pkg/errors v0.9.1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errBuf.Reset()
	if code := reusableci.RunCLI([]string{"sbom", "--root", cDir, "--out", sbomOut}, &out, &errBuf); code != 0 {
		t.Fatalf("RunCLI sbom failed code=%d stderr=%s", code, errBuf.String())
	}
	var parsed map[string]any
	rawSBOM, err := os.ReadFile(sbomOut)
	if err != nil || json.Unmarshal(rawSBOM, &parsed) != nil {
		t.Fatalf("invalid CLI SBOM JSON: %v", err)
	}

	out.Reset()
	errBuf.Reset()
	if code := reusableci.RunCLI([]string{"verify-container", "--file", goodContainer}, &out, &errBuf); code != 0 {
		t.Fatalf("RunCLI verify-container failed: %s", errBuf.String())
	}
	if code := reusableci.RunCLI([]string{"verify-container", "--file", filepath.Join(cDir, "missing")}, &out, &errBuf); code == 0 {
		t.Fatalf("expected verify-container to fail on missing file")
	}

	out.Reset()
	errBuf.Reset()
	wfFile := filepath.Join(root, ".github", "workflows", "reusable-service-ci.yml")
	if code := reusableci.RunCLI([]string{"verify-workflow", "--file", wfFile}, &out, &errBuf); code != 0 {
		t.Fatalf("RunCLI verify-workflow failed: %s", errBuf.String())
	}
	if code := reusableci.RunCLI([]string{"verify-workflow", "--file", filepath.Join(cDir, "missing.yml")}, &out, &errBuf); code == 0 {
		t.Fatalf("expected verify-workflow to fail on missing file")
	}

	syncTarget := t.TempDir()
	out.Reset()
	errBuf.Reset()
	if code := reusableci.RunCLI([]string{
		"sync-dir",
		"--repo-dir", syncTarget,
		"--repo-name", "EV_PnC_Consent_infra",
		"--infra-ref", sampleInfraSHA,
		"--language", "go",
		"--build-container=false",
		"--post-test-command", "go run ./cmd/consent-infra-check",
	}, &out, &errBuf); code != 0 || !strings.Contains(out.String(), "changed=true") {
		t.Fatalf("RunCLI sync-dir failed code=%d out=%s err=%s", code, out.String(), errBuf.String())
	}
	if code := reusableci.RunCLI([]string{"sync-dir", "--repo-dir", syncTarget, "--repo-name", "bad", "--infra-ref", "not-sha"}, &out, &errBuf); code == 0 {
		t.Fatalf("expected sync-dir to fail on invalid SHA")
	}

	out.Reset()
	errBuf.Reset()
	if code := reusableci.RunCLI([]string{"verify-caller", "--root", syncTarget}, &out, &errBuf); code != 0 {
		t.Fatalf("RunCLI verify-caller failed: %s", errBuf.String())
	}
	if code := reusableci.RunCLI([]string{"verify-caller", "--root", badRepo}, &out, &errBuf); code == 0 {
		t.Fatalf("expected verify-caller to fail on badRepo")
	}

	out.Reset()
	errBuf.Reset()
	if code := reusableci.RunCLI([]string{"list-repos", "--components", filepath.Join(root, "packaging", "components.csv")}, &out, &errBuf); code != 0 || !strings.Contains(out.String(), "EV_PnC_Consent_infra") {
		t.Fatalf("RunCLI list-repos failed: %s / %s", out.String(), errBuf.String())
	}
	if code := reusableci.RunCLI([]string{"list-repos", "--components", filepath.Join(cDir, "missing.csv")}, &out, &errBuf); code == 0 {
		t.Fatalf("expected list-repos to fail on missing csv")
	}

	if code := reusableci.RunCLI([]string{"unknown-subcmd"}, &out, &errBuf); code == 0 {
		t.Fatalf("expected non-zero exit code for unknown subcommand")
	}

	// Verify sync-reusable-ci-prs.sh rejects invalid args fail-closed
	script := filepath.Join(root, "scripts", "sync-reusable-ci-prs.sh")
	cmd := exec.Command("bash", script)
	if err := cmd.Run(); err == nil {
		t.Fatalf("expected sync-reusable-ci-prs.sh with no args to fail closed")
	}
	cmdBadSha := exec.Command("bash", script, "COPUR/EV_PnC_Consent_infra")
	cmdBadSha.Env = append(os.Environ(), "INFRA_REF=not-a-sha")
	if err := cmdBadSha.Run(); err == nil {
		t.Fatalf("expected sync-reusable-ci-prs.sh with non-SHA INFRA_REF to fail closed")
	}
}
