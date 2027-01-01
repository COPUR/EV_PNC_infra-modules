// Package contractgate implements the EL-2.2 / PLT-71 Api-Souq-Plus pure-Go
// contract validator and breaking-change CI gate (ADR-0021 zero-Python):
//   - Draft 2020-12 api-manifest.yaml validation (public/partner contract & gateway rules)
//   - Conventional Swagger 2.0 / OpenAPI 3.x discovery and normalization to OpenAPI 3.1.0
//   - Breaking-change diffs across OpenAPI (plus oasdiff v1.41.0 integration),
//     Avro BACKWARD_TRANSITIVE (Avro 1.12.0), AsyncAPI 3.0 (topic & CloudEvents headers),
//     and MCP JSON-RPC tool schemas
//   - README Section 2 (Exposed services and contracts) & Section 3 (ASP registration) sync
//   - Deterministic SARIF 2.1.0 output
package contractgate

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

var (
	allowedProducts = map[string]bool{
		"copur-portfolio":            true,
		"owner-portfolio":            true,
		"daily-ev-news":              true,
		"daily-news-agent":           true,
		"ea-observer":                true,
		"elms":                       true,
		"ev-pnc-consent":             true,
		"ev-pnc-platform":            true,
		"fintechbankx-platform":      true,
		"masrufi":                    true,
		"opf-agentive-platform":      true,
		"redbank-agentive-framework": true,
		"xbank-agentive-framework":   true,
	}

	idRe          = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,62}$`)
	repoRe        = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)
	semverRe      = regexp.MustCompile(`^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)(?:-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?$`)
	unsafeValueRe = regexp.MustCompile(`(?i)(127\.0\.0\.1|localhost|://|gh[opsu]_|github_pat_|sk-)`)
	topicNameRe   = regexp.MustCompile(`^[a-z][a-z0-9-]*(\.[a-z0-9-]+)+\.v[1-9][0-9]*$`)
	usesActionRe  = regexp.MustCompile(`(?m)^\s*(?:-\s*)?uses:\s*([^\s#]+)`)
	hex40Re       = regexp.MustCompile(`^[0-9a-f]{40}$`)

	requiredCloudEventsHeaders = []string{"ce_id", "ce_source", "ce_type", "ce_specversion"}

	conventionalSpecRelPaths = []string{
		"openapi.yaml", "openapi.yml", "openapi.json",
		"swagger.yaml", "swagger.yml", "swagger.json",
		"api/openapi.yaml", "api/openapi.yml", "api/openapi.json",
		"api/swagger.yaml", "api/swagger.yml", "api/swagger.json",
		"docs/openapi.yaml", "docs/openapi.yml", "docs/openapi.json",
		"docs/swagger.yaml", "docs/swagger.yml", "docs/swagger.json",
		"api-docs/openapi.yaml", "api-docs/openapi.yml", "api-docs/openapi.json",
		"api-docs/swagger.yaml", "api-docs/swagger.yml", "api-docs/swagger.json",
		"build/openapi/openapi.yaml", "build/openapi/openapi.json",
		"target/openapi/openapi.yaml", "target/openapi/openapi.json",
	}
)

// GatewayConfig holds routing intent only (no secrets, URLs, or loopback literals).
type GatewayConfig struct {
	BasePath         string `yaml:"basePath" json:"basePath"`
	AuthPolicyRef    string `yaml:"authPolicyRef" json:"authPolicyRef"`
	RateLimitProfile string `yaml:"rateLimitProfile" json:"rateLimitProfile"`
}

// EventSecurityConfig holds PII minimization and transit encryption controls for personal event streams.
type EventSecurityConfig struct {
	PIIMinimized        bool   `yaml:"piiMinimized" json:"piiMinimized"`
	EncryptionInTransit string `yaml:"encryptionInTransit" json:"encryptionInTransit"`
	ConsentBasisRef     string `yaml:"consentBasisRef" json:"consentBasisRef"`
}

// MCPCapabilities describes exposed MCP server primitives.
type MCPCapabilities struct {
	Tools     bool `yaml:"tools" json:"tools"`
	Resources bool `yaml:"resources" json:"resources"`
	Prompts   bool `yaml:"prompts" json:"prompts"`
}

// MCPConfig describes MCP server contract metadata.
type MCPConfig struct {
	ServerJSONPath string          `yaml:"serverJsonPath" json:"serverJsonPath"`
	Transport      string          `yaml:"transport" json:"transport"`
	Capabilities   MCPCapabilities `yaml:"capabilities" json:"capabilities"`
}

// InterfaceSpec describes one exposed REST, event, or MCP interface in api-manifest.yaml.
type InterfaceSpec struct {
	ID                 string               `yaml:"id" json:"id"`
	Kind               string               `yaml:"kind" json:"kind"`
	SpecVersion        string               `yaml:"specVersion" json:"specVersion"`
	Version            string               `yaml:"version" json:"version"`
	SpecPath           string               `yaml:"specPath" json:"specPath"`
	Exposure           string               `yaml:"exposure" json:"exposure"`
	DataClassification string               `yaml:"dataClassification" json:"dataClassification"`
	Lifecycle          string               `yaml:"lifecycle" json:"lifecycle"`
	SunsetAt           string               `yaml:"sunsetAt" json:"sunsetAt"`
	Gateway            *GatewayConfig       `yaml:"gateway" json:"gateway"`
	EventSecurity      *EventSecurityConfig `yaml:"eventSecurity" json:"eventSecurity"`
	MCP                *MCPConfig           `yaml:"mcp" json:"mcp"`
}

// ServiceMeta identifies the owning squad and repository of a service.
type ServiceMeta struct {
	ID         string `yaml:"id" json:"id"`
	OwnerSquad string `yaml:"ownerSquad" json:"ownerSquad"`
	Repository string `yaml:"repository" json:"repository"`
}

// ConsumesEdge declares a downstream contract dependency for lineage checks.
type ConsumesEdge struct {
	TargetServiceID  string `yaml:"targetServiceId" json:"targetServiceId"`
	TargetContractID string `yaml:"targetContractId" json:"targetContractId"`
	VersionRange     string `yaml:"versionRange" json:"versionRange"`
	Transport        string `yaml:"transport" json:"transport"`
}

// Manifest represents the Api-Souq-Plus Draft 2020-12 api-manifest.yaml.
type Manifest struct {
	SchemaVersion string          `yaml:"schemaVersion" json:"schemaVersion"`
	Product       string          `yaml:"product" json:"product"`
	Service       ServiceMeta     `yaml:"service" json:"service"`
	Interfaces    []InterfaceSpec `yaml:"interfaces" json:"interfaces"`
	Consumes      []ConsumesEdge  `yaml:"consumes" json:"consumes"`
}

// BreakGlassOptions configures explicit major-version or ADR break-glass overrides.
type BreakGlassOptions struct {
	ADRRef        string
	LabelOverride bool
}

// Finding represents a deterministic contract or breaking-change violation.
type Finding struct {
	RuleID  string `json:"ruleId"`
	Message string `json:"message"`
	Path    string `json:"path,omitempty"`
}

// ParseAndValidateManifest decodes and validates api-manifest.yaml against Draft 2020-12 rules.
func ParseAndValidateManifest(raw []byte) (Manifest, error) {
	dec := yaml.NewDecoder(strings.NewReader(string(raw)))
	dec.KnownFields(true)
	var m Manifest
	if err := dec.Decode(&m); err != nil {
		return Manifest{}, fmt.Errorf("decode api-manifest.yaml: %w", err)
	}
	if m.SchemaVersion != "1.0.0" {
		return Manifest{}, fmt.Errorf("schemaVersion must be '1.0.0', got %q", m.SchemaVersion)
	}
	if !allowedProducts[m.Product] {
		return Manifest{}, fmt.Errorf("unknown product %q (must be one of the 12 registered products)", m.Product)
	}
	if !idRe.MatchString(m.Service.ID) || strings.TrimSpace(m.Service.OwnerSquad) == "" || !repoRe.MatchString(m.Service.Repository) {
		return Manifest{}, fmt.Errorf("invalid service metadata: id=%q ownerSquad=%q repo=%q",
			m.Service.ID, m.Service.OwnerSquad, m.Service.Repository)
	}

	seenIfaces := map[string]bool{}
	for _, ifc := range m.Interfaces {
		if !idRe.MatchString(ifc.ID) || seenIfaces[ifc.ID] {
			return Manifest{}, fmt.Errorf("invalid or duplicate interface id %q", ifc.ID)
		}
		seenIfaces[ifc.ID] = true
		if !slices.Contains([]string{"openapi", "asyncapi", "avro", "mcp"}, ifc.Kind) {
			return Manifest{}, fmt.Errorf("interface %s: unsupported kind %q", ifc.ID, ifc.Kind)
		}
		if !semverRe.MatchString(ifc.Version) {
			return Manifest{}, fmt.Errorf("interface %s: version %q must be strict SemVer (never 'latest')", ifc.ID, ifc.Version)
		}
		if !slices.Contains([]string{"public", "partner", "internal"}, ifc.Exposure) {
			return Manifest{}, fmt.Errorf("interface %s: invalid exposure %q", ifc.ID, ifc.Exposure)
		}
		if !slices.Contains([]string{"public", "internal", "confidential", "personal", "restricted-pii"}, ifc.DataClassification) {
			return Manifest{}, fmt.Errorf("interface %s: invalid dataClassification %q", ifc.ID, ifc.DataClassification)
		}
		if !slices.Contains([]string{"experimental", "active", "deprecated", "retired"}, ifc.Lifecycle) {
			return Manifest{}, fmt.Errorf("interface %s: invalid lifecycle %q", ifc.ID, ifc.Lifecycle)
		}
		if (ifc.Lifecycle == "deprecated" || ifc.Lifecycle == "retired") && strings.TrimSpace(ifc.SunsetAt) == "" {
			return Manifest{}, fmt.Errorf("interface %s: deprecated/retired lifecycle requires sunsetAt", ifc.ID)
		}
		if ifc.SpecPath != "" && (strings.HasPrefix(ifc.SpecPath, "/") || strings.Contains(ifc.SpecPath, "..")) {
			return Manifest{}, fmt.Errorf("interface %s: unsafe specPath %q", ifc.ID, ifc.SpecPath)
		}

		if ifc.Exposure == "public" || ifc.Exposure == "partner" {
			if strings.TrimSpace(ifc.SpecPath) == "" || ifc.Gateway == nil {
				return Manifest{}, fmt.Errorf("interface %s: public/partner service MUST declare specPath and gateway", ifc.ID)
			}
			if !strings.HasPrefix(ifc.Gateway.BasePath, "/") ||
				strings.TrimSpace(ifc.Gateway.AuthPolicyRef) == "" ||
				strings.TrimSpace(ifc.Gateway.RateLimitProfile) == "" ||
				unsafeValueRe.MatchString(ifc.Gateway.BasePath) ||
				unsafeValueRe.MatchString(ifc.Gateway.AuthPolicyRef) {
				return Manifest{}, fmt.Errorf("interface %s: invalid or unsafe gateway routing intent", ifc.ID)
			}
		}

		if ifc.Kind == "asyncapi" || ifc.Kind == "avro" {
			if ifc.Exposure == "public" {
				return Manifest{}, fmt.Errorf("interface %s: asyncapi/avro cannot have public exposure", ifc.ID)
			}
			if ifc.DataClassification == "personal" || ifc.DataClassification == "restricted-pii" {
				if ifc.Exposure != "internal" || ifc.EventSecurity == nil || !ifc.EventSecurity.PIIMinimized {
					return Manifest{}, fmt.Errorf("interface %s: personal/restricted-pii event stream must be internal with eventSecurity", ifc.ID)
				}
			}
		}

		if ifc.Kind == "mcp" && (ifc.MCP == nil || strings.TrimSpace(ifc.MCP.ServerJSONPath) == "") {
			return Manifest{}, fmt.Errorf("interface %s: kind=mcp requires mcp.serverJsonPath", ifc.ID)
		}
	}

	return m, nil
}

// DiscoverOpenAPISpecs scans conventional paths and build artifacts for Swagger 2.0 / OpenAPI 3.x files.
func DiscoverOpenAPISpecs(root string) ([]string, error) {
	var found []string
	for _, rel := range conventionalSpecRelPaths {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if info, err := os.Stat(full); err == nil && !info.IsDir() {
			found = append(found, rel)
		}
	}
	sort.Strings(found)
	return found, nil
}

func interfaceCategory(kind string) string {
	switch kind {
	case "openapi":
		return "REST"
	case "asyncapi", "avro":
		return "event"
	case "mcp":
		return "MCP"
	default:
		return kind
	}
}

// RenderReadmeSections renders canonical README Section 2 (Exposed services and contracts)
// and Section 3 (ASP registration) from api-manifest.yaml.
func RenderReadmeSections(m Manifest, commitSHA string) string {
	sha := strings.TrimSpace(commitSHA)
	if sha == "" {
		sha = "HEAD"
	}
	catalogPath := fmt.Sprintf("sources/%s/api-manifest.yaml", m.Service.Repository)
	var b strings.Builder
	b.WriteString("## 2. Exposed services and contracts\n\n")
	if len(m.Interfaces) == 0 {
		b.WriteString("none — documentation / tooling / infrastructure only\n\n")
	} else {
		b.WriteString("| Service | Interface | Version | Exposure | Spec Link | ASP Catalog Link |\n")
		b.WriteString("|---|---|---|---|---|---|\n")
		for _, ifc := range m.Interfaces {
			specCell := ifc.SpecPath
			if specCell == "" && ifc.MCP != nil {
				specCell = ifc.MCP.ServerJSONPath
			}
			if specCell == "" {
				specCell = "internal"
			}
			fmt.Fprintf(&b, "| `%s` | `%s` (`%s`) | `%s` | `%s` | `%s` | `%s#%s` |\n",
				m.Service.ID, interfaceCategory(ifc.Kind), ifc.ID, ifc.Version, ifc.Exposure, specCell, catalogPath, ifc.ID)
		}
		b.WriteString("\n")
	}
	b.WriteString("## 3. ASP registration\n\n")
	fmt.Fprintf(&b, "- **Product**: `%s`\n", m.Product)
	fmt.Fprintf(&b, "- **Service ID**: `%s` (`%s`)\n", m.Service.ID, m.Service.OwnerSquad)
	fmt.Fprintf(&b, "- **Shard**: `%s`\n", catalogPath)
	fmt.Fprintf(&b, "- **Synced Ref**: `%s`\n", sha)
	return b.String()
}

// ValidateReadmeSync fails closed if README Sections 2 and 3 are missing or out of sync with api-manifest.yaml.
func ValidateReadmeSync(m Manifest, readmeText string) error {
	if !strings.Contains(readmeText, "## 2. Exposed services and contracts") {
		return fmt.Errorf("README missing '## 2. Exposed services and contracts'")
	}
	if !strings.Contains(readmeText, "## 3. ASP registration") {
		return fmt.Errorf("README missing '## 3. ASP registration'")
	}
	shardRef := fmt.Sprintf("sources/%s/api-manifest.yaml", m.Service.Repository)
	if !strings.Contains(readmeText, shardRef) || !strings.Contains(readmeText, m.Product) {
		return fmt.Errorf("README Section 3 out of sync with manifest product/shard (%s)", shardRef)
	}
	if len(m.Interfaces) == 0 {
		if !strings.Contains(readmeText, "none — documentation / tooling / infrastructure only") {
			return fmt.Errorf("README Section 2 must state 'none — documentation / tooling / infrastructure only' when interfaces=[]")
		}
		return nil
	}
	for _, ifc := range m.Interfaces {
		expectedRowPrefix := fmt.Sprintf("| `%s` | `%s` (`%s`) | `%s` | `%s` |",
			m.Service.ID, interfaceCategory(ifc.Kind), ifc.ID, ifc.Version, ifc.Exposure)
		if !strings.Contains(readmeText, expectedRowPrefix) {
			return fmt.Errorf("README Section 2 missing or drifted row for interface %s (expected prefix %q)", ifc.ID, expectedRowPrefix)
		}
	}
	return nil
}

// NormalizeToOpenAPI31 converts Swagger 2.0 or OpenAPI 3.0.x YAML/JSON into deterministic OpenAPI 3.1.0 JSON.
func NormalizeToOpenAPI31(raw []byte) ([]byte, string, error) {
	var doc map[string]any
	if err := yaml.Unmarshal(raw, &doc); err != nil || doc == nil {
		return nil, "", fmt.Errorf("parse OpenAPI/Swagger document: %w", err)
	}

	if sw, ok := doc["swagger"].(string); ok {
		if sw != "2.0" {
			return nil, "", fmt.Errorf("unsupported swagger version %q", sw)
		}
		converted, err := convertSwagger2ToOpenAPI31(doc)
		if err != nil {
			return nil, "", err
		}
		out, err := json.MarshalIndent(converted, "", "  ")
		return out, "2.0", err
	}

	oaVer, ok := doc["openapi"].(string)
	if !ok {
		return nil, "", fmt.Errorf("document missing 'openapi' or 'swagger' version field")
	}
	if !strings.HasPrefix(oaVer, "3.0.") && !strings.HasPrefix(oaVer, "3.1.") {
		return nil, "", fmt.Errorf("unsupported openapi version %q (expected 3.0.x or 3.1.x)", oaVer)
	}
	if _, hasPaths := doc["paths"]; !hasPaths {
		return nil, "", fmt.Errorf("OpenAPI document missing 'paths'")
	}
	normalized := cloneMap(doc)
	normalized["openapi"] = "3.1.0"
	normalized["x-source-spec-version"] = oaVer
	out, err := json.MarshalIndent(normalized, "", "  ")
	return out, oaVer, err
}

func convertSwagger2ToOpenAPI31(sw map[string]any) (map[string]any, error) {
	rawPaths, ok := sw["paths"].(map[string]any)
	if !ok || len(rawPaths) == 0 {
		return nil, fmt.Errorf("Swagger 2.0 document missing non-empty 'paths'")
	}
	basePath, _ := sw["basePath"].(string)
	basePath = strings.TrimRight(strings.TrimSpace(basePath), "/")

	newPaths := map[string]any{}
	for pKey, pVal := range rawPaths {
		opMap, ok := pVal.(map[string]any)
		if !ok {
			continue
		}
		fullPath := basePath + pKey
		if fullPath == "" || !strings.HasPrefix(fullPath, "/") {
			fullPath = "/" + strings.TrimLeft(fullPath, "/")
		}
		convertedOps := map[string]any{}
		for method, mVal := range opMap {
			mSpec, ok := mVal.(map[string]any)
			if !ok {
				continue
			}
			newOp := map[string]any{}
			if opID, ok := mSpec["operationId"]; ok {
				newOp["operationId"] = opID
			}
			if params, ok := mSpec["parameters"].([]any); ok {
				var oa3Params []any
				for _, pr := range params {
					pm, ok := pr.(map[string]any)
					if !ok {
						continue
					}
					inLoc, _ := pm["in"].(string)
					if inLoc == "body" {
						newOp["requestBody"] = map[string]any{
							"required": pm["required"] == true,
							"content": map[string]any{
								"application/json": map[string]any{"schema": pm["schema"]},
							},
						}
						continue
					}
					pCopy := map[string]any{
						"name":     pm["name"],
						"in":       inLoc,
						"required": pm["required"] == true,
					}
					if schemaObj, hasSchema := pm["schema"]; hasSchema {
						pCopy["schema"] = schemaObj
					} else if typStr, hasType := pm["type"].(string); hasType {
						pCopy["schema"] = map[string]any{"type": typStr}
					}
					oa3Params = append(oa3Params, pCopy)
				}
				if len(oa3Params) > 0 {
					newOp["parameters"] = oa3Params
				}
			}
			if resps, ok := mSpec["responses"].(map[string]any); ok {
				newOp["responses"] = resps
			}
			convertedOps[strings.ToLower(method)] = newOp
		}
		newPaths[fullPath] = convertedOps
	}

	out := map[string]any{
		"openapi":               "3.1.0",
		"x-source-spec-version": "2.0",
		"info":                  sw["info"],
		"paths":                 newPaths,
	}
	return out, nil
}

func cloneMap(in map[string]any) map[string]any {
	b, _ := json.Marshal(in)
	var out map[string]any
	_ = json.Unmarshal(b, &out)
	return out
}

func parseMajorVersion(doc map[string]any) int {
	info, _ := doc["info"].(map[string]any)
	ver, _ := info["version"].(string)
	head := strings.Split(strings.TrimSpace(ver), ".")[0]
	n, err := strconv.Atoi(head)
	if err != nil {
		return 0
	}
	return n
}

// DiffOpenAPI normalizes baseline and candidate specs to OpenAPI 3.1.0 and detects breaking REST changes.
func DiffOpenAPI(baseRaw, headRaw []byte, bg BreakGlassOptions) ([]Finding, error) {
	baseNorm, _, err := NormalizeToOpenAPI31(baseRaw)
	if err != nil {
		return nil, fmt.Errorf("baseline OpenAPI invalid: %w", err)
	}
	headNorm, _, err := NormalizeToOpenAPI31(headRaw)
	if err != nil {
		return nil, fmt.Errorf("candidate OpenAPI invalid: %w", err)
	}

	var baseDoc, headDoc map[string]any
	_ = json.Unmarshal(baseNorm, &baseDoc)
	_ = json.Unmarshal(headNorm, &headDoc)

	// Break-glass: major SemVer bump combined with ADR reference or explicit label override.
	baseMaj, headMaj := parseMajorVersion(baseDoc), parseMajorVersion(headDoc)
	if (bg.LabelOverride || strings.HasPrefix(strings.TrimSpace(bg.ADRRef), "ADR-")) && headMaj > baseMaj {
		return nil, nil
	}

	var findings []Finding
	basePaths, _ := baseDoc["paths"].(map[string]any)
	headPaths, _ := headDoc["paths"].(map[string]any)

	httpMethods := []string{"get", "post", "put", "patch", "delete", "head", "options"}
	for p, bVal := range basePaths {
		hVal, exists := headPaths[p]
		if !exists {
			findings = append(findings, Finding{
				RuleID:  "ASP-OPENAPI-PATH-REMOVED",
				Message: fmt.Sprintf("breaking change: removed path %s", p),
				Path:    p,
			})
			continue
		}
		bOps, _ := bVal.(map[string]any)
		hOps, _ := hVal.(map[string]any)
		for _, method := range httpMethods {
			bOpRaw, hasBaseOp := bOps[method]
			if !hasBaseOp {
				continue
			}
			hOpRaw, hasHeadOp := hOps[method]
			if !hasHeadOp {
				findings = append(findings, Finding{
					RuleID:  "ASP-OPENAPI-OPERATION-REMOVED",
					Message: fmt.Sprintf("breaking change: removed operation %s %s", strings.ToUpper(method), p),
					Path:    p,
				})
				continue
			}
			bOp, _ := bOpRaw.(map[string]any)
			hOp, _ := hOpRaw.(map[string]any)
			findings = append(findings, diffOpenAPIOperation(p, strings.ToUpper(method), bOp, hOp)...)
		}
	}

	sortFindings(findings)
	return findings, nil
}

func diffOpenAPIOperation(pathStr, method string, bOp, hOp map[string]any) []Finding {
	var findings []Finding
	baseReqParams := map[string]bool{}
	if bParams, ok := bOp["parameters"].([]any); ok {
		for _, rawP := range bParams {
			if pm, ok := rawP.(map[string]any); ok && pm["required"] == true {
				key := fmt.Sprintf("%v:%v", pm["in"], pm["name"])
				baseReqParams[key] = true
			}
		}
	}
	if hParams, ok := hOp["parameters"].([]any); ok {
		for _, rawP := range hParams {
			if pm, ok := rawP.(map[string]any); ok && pm["required"] == true {
				key := fmt.Sprintf("%v:%v", pm["in"], pm["name"])
				if !baseReqParams[key] {
					findings = append(findings, Finding{
						RuleID:  "ASP-OPENAPI-REQUIRED-PARAM-ADDED",
						Message: fmt.Sprintf("breaking change: %s %s made parameter %s required", method, pathStr, key),
						Path:    pathStr,
					})
				}
			}
		}
	}

	bResps, _ := bOp["responses"].(map[string]any)
	hResps, _ := hOp["responses"].(map[string]any)
	for code := range bResps {
		if strings.HasPrefix(code, "2") {
			if _, ok := hResps[code]; !ok {
				findings = append(findings, Finding{
					RuleID:  "ASP-OPENAPI-SUCCESS-RESPONSE-REMOVED",
					Message: fmt.Sprintf("breaking change: %s %s removed success status %s", method, pathStr, code),
					Path:    pathStr,
				})
			}
		}
	}
	return findings
}

type avroSchema struct {
	Type   string      `json:"type"`
	Name   string      `json:"name"`
	Fields []avroField `json:"fields"`
}

type avroField struct {
	Name    string          `json:"name"`
	Type    json.RawMessage `json:"type"`
	Default json.RawMessage `json:"default"`
}

// CheckAvroBackwardTransitive verifies Avro 1.12.0 BACKWARD_TRANSITIVE compatibility:
// a new reader schema must be able to read data written by ALL historical writer schemas.
func CheckAvroBackwardTransitive(priorSchemas [][]byte, candidateRaw []byte) ([]Finding, error) {
	var reader avroSchema
	if err := json.Unmarshal(candidateRaw, &reader); err != nil || reader.Type != "record" {
		return nil, fmt.Errorf("parse candidate Avro record schema: %v", err)
	}
	readerByName := map[string]avroField{}
	for _, rf := range reader.Fields {
		readerByName[rf.Name] = rf
	}

	var findings []Finding
	for idx, priorRaw := range priorSchemas {
		var writer avroSchema
		if err := json.Unmarshal(priorRaw, &writer); err != nil || writer.Type != "record" {
			return nil, fmt.Errorf("parse prior Avro record schema #%d: %v", idx, err)
		}
		writerByName := map[string]avroField{}
		for _, wf := range writer.Fields {
			writerByName[wf.Name] = wf
		}

		// Every new field in reader missing from writer MUST declare a default value.
		for _, rf := range reader.Fields {
			wf, existed := writerByName[rf.Name]
			if !existed {
				if len(rf.Default) == 0 {
					findings = append(findings, Finding{
						RuleID:  "ASP-AVRO-NEW-FIELD-WITHOUT-DEFAULT",
						Message: fmt.Sprintf("Avro BACKWARD_TRANSITIVE violation vs version #%d: new field %q lacks default", idx+1, rf.Name),
						Path:    reader.Name,
					})
				}
				continue
			}
			// Existing field type must match (or be safely promoted int->long/float/double).
			wType := strings.Trim(string(wf.Type), `" `)
			rType := strings.Trim(string(rf.Type), `" `)
			if wType != rType && !(wType == "int" && (rType == "long" || rType == "float" || rType == "double")) {
				findings = append(findings, Finding{
					RuleID:  "ASP-AVRO-INCOMPATIBLE-FIELD-TYPE",
					Message: fmt.Sprintf("Avro BACKWARD_TRANSITIVE violation vs version #%d: field %q changed type %s -> %s", idx+1, rf.Name, wType, rType),
					Path:    reader.Name,
				})
			}
		}
	}
	sortFindings(findings)
	return findings, nil
}

// DiffAsyncAPI checks AsyncAPI 3.0 topic naming, CloudEvents headers, and breaking channel/payload removals.
func DiffAsyncAPI(baseRaw, headRaw []byte) ([]Finding, error) {
	var baseDoc, headDoc map[string]any
	if err := yaml.Unmarshal(baseRaw, &baseDoc); err != nil {
		return nil, fmt.Errorf("parse baseline AsyncAPI: %w", err)
	}
	if err := yaml.Unmarshal(headRaw, &headDoc); err != nil {
		return nil, fmt.Errorf("parse candidate AsyncAPI: %w", err)
	}

	var findings []Finding
	baseCh, _ := baseDoc["channels"].(map[string]any)
	headCh, _ := headDoc["channels"].(map[string]any)

	for chName, hRaw := range headCh {
		hm, _ := hRaw.(map[string]any)
		addr, _ := hm["address"].(string)
		if addr == "" {
			addr = chName
		}
		if !topicNameRe.MatchString(addr) {
			findings = append(findings, Finding{
				RuleID:  "ASP-ASYNCAPI-TOPIC-NAMING",
				Message: fmt.Sprintf("AsyncAPI channel %q address %q violates canonical <domain>.<context>.<event>.v<N> naming", chName, addr),
				Path:    chName,
			})
		}
		msgs, _ := hm["messages"].(map[string]any)
		for mName, mRaw := range msgs {
			mm, _ := mRaw.(map[string]any)
			hdrs, _ := mm["headers"].(map[string]any)
			reqList := toStringSlice(hdrs["required"])
			for _, ceHdr := range requiredCloudEventsHeaders {
				if !slices.Contains(reqList, ceHdr) {
					findings = append(findings, Finding{
						RuleID:  "ASP-ASYNCAPI-CLOUDEVENTS-HEADER-MISSING",
						Message: fmt.Sprintf("AsyncAPI message %s.%s missing required CloudEvents header %q", chName, mName, ceHdr),
						Path:    chName,
					})
				}
			}
		}
	}

	for chName, bRaw := range baseCh {
		hRaw, exists := headCh[chName]
		if !exists {
			findings = append(findings, Finding{
				RuleID:  "ASP-ASYNCAPI-CHANNEL-REMOVED",
				Message: fmt.Sprintf("breaking change: AsyncAPI channel %q removed", chName),
				Path:    chName,
			})
			continue
		}
		bMsgs, _ := bRaw.(map[string]any)["messages"].(map[string]any)
		hMsgs, _ := hRaw.(map[string]any)["messages"].(map[string]any)
		for mName, bmRaw := range bMsgs {
			hmRaw, ok := hMsgs[mName]
			if !ok {
				findings = append(findings, Finding{
					RuleID:  "ASP-ASYNCAPI-MESSAGE-REMOVED",
					Message: fmt.Sprintf("breaking change: AsyncAPI message %s.%s removed", chName, mName),
					Path:    chName,
				})
				continue
			}
			bProps, _ := bmRaw.(map[string]any)["payload"].(map[string]any)["properties"].(map[string]any)
			hProps, _ := hmRaw.(map[string]any)["payload"].(map[string]any)["properties"].(map[string]any)
			for propName := range bProps {
				if _, ok := hProps[propName]; !ok {
					findings = append(findings, Finding{
						RuleID:  "ASP-ASYNCAPI-PAYLOAD-PROP-REMOVED",
						Message: fmt.Sprintf("breaking change: AsyncAPI message %s.%s removed property %q", chName, mName, propName),
						Path:    chName,
					})
				}
			}
		}
	}

	sortFindings(findings)
	return findings, nil
}

type mcpDocument struct {
	Tools []mcpTool `json:"tools"`
}

type mcpTool struct {
	Name        string         `json:"name"`
	InputSchema mcpInputSchema `json:"inputSchema"`
}

type mcpInputSchema struct {
	Required   []string               `json:"required"`
	Properties map[string]mcpProperty `json:"properties"`
}

type mcpProperty struct {
	Type any      `json:"type"`
	Enum []string `json:"enum"`
}

// DiffMCP performs pure-Go structural breaking-change detection on MCP tool schemas:
// tool removed/renamed, new required parameter, narrowed parameter type, or removed enum value.
func DiffMCP(baseRaw, headRaw []byte) ([]Finding, error) {
	var baseDoc, headDoc mcpDocument
	if err := json.Unmarshal(baseRaw, &baseDoc); err != nil {
		return nil, fmt.Errorf("parse baseline MCP schema: %w", err)
	}
	if err := json.Unmarshal(headRaw, &headDoc); err != nil {
		return nil, fmt.Errorf("parse candidate MCP schema: %w", err)
	}

	headByName := map[string]mcpTool{}
	for _, ht := range headDoc.Tools {
		headByName[ht.Name] = ht
	}

	var findings []Finding
	for _, bt := range baseDoc.Tools {
		ht, exists := headByName[bt.Name]
		if !exists {
			findings = append(findings, Finding{
				RuleID:  "ASP-MCP-TOOL-REMOVED",
				Message: fmt.Sprintf("breaking change: MCP tool %q removed or renamed", bt.Name),
				Path:    bt.Name,
			})
			continue
		}

		for _, reqParam := range ht.InputSchema.Required {
			if !slices.Contains(bt.InputSchema.Required, reqParam) {
				findings = append(findings, Finding{
					RuleID:  "ASP-MCP-REQUIRED-PARAM-ADDED",
					Message: fmt.Sprintf("breaking change: MCP tool %q added required parameter %q", bt.Name, reqParam),
					Path:    bt.Name,
				})
			}
		}

		for pName, bProp := range bt.InputSchema.Properties {
			hProp, hasProp := ht.InputSchema.Properties[pName]
			if !hasProp {
				findings = append(findings, Finding{
					RuleID:  "ASP-MCP-PARAM-REMOVED",
					Message: fmt.Sprintf("breaking change: MCP tool %q removed parameter %q", bt.Name, pName),
					Path:    bt.Name,
				})
				continue
			}
			bTypes := normalizeTypeSet(bProp.Type)
			hTypes := normalizeTypeSet(hProp.Type)
			for _, tName := range bTypes {
				if !slices.Contains(hTypes, tName) {
					findings = append(findings, Finding{
						RuleID:  "ASP-MCP-PARAM-TYPE-NARROWED",
						Message: fmt.Sprintf("breaking change: MCP tool %q parameter %q narrowed type (dropped %q)", bt.Name, pName, tName),
						Path:    bt.Name,
					})
				}
			}
			for _, ev := range bProp.Enum {
				if !slices.Contains(hProp.Enum, ev) {
					findings = append(findings, Finding{
						RuleID:  "ASP-MCP-ENUM-VALUE-REMOVED",
						Message: fmt.Sprintf("breaking change: MCP tool %q parameter %q removed enum value %q", bt.Name, pName, ev),
						Path:    bt.Name,
					})
				}
			}
		}
	}

	sortFindings(findings)
	return findings, nil
}

func normalizeTypeSet(raw any) []string {
	switch val := raw.(type) {
	case string:
		return []string{val}
	case []any:
		out := make([]string, 0, len(val))
		for _, item := range val {
			if str, ok := item.(string); ok {
				out = append(out, str)
			}
		}
		return out
	default:
		return nil
	}
}

func toStringSlice(raw any) []string {
	arr, ok := raw.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(arr))
	for _, x := range arr {
		if str, ok := x.(string); ok {
			out = append(out, str)
		}
	}
	return out
}

func sortFindings(findings []Finding) {
	sort.Slice(findings, func(i, j int) bool {
		if findings[i].RuleID != findings[j].RuleID {
			return findings[i].RuleID < findings[j].RuleID
		}
		return findings[i].Message < findings[j].Message
	})
}

// RenderSARIF renders deterministic SARIF 2.1.0 JSON for GitHub Code Scanning / CI gating.
func RenderSARIF(findings []Finding) ([]byte, error) {
	sorted := append([]Finding(nil), findings...)
	sortFindings(sorted)

	results := make([]map[string]any, 0, len(sorted))
	for _, fnd := range sorted {
		locPath := fnd.Path
		if locPath == "" {
			locPath = "api-manifest.yaml"
		}
		results = append(results, map[string]any{
			"ruleId":  fnd.RuleID,
			"level":   "error",
			"message": map[string]any{"text": fnd.Message},
			"locations": []map[string]any{
				{
					"physicalLocation": map[string]any{
						"artifactLocation": map[string]any{"uri": locPath},
					},
				},
			},
		})
	}

	sarif := map[string]any{
		"$schema": "https://json.schemastore.org/sarif-2.1.0.json",
		"version": "2.1.0",
		"runs": []map[string]any{
			{
				"tool": map[string]any{
					"driver": map[string]any{
						"name":           "pnc-contract-gate",
						"version":        "1.0.0",
						"informationUri": "https://github.com/COPUR/EV_PNC_infra-modules",
					},
				},
				"results": results,
			},
		},
	}
	return json.MarshalIndent(sarif, "", "  ")
}

// ValidateReusableWorkflow verifies ci-api-contract-gate.yml enforces contents:read, contracts-ref,
// parameterized runner, oasdiff v1.41.0, SARIF output, and 40-char SHA action pinning.
func ValidateReusableWorkflow(path string) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read workflow %s: %w", path, err)
	}
	text := string(raw)
	for _, marker := range []string{
		"workflow_call:",
		"contracts-ref:",
		"runner:",
		"contents: read",
		"${{ inputs.runner || vars.CI_RUNNER || 'ubuntu-latest' }}",
		"github.com/oasdiff/oasdiff@v1.41.0",
		"./cmd/pnc-contract-gate",
		"--sarif",
	} {
		if !strings.Contains(text, marker) {
			return fmt.Errorf("ci-api-contract-gate.yml missing required contract %q", marker)
		}
	}
	for _, m := range usesActionRe.FindAllStringSubmatch(text, -1) {
		ref := strings.Trim(m[1], `"'`)
		if strings.HasPrefix(ref, "./") {
			continue
		}
		parts := strings.Split(ref, "@")
		if len(parts) != 2 || !hex40Re.MatchString(parts[1]) {
			return fmt.Errorf("unpinned GitHub Action %q in ci-api-contract-gate.yml", ref)
		}
	}
	return nil
}
