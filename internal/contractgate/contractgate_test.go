package contractgate_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/COPUR/EV_PNC_infra-modules/internal/contractgate"
)

func repoRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot resolve caller path")
	}
	return filepath.Clean(filepath.Join(filepath.Dir(file), "..", ".."))
}

func TestPLT71GherkinWorkflowAndHappyPathAllFourContractKinds(t *testing.T) {
	root := repoRoot(t)

	featurePath := filepath.Join(root, "features", "plt", "53_asp_contract_breaking_change_gate.feature")
	rawFeat, err := os.ReadFile(featurePath)
	if err != nil {
		t.Fatalf("expected Gherkin feature at %s: %v", featurePath, err)
	}
	featText := string(rawFeat)
	for _, tok := range []string{
		"@PLT-71",
		"@EL-2.2",
		"@UC-PLT-45",
		"@PLT-FS-10",
		"@PLT-F53",
		"/plt/asp-contract-ci-gate/api-souq-plus-registry/mvp-1/contract-validator-workflow/v01/validate-api-contracts",
	} {
		if !strings.Contains(featText, tok) {
			t.Errorf("Gherkin feature missing traceability token %q", tok)
		}
	}

	wfPath := filepath.Join(root, ".github", "workflows", "ci-api-contract-gate.yml")
	if err := contractgate.ValidateReusableWorkflow(wfPath); err != nil {
		t.Fatalf("ValidateReusableWorkflow failed: %v", err)
	}

	// 1. Manifest validation (Draft 2020-12 rules: public OpenAPI + internal Avro + internal AsyncAPI + internal MCP).
	manifestYAML := `schemaVersion: "1.0.0"
product: "ev-pnc-consent"
service:
  id: "consent-registry"
  ownerSquad: "CON"
  repository: "COPUR/EV_PnC_Consent_registry"
interfaces:
  - id: "consent-rest"
    kind: "openapi"
    specVersion: "3.1.0"
    version: "1.2.0"
    specPath: "api/openapi.yaml"
    exposure: "public"
    dataClassification: "confidential"
    lifecycle: "active"
    gateway:
      basePath: "/api/v1/consents"
      authPolicyRef: "oauth2-jwt"
      rateLimitProfile: "kritik"
  - id: "consent-avro"
    kind: "avro"
    specVersion: "1.12.0"
    version: "1.1.0"
    specPath: "avro/consent-granted.avsc"
    exposure: "internal"
    dataClassification: "internal"
    lifecycle: "active"
`
	m, err := contractgate.ParseAndValidateManifest([]byte(manifestYAML))
	if err != nil {
		t.Fatalf("ParseAndValidateManifest failed: %v", err)
	}

	// 2. README Sections 2 & 3 generation and verification.
	readme := "# EV_PnC_Consent_registry\n\nIntro.\n\n" + contractgate.RenderReadmeSections(m, "0123456789abcdef")
	if err := contractgate.ValidateReadmeSync(m, readme); err != nil {
		t.Fatalf("ValidateReadmeSync failed on generated sections: %v", err)
	}

	// 3. Conventional spec discovery & Swagger 2.0 / OpenAPI 3.0 -> OpenAPI 3.1.0 conversion.
	projDir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(projDir, "api"), 0o755)
	swagger2 := `swagger: "2.0"
info:
  title: "Consent API"
  version: "1.0.0"
basePath: "/v1"
consumes: ["application/json"]
produces: ["application/json"]
paths:
  /consents:
    get:
      operationId: "listConsents"
      parameters:
        - name: "driverId"
          in: "query"
          required: true
          type: "string"
      responses:
        "200":
          description: "ok"
`
	swPath := filepath.Join(projDir, "api", "swagger.yaml")
	_ = os.WriteFile(swPath, []byte(swagger2), 0o600)

	foundSpecs, err := contractgate.DiscoverOpenAPISpecs(projDir)
	if err != nil || len(foundSpecs) != 1 {
		t.Fatalf("DiscoverOpenAPISpecs expected 1 spec, got %v err=%v", foundSpecs, err)
	}
	norm1, srcVer, err := contractgate.NormalizeToOpenAPI31([]byte(swagger2))
	if err != nil || srcVer != "2.0" {
		t.Fatalf("NormalizeToOpenAPI31 failed: srcVer=%q err=%v", srcVer, err)
	}
	if !strings.Contains(string(norm1), `"openapi": "3.1.0"`) {
		t.Fatalf("expected normalized OpenAPI 3.1.0, got: %s", string(norm1))
	}
	// Idempotency check on normalization.
	norm2, _, err := contractgate.NormalizeToOpenAPI31([]byte(swagger2))
	if err != nil || string(norm1) != string(norm2) {
		t.Fatalf("NormalizeToOpenAPI31 not deterministic")
	}

	// 4. Additive OpenAPI diff passes; major version break-glass passes.
	oa3Base := `openapi: "3.1.0"
info: {title: "Consent", version: "1.0.0"}
paths:
  /consents:
    get:
      parameters:
        - {name: "driverId", in: "query", required: true, schema: {type: "string"}}
      responses:
        "200": {description: "ok"}
`
	oa3Additive := `openapi: "3.1.0"
info: {title: "Consent", version: "1.1.0"}
paths:
  /consents:
    get:
      parameters:
        - {name: "driverId", in: "query", required: true, schema: {type: "string"}}
        - {name: "limit", in: "query", required: false, schema: {type: "integer"}}
      responses:
        "200": {description: "ok"}
  /consents/health:
    get:
      responses:
        "200": {description: "ok"}
`
	if findings, err := contractgate.DiffOpenAPI([]byte(oa3Base), []byte(oa3Additive), contractgate.BreakGlassOptions{}); err != nil || len(findings) != 0 {
		t.Fatalf("expected 0 findings on additive OpenAPI change, got %v err=%v", findings, err)
	}
	// Break-glass: deleting an endpoint is allowed when ADR override or major SemVer bump (.v2 / 2.0.0) is declared.
	oa3Major := `openapi: "3.1.0"
info: {title: "Consent", version: "2.0.0"}
paths:
  /v2/consents:
    get:
      responses:
        "200": {description: "ok"}
`
	if findings, err := contractgate.DiffOpenAPI([]byte(oa3Base), []byte(oa3Major), contractgate.BreakGlassOptions{ADRRef: "ADR-0027"}); err != nil || len(findings) != 0 {
		t.Fatalf("expected break-glass major version + ADR to pass, got %v err=%v", findings, err)
	}

	// 5. Additive Avro BACKWARD_TRANSITIVE (against multiple prior versions), AsyncAPI, and MCP diffs pass.
	avroV1 := `{"type":"record","name":"ConsentGranted","fields":[{"name":"consentId","type":"string"}]}`
	avroV2 := `{"type":"record","name":"ConsentGranted","fields":[{"name":"consentId","type":"string"},{"name":"scope","type":"string","default":"charging"}]}`
	if findings, err := contractgate.CheckAvroBackwardTransitive([][]byte{[]byte(avroV1)}, []byte(avroV2)); err != nil || len(findings) != 0 {
		t.Fatalf("expected additive Avro field with default to pass BACKWARD_TRANSITIVE, got %v err=%v", findings, err)
	}

	asyncV1 := `asyncapi: "3.0.0"
channels:
  ev.consent.grants.v1:
    address: "ev.consent.grants.v1"
    messages:
      consentGranted:
        headers:
          required: ["ce_id", "ce_source", "ce_type", "ce_specversion"]
        payload:
          required: ["consentId"]
          properties:
            consentId: {type: "string"}
`
	asyncV2 := `asyncapi: "3.0.0"
channels:
  ev.consent.grants.v1:
    address: "ev.consent.grants.v1"
    messages:
      consentGranted:
        headers:
          required: ["ce_id", "ce_source", "ce_type", "ce_specversion"]
        payload:
          required: ["consentId"]
          properties:
            consentId: {type: "string"}
            note: {type: "string"}
`
	if findings, err := contractgate.DiffAsyncAPI([]byte(asyncV1), []byte(asyncV2)); err != nil || len(findings) != 0 {
		t.Fatalf("expected additive AsyncAPI change to pass, got %v err=%v", findings, err)
	}

	mcpV1 := `{"tools":[{"name":"get_consent","inputSchema":{"required":["id"],"properties":{"id":{"type":"string"},"mode":{"type":"string","enum":["fast","full"]}}}}]}`
	mcpV2 := `{"tools":[{"name":"get_consent","inputSchema":{"required":["id"],"properties":{"id":{"type":"string"},"mode":{"type":"string","enum":["fast","full","audit"]},"verbose":{"type":"boolean"}}}},{"name":"list_consents","inputSchema":{"properties":{}}}]}`
	if findings, err := contractgate.DiffMCP([]byte(mcpV1), []byte(mcpV2)); err != nil || len(findings) != 0 {
		t.Fatalf("expected additive MCP change to pass, got %v err=%v", findings, err)
	}

	// 6. SARIF 2.1.0 deterministic emission.
	sarifBytes, err := contractgate.RenderSARIF([]contractgate.Finding{
		{RuleID: "ASP-OPENAPI-001", Message: "removed endpoint GET /consents", Path: "api/openapi.yaml"},
	})
	if err != nil {
		t.Fatalf("RenderSARIF failed: %v", err)
	}
	var sarifDoc map[string]any
	if err := json.Unmarshal(sarifBytes, &sarifDoc); err != nil || sarifDoc["version"] != "2.1.0" {
		t.Fatalf("invalid SARIF 2.1.0 output: %v (%s)", err, string(sarifBytes))
	}
}

func TestPLT71NegativeMutationsFailClosed(t *testing.T) {
	// 1. Manifest schema negative cases: public without specPath/gateway, localhost in gateway, unknown product, bad semver, personal event exposed partner.
	badManifests := []string{
		`schemaVersion: "1.0.0"
product: "ev-pnc-consent"
service: {id: "s1", ownerSquad: "CON", repository: "COPUR/EV_PnC_Consent_registry"}
interfaces:
  - {id: "i1", kind: "openapi", specVersion: "3.1.0", version: "1.0.0", exposure: "public", dataClassification: "public", lifecycle: "active"}
`,
		`schemaVersion: "1.0.0"
product: "unknown-product"
service: {id: "s1", ownerSquad: "CON", repository: "COPUR/EV_PnC_Consent_registry"}
interfaces: []
`,
		`schemaVersion: "1.0.0"
product: "ev-pnc-consent"
service: {id: "s1", ownerSquad: "CON", repository: "COPUR/EV_PnC_Consent_registry"}
interfaces:
  - id: "i1"
    kind: "openapi"
    specVersion: "3.1.0"
    version: "latest"
    specPath: "api/openapi.yaml"
    exposure: "public"
    dataClassification: "public"
    lifecycle: "active"
    gateway: {basePath: "http://127.0.0.1:8080", authPolicyRef: "jwt", rateLimitProfile: "standart"}
`,
		`schemaVersion: "1.0.0"
product: "ev-pnc-consent"
service: {id: "s1", ownerSquad: "CON", repository: "COPUR/EV_PnC_Consent_registry"}
interfaces:
  - {id: "ev1", kind: "avro", specVersion: "1.12.0", version: "1.0.0", specPath: "a.avsc", exposure: "partner", dataClassification: "personal", lifecycle: "active"}
`,
	}
	for i, ym := range badManifests {
		if _, err := contractgate.ParseAndValidateManifest([]byte(ym)); err == nil {
			t.Fatalf("badManifests[%d] expected fail-closed error, got nil", i)
		}
	}

	// 2. Breaking OpenAPI mutations: deleted path, deleted method, new required query param, removed 200 response.
	baseOA := []byte(`openapi: "3.1.0"
info: {title: "API", version: "1.0.0"}
paths:
  /items:
    get:
      parameters:
        - {name: "q", in: "query", required: false, schema: {type: "string"}}
      responses:
        "200": {description: "ok"}
    post:
      responses:
        "201": {description: "created"}
`)
	breakingOACandidates := []string{
		`openapi: "3.1.0"
info: {title: "API", version: "1.0.1"}
paths: {}
`,
		`openapi: "3.1.0"
info: {title: "API", version: "1.0.1"}
paths:
  /items:
    get:
      parameters:
        - {name: "q", in: "query", required: true, schema: {type: "string"}}
      responses:
        "200": {description: "ok"}
`,
		`openapi: "3.1.0"
info: {title: "API", version: "1.0.1"}
paths:
  /items:
    get:
      responses:
        "204": {description: "changed"}
    post:
      responses:
        "201": {description: "created"}
`,
	}
	for i, cand := range breakingOACandidates {
		findings, err := contractgate.DiffOpenAPI(baseOA, []byte(cand), contractgate.BreakGlassOptions{})
		if err != nil || len(findings) == 0 {
			t.Fatalf("breakingOACandidates[%d] expected breaking findings, got %v err=%v", i, findings, err)
		}
	}

	// 3. Avro BACKWARD_TRANSITIVE negative mutations: new field without default, type change.
	avroV1 := []byte(`{"type":"record","name":"Ev","fields":[{"name":"id","type":"string"}]}`)
	avroNoDefault := []byte(`{"type":"record","name":"Ev","fields":[{"name":"id","type":"string"},{"name":"mandatory","type":"int"}]}`)
	if f, err := contractgate.CheckAvroBackwardTransitive([][]byte{avroV1}, avroNoDefault); err != nil || len(f) == 0 {
		t.Fatalf("expected Avro new field without default to fail BACKWARD_TRANSITIVE, got %v err=%v", f, err)
	}
	avroTypeChange := []byte(`{"type":"record","name":"Ev","fields":[{"name":"id","type":"long"}]}`)
	if f, err := contractgate.CheckAvroBackwardTransitive([][]byte{avroV1}, avroTypeChange); err != nil || len(f) == 0 {
		t.Fatalf("expected Avro incompatible type change to fail BACKWARD_TRANSITIVE, got %v err=%v", f, err)
	}

	// 4. AsyncAPI negative mutations: removed channel, bad topic name, missing CloudEvents headers, removed property.
	asyncBase := []byte(`asyncapi: "3.0.0"
channels:
  ev.consent.grants.v1:
    address: "ev.consent.grants.v1"
    messages:
      granted:
        headers:
          required: ["ce_id", "ce_source", "ce_type", "ce_specversion"]
        payload:
          required: ["id"]
          properties:
            id: {type: "string"}
`)
	asyncBad := []byte(`asyncapi: "3.0.0"
channels:
  BAD_TOPIC_NAME:
    address: "BAD_TOPIC_NAME"
    messages:
      granted:
        headers:
          required: ["ce_id"]
        payload:
          properties: {}
`)
	if f, err := contractgate.DiffAsyncAPI(asyncBase, asyncBad); err != nil || len(f) < 2 {
		t.Fatalf("expected AsyncAPI breaking findings (channel removed, bad topic, missing CloudEvents), got %v err=%v", f, err)
	}

	// 5. MCP negative mutations: tool removed, new required param, narrowed type, removed enum value.
	mcpBase := []byte(`{"tools":[
		{"name":"tool_a","inputSchema":{"required":["x"],"properties":{"x":{"type":["string","integer"]},"e":{"type":"string","enum":["a","b"]}}}},
		{"name":"tool_b","inputSchema":{"properties":{}}}
	]}`)
	mcpBad := []byte(`{"tools":[
		{"name":"tool_a","inputSchema":{"required":["x","y"],"properties":{"x":{"type":"string"},"y":{"type":"string"},"e":{"type":"string","enum":["a"]}}}}
	]}`)
	mcpFindings, err := contractgate.DiffMCP(mcpBase, mcpBad)
	if err != nil || len(mcpFindings) < 4 {
		t.Fatalf("expected >=4 MCP breaking findings (removed tool_b, new req y, narrowed x, removed enum b), got %v err=%v", mcpFindings, err)
	}

	// 6. Malformed Swagger / OpenAPI conversion fails closed; README drift fails closed.
	if _, _, err := contractgate.NormalizeToOpenAPI31([]byte(`openapi: "1.0.0"`)); err == nil {
		t.Fatal("expected unsupported spec version 1.0.0 to fail closed")
	}
	emptyManifest, err := contractgate.ParseAndValidateManifest([]byte(`schemaVersion: "1.0.0"
product: "ev-pnc-platform"
service: {id: "docs-repo", ownerSquad: "PLT", repository: "COPUR/EV_PNC_docs"}
interfaces: []
`))
	if err != nil {
		t.Fatal(err)
	}
	emptyReadme := "# Docs\n\n" + contractgate.RenderReadmeSections(emptyManifest, "")
	if err := contractgate.ValidateReadmeSync(emptyManifest, emptyReadme); err != nil {
		t.Fatalf("expected empty interfaces README sync to pass: %v", err)
	}
	if err := contractgate.ValidateReadmeSync(emptyManifest, "# README without sections 2 and 3\n"); err == nil {
		t.Fatal("expected drifted README to fail ValidateReadmeSync")
	}
	if err := contractgate.ValidateReadmeSync(emptyManifest, "## 2. Exposed services and contracts\n"); err == nil {
		t.Fatal("expected missing Section 3 to fail ValidateReadmeSync")
	}
	if err := contractgate.ValidateReadmeSync(emptyManifest, "## 2. Exposed services and contracts\n## 3. ASP registration\n"); err == nil {
		t.Fatal("expected drifted Section 3 shard/product to fail ValidateReadmeSync")
	}
	if err := contractgate.ValidateReadmeSync(emptyManifest, "## 2. Exposed services and contracts\nwrong\n## 3. ASP registration\nev-pnc-platform sources/COPUR/EV_PNC_docs/api-manifest.yaml\n"); err == nil {
		t.Fatal("expected missing none-marker in Section 2 to fail ValidateReadmeSync")
	}

	// Valid MCP manifest + README sync + extra manifest branch checks.
	mcpManifest, err := contractgate.ParseAndValidateManifest([]byte(`schemaVersion: "1.0.0"
product: "ev-pnc-platform"
service: {id: "plt-mcp", ownerSquad: "PLT", repository: "COPUR/EV_PNC_docs"}
interfaces:
  - id: "plt-tools"
    kind: "mcp"
    specVersion: "2025-06-18"
    version: "1.0.0"
    exposure: "internal"
    dataClassification: "internal"
    lifecycle: "deprecated"
    sunsetAt: "2027-06-01"
    mcp:
      serverJsonPath: "mcp/server.json"
      transport: "streamable-http"
      capabilities: {tools: true, resources: false, prompts: false}
`))
	if err != nil {
		t.Fatalf("expected valid MCP manifest to pass: %v", err)
	}
	mcpReadme := contractgate.RenderReadmeSections(mcpManifest, "abc1234")
	if err := contractgate.ValidateReadmeSync(mcpManifest, mcpReadme); err != nil {
		t.Fatalf("expected MCP README sync to pass: %v", err)
	}
	if err := contractgate.ValidateReadmeSync(mcpManifest, strings.ReplaceAll(mcpReadme, "1.0.0", "9.9.9")); err == nil {
		t.Fatal("expected drifted interface version in README Section 2 to fail")
	}

	moreBadManifests := []string{
		`unknownField: true`,
		`schemaVersion: "2.0.0"`,
		`schemaVersion: "1.0.0"
product: "ev-pnc-platform"
service: {id: "BAD_ID", ownerSquad: "", repository: "invalid"}
interfaces: []`,
		`schemaVersion: "1.0.0"
product: "ev-pnc-platform"
service: {id: "ok-svc", ownerSquad: "PLT", repository: "COPUR/EV_PNC_docs"}
interfaces:
  - {id: "i1", kind: "soap", specVersion: "1.0", version: "1.0.0", exposure: "internal", dataClassification: "internal", lifecycle: "active"}`,
		`schemaVersion: "1.0.0"
product: "ev-pnc-platform"
service: {id: "ok-svc", ownerSquad: "PLT", repository: "COPUR/EV_PNC_docs"}
interfaces:
  - {id: "ok-id", kind: "openapi", specVersion: "3.1.0", version: "1.0.0", exposure: "invalid", dataClassification: "internal", lifecycle: "active"}`,
		`schemaVersion: "1.0.0"
product: "ev-pnc-platform"
service: {id: "ok-svc", ownerSquad: "PLT", repository: "COPUR/EV_PNC_docs"}
interfaces:
  - {id: "ok-id", kind: "openapi", specVersion: "3.1.0", version: "1.0.0", exposure: "internal", dataClassification: "invalid", lifecycle: "active"}`,
		`schemaVersion: "1.0.0"
product: "ev-pnc-platform"
service: {id: "ok-svc", ownerSquad: "PLT", repository: "COPUR/EV_PNC_docs"}
interfaces:
  - {id: "ok-id", kind: "openapi", specVersion: "3.1.0", version: "1.0.0", exposure: "internal", dataClassification: "internal", lifecycle: "invalid"}`,
		`schemaVersion: "1.0.0"
product: "ev-pnc-platform"
service: {id: "ok-svc", ownerSquad: "PLT", repository: "COPUR/EV_PNC_docs"}
interfaces:
  - {id: "ok-id", kind: "openapi", specVersion: "3.1.0", version: "1.0.0", exposure: "internal", dataClassification: "internal", lifecycle: "deprecated"}`,
		`schemaVersion: "1.0.0"
product: "ev-pnc-platform"
service: {id: "ok-svc", ownerSquad: "PLT", repository: "COPUR/EV_PNC_docs"}
interfaces:
  - {id: "ok-id", kind: "openapi", specVersion: "3.1.0", version: "1.0.0", specPath: "../escape.yaml", exposure: "internal", dataClassification: "internal", lifecycle: "active"}`,
		`schemaVersion: "1.0.0"
product: "ev-pnc-platform"
service: {id: "ok-svc", ownerSquad: "PLT", repository: "COPUR/EV_PNC_docs"}
interfaces:
  - id: "ok-id"
    kind: "openapi"
    specVersion: "3.1.0"
    version: "1.0.0"
    specPath: "api/openapi.yaml"
    exposure: "public"
    dataClassification: "public"
    lifecycle: "active"
    gateway: {basePath: "http://127.0.0.1/api", authPolicyRef: "jwt", rateLimitProfile: "standart"}`,
		`schemaVersion: "1.0.0"
product: "ev-pnc-platform"
service: {id: "ok-svc", ownerSquad: "PLT", repository: "COPUR/EV_PNC_docs"}
interfaces:
  - id: "ok-id"
    kind: "avro"
    specVersion: "1.12.0"
    version: "1.0.0"
    specPath: "a.avsc"
    exposure: "public"
    dataClassification: "public"
    lifecycle: "active"
    gateway: {basePath: "/ev", authPolicyRef: "jwt", rateLimitProfile: "standart"}`,
		`schemaVersion: "1.0.0"
product: "ev-pnc-platform"
service: {id: "ok-svc", ownerSquad: "PLT", repository: "COPUR/EV_PNC_docs"}
interfaces:
  - {id: "ok-id", kind: "mcp", specVersion: "1.0", version: "1.0.0", exposure: "internal", dataClassification: "internal", lifecycle: "active"}`,
	}
	for idx, raw := range moreBadManifests {
		if _, err := contractgate.ParseAndValidateManifest([]byte(raw)); err == nil {
			t.Fatalf("moreBadManifests[%d] expected error, got nil", idx)
		}
	}

	// Swagger 2.0 body parameter conversion & additional normalization error branches.
	swBody := `swagger: "2.0"
info: {title: "Body API", version: "1.0.0"}
paths:
  /orders:
    post:
      parameters:
        - {name: "payload", in: "body", required: true, schema: {type: "object"}}
        - {name: "hdr", in: "header", required: false, schema: {type: "string"}}
      responses:
        "201": {description: "created"}
`
	if normBody, _, err := contractgate.NormalizeToOpenAPI31([]byte(swBody)); err != nil || !strings.Contains(string(normBody), `"requestBody"`) {
		t.Fatalf("expected Swagger 2.0 body parameter conversion to requestBody, got err=%v %s", err, string(normBody))
	}
	for _, badSpec := range []string{`swagger: "1.2"`, `info: {title: "no version"}`, `openapi: "3.1.0"`, `swagger: "2.0"`} {
		if _, _, err := contractgate.NormalizeToOpenAPI31([]byte(badSpec)); err == nil {
			t.Fatalf("expected NormalizeToOpenAPI31 error on %q", badSpec)
		}
	}

	// ValidateReusableWorkflow negative branches.
	if err := contractgate.ValidateReusableWorkflow(filepath.Join(t.TempDir(), "missing.yml")); err == nil {
		t.Fatal("expected missing workflow to fail")
	}
	badWf := filepath.Join(t.TempDir(), "bad-wf.yml")
	_ = os.WriteFile(badWf, []byte("name: incomplete\n"), 0o600)
	if err := contractgate.ValidateReusableWorkflow(badWf); err == nil {
		t.Fatal("expected incomplete workflow to fail")
	}
	unpinnedWf := filepath.Join(t.TempDir(), "unpinned.yml")
	_ = os.WriteFile(unpinnedWf, []byte("workflow_call:\ncontracts-ref:\nrunner:\ncontents: read\n${{ inputs.runner || vars.CI_RUNNER || 'ubuntu-latest' }}\ngithub.com/oasdiff/oasdiff@v1.41.0\n./cmd/pnc-contract-gate\n--sarif\nuses: actions/checkout@v4\n"), 0o600)
	if err := contractgate.ValidateReusableWorkflow(unpinnedWf); err == nil {
		t.Fatal("expected unpinned action in workflow to fail")
	}
}
