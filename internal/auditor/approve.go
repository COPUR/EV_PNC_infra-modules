package auditor

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const StatusContext = "ci-approver"

var (
	SensitiveDefault = []string{
		".github/CODEOWNERS", "CODEOWNERS",
		".github/dependabot.yml", ".gitleaks.toml", ".auditor-allow", "auditor/*",
		"*.tf", "*.tfvars", "*Dockerfile*",
	}
	okConclusions       = map[string]bool{"success": true, "neutral": true, "skipped": true}
	binarySuffix        = []string{".png", ".jpg", ".jpeg", ".gif", ".ico", ".pdf", ".zip", ".gz", ".woff", ".woff2"}
	testPathRe          = regexp.MustCompile(`(^|/)(tests?|__tests__|spec)(/|$)|(^|/)(test_[^/]*|[^/]*_test\.[^/]+|[^/]*\.(test|spec)\.[^/]+)$`)
	skipTestRe          = regexp.MustCompile(`@pytest\.mark\.(skip|xfail)|@unittest\.skip|\bxit\(|\bxdescribe\(|\bit\.skip\(|\bdescribe\.skip\(|@Disabled|@Ignore\b|\bt\.Skip\(|\bskipTest\(`)
	workflowWeakenAddRe = regexp.MustCompile(`(?:--ignore(?:=|\s)|--no-verify\b|continue-on-error:\s*true\b)`)
	workflowWeakenDelRe = regexp.MustCompile(`(?:--cov-fail-under(?:=|\s)|\bgitleaks\b)`)
	conflictRe          = regexp.MustCompile(`^(?:<{7}|>{7}) `)
	splitSepRe          = regexp.MustCompile(`[\s,]+`)
)

type Policy struct {
	TrustedAuthors []string
	MaxFiles       int
	MaxLines       int
	Sensitive      []string
	HoldLabels     []string
	RequiredChecks []string
}

func DefaultPolicy() Policy {
	sens := make([]string, len(SensitiveDefault))
	copy(sens, SensitiveDefault)
	return Policy{
		TrustedAuthors: []string{"COPUR", "linux-agent-host-pilot[bot]"},
		MaxFiles:       100,
		MaxLines:       3000,
		Sensitive:      sens,
		HoldLabels:     []string{"hold", "do-not-merge", "needs-human"},
	}
}

type PRFile struct {
	Filename  string  `json:"filename"`
	Status    string  `json:"status"`
	Additions int     `json:"additions"`
	Deletions int     `json:"deletions"`
	Patch     *string `json:"patch"`
}

type CheckRun struct {
	ID         int64  `json:"id,omitempty"`
	Name       string `json:"name"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
	DetailsURL string `json:"details_url"`
}

type CommitStatus struct {
	Context string `json:"context"`
	State   string `json:"state"`
}

type Facts struct {
	State             string
	Merged            bool
	Draft             bool
	HeadSHA           string
	BaseRef           string
	DefaultBranch     string
	HeadRepo          string
	BaseRepo          string
	Author            string
	Labels            []string
	Files             []PRFile
	ReviewStates      map[string]string
	Reviews           []ReviewItem
	UnresolvedThreads int
	MergeableState    string
	Checks            []CheckRun
	Statuses          []CommitStatus
}

type Decision struct {
	Verdict string // approve | wait | hold | block
	Reasons []string
}

func IsSensitive(path string, patterns []string) bool {
	for _, p := range patterns {
		if Fnmatch(p, path) {
			return true
		}
	}
	return false
}

func InspectFiles(files []PRFile, policy Policy) (hold, block []string) {
	var sensitive []string
	for _, f := range files {
		if IsSensitive(f.Filename, policy.Sensitive) {
			sensitive = append(sensitive, f.Filename)
		}
	}
	sort.Strings(sensitive)
	if len(sensitive) > 0 {
		limit := len(sensitive)
		if limit > 5 {
			limit = 5
		}
		shownParts := make([]string, limit)
		for i := 0; i < limit; i++ {
			shownParts[i] = "`" + sensitive[i] + "`"
		}
		shown := strings.Join(shownParts, ", ")
		if len(sensitive) > 5 {
			shown += fmt.Sprintf(" and %d more", len(sensitive)-5)
		}
		hold = append(hold, "touches CI, secret-scanning, ownership or infrastructure files: "+shown)
	}

	changed := 0
	var uninspected []string
	for _, f := range files {
		changed += f.Additions + f.Deletions
		if f.Patch == nil && (f.Additions+f.Deletions) > 0 && !hasAnySuffix(strings.ToLower(f.Filename), binarySuffix) {
			uninspected = append(uninspected, f.Filename)
		}
	}
	if len(files) > policy.MaxFiles {
		hold = append(hold, fmt.Sprintf("%d files changed (limit %d)", len(files), policy.MaxFiles))
	}
	if changed > policy.MaxLines {
		hold = append(hold, fmt.Sprintf("%d lines changed (limit %d)", changed, policy.MaxLines))
	}
	if len(uninspected) > 0 {
		hold = append(hold, fmt.Sprintf("%d file(s) too large to inspect, for example `%s`", len(uninspected), uninspected[0]))
	}
	for _, f := range files {
		if f.Status == "removed" && testPathRe.MatchString(f.Filename) {
			hold = append(hold, fmt.Sprintf("removes test file `%s`", f.Filename))
		}
		if f.Patch == nil {
			continue
		}
		isWorkflow := Fnmatch(".github/workflows/*", f.Filename) || Fnmatch(".github/actions/*", f.Filename)
		for _, line := range strings.Split(*f.Patch, "\n") {
			if strings.HasPrefix(line, "-") && !strings.HasPrefix(line, "---") {
				if isWorkflow && workflowWeakenDelRe.MatchString(line[1:]) {
					block = append(block, fmt.Sprintf("weakens or removes a CI gate in `%s`", f.Filename))
					break
				}
				continue
			}
			if !strings.HasPrefix(line, "+") || strings.HasPrefix(line, "+++") {
				continue
			}
			added := line[1:]
			if conflictRe.MatchString(added) {
				block = append(block, fmt.Sprintf("conflict marker left in `%s`", f.Filename))
				break
			}
			if privateKeyRe.MatchString(added) {
				block = append(block, fmt.Sprintf("private key added in `%s`", f.Filename))
				break
			}
			if isWorkflow && workflowWeakenAddRe.MatchString(added) {
				block = append(block, fmt.Sprintf("weakens or bypasses a CI gate in `%s`", f.Filename))
				break
			}
			if testPathRe.MatchString(f.Filename) && skipTestRe.MatchString(added) {
				hold = append(hold, fmt.Sprintf("disables a test in `%s`", f.Filename))
				break
			}
		}
	}
	return hold, block
}

func Decide(facts Facts, policy Policy) Decision {
	if facts.State != "open" || facts.Merged {
		return Decision{Verdict: "hold", Reasons: []string{"pull request is not open"}}
	}
	var block, hold, wait []string
	if facts.Draft {
		hold = append(hold, "pull request is a draft (mark it ready for review so the approver can merge it)")
	}
	if facts.BaseRef != facts.DefaultBranch {
		hold = append(hold, fmt.Sprintf("base is `%s`, not the default branch `%s` (stacked pull request)", facts.BaseRef, facts.DefaultBranch))
	}
	if facts.HeadRepo != facts.BaseRepo {
		hold = append(hold, "pull request comes from a fork")
	}
	if !containsStr(policy.TrustedAuthors, facts.Author) {
		hold = append(hold, fmt.Sprintf("author `%s` is not in the trusted list", facts.Author))
	}
	for _, lbl := range facts.Labels {
		if containsStr(policy.HoldLabels, lbl) {
			hold = append(hold, fmt.Sprintf("label `%s` asks for a human", lbl))
		}
	}
	dHold, dBlock := InspectFiles(facts.Files, policy)
	hold = append(hold, dHold...)
	block = append(block, dBlock...)

	reviewStates := facts.ReviewStates
	if len(reviewStates) == 0 && len(facts.Reviews) > 0 {
		reviewStates = LatestReviewStatesForHead(facts.Reviews, facts.HeadSHA)
	}
	revNames := make([]string, 0, len(reviewStates))
	for k := range reviewStates {
		revNames = append(revNames, k)
	}
	sort.Strings(revNames)
	for _, r := range revNames {
		if reviewStates[r] == "CHANGES_REQUESTED" {
			block = append(block, fmt.Sprintf("changes requested by `%s`", r))
		}
	}
	if facts.UnresolvedThreads > 0 {
		hold = append(hold, fmt.Sprintf("%d unresolved review thread(s)", facts.UnresolvedThreads))
	}
	if facts.MergeableState == "dirty" {
		block = append(block, "merge conflict with the base branch")
	} else if facts.MergeableState == "unknown" {
		wait = append(wait, "GitHub has not computed mergeability yet")
	}

	cWait, cHold, cBlock := evaluateChecks(facts.Checks, facts.Statuses, policy.RequiredChecks)
	wait = append(wait, cWait...)
	hold = append(hold, cHold...)
	block = append(block, cBlock...)
	if len(block) > 0 {
		return Decision{Verdict: "block", Reasons: append(block, hold...)}
	}
	if len(hold) > 0 {
		return Decision{Verdict: "hold", Reasons: hold}
	}
	if len(wait) > 0 {
		return Decision{Verdict: "wait", Reasons: wait}
	}
	return Decision{Verdict: "approve", Reasons: []string{"all gates green, no sensitive paths, within size limits"}}
}

func latestCheckRuns(runs []CheckRun) []CheckRun {
	order := make([]string, 0, len(runs))
	latest := make(map[string]CheckRun, len(runs))
	for _, c := range runs {
		prev, exists := latest[c.Name]
		if !exists {
			order = append(order, c.Name)
			latest[c.Name] = c
			continue
		}
		if (c.ID > 0 && c.ID >= prev.ID) || (c.ID == 0 && prev.ID == 0) {
			latest[c.Name] = c
		}
	}
	out := make([]CheckRun, 0, len(order))
	for _, name := range order {
		out = append(out, latest[name])
	}
	return out
}

func evaluateChecks(checks []CheckRun, statuses []CommitStatus, requiredChecks []string) (wait, hold, block []string) {
	latest := latestCheckRuns(checks)
	req := parseCommaList(strings.Join(requiredChecks, ","))
	if len(req) > 0 {
		checkByName := make(map[string]CheckRun, len(latest))
		for _, c := range latest {
			checkByName[c.Name] = c
		}
		statusByContext := make(map[string]CommitStatus, len(statuses))
		for _, s := range statuses {
			if s.Context == StatusContext {
				continue
			}
			statusByContext[s.Context] = s
		}
		for _, name := range req {
			if c, ok := checkByName[name]; ok {
				if c.Status != "completed" {
					wait = append(wait, fmt.Sprintf("check `%s` is %s", c.Name, c.Status))
				} else if c.Conclusion == "action_required" {
					hold = append(hold, fmt.Sprintf("check `%s` needs approval", c.Name))
				} else if !okConclusions[c.Conclusion] {
					block = append(block, fmt.Sprintf("check `%s` %s", c.Name, c.Conclusion))
				}
				continue
			}
			if s, ok := statusByContext[name]; ok {
				if s.State == "failure" || s.State == "error" {
					block = append(block, fmt.Sprintf("status `%s` %s", s.Context, s.State))
				} else if s.State == "pending" {
					wait = append(wait, fmt.Sprintf("status `%s` is pending", s.Context))
				}
				continue
			}
			wait = append(wait, fmt.Sprintf("required check `%s` has not reported yet", name))
		}
		return wait, hold, block
	}

	for _, c := range latest {
		if c.Status != "completed" {
			wait = append(wait, fmt.Sprintf("check `%s` is %s", c.Name, c.Status))
		} else if c.Conclusion == "action_required" {
			hold = append(hold, fmt.Sprintf("check `%s` needs approval", c.Name))
		} else if !okConclusions[c.Conclusion] {
			block = append(block, fmt.Sprintf("check `%s` %s", c.Name, c.Conclusion))
		}
	}
	for _, s := range statuses {
		if s.Context == StatusContext {
			continue
		}
		if s.State == "failure" || s.State == "error" {
			block = append(block, fmt.Sprintf("status `%s` %s", s.Context, s.State))
		} else if s.State == "pending" {
			wait = append(wait, fmt.Sprintf("status `%s` is pending", s.Context))
		}
	}
	if len(checks) == 0 && len(statuses) == 0 {
		wait = append(wait, "no checks reported on the head commit yet")
	}
	return wait, hold, block
}

func ParseStream(text string) ([]json.RawMessage, error) {
	dec := json.NewDecoder(strings.NewReader(text))
	var out []json.RawMessage
	for {
		var raw json.RawMessage
		err := dec.Decode(&raw)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		out = append(out, raw)
	}
	return out, nil
}

type ReviewItem struct {
	ID   int64 `json:"id,omitempty"`
	User struct {
		Login string `json:"login"`
	} `json:"user"`
	State       string `json:"state"`
	CommitID    string `json:"commit_id,omitempty"`
	SubmittedAt string `json:"submitted_at"`
}

func LatestReviewStates(reviews []ReviewItem) map[string]string {
	return LatestReviewStatesForHead(reviews, "")
}

// LatestReviewStatesForHead computes the latest effective review state per
// reviewer for headSHA. Automation ([bot]) reviews explicitly tied to an older
// commit_id are ignored so stale bot CHANGES_REQUESTED reviews do not block a
// newer head commit, while human CHANGES_REQUESTED reviews remain sticky until
// that reviewer approves or their review is dismissed.
func LatestReviewStatesForHead(reviews []ReviewItem, headSHA string) map[string]string {
	sorted := append([]ReviewItem(nil), reviews...)
	sort.SliceStable(sorted, func(i, j int) bool {
		if sorted[i].SubmittedAt != sorted[j].SubmittedAt {
			return sorted[i].SubmittedAt < sorted[j].SubmittedAt
		}
		return sorted[i].ID < sorted[j].ID
	})
	states := map[string]string{}
	for _, r := range sorted {
		user := r.User.Login
		if user == "" {
			user = "?"
		}
		if strings.HasSuffix(user, "[bot]") && headSHA != "" && r.CommitID != "" && r.CommitID != headSHA {
			continue
		}
		switch r.State {
		case "COMMENTED":
			// Follow-up comments on the same commit must not clear CHANGES_REQUESTED or APPROVED.
			continue
		case "DISMISSED":
			delete(states, user)
		case "APPROVED", "CHANGES_REQUESTED":
			states[user] = r.State
		}
	}
	return states
}

type CmdRunner func(args ...string) (int, string, string)

func defaultRunner(args ...string) (int, string, string) {
	cmd := exec.Command("gh", args...)
	var out, errBuf bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errBuf
	err := cmd.Run()
	rc := 0
	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			rc = exitErr.ExitCode()
		} else {
			rc = 1
		}
	}
	return rc, out.String(), errBuf.String()
}

func MergePR(repo string, pr int, sha, method string, attempts int, delay time.Duration, run CmdRunner, sleep func(time.Duration)) (bool, string) {
	if run == nil {
		run = defaultRunner
	}
	if sleep == nil {
		sleep = time.Sleep
	}
	last := ""
	for attempt := 0; attempt < attempts; attempt++ {
		rc, stdout, stderr := run("api", "-X", "PUT", fmt.Sprintf("repos/%s/pulls/%d/merge", repo, pr), "-f", "sha="+sha, "-f", "merge_method="+method)
		if rc == 0 {
			var res struct {
				SHA string `json:"sha"`
			}
			_ = json.Unmarshal([]byte(stdout), &res)
			return true, res.SHA
		}
		combined := strings.TrimSpace(stdout + stderr)
		last = strings.TrimSpace(stdout)
		if last == "" {
			last = strings.TrimSpace(stderr)
		}
		if len(last) > 300 {
			last = last[:300]
		}
		if !strings.Contains(combined, "405") || attempt == attempts-1 {
			break
		}
		sleep(delay)
	}
	return false, last
}

func ghMustWith(run CmdRunner, args ...string) (string, error) {
	if run == nil {
		run = defaultRunner
	}
	rc, out, errText := run(args...)
	if rc != 0 {
		return "", fmt.Errorf("gh %v failed (%d): %s", args, rc, strings.TrimSpace(errText))
	}
	return out, nil
}

func gatherWith(repo string, pr int, runID string, run CmdRunner) (Facts, error) {
	owner, name, _ := strings.Cut(repo, "/")
	prRaw, err := ghMustWith(run, "api", fmt.Sprintf("repos/%s/pulls/%d", repo, pr))
	if err != nil {
		return Facts{}, err
	}
	var p struct {
		State  string `json:"state"`
		Merged bool   `json:"merged"`
		Draft  bool   `json:"draft"`
		Head   struct {
			SHA  string `json:"sha"`
			Repo *struct {
				FullName string `json:"full_name"`
			} `json:"repo"`
		} `json:"head"`
		Base struct {
			Ref  string `json:"ref"`
			Repo struct {
				FullName string `json:"full_name"`
			} `json:"repo"`
		} `json:"base"`
		User struct {
			Login string `json:"login"`
		} `json:"user"`
		Labels []struct {
			Name string `json:"name"`
		} `json:"labels"`
		MergeableState string `json:"mergeable_state"`
	}
	if err := json.Unmarshal([]byte(prRaw), &p); err != nil {
		return Facts{}, err
	}
	repoRaw, err := ghMustWith(run, "api", "repos/"+repo)
	if err != nil {
		return Facts{}, err
	}
	var rm struct {
		DefaultBranch string `json:"default_branch"`
	}
	if err := json.Unmarshal([]byte(repoRaw), &rm); err != nil {
		return Facts{}, err
	}
	filesText, err := ghMustWith(run, "api", "--paginate", fmt.Sprintf("repos/%s/pulls/%d/files?per_page=100", repo, pr), "--jq", ".[] | {filename,status,additions,deletions,patch}")
	if err != nil {
		return Facts{}, err
	}
	filesStream, _ := ParseStream(filesText)
	var files []PRFile
	for _, r := range filesStream {
		var f PRFile
		if json.Unmarshal(r, &f) == nil {
			files = append(files, f)
		}
	}
	reviewsText, err := ghMustWith(run, "api", "--paginate", fmt.Sprintf("repos/%s/pulls/%d/reviews?per_page=100", repo, pr), "--jq", ".[] | {id,user:{login:.user.login},state,commit_id,submitted_at}")
	if err != nil {
		return Facts{}, err
	}
	revStream, _ := ParseStream(reviewsText)
	var reviews []ReviewItem
	for _, r := range revStream {
		var it ReviewItem
		if json.Unmarshal(r, &it) == nil {
			reviews = append(reviews, it)
		}
	}
	runsText, err := ghMustWith(run, "api", "--paginate", fmt.Sprintf("repos/%s/commits/%s/check-runs?per_page=100", repo, p.Head.SHA), "--jq", ".check_runs[] | {id,name,status,conclusion,details_url}")
	if err != nil {
		return Facts{}, err
	}
	runsStream, _ := ParseStream(runsText)
	own := ""
	if runID != "" {
		own = "/actions/runs/" + runID + "/"
	}
	var checks []CheckRun
	for _, r := range runsStream {
		var c CheckRun
		if json.Unmarshal(r, &c) == nil {
			if own != "" && strings.Contains(c.DetailsURL, own) && c.Status != "completed" {
				continue
			}
			checks = append(checks, c)
		}
	}
	statusRaw, err := ghMustWith(run, "api", fmt.Sprintf("repos/%s/commits/%s/status", repo, p.Head.SHA))
	if err != nil {
		return Facts{}, err
	}
	var stWrap struct {
		Statuses []CommitStatus `json:"statuses"`
	}
	_ = json.Unmarshal([]byte(statusRaw), &stWrap)

	query := "query($o:String!,$r:String!,$n:Int!){repository(owner:$o,name:$r){pullRequest(number:$n){reviewThreads(first:100){nodes{isResolved isOutdated}}}}}"
	gqlRaw, err := ghMustWith(run, "api", "graphql", "-f", "query="+query, "-f", "o="+owner, "-f", "r="+name, "-F", "n="+strconv.Itoa(pr))
	if err != nil {
		return Facts{}, err
	}
	var gql struct {
		Data struct {
			Repository struct {
				PullRequest struct {
					ReviewThreads struct {
						Nodes []struct {
							IsResolved bool `json:"isResolved"`
							IsOutdated bool `json:"isOutdated"`
						} `json:"nodes"`
					} `json:"reviewThreads"`
				} `json:"pullRequest"`
			} `json:"repository"`
		} `json:"data"`
	}
	_ = json.Unmarshal([]byte(gqlRaw), &gql)
	unresolved := 0
	for _, n := range gql.Data.Repository.PullRequest.ReviewThreads.Nodes {
		if !n.IsResolved && !n.IsOutdated {
			unresolved++
		}
	}
	headRepo := ""
	if p.Head.Repo != nil {
		headRepo = p.Head.Repo.FullName
	}
	labels := make([]string, len(p.Labels))
	for i, l := range p.Labels {
		labels[i] = l.Name
	}
	mState := p.MergeableState
	if mState == "" {
		mState = "unknown"
	}
	return Facts{
		State: p.State, Merged: p.Merged, Draft: p.Draft, HeadSHA: p.Head.SHA,
		BaseRef: p.Base.Ref, DefaultBranch: rm.DefaultBranch, HeadRepo: headRepo,
		BaseRepo: p.Base.Repo.FullName, Author: p.User.Login, Labels: labels,
		Files: files, ReviewStates: LatestReviewStatesForHead(reviews, p.Head.SHA), Reviews: reviews, UnresolvedThreads: unresolved,
		MergeableState: mState, Checks: checks, Statuses: stWrap.Statuses,
	}, nil
}

func setStatusWith(repo, sha, state, desc, targetURL string, stdout io.Writer, run CmdRunner) {
	if len(desc) > 140 {
		desc = desc[:140]
	}
	args := []string{"api", "-X", "POST", fmt.Sprintf("repos/%s/statuses/%s", repo, sha),
		"-f", "state=" + state, "-f", "context=" + StatusContext, "-f", "description=" + desc}
	if targetURL != "" {
		args = append(args, "-f", "target_url="+targetURL)
	}
	if _, err := ghMustWith(run, args...); err != nil {
		fmt.Fprintf(stdout, "::warning::could not set the %s status: %v\n", StatusContext, err)
	}
}

func splitList(raw string) []string {
	var out []string
	for _, s := range splitSepRe.Split(raw, -1) {
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

func parseCommaList(raw string) []string {
	var out []string
	seen := make(map[string]bool)
	for _, part := range strings.Split(raw, ",") {
		trimmed := strings.TrimSpace(part)
		if trimmed == "" || seen[trimmed] {
			continue
		}
		seen[trimmed] = true
		out = append(out, trimmed)
	}
	return out
}

func RunApproveCLI(argv []string, stdout, stderr io.Writer) int {
	return runApproveCLIWith(argv, stdout, stderr, defaultRunner, time.Sleep)
}

func runApproveCLIWith(argv []string, stdout, stderr io.Writer, run CmdRunner, sleep func(time.Duration)) int {
	if run == nil {
		run = defaultRunner
	}
	if sleep == nil {
		sleep = time.Sleep
	}
	fs := flag.NewFlagSet("pnc-approver", flag.ContinueOnError)
	fs.SetOutput(stderr)
	repo := fs.String("repo", "", "owner/repo")
	pr := fs.Int("pr", 0, "PR number")
	sha := fs.String("sha", "", "head commit SHA")
	runID := fs.String("run-id", "", "actions run id")
	mergeFlag := fs.String("merge", "true", "merge on approve")
	mergeMethod := fs.String("merge-method", "squash", "merge|squash|rebase")
	waitMin := fs.Float64("wait-minutes", 15, "wait timeout minutes")
	trusted := fs.String("trusted-authors", "COPUR", "trusted authors")
	maxFiles := fs.Int("max-files", 100, "max files")
	maxLines := fs.Int("max-lines", 3000, "max lines")
	extraSens := fs.String("extra-sensitive", "", "extra sensitive path globs")
	reqChecks := fs.String("required-checks", "", "comma-separated required checks")
	targetURL := fs.String("target-url", "", "status target URL")
	if err := fs.Parse(argv); err != nil {
		return 2
	}
	if *repo == "" || *pr == 0 || *sha == "" {
		fmt.Fprintln(stderr, "pnc-approver: --repo, --pr, and --sha are required")
		return 2
	}

	pol := Policy{
		TrustedAuthors: splitList(*trusted),
		MaxFiles:       *maxFiles,
		MaxLines:       *maxLines,
		Sensitive:      append(append([]string(nil), SensitiveDefault...), splitList(*extraSens)...),
		HoldLabels:     []string{"hold", "do-not-merge", "needs-human"},
		RequiredChecks: parseCommaList(*reqChecks),
	}
	wMin := *waitMin
	if wMin > 20 {
		wMin = 20
	}
	deadline := time.Now().Add(time.Duration(wMin * float64(time.Minute)))
	setStatusWith(*repo, *sha, "pending", "evaluating", *targetURL, stdout, run)

	var dec Decision
	for {
		facts, err := gatherWith(*repo, *pr, *runID, run)
		if err != nil {
			fmt.Fprintf(stderr, "pnc-approver: %v\n", err)
			return 1
		}
		if facts.HeadSHA != *sha {
			dec = Decision{Verdict: "hold", Reasons: []string{"head commit moved; a newer run will decide"}}
			break
		}
		dec = Decide(facts, pol)
		if dec.Verdict != "wait" || !time.Now().Before(deadline) {
			break
		}
		fmt.Fprintln(stdout, "waiting: "+strings.Join(dec.Reasons, "; "))
		sleep(30 * time.Second)
	}
	if dec.Verdict == "wait" {
		dec = Decision{Verdict: "hold", Reasons: []string{"timed out waiting: " + strings.Join(dec.Reasons, "; ")}}
	}

	merged, note := "", ""
	switch dec.Verdict {
	case "approve":
		setStatusWith(*repo, *sha, "success", "approved by ci-approver", *targetURL, stdout, run)
		if *mergeFlag == "true" {
			ok, info := MergePR(*repo, *pr, *sha, *mergeMethod, 5, 6*time.Second, run, sleep)
			if ok {
				merged = info
			} else {
				dec = Decision{Verdict: "hold", Reasons: []string{"approved, but GitHub refused the merge: " + info}}
				setStatusWith(*repo, *sha, "pending", "approved, merge refused", *targetURL, stdout, run)
			}
		} else {
			note = "Merging is switched off for this repository (`merge: false`)."
		}
	case "block":
		setStatusWith(*repo, *sha, "failure", dec.Reasons[0], *targetURL, stdout, run)
	default:
		setStatusWith(*repo, *sha, "pending", "held: "+dec.Reasons[0], *targetURL, stdout, run)
	}
	for _, r := range dec.Reasons {
		lvl := "notice"
		if dec.Verdict == "block" {
			lvl = "error"
		}
		fmt.Fprintf(stdout, "::%s title=ci-approver %s::%s\n", lvl, dec.Verdict, r)
	}
	lines := []string{fmt.Sprintf("### ci-approver: %s", strings.ToUpper(dec.Verdict)), ""}
	for _, r := range dec.Reasons {
		lines = append(lines, "- "+r)
	}
	if merged != "" {
		lines = append(lines, "", fmt.Sprintf("Merged as `%s`.", merged))
	}
	if note != "" {
		lines = append(lines, "", note)
	}
	text := strings.Join(lines, "\n") + "\n"
	if p := os.Getenv("GITHUB_STEP_SUMMARY"); p != "" {
		if fh, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644); err == nil {
			_, _ = fh.WriteString(text)
			_ = fh.Close()
		}
	}
	fmt.Fprint(stdout, text)
	if dec.Verdict == "block" {
		return 1
	}
	return 0
}
