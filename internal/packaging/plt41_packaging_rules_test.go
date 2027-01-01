package packaging

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func initGitRepo(t *testing.T) (string, func(args ...string)) {
	t.Helper()
	root := t.TempDir()
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", root}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v (%s)", args, err, string(out))
		}
	}
	runGit("init", "-q", "-b", "main")
	runGit("config", "user.email", "plt41@example.invalid")
	runGit("config", "user.name", "plt41")
	return root, runGit
}

func TestPLT41GherkinAndReusableWorkflowContract(t *testing.T) {
	repoRoot := filepath.Join("..", "..")
	featurePath := filepath.Join(repoRoot, "features", "plt", "74_ci_packaging_check_model_rules.feature")
	raw, err := os.ReadFile(featurePath)
	if err != nil {
		t.Fatalf("expected Gherkin feature at %s: %v", featurePath, err)
	}
	text := string(raw)
	for _, token := range []string{
		"@PLT-41",
		"@M-02",
		"@UC-PLT-33",
		"@PLT-FS-07",
		"@PLT-F74",
		"/plt/reusable-ci-workflows/repo-ci-guardrails/mvp-1/packaging-check-ci/v01/run-packaging-check",
	} {
		if !strings.Contains(text, token) {
			t.Errorf("feature missing required traceability token %q", token)
		}
	}

	wfPath := filepath.Join(repoRoot, ".github", "workflows", "packaging-check.yml")
	if err := VerifyReusablePackagingWorkflow(wfPath); err != nil {
		t.Fatalf("VerifyReusablePackagingWorkflow(%s) failed: %v", wfPath, err)
	}

	// Idempotency and CLI dispatch for verify-workflow.
	var out, errB bytes.Buffer
	if rc := RunChangeRulesCLI([]string{"verify-workflow", "--workflow", wfPath}, &out, &errB); rc != 0 {
		t.Fatalf("verify-workflow CLI expected rc=0, got %d (%s)", rc, errB.String())
	}
	firstOut := out.String()
	out.Reset()
	errB.Reset()
	if rc := RunChangeRulesCLI([]string{"verify-workflow", "--workflow", wfPath}, &out, &errB); rc != 0 || out.String() != firstOut {
		t.Fatalf("verify-workflow CLI not idempotent: rc=%d out=%q want=%q", rc, out.String(), firstOut)
	}

	// Fail-closed when workflow omits --strict or model/deps steps.
	badWF := filepath.Join(t.TempDir(), "bad-packaging.yml")
	_ = os.WriteFile(badWF, []byte("name: packaging-check\non:\n  workflow_call:\njobs:\n  packaging:\n    steps:\n      - run: echo noop\n"), 0o644)
	if err := VerifyReusablePackagingWorkflow(badWF); err == nil {
		t.Fatal("expected VerifyReusablePackagingWorkflow to fail closed on workflow missing --strict, deps, and model gates")
	}
	if rc := RunChangeRulesCLI([]string{"verify-workflow", "--workflow", badWF}, &out, &errB); rc == 0 {
		t.Fatal("expected verify-workflow CLI to return non-zero on invalid workflow")
	}
}

func TestPLT41PRCrossRepoDependencyRequiresComponentsCSVUpdate(t *testing.T) {
	compBytes, err := os.ReadFile(filepath.Join("..", "..", "packaging", "components.csv"))
	if err != nil {
		t.Fatal(err)
	}
	baseComponents := string(compBytes)

	root, runGit := initGitRepo(t)
	writeTestFile(t, root, "go.mod", "module github.com/COPUR/EV_PNC_telemetry\n\ngo 1.27\n\nrequire github.com/COPUR/EV_PNC_ocpi-model/generated/go v0.1.0\n")
	writeTestFile(t, root, "packaging/components.csv", baseComponents)
	runGit("add", "-A")
	runGit("commit", "-q", "-m", "base telemetry with declared ocpi-model")
	runGit("checkout", "-q", "-b", "feat/add-pricing-dep")

	// PR adds a new cross-repo dependency on EV_PNC_pricing AND a Go replace directive without updating components.csv.
	writeTestFile(t, root, "go.mod", "module github.com/COPUR/EV_PNC_telemetry\n\ngo 1.27\n\nrequire (\n\tgithub.com/COPUR/EV_PNC_ocpi-model/generated/go v0.1.0\n\tgithub.com/COPUR/EV_PNC_pricing v0.2.0\n)\n")
	writeTestFile(t, root, "build.gradle.kts", `dependencies { implementation("com.evpnc:hub-contracts:0.1.0") }`+"\n")
	runGit("add", "-A")
	runGit("commit", "-q", "-m", "add cross-repo deps without updating components.csv")

	var out, errB bytes.Buffer
	rc := RunChangeRulesCLI([]string{
		"deps",
		"--components", filepath.Join(root, "packaging", "components.csv"),
		"--repo", "EV_PNC_telemetry",
		"--root", root,
		"--base", "main",
		"--head", "HEAD",
	}, &out, &errB)
	if rc != 1 {
		t.Fatalf("expected rc=1 when PR adds cross-repo dep without updating components.csv, got %d (out=%s err=%s)", rc, out.String(), errB.String())
	}
	if !strings.Contains(out.String(), "EV_PNC_pricing") || !strings.Contains(out.String(), "hub-contracts") {
		t.Fatalf("expected diff-aware deps check to report newly added undeclared deps, got:\n%s", out.String())
	}

	// Now update components.csv in the PR so telemetry-server declares pricing-api and hub-contracts, and ensure strict graph check + deps check both pass.
	updatedComponents := strings.Replace(
		baseComponents,
		"telemetry-server,EV_PNC_telemetry,deployable,0.05,telemetry-api;ocpi-model",
		"telemetry-server,EV_PNC_telemetry,deployable,0.05,telemetry-api;ocpi-model;pricing-api;hub-contracts",
		1,
	)
	writeTestFile(t, root, "packaging/components.csv", updatedComponents)
	runGit("add", "-A")
	runGit("commit", "-q", "-m", "declare pricing-api and hub-contracts in components.csv")

	res, err := Analyze(updatedComponents)
	if err != nil || res.Failed() {
		t.Fatalf("updated components.csv should satisfy strict ADP/SDP/SAP, failed=%v err=%v", res.Failed(), err)
	}

	out.Reset()
	errB.Reset()
	rc = RunChangeRulesCLI([]string{
		"deps",
		"--components", filepath.Join(root, "packaging", "components.csv"),
		"--repo", "EV_PNC_telemetry",
		"--root", root,
		"--base", "main",
		"--head", "HEAD",
	}, &out, &errB)
	if rc != 0 {
		t.Fatalf("expected rc=0 once components.csv declares added cross-repo deps, got %d (out=%s err=%s)", rc, out.String(), errB.String())
	}
}

func TestPLT41OcpiModelDirectGeneratedEditAndADREnforcement(t *testing.T) {
	adrDir := t.TempDir()
	writeTestFile(t, adrDir, "0001-translate-at-the-edge.md", "# ADR-0001\n")
	writeTestFile(t, adrDir, "0021-zero-python-enterprise-stack-guardrail.md", "# ADR-0021\n")

	root, runGit := initGitRepo(t)
	writeModelState := func(ver, schema, genGo, changelog string) {
		writeTestFile(t, root, "schema/ocpi.schema.json", schema)
		writeTestFile(t, root, "tools/ocpi-spec-pin.json", `{"version":"2.3.0","commit":"1111111"}`+"\n")
		writeTestFile(t, root, "generated/java/build.gradle", "group = 'com.evpnc'\nversion = '"+ver+"'\n")
		writeTestFile(t, root, "generated/go/go.mod", "module github.com/COPUR/EV_PNC_ocpi-model/generated/go\n\ngo 1.24\n")
		writeTestFile(t, root, "generated/go/ocpi.go", genGo)
		writeTestFile(t, root, "CHANGELOG.md", "# Changelog\n\n"+changelog)
	}

	writeModelState(
		"0.1.0",
		`{"$defs":{"Status":{"type":"string","enum":["ACTIVE"]}}}`,
		"package ocpimodel\n\ntype Status string\n",
		"## 0.1.0 (unreleased)\n\nFirst cut (`ADR-0021`).\n",
	)
	runGit("add", "-A")
	runGit("commit", "-q", "-m", "initial ocpi-model v0.1.0")
	runGit("checkout", "-q", "-b", "feat/model-change")

	// Case 1: Direct edit to generated/go/ocpi.go without touching schema/, no version bump, no new CHANGELOG entry -> must fail closed!
	writeModelState(
		"0.1.0",
		`{"$defs":{"Status":{"type":"string","enum":["ACTIVE"]}}}`,
		"package ocpimodel\n\ntype Status string\ntype ExtraField string\n",
		"## 0.1.0 (unreleased)\n\nFirst cut (`ADR-0021`).\n",
	)
	runGit("add", "-A")
	runGit("commit", "-q", "-m", "hand-edit generated go model without bump")

	probs, _, err := CheckModel(root, "main", "HEAD", adrDir)
	if err != nil {
		t.Fatalf("CheckModel unexpected error: %v", err)
	}
	if len(probs) == 0 {
		t.Fatal("expected CheckModel to fail closed when generated/ changes without semver bump")
	}

	// Case 2: Schema minor addition + version bumped to 0.2.0, but CHANGELOG cites ADR-0099 which does NOT exist in adrDir -> must fail closed!
	writeModelState(
		"0.2.0",
		`{"$defs":{"Status":{"type":"string","enum":["ACTIVE","BLOCKED"]}}}`,
		"package ocpimodel\n\ntype Status string\n",
		"## 0.2.0\n\nAdd BLOCKED status (`ADR-0099`).\n\n## 0.1.0 (unreleased)\n\nFirst cut (`ADR-0021`).\n",
	)
	runGit("add", "-A")
	runGit("commit", "-q", "-m", "bump to 0.2.0 with missing ADR-0099")

	var out, errB bytes.Buffer
	rc := RunChangeRulesCLI([]string{
		"model",
		"--base", "main",
		"--head", "HEAD",
		"--root", root,
		"--adr-dir", adrDir,
	}, &out, &errB)
	if rc != 1 || !strings.Contains(out.String(), "ADR-0099") {
		t.Fatalf("expected rc=1 for missing ADR-0099 file in adrDir, got rc=%d out=%s err=%s", rc, out.String(), errB.String())
	}

	// Case 3: Create ADR-0099 in adrDir -> model gate passes cleanly (even without generated/go/VERSION, matching real EV_PNC_ocpi-model layout).
	writeTestFile(t, adrDir, "0099-ocpi-blocked-status.md", "# ADR-0099: Add BLOCKED status\n")
	out.Reset()
	errB.Reset()
	rc = RunChangeRulesCLI([]string{
		"model",
		"--base", "main",
		"--head", "HEAD",
		"--root", root,
		"--adr-dir", adrDir,
	}, &out, &errB)
	if rc != 0 {
		t.Fatalf("expected rc=0 when semver bumped and ADR-0099 exists, got rc=%d out=%s err=%s", rc, out.String(), errB.String())
	}
}

func TestPLT41AdditionalFailClosedAndClassifyBranches(t *testing.T) {
	var out, errB bytes.Buffer
	// CLI flag validation fail-closed cases.
	for _, argv := range [][]string{
		{"check"},
		{"deps"},
		{"deps", "--components", "/no/such/components.csv", "--repo", "EV_PNC_telemetry"},
		{"model"},
		{"verify-workflow", "--workflow", "/no/such/workflow.yml"},
	} {
		out.Reset()
		errB.Reset()
		if rc := RunChangeRulesCLI(argv, &out, &errB); rc == 0 {
			t.Errorf("argv %v: expected non-zero exit code", argv)
		}
	}

	// ReadComponents fail-closed cases (missing column, invalid abstractness, zone of uselessness).
	if _, _, err := ReadComponents("component,repo\nx,R\n"); err == nil {
		t.Error("expected missing column error")
	}
	if _, _, err := ReadComponents(testHeader + "x,R,k,not-a-float,\n"); err == nil {
		t.Error("expected invalid abstractness error")
	}
	res, err := Analyze(testHeader + "abs,R1,api,1.0,dep\ndep,R2,lib,0.5,\n")
	if err != nil || !res.Failed() || !strings.Contains(res.Report, "zone of uselessness") {
		t.Errorf("expected zone of uselessness failure, got res=%+v err=%v", res, err)
	}

	// Classify edge cases: patch annotations, minLength relaxation/tightening, items recursion, non-map major, semver errors.
	if got := Classify("old", 42); got != "major" {
		t.Errorf("expected major for non-map values, got %s", got)
	}
	oldSchema := map[string]any{
		"description": "v1",
		"x-note":      "a",
		"minLength":   float64(4),
		"maxLength":   float64(10),
		"items":       map[string]any{"properties": map[string]any{"a": map[string]any{"type": "string"}}},
	}
	patchSchema := map[string]any{
		"description": "v2",
		"x-note":      "b",
		"minLength":   float64(4),
		"maxLength":   float64(10),
		"items":       map[string]any{"properties": map[string]any{"a": map[string]any{"type": "string"}}},
	}
	if got := Classify(oldSchema, patchSchema); got != "patch" {
		t.Errorf("expected patch, got %s", got)
	}
	minorSchema := map[string]any{
		"description": "v2",
		"x-note":      "b",
		"minLength":   float64(2),
		"items":       map[string]any{"properties": map[string]any{"a": map[string]any{"type": "string"}, "b": map[string]any{"type": "string"}}},
	}
	if got := Classify(oldSchema, minorSchema); got != "minor" {
		t.Errorf("expected minor when minLength lowered and maxLength lifted, got %s", got)
	}
	majorSchema := map[string]any{
		"minLength": float64(8),
		"maxLength": float64(5),
	}
	if got := Classify(oldSchema, majorSchema); got != "major" {
		t.Errorf("expected major when minLength raised or maxLength lowered, got %s", got)
	}
	if _, err := ParseSemver("not-semver"); err == nil {
		t.Error("expected ParseSemver error")
	}
	if ok, err := BumpedEnough("0.1.0", "0.1.1", "patch"); err != nil || !ok {
		t.Errorf("expected 0.1.0 -> 0.1.1 to satisfy patch, ok=%v err=%v", ok, err)
	}
}
