// Locked workflow permission and fail-closed tests for the shared CI reviewer.
//
// Card: PLT-TBD | Family: PLT | Target Repository: COPUR/EV_PNC_infra-modules
// UseCaseId: UC-PLT-REVIEWER-LEAST-PRIVILEGE
// FeatureSetId: FS-PLT-SHARED-CI-REVIEWER
// FeatureId: F-PLT-REVIEWER-PERMISSIONS-FAIL-CLOSED
// TemporalNamespace: agentops
//
// This test file is locked before implementation and MUST fail (red) on
// unmodified main (b9869aa64b958791b02b8bd5b449d4e1fdb5c6fd), where
// ci-reviewer.yml requests job permission actions: write and causes
// startup_failure for callers granting only contents: read and
// pull-requests: write.
//
// Governance: Draft only; drafter does not approve. Do not delete, skip, or
// weaken any assertion in this locked test.

package reviewer_permission_test

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"testing"
)

// leastPrivilegeCallerGrant models the ~19 caller review workflows that grant
// only contents: read and pull-requests: write (every unlisted scope is none).
var leastPrivilegeCallerGrant = map[string]string{
	"contents":      "read",
	"pull-requests": "write",
}

// consentRegistryCallerGrant models callers (such as consent registry) that
// already grant actions: write in addition to contents: read and
// pull-requests: write.
var consentRegistryCallerGrant = map[string]string{
	"contents":      "read",
	"pull-requests": "write",
	"actions":       "write",
}

type permissionSpec struct {
	Declared bool
	Scalar   string            // e.g. "write-all", "read-all"
	Scopes   map[string]string // scope -> level ("none", "read", "write")
}

type stepSpec struct {
	Name            string
	Uses            string
	IfExpr          string
	ContinueOnError string
	Run             string
	Script          string
}

type jobSpec struct {
	Name            string
	Permissions     permissionSpec
	ContinueOnError string
	IfExpr          string
	Steps           []stepSpec
}

type workflowSpec struct {
	HasWorkflowCall     bool
	TopLevelPermissions permissionSpec
	Jobs                map[string]*jobSpec
}

type permissionViolation struct {
	Location    string
	Scope       string
	Requested   string
	CallerGrant string
	Reason      string
}

func (v permissionViolation) String() string {
	return fmt.Sprintf(
		"%s: scope %q requests %q (caller grants %q) — %s",
		v.Location, v.Scope, v.Requested, v.CallerGrant, v.Reason,
	)
}

func permRank(level string) (int, bool) {
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "", "none":
		return 0, true
	case "read":
		return 1, true
	case "write":
		return 2, true
	default:
		return -1, false
	}
}

func evaluateReusableWorkflowStartup(wf *workflowSpec, callerGrant map[string]string) []permissionViolation {
	var violations []permissionViolation

	checkSpec := func(location string, spec permissionSpec) {
		if !spec.Declared {
			return
		}
		scalar := strings.ToLower(strings.TrimSpace(spec.Scalar))
		if scalar != "" {
			if scalar == "write-all" || scalar == "read-all" {
				violations = append(violations, permissionViolation{
					Location:    location,
					Scope:       "*",
					Requested:   scalar,
					CallerGrant: "least-privilege subset",
					Reason:      "startup_failure: wildcard permission exceeds caller token grant",
				})
				return
			}
			violations = append(violations, permissionViolation{
				Location:    location,
				Scope:       "*",
				Requested:   scalar,
				CallerGrant: "explicit map",
				Reason:      "startup_failure: unrecognized scalar permission value",
			})
			return
		}

		scopes := make([]string, 0, len(spec.Scopes))
		for k := range spec.Scopes {
			scopes = append(scopes, k)
		}
		sort.Strings(scopes)

		for _, scope := range scopes {
			reqLevel := strings.ToLower(strings.TrimSpace(spec.Scopes[scope]))
			reqRank, ok := permRank(reqLevel)
			if !ok {
				violations = append(violations, permissionViolation{
					Location:    location,
					Scope:       scope,
					Requested:   reqLevel,
					CallerGrant: callerGrant[scope],
					Reason:      "startup_failure: invalid permission level",
				})
				continue
			}

			granted := strings.ToLower(strings.TrimSpace(callerGrant[scope]))
			if granted == "" {
				granted = "none"
			}
			grantedRank, _ := permRank(granted)
			if reqRank > grantedRank {
				violations = append(violations, permissionViolation{
					Location:    location,
					Scope:       scope,
					Requested:   reqLevel,
					CallerGrant: granted,
					Reason:      "startup_failure: called workflow requests broader permission than caller grants",
				})
			}
		}
	}

	checkSpec("top-level permissions", wf.TopLevelPermissions)

	jobNames := make([]string, 0, len(wf.Jobs))
	for name := range wf.Jobs {
		jobNames = append(jobNames, name)
	}
	sort.Strings(jobNames)

	for _, name := range jobNames {
		job := wf.Jobs[name]
		checkSpec(fmt.Sprintf("jobs.%s.permissions", name), job.Permissions)
	}

	return violations
}

// --- Indentation-aware YAML workflow parser (Go stdlib only) ---

func countIndent(line string) int {
	n := 0
	for i := 0; i < len(line); i++ {
		if line[i] == ' ' {
			n++
		} else if line[i] == '\t' {
			n += 2
		} else {
			break
		}
	}
	return n
}

func stripYAMLComment(s string) string {
	inSingle := false
	inDouble := false
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if ch == '\'' && !inDouble {
			inSingle = !inSingle
		} else if ch == '"' && !inSingle {
			if i == 0 || s[i-1] != '\\' {
				inDouble = !inDouble
			}
		} else if ch == '#' && !inSingle && !inDouble {
			if i == 0 || s[i-1] == ' ' || s[i-1] == '\t' {
				return strings.TrimRight(s[:i], " \t")
			}
		}
	}
	return strings.TrimRight(s, " \t")
}

func unquoteYAMLScalar(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 {
		if (s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'') {
			return s[1 : len(s)-1]
		}
	}
	return s
}

func splitYAMLKeyValue(trimmed string) (key, val string, ok bool) {
	inSingle := false
	inDouble := false
	for i := 0; i < len(trimmed); i++ {
		ch := trimmed[i]
		if ch == '\'' && !inDouble {
			inSingle = !inSingle
		} else if ch == '"' && !inSingle {
			if i == 0 || trimmed[i-1] != '\\' {
				inDouble = !inDouble
			}
		} else if ch == ':' && !inSingle && !inDouble {
			if i+1 == len(trimmed) || trimmed[i+1] == ' ' || trimmed[i+1] == '\t' {
				key = unquoteYAMLScalar(trimmed[:i])
				val = strings.TrimSpace(trimmed[i+1:])
				return key, val, true
			}
		}
	}
	return "", "", false
}

var blockScalarHeaderRe = regexp.MustCompile(`^[|>][0-9]*[-+]?$`)

func isBlockScalarHeader(val string) bool {
	return blockScalarHeaderRe.MatchString(strings.TrimSpace(val))
}

func parseFlowPermissionMap(raw string) (map[string]string, bool) {
	s := strings.TrimSpace(raw)
	if !strings.HasPrefix(s, "{") || !strings.HasSuffix(s, "}") {
		return nil, false
	}
	inner := strings.TrimSpace(s[1 : len(s)-1])
	out := make(map[string]string)
	if inner == "" {
		return out, true
	}
	for _, entry := range strings.Split(inner, ",") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		k, v, ok := splitYAMLKeyValue(entry)
		if ok && k != "" {
			out[strings.ToLower(k)] = strings.ToLower(unquoteYAMLScalar(v))
		}
	}
	return out, true
}

func consumeBlockScalar(lines []string, startIdx int, parentIndent int) (string, int) {
	var body []string
	blockIndent := -1
	i := startIdx
	for i < len(lines) {
		raw := lines[i]
		if strings.TrimSpace(raw) == "" {
			body = append(body, "")
			i++
			continue
		}
		ind := countIndent(raw)
		if ind <= parentIndent {
			break
		}
		if blockIndent == -1 {
			blockIndent = ind
		}
		if len(raw) >= blockIndent {
			body = append(body, raw[blockIndent:])
		} else {
			body = append(body, strings.TrimLeft(raw, " \t"))
		}
		i++
	}
	return strings.Join(body, "\n"), i
}

func parsePermissionsBlock(lines []string, idx int, permIndent int, inlineVal string) (permissionSpec, int) {
	spec := permissionSpec{
		Declared: true,
		Scopes:   make(map[string]string),
	}
	cleanVal := stripYAMLComment(inlineVal)
	if cleanVal != "" {
		if m, ok := parseFlowPermissionMap(cleanVal); ok {
			spec.Scopes = m
			return spec, idx + 1
		}
		spec.Scalar = unquoteYAMLScalar(cleanVal)
		return spec, idx + 1
	}

	i := idx + 1
	for i < len(lines) {
		clean := stripYAMLComment(lines[i])
		trimmed := strings.TrimSpace(clean)
		if trimmed == "" {
			i++
			continue
		}
		ind := countIndent(lines[i])
		if ind <= permIndent {
			break
		}
		k, v, ok := splitYAMLKeyValue(trimmed)
		if ok && k != "" {
			spec.Scopes[strings.ToLower(k)] = strings.ToLower(unquoteYAMLScalar(v))
		}
		i++
	}
	return spec, i
}

func parseWorkflowYAML(content string) (*workflowSpec, error) {
	content = strings.ReplaceAll(content, "\r\n", "\n")
	lines := strings.Split(content, "\n")

	wf := &workflowSpec{
		Jobs: make(map[string]*jobSpec),
	}

	i := 0
	for i < len(lines) {
		clean := stripYAMLComment(lines[i])
		trimmed := strings.TrimSpace(clean)
		if trimmed == "" || trimmed == "---" || trimmed == "..." {
			i++
			continue
		}
		ind := countIndent(lines[i])
		if ind != 0 {
			i++
			continue
		}
		key, val, ok := splitYAMLKeyValue(trimmed)
		if !ok {
			i++
			continue
		}

		switch key {
		case "on":
			if val != "" {
				lower := strings.ToLower(val)
				if strings.Contains(lower, "workflow_call") {
					wf.HasWorkflowCall = true
				}
				i++
			} else {
				i++
				for i < len(lines) {
					subClean := stripYAMLComment(lines[i])
					subTrim := strings.TrimSpace(subClean)
					if subTrim == "" {
						i++
						continue
					}
					subInd := countIndent(lines[i])
					if subInd <= ind {
						break
					}
					if strings.HasPrefix(subTrim, "-") {
						item := unquoteYAMLScalar(strings.TrimSpace(strings.TrimPrefix(subTrim, "-")))
						if item == "workflow_call" {
							wf.HasWorkflowCall = true
						}
					} else if sk, _, sok := splitYAMLKeyValue(subTrim); sok && sk == "workflow_call" {
						wf.HasWorkflowCall = true
					}
					i++
				}
			}

		case "permissions":
			spec, next := parsePermissionsBlock(lines, i, ind, val)
			wf.TopLevelPermissions = spec
			i = next

		case "jobs":
			i++
			jobIndent := -1
			for i < len(lines) {
				jClean := stripYAMLComment(lines[i])
				jTrim := strings.TrimSpace(jClean)
				if jTrim == "" {
					i++
					continue
				}
				jInd := countIndent(lines[i])
				if jInd <= ind {
					break
				}
				if jobIndent == -1 {
					jobIndent = jInd
				}
				if jInd != jobIndent {
					i++
					continue
				}
				jobName, _, jok := splitYAMLKeyValue(jTrim)
				if !jok || jobName == "" {
					i++
					continue
				}
				job := &jobSpec{Name: jobName}
				wf.Jobs[jobName] = job
				i++

				for i < len(lines) {
					propClean := stripYAMLComment(lines[i])
					propTrim := strings.TrimSpace(propClean)
					if propTrim == "" {
						i++
						continue
					}
					propInd := countIndent(lines[i])
					if propInd <= jobIndent {
						break
					}
					pKey, pVal, pok := splitYAMLKeyValue(propTrim)
					if !pok {
						i++
						continue
					}
					switch pKey {
					case "permissions":
						spec, next := parsePermissionsBlock(lines, i, propInd, pVal)
						job.Permissions = spec
						i = next
					case "continue-on-error":
						job.ContinueOnError = unquoteYAMLScalar(pVal)
						i++
					case "if":
						if isBlockScalarHeader(pVal) {
							body, next := consumeBlockScalar(lines, i+1, propInd)
							job.IfExpr = strings.TrimSpace(body)
							i = next
						} else {
							job.IfExpr = unquoteYAMLScalar(pVal)
							i++
						}
					case "steps":
						steps, next := parseStepsBlock(lines, i+1, propInd)
						job.Steps = steps
						i = next
					default:
						if isBlockScalarHeader(pVal) {
							_, next := consumeBlockScalar(lines, i+1, propInd)
							i = next
						} else {
							i++
						}
					}
				}
			}

		default:
			if isBlockScalarHeader(val) {
				_, next := consumeBlockScalar(lines, i+1, ind)
				i = next
			} else {
				i++
			}
		}
	}

	return wf, nil
}

func parseStepsBlock(lines []string, startIdx int, stepsKeyIndent int) ([]stepSpec, int) {
	var steps []stepSpec
	var current *stepSpec
	itemIndent := -1
	inWith := false
	withIndent := -1

	i := startIdx
	for i < len(lines) {
		raw := lines[i]
		clean := stripYAMLComment(raw)
		trimmed := strings.TrimSpace(clean)
		if trimmed == "" {
			i++
			continue
		}
		ind := countIndent(raw)
		if ind <= stepsKeyIndent {
			break
		}

		if strings.HasPrefix(trimmed, "-") && (len(trimmed) == 1 || trimmed[1] == ' ' || trimmed[1] == '\t') {
			if itemIndent == -1 || ind <= itemIndent {
				itemIndent = ind
				inWith = false
				withIndent = -1
				steps = append(steps, stepSpec{})
				current = &steps[len(steps)-1]

				rest := strings.TrimSpace(strings.TrimPrefix(trimmed, "-"))
				if rest != "" {
					k, v, ok := splitYAMLKeyValue(rest)
					if ok {
						nextIdx := applyStepField(current, k, v, lines, i, ind+2, &inWith, &withIndent)
						i = nextIdx
						continue
					}
				}
				i++
				continue
			}
		}

		if current == nil {
			i++
			continue
		}

		if inWith && ind <= withIndent {
			inWith = false
			withIndent = -1
		}

		k, v, ok := splitYAMLKeyValue(trimmed)
		if !ok {
			i++
			continue
		}

		if inWith {
			if k == "script" {
				if isBlockScalarHeader(v) {
					body, next := consumeBlockScalar(lines, i+1, ind)
					current.Script = body
					i = next
					continue
				}
				current.Script = unquoteYAMLScalar(v)
				i++
				continue
			}
			if isBlockScalarHeader(v) {
				_, next := consumeBlockScalar(lines, i+1, ind)
				i = next
				continue
			}
			i++
			continue
		}

		i = applyStepField(current, k, v, lines, i, ind, &inWith, &withIndent)
	}

	return steps, i
}

func applyStepField(
	step *stepSpec,
	key, val string,
	lines []string,
	idx int,
	fieldIndent int,
	inWith *bool,
	withIndent *int,
) int {
	switch key {
	case "name":
		step.Name = unquoteYAMLScalar(val)
		return idx + 1
	case "uses":
		step.Uses = unquoteYAMLScalar(val)
		return idx + 1
	case "continue-on-error":
		step.ContinueOnError = unquoteYAMLScalar(val)
		return idx + 1
	case "if":
		if isBlockScalarHeader(val) {
			body, next := consumeBlockScalar(lines, idx+1, fieldIndent)
			step.IfExpr = strings.TrimSpace(body)
			return next
		}
		step.IfExpr = unquoteYAMLScalar(val)
		return idx + 1
	case "run":
		if isBlockScalarHeader(val) {
			body, next := consumeBlockScalar(lines, idx+1, fieldIndent)
			step.Run = body
			return next
		}
		step.Run = unquoteYAMLScalar(val)
		return idx + 1
	case "with":
		*inWith = true
		*withIndent = fieldIndent
		return idx + 1
	default:
		if isBlockScalarHeader(val) {
			_, next := consumeBlockScalar(lines, idx+1, fieldIndent)
			return next
		}
		return idx + 1
	}
}

// --- Repository discovery ---

func locateReviewerWorkflow(t *testing.T) (repoRoot string, workflowPath string) {
	t.Helper()

	if override := strings.TrimSpace(os.Getenv("CI_REVIEWER_WORKFLOW_PATH")); override != "" {
		abs, err := filepath.Abs(override)
		if err != nil {
			t.Fatalf("failed to resolve CI_REVIEWER_WORKFLOW_PATH: %v", err)
		}
		if _, err := os.Stat(abs); err != nil {
			t.Fatalf("CI_REVIEWER_WORKFLOW_PATH does not exist: %v", err)
		}
		// Walk up from workflow file to find repository root (parent of .github).
		dir := filepath.Dir(abs)
		for {
			if _, err := os.Stat(filepath.Join(dir, ".github")); err == nil {
				return dir, abs
			}
			parent := filepath.Dir(dir)
			if parent == dir {
				return filepath.Dir(abs), abs
			}
			dir = parent
		}
	}

	var startDirs []string
	if cwd, err := os.Getwd(); err == nil {
		startDirs = append(startDirs, cwd)
	}
	if _, file, _, ok := runtime.Caller(0); ok {
		startDirs = append(startDirs, filepath.Dir(file))
	}

	seen := make(map[string]bool)
	for _, start := range startDirs {
		dir, err := filepath.Abs(start)
		if err != nil {
			continue
		}
		for {
			if seen[dir] {
				break
			}
			seen[dir] = true
			candidate := filepath.Join(dir, ".github", "workflows", "ci-reviewer.yml")
			if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
				return dir, candidate
			}
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}

	t.Fatalf(
		"could not locate ci-reviewer.yml inside repository workflows directory; " +
			"run go test from COPUR/EV_PNC_infra-modules or set CI_REVIEWER_WORKFLOW_PATH",
	)
	return "", ""
}

func loadReviewerWorkflow(t *testing.T) (repoRoot string, raw string, wf *workflowSpec) {
	t.Helper()
	repoRoot, wfPath := locateReviewerWorkflow(t)
	data, err := os.ReadFile(wfPath)
	if err != nil {
		t.Fatalf("failed to read ci-reviewer.yml: %v", err)
	}
	parsed, err := parseWorkflowYAML(string(data))
	if err != nil {
		t.Fatalf("failed to parse ci-reviewer.yml: %v", err)
	}
	return repoRoot, string(data), parsed
}

// --- INFRA-BLOCKED fail-closed and referenced-script helpers ---

var (
	localScriptRefRe = regexp.MustCompile(`(?m)(?:^|[\s"'=(])(\.?/?(?:scripts|tools|\.github/scripts|\.github/workflows)/[A-Za-z0-9._/-]+\.(?:sh|bash|py|js|mjs|ts|go))`)
	failClosedRe     = regexp.MustCompile(`(?m)\b(?:exit\s+[1-9][0-9]*|exit\s+"?\$\{?[A-Za-z_][A-Za-z0-9_]*\}?"?|return\s+[1-9][0-9]*|sys\.exit\(\s*[1-9]|process\.exit\(\s*[1-9]|os\.Exit\(\s*[1-9]|core\.setFailed\s*\(|raise\s+\w|throw\s+new\s+Error)\b`)
	failOpenRe       = regexp.MustCompile(`(?m)\b(?:exit\s+0|sys\.exit\(\s*0\s*\)|process\.exit\(\s*0\s*\)|os\.Exit\(\s*0\s*\))\b`)
	cancelCallRe     = regexp.MustCompile(`(?i)(?:gh\s+run\s+cancel|/actions/runs/[^\s"']+/cancel|cancelWorkflowRun)`)
	cancelFailOpenRe = regexp.MustCompile(`(?i)(?:gh\s+run\s+cancel|/actions/runs/[^\s"']+/cancel|cancelWorkflowRun)[^\n]*\|\|\s*exit\s+0\b`)
	disabledIfRe     = regexp.MustCompile(`(?i)^\s*(?:\$\{\{\s*)?false(?:\s*\}\})?\s*$`)
)

type infraBlockedSource struct {
	Origin      string
	JobName     string
	Step        *stepSpec
	Code        string
	BranchSlice string
}

// extractInfraBlockedBranch narrows a script to the code block handling
// INFRA-BLOCKED so unrelated branches (e.g. APPROVE -> exit 0) do not cause
// false positives, while still inspecting the full INFRA-BLOCKED decision path.
func extractInfraBlockedBranch(code string) string {
	lines := strings.Split(code, "\n")
	var slices []string

	for i, line := range lines {
		if !strings.Contains(line, "INFRA-BLOCKED") {
			continue
		}
		trimmed := strings.TrimSpace(line)
		// Skip pure comment lines unless no executable line mentions INFRA-BLOCKED.
		if strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "//") {
			continue
		}
		startIndent := countIndent(line)
		end := i + 1
		// Capture lines in the same branch until an elif/else/fi/;; or dedented
		// sibling block, capped reasonably to avoid swallowing the whole script.
		maxEnd := i + 40
		if maxEnd > len(lines) {
			maxEnd = len(lines)
		}
		for end < maxEnd {
			l := lines[end]
			t := strings.TrimSpace(l)
			if t == "" {
				end++
				continue
			}
			if t == ";;" || t == ";;&" || t == ";&" {
				break
			}
			ind := countIndent(l)
			if ind <= startIndent {
				if t == "fi" || strings.HasPrefix(t, "elif ") || t == "else" || t == "else:" ||
					t == "}" || strings.HasPrefix(t, "} else") {
					break
				}
				// Stop at a new top-level conditional/case at same indent after at least one statement.
				if end > i+1 && (strings.HasPrefix(t, "if ") || strings.HasPrefix(t, "case ") || strings.HasPrefix(t, "def ") || strings.HasPrefix(t, "function ")) {
					break
				}
			}
			end++
		}
		slices = append(slices, strings.Join(lines[i:end], "\n"))
	}

	if len(slices) == 0 {
		return code
	}
	return strings.Join(slices, "\n---\n")
}

func collectInfraBlockedSources(repoRoot string, wf *workflowSpec) []infraBlockedSource {
	var sources []infraBlockedSource
	seenScripts := make(map[string]bool)

	jobNames := make([]string, 0, len(wf.Jobs))
	for name := range wf.Jobs {
		jobNames = append(jobNames, name)
	}
	sort.Strings(jobNames)

	for _, jobName := range jobNames {
		job := wf.Jobs[jobName]
		for idx := range job.Steps {
			step := &job.Steps[idx]
			combined := strings.TrimSpace(step.Run + "\n" + step.Script)
			if combined == "" {
				continue
			}
			stepLabel := step.Name
			if stepLabel == "" {
				stepLabel = fmt.Sprintf("step[%d]", idx)
			}

			if strings.Contains(combined, "INFRA-BLOCKED") {
				sources = append(sources, infraBlockedSource{
					Origin:      fmt.Sprintf("jobs.%s.%s", jobName, stepLabel),
					JobName:     jobName,
					Step:        step,
					Code:        combined,
					BranchSlice: extractInfraBlockedBranch(combined),
				})
			}

			// Also inspect any repo-local scripts invoked by the step.
			for _, m := range localScriptRefRe.FindAllStringSubmatch(combined, -1) {
				rel := strings.TrimPrefix(m[1], "./")
				rel = strings.TrimPrefix(rel, "/")
				full := filepath.Join(repoRoot, filepath.FromSlash(rel))
				if seenScripts[full] {
					continue
				}
				seenScripts[full] = true
				data, err := os.ReadFile(full)
				if err != nil {
					continue
				}
				body := string(data)
				if strings.Contains(body, "INFRA-BLOCKED") {
					sources = append(sources, infraBlockedSource{
						Origin:      fmt.Sprintf("jobs.%s.%s -> %s", jobName, stepLabel, filepath.Base(full)),
						JobName:     jobName,
						Step:        step,
						Code:        body,
						BranchSlice: extractInfraBlockedBranch(body),
					})
				}
			}
		}
	}

	return sources
}

func isTruthyYAMLBool(val string) bool {
	return strings.EqualFold(strings.TrimSpace(val), "true")
}

// --- Locked Tests ---

// TestPermissionCompatibilityEvaluatorMatchesGitHubActionsRules proves the
// reusable-workflow permission checker mirrors GitHub Actions startup rules:
// requesting actions: write fails startup for least-privilege callers, while
// omitting actions: write (or setting actions: none) starts cleanly.
func TestPermissionCompatibilityEvaluatorMatchesGitHubActionsRules(t *testing.T) {
	mainStyleYAML := `
name: CI Reviewer
on:
  workflow_call:
jobs:
  review:
    runs-on: ubuntu-latest
    permissions:
      contents: read
      pull-requests: write
      actions: write
    steps:
      - name: Reviewer
        run: |
          echo "INFRA-BLOCKED"
          exit 1
`
	mainWF, err := parseWorkflowYAML(mainStyleYAML)
	if err != nil {
		t.Fatalf("failed to parse main-style fixture: %v", err)
	}
	if !mainWF.HasWorkflowCall {
		t.Fatalf("expected workflow_call trigger to be parsed")
	}
	if v := evaluateReusableWorkflowStartup(mainWF, leastPrivilegeCallerGrant); len(v) == 0 {
		t.Fatalf("expected startup_failure violation when job requests actions: write under least-privilege caller")
	}
	if v := evaluateReusableWorkflowStartup(mainWF, consentRegistryCallerGrant); len(v) != 0 {
		t.Fatalf("expected consent-registry caller (with actions: write) to start cleanly, got: %v", v)
	}

	fixedYAML := `
name: CI Reviewer
on:
  workflow_call:
jobs:
  review:
    runs-on: ubuntu-latest
    permissions:
      contents: read
      pull-requests: write
      # Previously requested actions: write; removed for least privilege.
    steps:
      - name: Reviewer
        run: |
          if [ "$VERDICT" = "INFRA-BLOCKED" ]; then
            echo "Missing actions: write permission; failing closed"
            exit 1
          fi
`
	fixedWF, err := parseWorkflowYAML(fixedYAML)
	if err != nil {
		t.Fatalf("failed to parse fixed fixture: %v", err)
	}
	if v := evaluateReusableWorkflowStartup(fixedWF, leastPrivilegeCallerGrant); len(v) != 0 {
		t.Fatalf("expected least-privilege workflow to start cleanly, got: %v", v)
	}

	wildcardYAML := `
on: workflow_call
permissions: write-all
jobs:
  review:
    runs-on: ubuntu-latest
    steps:
      - run: exit 1
`
	wildcardWF, err := parseWorkflowYAML(wildcardYAML)
	if err != nil {
		t.Fatalf("failed to parse wildcard fixture: %v", err)
	}
	if v := evaluateReusableWorkflowStartup(wildcardWF, leastPrivilegeCallerGrant); len(v) == 0 {
		t.Fatalf("expected startup_failure violation for permissions: write-all")
	}

	caseScript := `
case "$VERDICT" in
  INFRA-BLOCKED)
    echo "infra blocked; failing closed"
    exit 1
    ;;
  APPROVE)
    exit 0
    ;;
esac
`
	branch := extractInfraBlockedBranch(caseScript)
	if !failClosedRe.MatchString(branch) {
		t.Fatalf("expected fail-closed exit 1 in extracted INFRA-BLOCKED case branch, got:\n%s", branch)
	}
	if failOpenRe.MatchString(branch) {
		t.Fatalf("did not expect APPROVE exit 0 to bleed into extracted INFRA-BLOCKED case branch, got:\n%s", branch)
	}
}

// TestSharedReviewerStartsWithLeastPrivilegeCallerPermissions asserts that
// ci-reviewer.yml can start when a caller grants only contents: read and
// pull-requests: write (without startup_failure), and stays compatible with
// callers that already grant actions: write.
//
// MUST FAIL (RED) on current main (b9869aa64b958791b02b8bd5b449d4e1fdb5c6fd).
func TestSharedReviewerStartsWithLeastPrivilegeCallerPermissions(t *testing.T) {
	_, _, wf := loadReviewerWorkflow(t)

	if !wf.HasWorkflowCall {
		t.Fatalf("ci-reviewer.yml must expose an on.workflow_call reusable workflow trigger")
	}
	if len(wf.Jobs) == 0 {
		t.Fatalf("ci-reviewer.yml must define at least one job")
	}

	if violations := evaluateReusableWorkflowStartup(wf, leastPrivilegeCallerGrant); len(violations) > 0 {
		var msgs []string
		for _, v := range violations {
			msgs = append(msgs, "  - "+v.String())
		}
		t.Fatalf(
			"ci-reviewer.yml fails reusable workflow startup for callers granting only "+
				"contents: read and pull-requests: write (causes startup_failure):\n%s\n"+
				"Fix: remove actions: write from ci-reviewer.yml permissions (prefer least privilege in one place) "+
				"or degrade gracefully without requesting actions: write while keeping INFRA-BLOCKED fail-closed.",
			strings.Join(msgs, "\n"),
		)
	}

	if violations := evaluateReusableWorkflowStartup(wf, consentRegistryCallerGrant); len(violations) > 0 {
		t.Fatalf(
			"ci-reviewer.yml must remain compatible with callers granting contents: read, "+
				"pull-requests: write, and actions: write; got violations: %v",
			violations,
		)
	}
}

// TestInfraBlockedRemainsFailClosedAndDegradesGracefullyWithoutActionsWrite
// verifies that when a caller grants only contents: read and
// pull-requests: write, INFRA-BLOCKED (model quota or outage) still fails
// closed (non-zero exit) and never fails open or relies on actions: write to
// start.
//
// MUST FAIL (RED) on current main (b9869aa64b958791b02b8bd5b449d4e1fdb5c6fd).
func TestInfraBlockedRemainsFailClosedAndDegradesGracefullyWithoutActionsWrite(t *testing.T) {
	repoRoot, _, wf := loadReviewerWorkflow(t)

	// Confirm neither top-level nor any job requests actions: write or actions: read.
	if req, ok := wf.TopLevelPermissions.Scopes["actions"]; ok {
		if r, valid := permRank(req); !valid || r > 0 {
			t.Fatalf(
				"ci-reviewer.yml top-level permissions must not request actions: %s; "+
					"remove actions: write or degrade gracefully without requesting it",
				req,
			)
		}
	}
	for jobName, job := range wf.Jobs {
		if req, ok := job.Permissions.Scopes["actions"]; ok {
			if r, valid := permRank(req); !valid || r > 0 {
				t.Fatalf(
					"ci-reviewer.yml jobs.%s.permissions must not request actions: %s; "+
						"remove actions: write or degrade gracefully without requesting it",
					jobName, req,
				)
			}
		}
	}

	sources := collectInfraBlockedSources(repoRoot, wf)
	if len(sources) == 0 {
		t.Fatalf(
			"ci-reviewer.yml (or a local script it invokes) must retain explicit INFRA-BLOCKED " +
				"fail-closed handling; none was found",
		)
	}

	hasFailClosed := false
	for _, src := range sources {
		if src.Step != nil && isTruthyYAMLBool(src.Step.ContinueOnError) {
			t.Fatalf(
				"%s handles INFRA-BLOCKED but sets continue-on-error: true, weakening the fail-closed gate",
				src.Origin,
			)
		}
		if cancelFailOpenRe.MatchString(src.BranchSlice) || cancelFailOpenRe.MatchString(src.Code) {
			t.Fatalf(
				"%s degrades a run-cancel failure into exit 0 (fail-open); INFRA-BLOCKED must fail closed",
				src.Origin,
			)
		}
		if failOpenRe.MatchString(src.BranchSlice) {
			t.Fatalf(
				"%s exits 0 inside the INFRA-BLOCKED branch (fail-open); INFRA-BLOCKED must fail closed with non-zero exit",
				src.Origin,
			)
		}
		if failClosedRe.MatchString(src.BranchSlice) || failClosedRe.MatchString(src.Code) {
			hasFailClosed = true
		}
		// If a best-effort cancel call is kept for graceful degradation, it must
		// still be paired with an explicit fail-closed exit path.
		if cancelCallRe.MatchString(src.BranchSlice) && !failClosedRe.MatchString(src.BranchSlice) && !failClosedRe.MatchString(src.Code) {
			t.Fatalf(
				"%s keeps a run-cancel call for INFRA-BLOCKED without a fail-closed fallback (e.g. exit 1)",
				src.Origin,
			)
		}
	}

	if !hasFailClosed {
		t.Fatalf(
			"INFRA-BLOCKED handler in ci-reviewer.yml does not show a fail-closed non-zero exit " +
				"(e.g. exit 1 / sys.exit(1) / process.exit(1) / core.setFailed)",
		)
	}
}

// TestReviewGatesAreNotWeakened asserts that removing actions: write does not
// weaken review gates via continue-on-error, disabled jobs, or removed triggers.
func TestReviewGatesAreNotWeakened(t *testing.T) {
	_, _, wf := loadReviewerWorkflow(t)

	if !wf.HasWorkflowCall {
		t.Fatalf("ci-reviewer.yml must keep on.workflow_call trigger")
	}
	if len(wf.Jobs) == 0 {
		t.Fatalf("ci-reviewer.yml must keep at least one review job")
	}

	jobNames := make([]string, 0, len(wf.Jobs))
	for name := range wf.Jobs {
		jobNames = append(jobNames, name)
	}
	sort.Strings(jobNames)

	for _, name := range jobNames {
		job := wf.Jobs[name]
		if isTruthyYAMLBool(job.ContinueOnError) {
			t.Fatalf("jobs.%s sets continue-on-error: true, which weakens the review gate", name)
		}
		if disabledIfRe.MatchString(job.IfExpr) {
			t.Fatalf("jobs.%s is statically disabled (if: %q), which weakens the review gate", name, job.IfExpr)
		}
		for idx, step := range job.Steps {
			if !isTruthyYAMLBool(step.ContinueOnError) {
				continue
			}
			label := strings.ToLower(step.Name + " " + step.Run + " " + step.Script)
			if strings.Contains(label, "infra-blocked") ||
				strings.Contains(label, "verdict") ||
				strings.Contains(label, "gate") ||
				strings.Contains(label, "review") {
				t.Fatalf(
					"jobs.%s step[%d] (%q) sets continue-on-error: true on a review/gate step",
					name, idx, step.Name,
				)
			}
		}
	}
}
