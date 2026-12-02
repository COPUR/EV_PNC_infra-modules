package packaging

import (
	"encoding/csv"
	"fmt"
	"io"
	"math"
	"os"
	"sort"
	"strconv"
	"strings"
)

type ComponentsError string

func (e ComponentsError) Error() string { return string(e) }

type Component struct {
	Name         string
	Repo         string
	Kind         string
	Abstractness float64
	DependsOn    []string
}

type Metrics struct {
	Ca int
	Ce int
	I  float64
	A  float64
	Dp float64
}

type Result struct {
	Cycles        [][]string
	SDPViolations [][2]string
	Metrics       map[string]Metrics
	Report        string
}

func (r Result) Failed() bool {
	if len(r.Cycles) > 0 || len(r.SDPViolations) > 0 {
		return true
	}
	for _, m := range r.Metrics {
		if m.Dp > 0.5 {
			return true
		}
	}
	return false
}

func ReadComponents(text string) (map[string]Component, []string, error) {
	rd := csv.NewReader(strings.NewReader(text))
	rows, err := rd.ReadAll()
	if err != nil {
		return nil, nil, ComponentsError(err.Error())
	}
	if len(rows) < 1 {
		return nil, nil, ComponentsError("empty components CSV")
	}
	hdr := map[string]int{}
	for i, col := range rows[0] {
		hdr[strings.TrimSpace(col)] = i
	}
	for _, req := range []string{"component", "repo", "kind", "abstractness", "depends_on"} {
		if _, ok := hdr[req]; !ok {
			return nil, nil, ComponentsError("missing column " + req)
		}
	}
	comp := make(map[string]Component, len(rows)-1)
	order := make([]string, 0, len(rows)-1)
	for _, row := range rows[1:] {
		name := strings.TrimSpace(row[hdr["component"]])
		if _, dup := comp[name]; dup {
			return nil, nil, ComponentsError("duplicate component names")
		}
		a, err := strconv.ParseFloat(strings.TrimSpace(row[hdr["abstractness"]]), 64)
		if err != nil {
			return nil, nil, ComponentsError(fmt.Sprintf("%s: invalid abstractness: %v", name, err))
		}
		rawDeps := strings.TrimSpace(row[hdr["depends_on"]])
		var deps []string
		for _, d := range strings.Split(rawDeps, ";") {
			if d = strings.TrimSpace(d); d != "" {
				deps = append(deps, d)
			}
		}
		comp[name] = Component{
			Name:         name,
			Repo:         strings.TrimSpace(row[hdr["repo"]]),
			Kind:         strings.TrimSpace(row[hdr["kind"]]),
			Abstractness: a,
			DependsOn:    deps,
		}
		order = append(order, name)
	}
	return comp, order, nil
}

func Dependencies(comp map[string]Component, order []string) (map[string][]string, error) {
	deps := make(map[string][]string, len(comp))
	missingSet := map[string]bool{}
	for _, c := range order {
		deps[c] = comp[c].DependsOn
		for _, d := range comp[c].DependsOn {
			if _, ok := comp[d]; !ok {
				missingSet[d] = true
			}
		}
	}
	if len(missingSet) > 0 {
		var missing []string
		for k := range missingSet {
			missing = append(missing, k)
		}
		sort.Strings(missing)
		return nil, ComponentsError(fmt.Sprintf("unknown components: %v", missing))
	}
	return deps, nil
}

func findCycles(order []string, deps map[string][]string) [][]string {
	index := map[string]int{}
	low := map[string]int{}
	on := map[string]bool{}
	var stack []string
	var sccs [][]string
	counter := 0

	var strong func(string)
	strong = func(v string) {
		index[v] = counter
		low[v] = counter
		counter++
		stack = append(stack, v)
		on[v] = true
		for _, w := range deps[v] {
			if _, seen := index[w]; !seen {
				strong(w)
				if low[w] < low[v] {
					low[v] = low[w]
				}
			} else if on[w] && index[w] < low[v] {
				low[v] = index[w]
			}
		}
		if low[v] == index[v] {
			var scc []string
			for {
				w := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				on[w] = false
				scc = append(scc, w)
				if w == v {
					break
				}
			}
			if len(scc) > 1 {
				sort.Strings(scc)
				sccs = append(sccs, scc)
			}
		}
	}
	for _, v := range order {
		if _, seen := index[v]; !seen {
			strong(v)
		}
	}
	return sccs
}

func Analyze(text string) (Result, error) {
	comp, order, err := ReadComponents(text)
	if err != nil {
		return Result{}, err
	}
	deps, err := Dependencies(comp, order)
	if err != nil {
		return Result{}, err
	}
	res := Result{
		Cycles:  findCycles(order, deps),
		Metrics: make(map[string]Metrics, len(comp)),
	}
	ca := map[string]int{}
	for _, ds := range deps {
		for _, d := range ds {
			ca[d]++
		}
	}
	for _, c := range order {
		ce := len(deps[c])
		aIn := ca[c]
		instab := 0.0
		if aIn+ce > 0 {
			instab = float64(ce) / float64(aIn+ce)
		}
		a := comp[c].Abstractness
		res.Metrics[c] = Metrics{Ca: aIn, Ce: ce, I: instab, A: a, Dp: math.Abs(a + instab - 1)}
	}
	for _, c := range order {
		for _, d := range deps[c] {
			if res.Metrics[d].I > res.Metrics[c].I+1e-9 {
				res.SDPViolations = append(res.SDPViolations, [2]string{c, d})
			}
		}
	}

	repos := map[string][]string{}
	for _, c := range order {
		r := comp[c].Repo
		repos[r] = append(repos[r], c)
	}
	var out []string
	out = append(out, fmt.Sprintf("%d components, %d repos", len(comp), len(repos)), "")
	if len(res.Cycles) == 0 {
		out = append(out, "ADP (cycles): none")
	} else {
		out = append(out, "ADP (cycles): ")
		for _, s := range res.Cycles {
			out = append(out, "  CYCLE: "+strings.Join(s, " <-> "))
		}
	}
	out = append(out, "", fmt.Sprintf("%-24s%3s%4s%6s%6s%6s  flag", "component", "Ca", "Ce", "I", "A", "Dp"))

	sortedComps := append([]string(nil), order...)
	sort.SliceStable(sortedComps, func(i, j int) bool {
		return res.Metrics[sortedComps[i]].I < res.Metrics[sortedComps[j]].I
	})
	for _, c := range sortedComps {
		m := res.Metrics[c]
		flag := ""
		if m.Dp > 0.5 && m.A < 0.5 && m.I < 0.5 {
			flag = "zone of pain"
		} else if m.Dp > 0.5 && m.A >= 0.5 && m.I >= 0.5 {
			flag = "zone of uselessness"
		} else if m.Dp > 0.3 {
			flag = "review"
		}
		out = append(out, fmt.Sprintf("%-24s%3d%4d%6.2f%6.2f%6.2f  %s", c, m.Ca, m.Ce, m.I, m.A, m.Dp, flag))
	}
	out = append(out, "", "SDP violations (a component depends on a less stable one, I(dep) > I(self)):")
	if len(res.SDPViolations) == 0 {
		out = append(out, "  none")
	} else {
		for _, pair := range res.SDPViolations {
			c, d := pair[0], pair[1]
			out = append(out, fmt.Sprintf("  %s (I=%.2f) -> %s (I=%.2f)", c, res.Metrics[c].I, d, res.Metrics[d].I))
		}
	}
	out = append(out, "", "Repo roll-up (mean over components; I of a repo from its cross-repo edges):", fmt.Sprintf("%-34s%6s%4s%4s%6s", "repo", "comps", "Ca", "Ce", "I"))
	repoNames := make([]string, 0, len(repos))
	for r := range repos {
		repoNames = append(repoNames, r)
	}
	sort.Strings(repoNames)
	for _, repo := range repoNames {
		cs := repos[repo]
		ceSet := map[string]bool{}
		caSet := map[string]bool{}
		for _, c := range cs {
			for _, d := range deps[c] {
				if comp[d].Repo != repo {
					ceSet[d] = true
				}
			}
			for _, c2 := range order {
				if comp[c2].Repo != repo {
					for _, d := range deps[c2] {
						if d == c {
							caSet[c2] = true
							break
						}
					}
				}
			}
		}
		inst := 0.0
		if len(ceSet)+len(caSet) > 0 {
			inst = float64(len(ceSet)) / float64(len(ceSet)+len(caSet))
		}
		out = append(out, fmt.Sprintf("%-34s%6d%4d%4d%6.2f", repo, len(cs), len(caSet), len(ceSet), inst))
	}
	res.Report = strings.Join(out, "\n") + "\n"
	return res, nil
}

func RunCheckCLI(argv []string, stdout, stderr io.Writer) int {
	strict := false
	var args []string
	for _, a := range argv {
		if a == "--strict" {
			strict = true
		} else if !strings.HasPrefix(a, "--") {
			args = append(args, a)
		}
	}
	if len(args) != 1 {
		fmt.Fprintln(stderr, "usage: pnc-packaging check <components.csv> [--strict]")
		return 2
	}
	b, err := os.ReadFile(args[0])
	if err != nil {
		fmt.Fprintf(stderr, "packaging check: %v\n", err)
		return 2
	}
	res, err := Analyze(string(b))
	if err != nil {
		fmt.Fprintf(stderr, "packaging check: %v\n", err)
		return 2
	}
	fmt.Fprint(stdout, res.Report)
	if strict && res.Failed() {
		fmt.Fprintln(stderr, "packaging check failed: cycle, SDP violation or D' > 0.5")
		return 1
	}
	return 0
}
