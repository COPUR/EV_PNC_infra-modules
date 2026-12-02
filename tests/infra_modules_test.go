package tests

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var expectedModules = []string{
	"k8s-namespace",
	"postgres-ha",
	"redis-cache",
	"kafka-strimzi-topics",
	"worm-object-storage",
	"mtls-gateway",
}

func repoRoot(t *testing.T) string {
	t.Helper()
	return filepath.Clean(filepath.Join(".."))
}

func TestAllTerraformModulesEnforceCostTagsAndStructure(t *testing.T) {
	root := repoRoot(t)
	for _, mod := range expectedModules {
		mdir := filepath.Join(root, "terraform", "modules", mod)
		if st, err := os.Stat(mdir); err != nil || !st.IsDir() {
			t.Fatalf("missing module %s", mod)
		}
		for _, fname := range []string{"main.tf", "variables.tf", "outputs.tf"} {
			if _, err := os.Stat(filepath.Join(mdir, fname)); err != nil {
				t.Fatalf("missing %s/%s", mod, fname)
			}
		}
		varsTxt, err := os.ReadFile(filepath.Join(mdir, "variables.tf"))
		if err != nil {
			t.Fatal(err)
		}
		for _, tag := range []string{"project", "component", "env", "owner"} {
			if !strings.Contains(string(varsTxt), `"`+tag+`"`) {
				t.Fatalf("module %s missing mandatory tag check %s", mod, tag)
			}
		}
		mainTxt, err := os.ReadFile(filepath.Join(mdir, "main.tf"))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(mainTxt), "0.0.0.0/0") {
			t.Fatalf("module %s must not hardcode open ingress", mod)
		}
	}
}

func TestHelmLibraryChartEnforcesNonRootAndProbes(t *testing.T) {
	chart := filepath.Join(repoRoot(t), "helm", "library", "ev-pnc-common")
	chartYAML, err := os.ReadFile(filepath.Join(chart, "Chart.yaml"))
	if err != nil || !strings.Contains(string(chartYAML), "type: library") {
		t.Fatalf("Chart.yaml missing type: library: %v", err)
	}
	dep, err := os.ReadFile(filepath.Join(chart, "templates", "_deployment.tpl"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"runAsNonRoot: true", "readOnlyRootFilesystem: true", "livenessProbe:", "readinessProbe:"} {
		if !strings.Contains(string(dep), want) {
			t.Fatalf("_deployment.tpl missing %q", want)
		}
	}
	for _, tpl := range []string{"_service.tpl", "_hpa.tpl", "_pdb.tpl", "_networkpolicy.tpl"} {
		if _, err := os.Stat(filepath.Join(chart, "templates", tpl)); err != nil {
			t.Fatalf("missing template %s", tpl)
		}
	}
}

func TestReusableWorkflowsAndZeroPythonStandard(t *testing.T) {
	root := repoRoot(t)
	for _, wf := range []string{"reusable-java-ci.yml", "reusable-go-ci.yml", "packaging-check.yml", "ci-auditor.yml", "ci-approver.yml", "ci-reviewer.yml"} {
		b, err := os.ReadFile(filepath.Join(root, ".github", "workflows", wf))
		if err != nil || !strings.Contains(string(b), "workflow_call:") {
			t.Fatalf("workflow %s missing or lacks workflow_call", wf)
		}
	}
	if _, err := os.Stat(filepath.Join(root, ".github", "workflows", "reusable-python-ci.yml")); err == nil {
		t.Fatal("reusable-python-ci.yml must be removed under ADR-0021 zero-Python standard")
	}
}

func TestObservabilityPackPresent(t *testing.T) {
	root := repoRoot(t)
	otel, err := os.ReadFile(filepath.Join(root, "observability", "otel-collector-values.yaml"))
	if err != nil || !strings.Contains(string(otel), "otlp/tempo") || !strings.Contains(string(otel), "scrub_secrets") {
		t.Fatalf("otel collector values incomplete: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(root, "observability", "api-gateway-dashboard.json"))
	if err != nil {
		t.Fatal(err)
	}
	var dash struct {
		Panels []any `json:"panels"`
	}
	if err := json.Unmarshal(raw, &dash); err != nil || len(dash.Panels) < 4 {
		t.Fatalf("dashboard panels check failed: len=%d err=%v", len(dash.Panels), err)
	}
}
