package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPNCContractGateCLI(t *testing.T) {
	var out, errBuf bytes.Buffer
	if code := run([]string{"--bad-flag"}, &out, &errBuf); code != 2 {
		t.Fatalf("expected exit 2 on bad flag, got %d", code)
	}
	if code := run([]string{}, &out, &errBuf); code != 2 {
		t.Fatalf("expected exit 2 on missing manifest arg, got %d", code)
	}

	dir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(dir, "api"), 0o755)
	specYAML := `openapi: "3.1.0"
info: {title: "Pilot API", version: "1.0.0"}
paths:
  /ping:
    get:
      responses:
        "200": {description: "ok"}
`
	specPath := filepath.Join(dir, "api", "openapi.yaml")
	_ = os.WriteFile(specPath, []byte(specYAML), 0o600)

	manifestYAML := `schemaVersion: "1.0.0"
product: "ev-pnc-consent"
service:
  id: "consent-pilot"
  ownerSquad: "CON"
  repository: "COPUR/EV_PnC_Consent_contracts"
interfaces:
  - id: "pilot-rest"
    kind: "openapi"
    specVersion: "3.1.0"
    version: "1.0.0"
    specPath: "api/openapi.yaml"
    exposure: "public"
    dataClassification: "public"
    lifecycle: "active"
    gateway:
      basePath: "/api/v1/pilot"
      authPolicyRef: "apikey"
      rateLimitProfile: "standart"
`
	manifestPath := filepath.Join(dir, "api-manifest.yaml")
	_ = os.WriteFile(manifestPath, []byte(manifestYAML), 0o600)

	// Generate README sections via --write-readme, then run full gate with --sarif.
	readmePath := filepath.Join(dir, "README.md")
	_ = os.WriteFile(readmePath, []byte("# EV_PnC_Consent_contracts\n"), 0o600)

	out.Reset()
	errBuf.Reset()
	if code := run([]string{"--root", dir, "--manifest", manifestPath, "--readme", readmePath, "--write-readme"}, &out, &errBuf); code != 0 {
		t.Fatalf("expected --write-readme exit 0, got %d (err=%s)", code, errBuf.String())
	}

	sarifPath := filepath.Join(dir, "contract-gate.sarif")
	normOut := filepath.Join(dir, "normalized-openapi31.json")
	out.Reset()
	errBuf.Reset()
	code := run([]string{
		"--root", dir,
		"--manifest", manifestPath,
		"--readme", readmePath,
		"--base-openapi", specPath,
		"--head-openapi", specPath,
		"--normalized-out", normOut,
		"--sarif", sarifPath,
	}, &out, &errBuf)
	if code != 0 || !strings.Contains(out.String(), "pnc-contract-gate: OK") {
		t.Fatalf("expected exit 0 OK, got %d (out=%q err=%q)", code, out.String(), errBuf.String())
	}
	if _, err := os.Stat(sarifPath); err != nil {
		t.Fatalf("expected SARIF output file: %v", err)
	}

	// Breaking OpenAPI candidate returns exit 1 and writes SARIF findings.
	brokenSpec := filepath.Join(dir, "broken.yaml")
	_ = os.WriteFile(brokenSpec, []byte(`openapi: "3.1.0"
info: {title: "Pilot API", version: "1.0.1"}
paths: {}
`), 0o600)
	out.Reset()
	errBuf.Reset()
	if code := run([]string{
		"--root", dir,
		"--manifest", manifestPath,
		"--readme", readmePath,
		"--base-openapi", specPath,
		"--head-openapi", brokenSpec,
		"--sarif", sarifPath,
	}, &out, &errBuf); code != 1 {
		t.Fatalf("expected exit 1 on breaking OpenAPI diff, got %d", code)
	}

	// Additional CLI fail-closed branches: missing manifest, invalid manifest, drifted/missing README, missing/invalid head/base OpenAPI.
	if code := run([]string{"--manifest", filepath.Join(dir, "missing.yaml")}, &out, &errBuf); code != 1 {
		t.Fatalf("expected exit 1 on missing manifest, got %d", code)
	}
	badManifest := filepath.Join(dir, "bad-manifest.yaml")
	_ = os.WriteFile(badManifest, []byte(`schemaVersion: "9.9.9"`), 0o600)
	if code := run([]string{"--manifest", badManifest, "--sarif", sarifPath}, &out, &errBuf); code != 1 {
		t.Fatalf("expected exit 1 on invalid manifest schema, got %d", code)
	}
	if code := run([]string{"--manifest", manifestPath, "--readme", filepath.Join(dir, "missing-readme.md")}, &out, &errBuf); code != 1 {
		t.Fatalf("expected exit 1 on missing README, got %d", code)
	}
	driftedReadme := filepath.Join(dir, "drifted-readme.md")
	_ = os.WriteFile(driftedReadme, []byte("# Drifted\n"), 0o600)
	if code := run([]string{"--manifest", manifestPath, "--readme", driftedReadme}, &out, &errBuf); code != 1 {
		t.Fatalf("expected exit 1 on drifted README, got %d", code)
	}
	if code := run([]string{"--manifest", manifestPath, "--head-openapi", filepath.Join(dir, "no.yaml")}, &out, &errBuf); code != 1 {
		t.Fatalf("expected exit 1 on missing head OpenAPI, got %d", code)
	}
	badSpec := filepath.Join(dir, "bad-spec.yaml")
	_ = os.WriteFile(badSpec, []byte(`swagger: "1.2"`), 0o600)
	if code := run([]string{"--manifest", manifestPath, "--head-openapi", badSpec}, &out, &errBuf); code != 1 {
		t.Fatalf("expected exit 1 on unconvertible Swagger 1.2 spec, got %d", code)
	}
	if code := run([]string{"--manifest", manifestPath, "--head-openapi", specPath, "--base-openapi", filepath.Join(dir, "no-base.yaml")}, &out, &errBuf); code != 1 {
		t.Fatalf("expected exit 1 on missing base OpenAPI, got %d", code)
	}

	origArgs := os.Args
	origExit := exitFunc
	defer func() {
		os.Args = origArgs
		exitFunc = origExit
	}()
	gotCode := -1
	exitFunc = func(c int) { gotCode = c }
	os.Args = []string{"pnc-contract-gate", "--root", dir, "--manifest", manifestPath, "--readme", readmePath}
	main()
	if gotCode != 0 {
		t.Fatalf("main() expected exit 0, got %d", gotCode)
	}
}
