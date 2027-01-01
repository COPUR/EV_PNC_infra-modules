package reusableci

import (
	"bufio"
	"bytes"
	"encoding/csv"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

var (
	sha40Re       = regexp.MustCompile(`^[0-9a-f]{40}$`)
	usesActionRe  = regexp.MustCompile(`^\s*-?\s*uses:\s*([^\s#]+)`)
	repoSlugRe    = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)
	iamRoleARNRe  = regexp.MustCompile(`^arn:aws[a-z-]*:iam::[0-9]{12}:role/[A-Za-z0-9+=,.@/_-]+$`)
	dockerFromRe  = regexp.MustCompile(`(?i)^\s*FROM\s+(?:--platform=\S+\s+)?(\S+)(?:\s+AS\s+\S+)?\s*$`)
	dockerUserRe  = regexp.MustCompile(`(?i)^\s*USER\s+(\S+)\s*$`)
	goRequireRe   = regexp.MustCompile(`^\s*(?:require\s+)?([A-Za-z0-9._-]+(?:/[A-Za-z0-9._-]+)+)\s+(v[0-9][^\s/]*)\s*(?://.*)?$`)
	mavenDepRe    = regexp.MustCompile(`(?s)<dependency>\s*.*?<groupId>\s*([^<\s]+)\s*</groupId>\s*.*?<artifactId>\s*([^<\s]+)\s*</artifactId>\s*.*?<version>\s*([^<$\s]+)\s*</version>.*?</dependency>`)
	gradleCoordRe = regexp.MustCompile(`(?:implementation|api|runtimeOnly|compileOnly|testImplementation)\s*\(?\s*["']([A-Za-z0-9._-]+):([A-Za-z0-9._-]+):([0-9][^"'\s$]*)["']`)
	pyPinRe       = regexp.MustCompile(`^\s*["']?([A-Za-z0-9][A-Za-z0-9._-]*)\s*(?:==|>=|~=)\s*([0-9][A-Za-z0-9._+-]*)`)

	forbiddenStaticKeyPatterns = []string{
		"AWS_ACCESS_KEY_ID",
		"AWS_SECRET_ACCESS_KEY",
		"GCP_SA_KEY",
		"GOOGLE_APPLICATION_CREDENTIALS",
		"AZURE_CREDENTIALS",
		"DOCKER_PASSWORD",
		"DOCKERHUB_TOKEN",
		"REGISTRY_PASSWORD",
		"REGISTRY_TOKEN",
		"GHCR_PAT",
	}

	supportedLanguages = map[string]bool{
		"auto":   true,
		"java":   true,
		"go":     true,
		"python": true,
	}
)

type SBOMComponent struct {
	Type    string `json:"type"`
	Name    string `json:"name"`
	Version string `json:"version"`
	PURL    string `json:"purl"`
}

type SBOMMetadata struct {
	Component struct {
		Type string `json:"type"`
		Name string `json:"name"`
	} `json:"component"`
}

type SBOMDocument struct {
	BOMFormat   string          `json:"bomFormat"`
	SpecVersion string          `json:"specVersion"`
	Version     int             `json:"version"`
	Metadata    SBOMMetadata    `json:"metadata"`
	Components  []SBOMComponent `json:"components"`
}

type CallerConfig struct {
	RepoName        string
	InfraRef        string
	Language        string
	PostTestCommand string
	BuildContainer  bool
	OIDCRoleARN     string
}

func (c CallerConfig) Validate() error {
	if !repoSlugRe.MatchString(strings.TrimSpace(c.RepoName)) {
		return fmt.Errorf("invalid repo_name %q", c.RepoName)
	}
	if !sha40Re.MatchString(strings.TrimSpace(c.InfraRef)) {
		return fmt.Errorf("infra_ref %q must be a full 40-character lowercase commit SHA", c.InfraRef)
	}
	lang := strings.TrimSpace(c.Language)
	if lang == "" {
		lang = "auto"
	}
	if !supportedLanguages[lang] {
		return fmt.Errorf("unsupported language %q (expected auto, java, go, or python)", c.Language)
	}
	if arn := strings.TrimSpace(c.OIDCRoleARN); arn != "" && !iamRoleARNRe.MatchString(arn) {
		return fmt.Errorf("oidc_role_arn %q must be a valid IAM OIDC role ARN, never a static key", c.OIDCRoleARN)
	}
	return nil
}

func containsForbiddenStaticKey(text string) string {
	upper := strings.ToUpper(text)
	for _, token := range forbiddenStaticKeyPatterns {
		if strings.Contains(upper, token) {
			return token
		}
	}
	return ""
}

// VerifyReusableWorkflow enforces all PLT-32 / UC-PLT-33 contract invariants on reusable-service-ci.yml.
func VerifyReusableWorkflow(workflowYAML string) error {
	if !strings.Contains(workflowYAML, "workflow_call:") {
		return errors.New("reusable workflow must declare on.workflow_call")
	}
	if !strings.Contains(workflowYAML, "id-token: write") {
		return errors.New("reusable workflow must grant OIDC permission 'id-token: write'")
	}
	if bad := containsForbiddenStaticKey(workflowYAML); bad != "" {
		return fmt.Errorf("reusable workflow references forbidden long-lived static credential %s; use OIDC only", bad)
	}
	if !strings.Contains(workflowYAML, "pnc-packaging check packaging/components.csv --strict") ||
		!strings.Contains(workflowYAML, "tools/packaging_check.py") ||
		!strings.Contains(workflowYAML, "--strict") {
		return errors.New("reusable workflow must execute strict packaging gate (pnc-packaging --strict and tools/packaging_check.py --strict)")
	}
	for _, required := range []string{
		"actions/setup-java@",
		"actions/setup-go@",
		"actions/setup-python@",
		"sbom.cdx.json",
		"docker build",
		"${{ inputs.runner || vars.CI_RUNNER || 'ubuntu-latest' }}",
	} {
		if !strings.Contains(workflowYAML, required) {
			return fmt.Errorf("reusable workflow missing required multi-language/SBOM/container element %q", required)
		}
	}

	for idx, line := range strings.Split(workflowYAML, "\n") {
		m := usesActionRe.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		ref := m[1]
		if strings.HasPrefix(ref, "./") || strings.HasPrefix(strings.ToLower(ref), "copur/") {
			continue
		}
		_, rev, ok := strings.Cut(ref, "@")
		if !ok || !sha40Re.MatchString(rev) {
			return fmt.Errorf("line %d: third-party action %q must be pinned to a 40-character commit SHA", idx+1, ref)
		}
	}
	return nil
}

// VerifyCallerRepo inspects .github/workflows in a consumer repository to ensure zero long-lived static keys
// and proper SHA-pinned OIDC consumption when reusable-service-ci.yml is referenced.
func VerifyCallerRepo(repoRoot string) error {
	wfDir := filepath.Join(repoRoot, ".github", "workflows")
	entries, err := os.ReadDir(wfDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}

	reusablePinRe := regexp.MustCompile(`COPUR/EV_PNC_infra-modules/\.github/workflows/reusable-service-ci\.yml@([^\s#]+)`)
	for _, ent := range entries {
		if ent.IsDir() || (!strings.HasSuffix(ent.Name(), ".yml") && !strings.HasSuffix(ent.Name(), ".yaml")) {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(wfDir, ent.Name()))
		if err != nil {
			return err
		}
		text := string(raw)
		if bad := containsForbiddenStaticKey(text); bad != "" {
			return fmt.Errorf("%s references forbidden long-lived static key %s (OIDC required)", ent.Name(), bad)
		}
		for _, m := range reusablePinRe.FindAllStringSubmatch(text, -1) {
			if !sha40Re.MatchString(m[1]) {
				return fmt.Errorf("%s pins reusable-service-ci.yml to %q instead of a 40-character commit SHA", ent.Name(), m[1])
			}
			if !strings.Contains(text, "id-token: write") {
				return fmt.Errorf("%s calls reusable-service-ci.yml without 'id-token: write' OIDC permission", ent.Name())
			}
		}
	}
	return nil
}

// VerifyContainerFile enforces pinned base images (no :latest / untagged FROM) and non-root final USER.
func VerifyContainerFile(path string) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	sawFrom := false
	finalNonRoot := false
	for idx, line := range strings.Split(string(raw), "\n") {
		if fm := dockerFromRe.FindStringSubmatch(line); fm != nil {
			sawFrom = true
			finalNonRoot = false
			img := fm[1]
			if !strings.EqualFold(img, "scratch") && !strings.HasPrefix(img, "$") {
				lastPart := img[strings.LastIndexByte(img, '/')+1:]
				beforeAt, _, _ := strings.Cut(lastPart, "@")
				if (!strings.Contains(beforeAt, ":") && !strings.Contains(img, "@")) || strings.HasSuffix(strings.ToLower(img), ":latest") {
					return fmt.Errorf("%s:%d: base image %q must use a pinned version tag or digest (never :latest)", path, idx+1, img)
				}
			}
		}
		if um := dockerUserRe.FindStringSubmatch(line); um != nil {
			u := strings.ToLower(strings.TrimSpace(um[1]))
			if u == "root" || u == "0" || strings.HasPrefix(u, "root:") || strings.HasPrefix(u, "0:") {
				return fmt.Errorf("%s:%d: container USER %q must not run as root", path, idx+1, um[1])
			}
			finalNonRoot = true
		}
	}
	if !sawFrom {
		return fmt.Errorf("%s: missing FROM instruction", path)
	}
	if !finalNonRoot {
		return fmt.Errorf("%s: final stage must switch to a non-root USER", path)
	}
	return nil
}

// GenerateSBOM parses Go, Java (Maven/Gradle), and Python manifests into a deterministic CycloneDX 1.5 JSON SBOM.
func GenerateSBOM(repoRoot, outPath string) (SBOMDocument, error) {
	seen := make(map[string]SBOMComponent)
	addComp := func(name, version, purl string) {
		if name == "" || version == "" || purl == "" {
			return
		}
		seen[purl] = SBOMComponent{
			Type:    "library",
			Name:    name,
			Version: version,
			PURL:    purl,
		}
	}

	// 1. Go (go.mod)
	if raw, err := os.ReadFile(filepath.Join(repoRoot, "go.mod")); err == nil {
		inReqBlock := false
		scanner := bufio.NewScanner(bytes.NewReader(raw))
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if strings.HasPrefix(line, "//") || line == "" {
				continue
			}
			if strings.HasPrefix(line, "require (") || line == "require(" {
				inReqBlock = true
				continue
			}
			if inReqBlock && line == ")" {
				inReqBlock = false
				continue
			}
			if inReqBlock || strings.HasPrefix(line, "require ") {
				if m := goRequireRe.FindStringSubmatch(line); m != nil {
					addComp(m[1], m[2], fmt.Sprintf("pkg:golang/%s@%s", m[1], m[2]))
				}
			}
		}
	}

	// 2. Java Maven (pom.xml)
	if raw, err := os.ReadFile(filepath.Join(repoRoot, "pom.xml")); err == nil {
		for _, m := range mavenDepRe.FindAllStringSubmatch(string(raw), -1) {
			coord := m[1] + ":" + m[2]
			addComp(coord, m[3], fmt.Sprintf("pkg:maven/%s/%s@%s", m[1], m[2], m[3]))
		}
	}

	// 3. Java Gradle (build.gradle / build.gradle.kts)
	for _, gf := range []string{"build.gradle", "build.gradle.kts"} {
		if raw, err := os.ReadFile(filepath.Join(repoRoot, gf)); err == nil {
			for _, m := range gradleCoordRe.FindAllStringSubmatch(string(raw), -1) {
				coord := m[1] + ":" + m[2]
				addComp(coord, m[3], fmt.Sprintf("pkg:maven/%s/%s@%s", m[1], m[2], m[3]))
			}
		}
	}

	// 4. Python (requirements*.txt & pyproject.toml)
	for _, pf := range []string{"requirements.txt", "requirements-dev.txt"} {
		if raw, err := os.ReadFile(filepath.Join(repoRoot, pf)); err == nil {
			for _, line := range strings.Split(string(raw), "\n") {
				trimmed := strings.TrimSpace(line)
				if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "-") {
					continue
				}
				if m := pyPinRe.FindStringSubmatch(trimmed); m != nil {
					pkg := strings.ToLower(m[1])
					addComp(pkg, m[2], fmt.Sprintf("pkg:pypi/%s@%s", pkg, m[2]))
				}
			}
		}
	}
	if raw, err := os.ReadFile(filepath.Join(repoRoot, "pyproject.toml")); err == nil {
		inDeps := false
		for _, line := range strings.Split(string(raw), "\n") {
			trimmed := strings.TrimSpace(line)
			if strings.HasPrefix(trimmed, "dependencies") && strings.Contains(trimmed, "[") {
				inDeps = true
				continue
			}
			if inDeps {
				if strings.HasPrefix(trimmed, "]") {
					inDeps = false
					continue
				}
				clean := strings.Trim(trimmed, `",' `)
				if m := pyPinRe.FindStringSubmatch(clean); m != nil {
					pkg := strings.ToLower(m[1])
					addComp(pkg, m[2], fmt.Sprintf("pkg:pypi/%s@%s", pkg, m[2]))
				}
			}
		}
	}

	comps := make([]SBOMComponent, 0, len(seen))
	for _, c := range seen {
		comps = append(comps, c)
	}
	sort.Slice(comps, func(i, j int) bool {
		return comps[i].PURL < comps[j].PURL
	})

	var doc SBOMDocument
	doc.BOMFormat = "CycloneDX"
	doc.SpecVersion = "1.5"
	doc.Version = 1
	doc.Metadata.Component.Type = "application"
	doc.Metadata.Component.Name = filepath.Base(filepath.Clean(repoRoot))
	doc.Components = comps

	encoded, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return SBOMDocument{}, err
	}
	encoded = append(encoded, '\n')

	if strings.TrimSpace(outPath) != "" {
		if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
			return SBOMDocument{}, err
		}
		tmp := outPath + ".tmp"
		if err := os.WriteFile(tmp, encoded, 0o644); err != nil {
			return SBOMDocument{}, err
		}
		if err := os.Rename(tmp, outPath); err != nil {
			return SBOMDocument{}, err
		}
	}
	return doc, nil
}

// RenderCallerWorkflow produces a deterministic, SHA-pinned, OIDC-enabled .github/workflows/ci.yml caller file.
func RenderCallerWorkflow(cfg CallerConfig) ([]byte, error) {
	if cfg.Language == "" {
		cfg.Language = "auto"
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}

	var b strings.Builder
	b.WriteString("name: ci\n\n")
	b.WriteString("on:\n")
	b.WriteString("  pull_request:\n")
	b.WriteString("  push:\n")
	b.WriteString("    branches: [main]\n\n")
	b.WriteString("permissions:\n")
	b.WriteString("  contents: read\n\n")
	b.WriteString("jobs:\n")
	b.WriteString("  service-ci:\n")
	b.WriteString("    permissions:\n")
	b.WriteString("      contents: read\n")
	b.WriteString("      packages: write\n")
	b.WriteString("      id-token: write\n")
	b.WriteString(fmt.Sprintf("    uses: COPUR/EV_PNC_infra-modules/.github/workflows/reusable-service-ci.yml@%s # EV_PNC_infra-modules\n", cfg.InfraRef))
	b.WriteString("    with:\n")
	b.WriteString(fmt.Sprintf("      infra-ref: %s\n", cfg.InfraRef))
	b.WriteString(fmt.Sprintf("      repo-name: %s\n", strings.TrimSpace(cfg.RepoName)))
	b.WriteString(fmt.Sprintf("      language: %s\n", strings.TrimSpace(cfg.Language)))
	b.WriteString(fmt.Sprintf("      build-container: %t\n", cfg.BuildContainer))
	if cmd := strings.TrimSpace(cfg.PostTestCommand); cmd != "" {
		b.WriteString(fmt.Sprintf("      post-test-command: %q\n", cmd))
	}
	if arn := strings.TrimSpace(cfg.OIDCRoleARN); arn != "" {
		b.WriteString(fmt.Sprintf("      oidc-role-arn: %q\n", arn))
	}
	return []byte(b.String()), nil
}

// SyncConsumerDir idempotently writes .github/workflows/ci.yml for a consumer repository.
func SyncConsumerDir(repoDir string, cfg CallerConfig) (bool, error) {
	rendered, err := RenderCallerWorkflow(cfg)
	if err != nil {
		return false, err
	}
	target := filepath.Join(repoDir, ".github", "workflows", "ci.yml")
	if existing, err := os.ReadFile(target); err == nil && bytes.Equal(existing, rendered) {
		return false, nil
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return false, err
	}
	tmp := target + ".tmp"
	if err := os.WriteFile(tmp, rendered, 0o644); err != nil {
		return false, err
	}
	if err := os.Rename(tmp, target); err != nil {
		return false, err
	}
	return true, nil
}

// CatalogServiceRepos returns all unique service/component repositories from packaging/components.csv plus EV_PnC_Consent_infra.
func CatalogServiceRepos(componentsCSVPath string) ([]string, error) {
	f, err := os.Open(componentsCSVPath)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	r := csv.NewReader(f)
	rows, err := r.ReadAll()
	if err != nil {
		return nil, err
	}
	set := map[string]bool{
		"EV_PnC_Consent_infra": true,
	}
	for idx, row := range rows {
		if idx == 0 || len(row) < 2 {
			continue
		}
		repo := strings.TrimSpace(row[1])
		if repo != "" {
			set[repo] = true
		}
	}
	out := make([]string, 0, len(set))
	for repo := range set {
		out = append(out, repo)
	}
	sort.Strings(out)
	return out, nil
}

// RunCLI executes the pnc-reusable-ci command-line tool.
func RunCLI(argv []string, stdout, stderr io.Writer) int {
	if len(argv) == 0 {
		fmt.Fprintln(stderr, "usage: pnc-reusable-ci <sbom|verify-caller|verify-container|verify-workflow|sync-dir|list-repos> [flags]")
		return 2
	}
	sub := argv[0]
	args := argv[1:]

	switch sub {
	case "sbom":
		fs := flag.NewFlagSet("sbom", flag.ContinueOnError)
		fs.SetOutput(stderr)
		root := fs.String("root", ".", "repository root")
		out := fs.String("out", "sbom.cdx.json", "output CycloneDX JSON path")
		if err := fs.Parse(args); err != nil {
			return 2
		}
		doc, err := GenerateSBOM(*root, *out)
		if err != nil {
			fmt.Fprintf(stderr, "pnc-reusable-ci sbom: %v\n", err)
			return 1
		}
		fmt.Fprintf(stdout, "generated CycloneDX %s SBOM with %d component(s) at %s\n", doc.SpecVersion, len(doc.Components), *out)
		return 0

	case "verify-caller":
		fs := flag.NewFlagSet("verify-caller", flag.ContinueOnError)
		fs.SetOutput(stderr)
		root := fs.String("root", ".", "caller repository root")
		if err := fs.Parse(args); err != nil {
			return 2
		}
		if err := VerifyCallerRepo(*root); err != nil {
			fmt.Fprintf(stderr, "pnc-reusable-ci verify-caller: %v\n", err)
			return 1
		}
		fmt.Fprintln(stdout, "verify-caller: OK (OIDC-only, zero long-lived static keys)")
		return 0

	case "verify-container":
		fs := flag.NewFlagSet("verify-container", flag.ContinueOnError)
		fs.SetOutput(stderr)
		file := fs.String("file", "Containerfile", "container build file path")
		if err := fs.Parse(args); err != nil {
			return 2
		}
		if err := VerifyContainerFile(*file); err != nil {
			fmt.Fprintf(stderr, "pnc-reusable-ci verify-container: %v\n", err)
			return 1
		}
		fmt.Fprintf(stdout, "verify-container: OK (%s)\n", *file)
		return 0

	case "verify-workflow":
		fs := flag.NewFlagSet("verify-workflow", flag.ContinueOnError)
		fs.SetOutput(stderr)
		file := fs.String("file", ".github/workflows/reusable-service-ci.yml", "reusable workflow YAML path")
		if err := fs.Parse(args); err != nil {
			return 2
		}
		raw, err := os.ReadFile(*file)
		if err != nil {
			fmt.Fprintf(stderr, "pnc-reusable-ci verify-workflow: %v\n", err)
			return 1
		}
		if err := VerifyReusableWorkflow(string(raw)); err != nil {
			fmt.Fprintf(stderr, "pnc-reusable-ci verify-workflow: %v\n", err)
			return 1
		}
		fmt.Fprintf(stdout, "verify-workflow: OK (%s)\n", *file)
		return 0

	case "sync-dir":
		fs := flag.NewFlagSet("sync-dir", flag.ContinueOnError)
		fs.SetOutput(stderr)
		repoDir := fs.String("repo-dir", "", "consumer repository directory")
		repoName := fs.String("repo-name", "", "consumer repository name")
		infraRef := fs.String("infra-ref", "", "40-char commit SHA of EV_PNC_infra-modules")
		lang := fs.String("language", "auto", "language selector (auto|java|go|python)")
		postCmd := fs.String("post-test-command", "", "optional post-test command")
		buildContainer := fs.Bool("build-container", true, "enable container image stage")
		oidcRole := fs.String("oidc-role-arn", "", "optional IAM OIDC role ARN")
		if err := fs.Parse(args); err != nil {
			return 2
		}
		changed, err := SyncConsumerDir(*repoDir, CallerConfig{
			RepoName:        *repoName,
			InfraRef:        *infraRef,
			Language:        *lang,
			PostTestCommand: *postCmd,
			BuildContainer:  *buildContainer,
			OIDCRoleARN:     *oidcRole,
		})
		if err != nil {
			fmt.Fprintf(stderr, "pnc-reusable-ci sync-dir: %v\n", err)
			return 1
		}
		fmt.Fprintf(stdout, "changed=%t\n", changed)
		return 0

	case "list-repos":
		fs := flag.NewFlagSet("list-repos", flag.ContinueOnError)
		fs.SetOutput(stderr)
		csvPath := fs.String("components", "packaging/components.csv", "components.csv path")
		if err := fs.Parse(args); err != nil {
			return 2
		}
		repos, err := CatalogServiceRepos(*csvPath)
		if err != nil {
			fmt.Fprintf(stderr, "pnc-reusable-ci list-repos: %v\n", err)
			return 1
		}
		for _, r := range repos {
			fmt.Fprintln(stdout, r)
		}
		return 0

	default:
		fmt.Fprintf(stderr, "unknown subcommand %q\n", sub)
		return 2
	}
}
