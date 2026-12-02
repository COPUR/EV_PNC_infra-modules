package auditor

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

var (
	FirstPartyOwners = []string{"copur/"}
	LicenseNames     = []string{"LICENSE", "LICENSE.md", "LICENSE.txt", "COPYING"}
	ForbiddenNames   = []string{
		".env", ".env.*", "*.p12", "*.pfx", "*.jks", "*.keystore",
		"*.tfstate", "*.tfstate.*", "*.tfvars", "*.auto.tfvars",
		"id_rsa", "id_rsa.*", "id_ed25519", "id_ed25519.*", "id_ecdsa", "id_ecdsa.*",
		"kubeconfig", "kubeconfig.*", "*.kubeconfig",
		"credentials.json", "service-account*.json", "serviceaccount*.json",
	}
	TemplateSuffixes = []string{".example", ".sample", ".template", ".dist", ".pub"}

	privateKeyRe = regexp.MustCompile(`-----BEGIN (?:[A-Z0-9]+ )?PRIVATE KEY-----`)
	injectableRe = regexp.MustCompile(`\$\{\{\s*(?:github\.head_ref|github\.event\.(?:issue\.(?:title|body)|pull_request\.(?:title|body|head\.(?:ref|label|repo\.default_branch))|comment\.body|review\.body|review_comment\.body|discussion\.(?:title|body)|head_commit\.(?:message|author\.(?:name|email))|commits\[[^\]]*\]\.(?:message|author\.(?:name|email))|pages\[[^\]]*\]\.page_name))`)
	usesRe       = regexp.MustCompile(`^\s*-?\s*uses:\s*([^\s#]+)`)
	shaRe        = regexp.MustCompile(`^[0-9a-f]{40}$`)

	gitleaksExtendRe   = regexp.MustCompile(`(?m)^\s*useDefault\s*=\s*true\b`)
	gitleaksAllowAllRe = regexp.MustCompile(`^\s*paths\s*=.*(?:'''|")\s*\.\*\s*(?:'''|")`)
	workflowFileRe     = regexp.MustCompile(`^\.github/workflows/[^/]+\.ya?ml$`)
	topLevelPermsRe    = regexp.MustCompile(`(?m)^permissions:`)
	nestedPermsRe      = regexp.MustCompile(`(?m)^\s+permissions:`)
	pullReqTargetRe    = regexp.MustCompile(`^\s*pull_request_target\s*:?`)
	runLineRe          = regexp.MustCompile(`^(\s*)(?:-\s+)?run:\s*(.*)$`)
	dashRunLineRe      = regexp.MustCompile(`^\s*-\s+run:`)
	dockerfileRe       = regexp.MustCompile(`(^|/)Dockerfile(\.[\w.-]+)?$|\.dockerfile$`)
	dockerFromRe       = regexp.MustCompile(`(?i)^\s*FROM\s+(?:--platform=\S+\s+)?(\S+)(?:\s+AS\s+\S+)?\s*$`)
	dockerUserRe       = regexp.MustCompile(`(?i)^\s*USER\s+\S+`)
	dockerRootUserRe   = regexp.MustCompile(`(?i)^\s*USER\s+(?:root|0)\s*$`)
	tfOpenIngressRe    = regexp.MustCompile(`cidr_blocks\s*=\s*\[[^\]]*"0\.0\.0\.0/0"`)
	buildArtifactRe    = regexp.MustCompile(`(\.class$|\.py[cod]$|\$py\.class$|(^|/)__pycache__/|(^|/)node_modules/|(^|/)\.gradle/|(^|/)\.pytest_cache/|(^|/)target/(?:classes|test-classes|surefire-reports)/|(^|/)build/(?:classes|libs|tmp|reports|test-results)/|(^|/)bin/(?:main|test|default)/|(^|/)\.DS_Store$)`)
	pythonFileRe       = regexp.MustCompile(`(\.py$|(^|/)pyproject\.toml$|(^|/)requirements[^/]*\.txt$|(^|/)uv\.lock$)`)
	paymentPathRe      = regexp.MustCompile(`(?i)(payment|webhook|consent|ledger|settlement|cdr|billing|transfer)`)
	redisPubSubUsageRe = regexp.MustCompile(`(?i)(\.publish\(|\bpubsub\b|ChannelTopic|convertAndSend\(|redis\.Publish\(|PUBLISH\s+)`)
	codeFileExtRe      = regexp.MustCompile(`\.(go|java|kt|ts|js)$`)
)

type Finding struct {
	Level   string `json:"level"` // error | warning
	Check   string `json:"check"`
	Path    string `json:"path"`
	Line    int    `json:"line"`
	Message string `json:"message"`
}

// Fnmatch matches glob patterns like Python's fnmatch (* matches '/', '?' matches single char).
func Fnmatch(pattern, name string) bool {
	return globToRegex(pattern).MatchString(name)
}

func globToRegex(pat string) *regexp.Regexp {
	var b strings.Builder
	b.WriteByte('^')
	for i := 0; i < len(pat); i++ {
		switch pat[i] {
		case '*':
			b.WriteString(".*")
		case '?':
			b.WriteByte('.')
		default:
			b.WriteString(regexp.QuoteMeta(pat[i : i+1]))
		}
	}
	b.WriteByte('$')
	return regexp.MustCompile(b.String())
}

func GitFiles(root string) ([]string, error) {
	cmd := exec.Command("git", "-C", root, "ls-files", "-z")
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	var files []string
	for _, part := range bytes.Split(out, []byte{0}) {
		if len(part) > 0 {
			files = append(files, string(part))
		}
	}
	return files, nil
}

func ReadText(root, rel string) string {
	b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		return ""
	}
	return string(b)
}

func LoadAllow(root string) []string {
	var pats []string
	for _, line := range strings.Split(ReadText(root, ".auditor-allow"), "\n") {
		if idx := strings.IndexByte(line, '#'); idx >= 0 {
			line = line[:idx]
		}
		line = strings.TrimSpace(line)
		if line != "" {
			pats = append(pats, line)
		}
	}
	return pats
}

func Allowed(path string, pats []string) bool {
	for _, p := range pats {
		if Fnmatch(p, path) {
			return true
		}
	}
	return false
}

func containsStr(slice []string, target string) bool {
	for _, s := range slice {
		if s == target {
			return true
		}
	}
	return false
}

func hasAnySuffix(s string, suffixes []string) bool {
	for _, suf := range suffixes {
		if strings.HasSuffix(s, suf) {
			return true
		}
	}
	return false
}

func CheckRequired(files []string, public bool, out *[]Finding) {
	fset := make(map[string]bool, len(files))
	for _, f := range files {
		fset[f] = true
	}
	if !fset["README.md"] {
		*out = append(*out, Finding{"error", "required-files", "README.md", 0, "README.md is missing"})
	}
	if public {
		hasLic := false
		for _, n := range LicenseNames {
			if fset[n] {
				hasLic = true
				break
			}
		}
		if !hasLic {
			*out = append(*out, Finding{"error", "required-files", "LICENSE", 0, "public repository has no LICENSE file"})
		}
	}
	if !fset[".gitleaks.toml"] {
		*out = append(*out, Finding{"error", "required-files", ".gitleaks.toml", 0, "no .gitleaks.toml (copy auditor/templates/gitleaks.toml from EV_PNC_infra-modules)"})
	}
	if !fset[".github/CODEOWNERS"] && !fset["CODEOWNERS"] {
		*out = append(*out, Finding{"warning", "required-files", ".github/CODEOWNERS", 0, "no CODEOWNERS file"})
	}
	if !fset[".gitignore"] {
		*out = append(*out, Finding{"warning", "required-files", ".gitignore", 0, "no .gitignore"})
	}
}

func CheckGitleaksConfig(files []string, root string, out *[]Finding) {
	if !containsStr(files, ".gitleaks.toml") {
		return
	}
	text := ReadText(root, ".gitleaks.toml")
	if !gitleaksExtendRe.MatchString(text) {
		*out = append(*out, Finding{"error", "gitleaks-config", ".gitleaks.toml", 0, "config does not extend the default rules (`[extend] useDefault = true`)"})
	}
	for i, line := range strings.Split(text, "\n") {
		if gitleaksAllowAllRe.MatchString(line) {
			*out = append(*out, Finding{"error", "gitleaks-config", ".gitleaks.toml", i + 1, "allowlist path `.*` disables scanning for the whole repository"})
		}
	}
}

func CheckForbidden(files []string, root string, allow []string, out *[]Finding) {
	for _, p := range files {
		base := filepath.Base(p)
		if Allowed(p, allow) || hasAnySuffix(base, TemplateSuffixes) {
			continue
		}
		matched := false
		for _, pat := range ForbiddenNames {
			if Fnmatch(pat, base) {
				matched = true
				break
			}
		}
		if matched {
			*out = append(*out, Finding{"error", "forbidden-file", p, 0, "credential/state file must not be committed (add to .gitignore, rotate if real)"})
		} else if (strings.HasSuffix(base, ".pem") || strings.HasSuffix(base, ".key")) && privateKeyRe.MatchString(ReadText(root, p)) {
			*out = append(*out, Finding{"error", "forbidden-file", p, 0, "file contains a private key"})
		}
	}
}

func CheckBuildArtifacts(files []string, allow []string, out *[]Finding) {
	for _, p := range files {
		if Allowed(p, allow) {
			continue
		}
		if buildArtifactRe.MatchString(p) {
			*out = append(*out, Finding{"error", "build-artifact", p, 0, "compile/runtime/OS artifact must not be committed (clean and add to .gitignore)"})
		}
	}
}

func CheckZeroPython(files []string, allow []string, out *[]Finding) {
	for _, p := range files {
		if Allowed(p, allow) {
			continue
		}
		if pythonFileRe.MatchString(p) {
			*out = append(*out, Finding{"error", "zero-python-stack", p, 0, "Python toolchain/source is prohibited under ADR-0021 (use Go 1.27 or Java 26)"})
		}
	}
}

func CheckRedisPaymentGuard(files []string, root string, allow []string, out *[]Finding) {
	for _, p := range files {
		if Allowed(p, allow) || !codeFileExtRe.MatchString(p) || !paymentPathRe.MatchString(p) {
			continue
		}
		for i, line := range strings.Split(ReadText(root, p), "\n") {
			if redisPubSubUsageRe.MatchString(line) && !strings.Contains(strings.ToLower(p), "_test.") && !strings.Contains(strings.ToLower(p), "test/") {
				*out = append(*out, Finding{"warning", "redis-pubsub-payment-guard", p, i + 1, "Redis Pub/Sub pattern in payment/consent/billing path violates AWS REL04/ADTEqqQP06E; use Kafka Outbox or Redis Streams"})
			}
		}
	}
}

func CheckSize(files []string, root string, maxMB float64, allow []string, out *[]Finding) {
	limit := int64(maxMB * 1024 * 1024)
	for _, p := range files {
		st, err := os.Stat(filepath.Join(root, filepath.FromSlash(p)))
		if err != nil {
			continue
		}
		if st.Size() > limit && !Allowed(p, allow) {
			*out = append(*out, Finding{"error", "large-file", p, 0, fmt.Sprintf("%.1f MiB exceeds %.4g MiB (use release assets or LFS)", float64(st.Size())/1048576.0, maxMB)})
		}
	}
}

func CheckWorkflows(files []string, root string, strictPinning bool, allow []string, out *[]Finding) {
	for _, p := range files {
		if !workflowFileRe.MatchString(p) {
			continue
		}
		text := ReadText(root, p)
		lines := strings.Split(text, "\n")
		if !topLevelPermsRe.MatchString(text) {
			lvl := "error"
			if nestedPermsRe.MatchString(text) {
				lvl = "warning"
			}
			*out = append(*out, Finding{lvl, "workflow-permissions", p, 0, "no top-level `permissions:`; GITHUB_TOKEN defaults may be write-all"})
		}
		runIndent := -1
		for idx, line := range lines {
			lineNo := idx + 1
			trimmed := strings.TrimSpace(line)
			indent := len(line) - len(strings.TrimLeft(line, " \t"))
			if pullReqTargetRe.MatchString(line) && !Allowed(p, allow) {
				*out = append(*out, Finding{"error", "workflow-pull-request-target", p, lineNo, "pull_request_target runs with secrets on fork code; use pull_request or a workflow_run follow-up (allow with .auditor-allow if reviewed)"})
			}
			if m := usesRe.FindStringSubmatch(line); m != nil {
				ref := m[1]
				if !strings.HasPrefix(ref, "./") && !strings.HasPrefix(ref, "docker://") {
					name, version, _ := strings.Cut(ref, "@")
					firstParty := false
					lowerName := strings.ToLower(name)
					for _, owner := range FirstPartyOwners {
						if strings.HasPrefix(lowerName, owner) {
							firstParty = true
							break
						}
					}
					if !shaRe.MatchString(version) && !firstParty {
						lvl := "warning"
						if strictPinning {
							lvl = "error"
						}
						*out = append(*out, Finding{lvl, "workflow-unpinned-action", p, lineNo, fmt.Sprintf("`%s` is not pinned to a full commit SHA", ref)})
					}
				}
			}
			if runIndent >= 0 && (trimmed == "" || indent > runIndent) {
				if injectableRe.MatchString(line) {
					*out = append(*out, Finding{"error", "workflow-script-injection", p, lineNo, "attacker-controlled expression inside `run:`; pass it through `env:`"})
				}
				continue
			}
			runIndent = -1
			if rm := runLineRe.FindStringSubmatch(line); rm != nil {
				runIndent = len(rm[1])
				if dashRunLineRe.MatchString(line) {
					runIndent += 2
				}
				if injectableRe.MatchString(rm[2]) {
					*out = append(*out, Finding{"error", "workflow-script-injection", p, lineNo, "attacker-controlled expression inside `run:`; pass it through `env:`"})
				}
			}
		}
	}
}

func CheckDockerfiles(files []string, root string, out *[]Finding) {
	for _, p := range files {
		if !dockerfileRe.MatchString(p) {
			continue
		}
		lastStageUser := false
		for idx, line := range strings.Split(ReadText(root, p), "\n") {
			lineNo := idx + 1
			if m := dockerFromRe.FindStringSubmatch(line); m != nil {
				lastStageUser = false
				img := m[1]
				if !strings.EqualFold(img, "scratch") && !strings.HasPrefix(img, "$") {
					lastSlash := img[strings.LastIndexByte(img, '/')+1:]
					beforeAt, _, _ := strings.Cut(lastSlash, "@")
					if (!strings.Contains(beforeAt, ":") && !strings.Contains(img, "@")) || strings.HasSuffix(img, ":latest") {
						*out = append(*out, Finding{"warning", "dockerfile-latest", p, lineNo, fmt.Sprintf("`%s` has no pinned tag/digest", img)})
					}
				}
			}
			if dockerUserRe.MatchString(line) && !dockerRootUserRe.MatchString(line) {
				lastStageUser = true
			}
		}
		if !lastStageUser {
			*out = append(*out, Finding{"warning", "dockerfile-root", p, 0, "final stage never switches to a non-root USER"})
		}
	}
}

func CheckTerraform(files []string, root string, out *[]Finding) {
	for _, p := range files {
		if !strings.HasSuffix(p, ".tf") {
			continue
		}
		lines := strings.Split(ReadText(root, p), "\n")
		for i, line := range lines {
			if tfOpenIngressRe.MatchString(line) {
				start := i - 11
				if start < 0 {
					start = 0
				}
				hasIngress := false
				for j := start; j <= i; j++ {
					if strings.Contains(lines[j], "ingress") {
						hasIngress = true
						break
					}
				}
				if hasIngress {
					*out = append(*out, Finding{"warning", "terraform-open-ingress", p, i + 1, "ingress open to 0.0.0.0/0; confirm this is intentional"})
				}
			}
		}
	}
}

func WriteReports(findings []Finding, jsonPath, summaryPath string) (string, error) {
	if findings == nil {
		findings = []Finding{}
	}
	if jsonPath != "" {
		b, err := json.MarshalIndent(findings, "", "  ")
		if err != nil {
			return "", err
		}
		if err := os.WriteFile(jsonPath, b, 0o644); err != nil {
			return "", err
		}
	}
	var errCount, warnCount int
	for _, f := range findings {
		if f.Level == "error" {
			errCount++
		} else {
			warnCount++
		}
	}
	lines := []string{fmt.Sprintf("### Repository audit: %d error(s), %d warning(s)", errCount, warnCount), ""}
	if len(findings) > 0 {
		sorted := append([]Finding(nil), findings...)
		sort.Slice(sorted, func(i, j int) bool {
			if (sorted[i].Level != "error") != (sorted[j].Level != "error") {
				return sorted[i].Level == "error"
			}
			if sorted[i].Check != sorted[j].Check {
				return sorted[i].Check < sorted[j].Check
			}
			if sorted[i].Path != sorted[j].Path {
				return sorted[i].Path < sorted[j].Path
			}
			return sorted[i].Line < sorted[j].Line
		})
		lines = append(lines, "| Level | Check | Location | Message |", "|---|---|---|---|")
		for _, f := range sorted {
			loc := fmt.Sprintf("`%s`", f.Path)
			if f.Line > 0 {
				loc = fmt.Sprintf("`%s:%d`", f.Path, f.Line)
			}
			lines = append(lines, fmt.Sprintf("| %s | %s | %s | %s |", f.Level, f.Check, loc, strings.ReplaceAll(f.Message, "|", "/")))
		}
	} else {
		lines = append(lines, "No findings.")
	}
	text := strings.Join(lines, "\n") + "\n"
	if summaryPath != "" {
		f, err := os.OpenFile(summaryPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		if err == nil {
			_, _ = f.WriteString(text)
			_ = f.Close()
		}
	}
	return text, nil
}

func RunAuditCLI(argv []string, stdout io.Writer, stderr io.Writer) int {
	fs := flag.NewFlagSet("pnc-auditor", flag.ContinueOnError)
	fs.SetOutput(stderr)
	root := fs.String("root", ".", "repository root")
	public := fs.String("public", "true", "public repositories must carry a LICENSE")
	strictPinning := fs.String("strict-pinning", "false", "fail on unpinned workflow actions")
	forbidPython := fs.String("forbid-python", "false", "fail on Python files/manifests under ADR-0021")
	maxFileMB := fs.Float64("max-file-mb", 5.0, "max tracked file size in MiB")
	jsonPath := fs.String("json", "auditor-report.json", "output JSON report path")
	if err := fs.Parse(argv); err != nil {
		return 2
	}

	files, err := GitFiles(*root)
	if err != nil {
		fmt.Fprintf(stderr, "auditor: git ls-files failed: %v\n", err)
		return 2
	}
	allow := LoadAllow(*root)
	var findings []Finding
	CheckRequired(files, *public == "true", &findings)
	CheckGitleaksConfig(files, *root, &findings)
	CheckForbidden(files, *root, allow, &findings)
	CheckBuildArtifacts(files, allow, &findings)
	if *forbidPython == "true" {
		CheckZeroPython(files, allow, &findings)
	}
	CheckRedisPaymentGuard(files, *root, allow, &findings)
	CheckSize(files, *root, *maxFileMB, allow, &findings)
	CheckWorkflows(files, *root, *strictPinning == "true", allow, &findings)
	CheckDockerfiles(files, *root, &findings)
	CheckTerraform(files, *root, &findings)

	for _, f := range findings {
		loc := ""
		if f.Line > 0 {
			loc = fmt.Sprintf(",line=%d", f.Line)
		}
		fmt.Fprintf(stdout, "::%s file=%s%s,title=%s::%s\n", f.Level, f.Path, loc, f.Check, f.Message)
	}
	text, err := WriteReports(findings, *jsonPath, os.Getenv("GITHUB_STEP_SUMMARY"))
	if err != nil {
		fmt.Fprintf(stderr, "auditor: write report: %v\n", err)
		return 2
	}
	fmt.Fprint(stdout, text)
	for _, f := range findings {
		if f.Level == "error" {
			return 1
		}
	}
	return 0
}
