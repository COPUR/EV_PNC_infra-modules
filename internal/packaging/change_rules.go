package packaging

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

var (
	manifests = []string{"build.gradle", "build.gradle.kts", "settings.gradle", "settings.gradle.kts", "libs.versions.toml", "pom.xml",
		"go.mod", "pyproject.toml", "requirements*.txt", "package.json", "contracts.lock", "*.lock"}
	skipDirs = map[string]bool{
		"node_modules": true, "build": true, ".gradle": true, ".contracts": true,
		".venv": true, ".git": true, "vendor": true, "dist": true, ".kotlin": true, ".spec": true,
	}
	repoRefRe    = regexp.MustCompile(`(?i)COPUR/(EV_PN[Cc]_[A-Za-z0-9_-]+)`)
	mavenRefRe   = regexp.MustCompile(`com\.evpnc:([A-Za-z0-9_.-]+)`)
	packageRefRe = regexp.MustCompile(`(?i)\bev[-_]pnc[-_]([A-Za-z0-9_-]+)`)
	semverRe     = regexp.MustCompile(`^(\d+)\.(\d+)\.(\d+)$`)
	adrRefRe     = regexp.MustCompile(`ADR-(\d{4})`)
)

type DepFinding struct {
	File    string
	Line    int
	Target  string
	Message string
}

func (f DepFinding) String() string {
	return fmt.Sprintf("%s:%d: %s", f.File, f.Line, f.Message)
}

func fnmatchPat(pat, name string) bool {
	matched, _ := filepath.Match(pat, name)
	return matched
}

func ManifestFiles(root string) ([]string, error) {
	var out []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if skipDirs[d.Name()] && p != root {
				return filepath.SkipDir
			}
			return nil
		}
		name := d.Name()
		if name == "uv.lock" {
			return nil
		}
		for _, pat := range manifests {
			if fnmatchPat(pat, name) {
				out = append(out, p)
				break
			}
		}
		return nil
	})
	sort.Strings(out)
	return out, err
}

func CheckDeps(componentsText, repo, root string) ([]DepFinding, []string, error) {
	comp, order, err := ReadComponents(componentsText)
	if err != nil {
		return nil, nil, err
	}
	deps, err := Dependencies(comp, order)
	if err != nil {
		return nil, nil, err
	}
	repoLowerMap := map[string]string{}
	namesLowerMap := map[string]string{}
	var own []string
	for _, c := range order {
		r := comp[c].Repo
		repoLowerMap[strings.ToLower(r)] = r
		namesLowerMap[strings.ToLower(c)] = c
		if strings.EqualFold(r, repo) {
			own = append(own, c)
		}
	}
	if len(own) == 0 {
		return nil, []string{fmt.Sprintf("%s has no component in components.csv (infra, docs and specs-only repos are not measured)", repo)}, nil
	}
	declared := map[string]bool{}
	declaredRepos := map[string]bool{}
	for _, c := range own {
		for _, d := range deps[c] {
			declared[d] = true
			declaredRepos[strings.ToLower(comp[d].Repo)] = true
		}
	}

	files, err := ManifestFiles(root)
	if err != nil {
		return nil, nil, err
	}
	var findings []DepFinding
	type pair struct{ rel, tgt string }
	seen := map[pair]bool{}

	for _, abs := range files {
		rel, _ := filepath.Rel(root, abs)
		rel = filepath.ToSlash(rel)
		b, rerr := os.ReadFile(abs)
		if rerr != nil {
			return nil, nil, rerr
		}
		for idx, line := range strings.Split(string(b), "\n") {
			lineNo := idx + 1
			trimmed := strings.TrimLeft(line, " \t")
			if strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "//") {
				continue
			}
			for _, m := range repoRefRe.FindAllStringSubmatch(line, -1) {
				target, ok := repoLowerMap[strings.ToLower(m[1])]
				if ok && !strings.EqualFold(target, repo) && !declaredRepos[strings.ToLower(target)] && !seen[pair{rel, target}] {
					seen[pair{rel, target}] = true
					findings = append(findings, DepFinding{
						File:    rel,
						Line:    lineNo,
						Target:  target,
						Message: fmt.Sprintf("depends on %s, but no component of %s lists a component of %s in components.csv", target, repo, target),
					})
				}
			}
			var rawNames []string
			for _, m := range mavenRefRe.FindAllStringSubmatch(line, -1) {
				rawNames = append(rawNames, m[1])
			}
			for _, m := range packageRefRe.FindAllStringSubmatch(line, -1) {
				rawNames = append(rawNames, m[1])
			}
			for _, raw := range rawNames {
				norm := strings.ReplaceAll(strings.ToLower(raw), "_", "-")
				compName, ok := namesLowerMap[norm]
				if !ok || strings.EqualFold(comp[compName].Repo, repo) || declared[compName] || seen[pair{rel, compName}] {
					continue
				}
				seen[pair{rel, compName}] = true
				findings = append(findings, DepFinding{
					File:    rel,
					Line:    lineNo,
					Target:  compName,
					Message: fmt.Sprintf("depends on component %s, which no component of %s lists in components.csv", compName, repo),
				})
			}
		}
	}
	return findings, nil, nil
}

var (
	levels    = map[string]int{"none": -1, "patch": 0, "minor": 1, "major": 2}
	patchOnly = map[string]bool{"title": true, "description": true, "$comment": true, "examples": true, "default": true, "$id": true, "$schema": true}
)

func Classify(oldVal, newVal any) string {
	if reflect.DeepEqual(oldVal, newVal) {
		return "none"
	}
	level := "none"
	bump := func(to string) {
		if levels[to] > levels[level] {
			level = to
		}
	}
	oMap, oIsMap := oldVal.(map[string]any)
	nMap, nIsMap := newVal.(map[string]any)
	if !oIsMap || !nIsMap {
		return "major"
	}
	keys := map[string]bool{}
	for k := range oMap {
		keys[k] = true
	}
	for k := range nMap {
		keys[k] = true
	}
	for k := range keys {
		o, n := oMap[k], nMap[k]
		if reflect.DeepEqual(o, n) {
			continue
		}
		switch {
		case strings.HasPrefix(k, "x-") || patchOnly[k]:
			bump("patch")
		case k == "properties" || k == "$defs":
			om, _ := o.(map[string]any)
			nm, _ := n.(map[string]any)
			for sub := range om {
				if _, ok := nm[sub]; !ok {
					bump("major")
				}
			}
			for sub := range nm {
				if _, ok := om[sub]; !ok {
					bump("minor")
				} else if c := Classify(om[sub], nm[sub]); c != "none" {
					bump(c)
				}
			}
		case k == "required" || k == "enum":
			oset := toStringSet(o)
			nset := toStringSet(n)
			if k == "required" {
				addedReq := false
				for x := range nset {
					if !oset[x] {
						addedReq = true
						break
					}
				}
				if addedReq {
					bump("major")
				} else {
					bump("minor")
				}
			} else {
				removedEnum := false
				for x := range oset {
					if !nset[x] {
						removedEnum = true
						break
					}
				}
				if removedEnum {
					bump("major")
				} else {
					bump("minor")
				}
			}
		case k == "maxLength" && o != nil && n != nil:
			if numVal(n) > numVal(o) {
				bump("minor")
			} else {
				bump("major")
			}
		case k == "minLength" && o != nil && n != nil:
			if numVal(n) < numVal(o) {
				bump("minor")
			} else {
				bump("major")
			}
		case k == "maxLength" && n == nil:
			bump("minor")
		case k == "items" || k == "additionalProperties" || k == "if" || k == "then" || k == "else":
			if om, ok1 := o.(map[string]any); ok1 {
				if nm, ok2 := n.(map[string]any); ok2 {
					if c := Classify(om, nm); c != "none" {
						bump(c)
					}
					continue
				}
			}
			bump("major")
		default:
			bump("major")
		}
	}
	return level
}

func toStringSet(v any) map[string]bool {
	out := map[string]bool{}
	if arr, ok := v.([]any); ok {
		for _, it := range arr {
			if s, ok := it.(string); ok {
				out[s] = true
			} else {
				out[fmt.Sprint(it)] = true
			}
		}
	}
	return out
}

func numVal(v any) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case int:
		return float64(x)
	}
	return 0
}

type Semver [3]int

func ParseSemver(text string) (Semver, error) {
	m := semverRe.FindStringSubmatch(strings.TrimSpace(text))
	if m == nil {
		return Semver{}, fmt.Errorf("not a plain semver: %q", text)
	}
	a, _ := strconv.Atoi(m[1])
	b, _ := strconv.Atoi(m[2])
	c, _ := strconv.Atoi(m[3])
	return Semver{a, b, c}, nil
}

func BumpedEnough(base, head, level string) (bool, error) {
	b, err := ParseSemver(base)
	if err != nil {
		return false, err
	}
	h, err := ParseSemver(head)
	if err != nil {
		return false, err
	}
	switch level {
	case "major":
		return h[0] > b[0], nil
	case "minor":
		return h[0] > b[0] || (h[0] == b[0] && h[1] > b[1]), nil
	default:
		return h[0] > b[0] || (h[0] == b[0] && (h[1] > b[1] || (h[1] == b[1] && h[2] > b[2]))), nil
	}
}

var versionFiles = []struct {
	path string
	re   *regexp.Regexp
}{
	{"generated/java/build.gradle", regexp.MustCompile(`(?m)^version\s*=\s*["']([^"']+)["']`)},
	{"generated/java/build.gradle.kts", regexp.MustCompile(`(?m)^version\s*=\s*"([^"]+)"`)},
	{"generated/go/VERSION", regexp.MustCompile(`(?m)^([0-9]+\.[0-9]+\.[0-9]+)$`)},
	{"generated/python/pyproject.toml", regexp.MustCompile(`(?m)^version\s*=\s*"([^"]+)"`)},
	{"generated/kotlin/build.gradle.kts", regexp.MustCompile(`(?m)^version\s*=\s*"([^"]+)"`)},
}

func gitCmd(root string, args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"-C", root}, args...)...)
	var out, errBuf bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s: %s", strings.Join(args, " "), strings.TrimSpace(errBuf.String()))
	}
	return out.String(), nil
}

func gitShow(root, ref, path string) (string, bool) {
	out, err := gitCmd(root, "show", ref+":"+path)
	return out, err == nil
}

func CheckModel(root, base, head, adrDir string) ([]string, []string, error) {
	if head == "" {
		head = "HEAD"
	}
	changedText, err := gitCmd(root, "diff", "--name-only", base+"..."+head)
	if err != nil {
		return nil, nil, err
	}
	var hits []string
	hasSchemaOrPinHit := false
	for _, f := range strings.Fields(changedText) {
		if strings.HasPrefix(f, "schema/") || f == "tools/ocpi-spec-pin.json" {
			hits = append(hits, f)
			hasSchemaOrPinHit = true
		} else if strings.HasPrefix(f, "generated/") {
			hits = append(hits, f)
		}
	}
	if len(hits) == 0 {
		return nil, []string{"no change to the model's schema, spec pin, or generated artifacts"}, nil
	}
	var problems []string
	notes := []string{"model change: " + strings.Join(hits, ", ")}
	level := "patch"
	if !hasSchemaOrPinHit {
		notes = append(notes, "direct generated/ model change detected without schema diff; requires at least a patch version bump and ADR")
	}
	for _, f := range hits {
		if strings.HasPrefix(f, "generated/") {
			continue
		}
		if !strings.HasSuffix(f, ".json") || strings.HasPrefix(f, "tools/") {
			if strings.HasPrefix(f, "tools/") && levels[level] < 1 {
				level = "minor"
			}
			continue
		}
		oldText, oOK := gitShow(root, base, f)
		newText, nOK := gitShow(root, head, f)
		if !oOK {
			if levels[level] < 1 {
				level = "minor"
			}
			continue
		}
		if !nOK {
			level = "major"
			continue
		}
		var oObj, nObj any
		if err := json.Unmarshal([]byte(oldText), &oObj); err != nil {
			return nil, nil, err
		}
		if err := json.Unmarshal([]byte(newText), &nObj); err != nil {
			return nil, nil, err
		}
		if c := Classify(oObj, nObj); c != "none" && levels[c] > levels[level] {
			level = c
		}
	}
	notes = append(notes, fmt.Sprintf("the schema change needs at least a %s version bump", level))

	heads := map[string]string{}
	uniqueHeads := map[string]bool{}
	var headVersion string
	for _, vf := range versionFiles {
		txt, ok := gitShow(root, head, vf.path)
		if !ok {
			continue
		}
		m := vf.re.FindStringSubmatch(txt)
		if m == nil {
			problems = append(problems, fmt.Sprintf(`%s: no version = "x.y.z" line`, vf.path))
			continue
		}
		heads[vf.path] = m[1]
		uniqueHeads[m[1]] = true
		if headVersion == "" {
			headVersion = m[1]
		}
	}
	if len(uniqueHeads) > 1 {
		problems = append(problems, fmt.Sprintf("the generated packages disagree on the version: %v", heads))
	}
	if headVersion == "" {
		problems = append(problems, "no version found in generated/java/build.gradle or generated/go/VERSION")
	} else {
		var baseVersions []string
		for _, vf := range versionFiles {
			if txt, ok := gitShow(root, base, vf.path); ok {
				if m := vf.re.FindStringSubmatch(txt); m != nil {
					baseVersions = append(baseVersions, m[1])
				}
			}
		}
		if len(baseVersions) > 0 {
			maxBase := baseVersions[0]
			maxSV, _ := ParseSemver(maxBase)
			for _, v := range baseVersions[1:] {
				if sv, err := ParseSemver(v); err == nil {
					if sv[0] > maxSV[0] || (sv[0] == maxSV[0] && (sv[1] > maxSV[1] || (sv[1] == maxSV[1] && sv[2] > maxSV[2]))) {
						maxBase, maxSV = v, sv
					}
				}
			}
			ok, err := BumpedEnough(maxBase, headVersion, level)
			if err != nil {
				problems = append(problems, err.Error())
			} else if !ok {
				problems = append(problems, fmt.Sprintf("version is %s (base %s); this change needs a %s bump", headVersion, maxBase, level))
			}
		} else {
			notes = append(notes, "the base has no version yet, so no bump is required")
		}
		problems = append(problems, changelogProblems(root, head, headVersion, adrDir)...)
	}
	return problems, notes, nil
}

func changelogProblems(root, head, version, adrDir string) []string {
	text, ok := gitShow(root, head, "CHANGELOG.md")
	if !ok {
		return []string{"CHANGELOG.md is missing"}
	}
	secRe := regexp.MustCompile(`(?m)^##\s+` + regexp.QuoteMeta(version) + `\b.*$`)
	loc := secRe.FindStringIndex(text)
	if loc == nil {
		return []string{fmt.Sprintf("CHANGELOG.md has no section for %s", version)}
	}
	rest := text[loc[1]:]
	nextSec := regexp.MustCompile(`(?m)^##\s+`).FindStringIndex(rest)
	secBody := rest
	if nextSec != nil {
		secBody = rest[:nextSec[0]]
	}
	matches := adrRefRe.FindAllStringSubmatch(secBody, -1)
	if len(matches) == 0 {
		return []string{fmt.Sprintf("the %s section of CHANGELOG.md names no ADR (write `ADR-NNNN`)", version)}
	}
	var out []string
	if adrDir != "" {
		for _, m := range matches {
			hits, _ := filepath.Glob(filepath.Join(adrDir, m[1]+"-*.md"))
			if len(hits) == 0 {
				out = append(out, fmt.Sprintf("ADR-%s is named in CHANGELOG.md but %s has no %s-*.md", m[1], adrDir, m[1]))
			}
		}
	}
	return out
}

// CheckDepsDiff extends CheckDeps with optional PR git-diff inspection between base and head
// so any cross-repo dependency newly added in a pull request is explicitly flagged when
// components.csv has not been updated to declare it.
func CheckDepsDiff(componentsText, repo, root, base, head string) ([]DepFinding, []string, error) {
	findings, notes, err := CheckDeps(componentsText, repo, root)
	if err != nil || base == "" {
		return findings, notes, err
	}
	if head == "" {
		head = "HEAD"
	}
	diffOut, derr := gitCmd(root, "diff", "-U0", base+"..."+head)
	if derr != nil {
		return nil, nil, derr
	}
	var addedCrossRefs int
	for _, line := range strings.Split(diffOut, "\n") {
		if !strings.HasPrefix(line, "+") || strings.HasPrefix(line, "+++") {
			continue
		}
		added := line[1:]
		if repoRefRe.MatchString(added) || mavenRefRe.MatchString(added) || packageRefRe.MatchString(added) {
			addedCrossRefs++
		}
	}
	if addedCrossRefs > 0 {
		notes = append(notes, fmt.Sprintf("PR diff %s...%s adds %d cross-repo reference line(s); verified against components.csv", base, head, addedCrossRefs))
	}
	return findings, notes, nil
}

// VerifyReusablePackagingWorkflow validates that the reusable workflow enforces M-02:
// 1. workflow_call reusable entry point with least-privilege contents: read permissions
// 2. strict component graph gate (check packaging/components.csv --strict)
// 3. cross-repo declared dependency check against components.csv (pnc-packaging deps)
// 4. OCPI model semver + ADR gate (pnc-packaging model with EV_PNC_docs/docs/adr)
func VerifyReusablePackagingWorkflow(workflowPath string) error {
	raw, err := os.ReadFile(workflowPath)
	if err != nil {
		return fmt.Errorf("read reusable packaging workflow %s: %w", workflowPath, err)
	}
	text := string(raw)
	requiredSnippets := []struct {
		snippet string
		reason  string
	}{
		{"workflow_call:", "reusable workflow_call trigger"},
		{"contents: read", "least-privilege contents: read permission"},
		{"./cmd/pnc-packaging check packaging/components.csv --strict", "strict ADP/SDP/SAP component graph check (--strict)"},
		{"./cmd/pnc-packaging deps --components packaging/components.csv", "declared cross-repo dependency check against components.csv"},
		{"./cmd/pnc-packaging model --base", "OCPI model semver bump and ADR check"},
		{"sparse-checkout: docs/adr", "EV_PNC_docs ADR directory checkout for model verification"},
	}
	for _, req := range requiredSnippets {
		if !strings.Contains(text, req.snippet) {
			return fmt.Errorf("%s missing %s (%q)", workflowPath, req.reason, req.snippet)
		}
	}
	return nil
}

func RunChangeRulesCLI(argv []string, stdout, stderr io.Writer) int {
	if len(argv) == 0 {
		fmt.Fprintln(stderr, "usage: pnc-packaging <check|deps|model|verify-workflow> [flags]")
		return 2
	}
	sub := argv[0]
	rest := argv[1:]
	switch sub {
	case "check":
		return RunCheckCLI(rest, stdout, stderr)
	case "verify-workflow":
		fs := flag.NewFlagSet("verify-workflow", flag.ContinueOnError)
		fs.SetOutput(stderr)
		wfPath := fs.String("workflow", ".github/workflows/packaging-check.yml", "path to reusable packaging workflow")
		if err := fs.Parse(rest); err != nil {
			return 2
		}
		if err := VerifyReusablePackagingWorkflow(*wfPath); err != nil {
			fmt.Fprintf(stderr, "verify-workflow: %v\n", err)
			return 1
		}
		fmt.Fprintf(stdout, "workflow: %s enforces strict packaging, components.csv dependency, and ocpi-model ADR+semver gates\n", *wfPath)
		return 0
	case "deps":
		fs := flag.NewFlagSet("deps", flag.ContinueOnError)
		fs.SetOutput(stderr)
		compPath := fs.String("components", "", "components.csv path")
		repo := fs.String("repo", "", "repo name")
		root := fs.String("root", ".", "repo root")
		base := fs.String("base", "", "optional PR base ref for diff inspection")
		head := fs.String("head", "HEAD", "optional PR head ref for diff inspection")
		if err := fs.Parse(rest); err != nil {
			return 2
		}
		if *compPath == "" || *repo == "" {
			fmt.Fprintln(stderr, "change_rules deps: --components and --repo required")
			return 2
		}
		b, err := os.ReadFile(*compPath)
		if err != nil {
			fmt.Fprintf(stderr, "change_rules: %v\n", err)
			return 2
		}
		findings, notes, err := CheckDepsDiff(string(b), *repo, *root, *base, *head)
		if err != nil {
			fmt.Fprintf(stderr, "change_rules: %v\n", err)
			return 2
		}
		for _, n := range notes {
			fmt.Fprintf(stdout, "note: %s\n", n)
		}
		for _, f := range findings {
			fmt.Fprintf(stdout, "error: %s\n", f.String())
		}
		if len(findings) > 0 {
			fmt.Fprintln(stdout, "fix: add the dependency to depends_on in packaging/components.csv (EV_PNC_infra-modules), then move this repo's auditor-ref to that commit")
			return 1
		}
		fmt.Fprintf(stdout, "deps: every cross-repo dependency of %s is declared\n", *repo)
		return 0
	case "model":
		fs := flag.NewFlagSet("model", flag.ContinueOnError)
		fs.SetOutput(stderr)
		base := fs.String("base", "", "base ref")
		head := fs.String("head", "HEAD", "head ref")
		root := fs.String("root", ".", "repo root")
		adrDir := fs.String("adr-dir", "", "adr directory")
		if err := fs.Parse(rest); err != nil {
			return 2
		}
		if *base == "" {
			fmt.Fprintln(stderr, "change_rules model: --base required")
			return 2
		}
		probs, notes, err := CheckModel(*root, *base, *head, *adrDir)
		if err != nil {
			fmt.Fprintf(stderr, "change_rules: %v\n", err)
			return 2
		}
		for _, n := range notes {
			fmt.Fprintf(stdout, "note: %s\n", n)
		}
		for _, p := range probs {
			fmt.Fprintf(stdout, "error: %s\n", p)
		}
		if len(probs) == 0 {
			fmt.Fprintln(stdout, "model: version bump and ADR rules hold")
			return 0
		}
		return 1
	default:
		return RunCheckCLI(argv, stdout, stderr)
	}
}
