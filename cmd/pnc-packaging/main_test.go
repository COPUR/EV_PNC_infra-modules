package main

import (
	"bytes"
	"path/filepath"
	"testing"

	"github.com/COPUR/EV_PNC_infra-modules/internal/packaging"
)

func TestPncPackagingCLIEntrypoint(t *testing.T) {
	compPath := filepath.Join("..", "..", "packaging", "components.csv")
	wfPath := filepath.Join("..", "..", ".github", "workflows", "packaging-check.yml")

	var out, errB bytes.Buffer
	if rc := run([]string{"check", compPath, "--strict"}, &out, &errB); rc != 0 {
		t.Fatalf("run(check --strict) expected 0, got %d: %s", rc, errB.String())
	}

	out.Reset()
	errB.Reset()
	if rc := run([]string{"verify-workflow", "--workflow", wfPath}, &out, &errB); rc != 0 {
		t.Fatalf("run(verify-workflow) expected 0, got %d: %s", rc, errB.String())
	}

	out.Reset()
	errB.Reset()
	if rc := packaging.RunChangeRulesCLI(nil, &out, &errB); rc != 2 {
		t.Fatalf("empty args expected 2, got %d", rc)
	}
}
