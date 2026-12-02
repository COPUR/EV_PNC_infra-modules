package packaging

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const testHeader = "component,repo,kind,abstractness,depends_on\n"

func writeTestFile(t *testing.T, root, rel, txt string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(txt), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestPackagingCheckSuite(t *testing.T) {
	compPath := filepath.Join("..", "..", "packaging", "components.csv")
	b, err := os.ReadFile(compPath)
	if err != nil {
		t.Fatal(err)
	}
	compText := string(b)

	t.Run("shipped components pass strict", func(t *testing.T) {
		res, err := Analyze(compText)
		if err != nil {
			t.Fatal(err)
		}
		if res.Failed() || len(res.Cycles) != 0 || !strings.Contains(res.Report, "33 components, 19 repos") {
			t.Fatalf("unexpected result failed=%v cycles=%v report=%s", res.Failed(), res.Cycles, res.Report)
		}
	})

	t.Run("cycle fails", func(t *testing.T) {
		res, err := Analyze(testHeader + "a,R1,x,0.5,b\nb,R2,x,0.5,a\n")
		if err != nil || !res.Failed() || len(res.Cycles) != 1 || !strings.Contains(res.Report, "CYCLE: a <-> b") {
			t.Fatalf("unexpected cycle result: %+v err=%v", res, err)
		}
	})

	t.Run("sdp violation fails", func(t *testing.T) {
		csv := testHeader + "p,R1,x,0.5,x\nq,R2,x,0.5,x\nx,R3,x,0.5,y\ny,R4,x,0.5,s1;s2\ns1,R5,x,0.5,\ns2,R6,x,0.5,\n"
		res, err := Analyze(csv)
		if err != nil || !res.Failed() || len(res.SDPViolations) != 1 || res.SDPViolations[0] != [2]string{"x", "y"} {
			t.Fatalf("unexpected sdp result: %+v err=%v", res, err)
		}
	})

	t.Run("zone of pain fails", func(t *testing.T) {
		res, err := Analyze(testHeader + "lib,R1,x,0.0,\napp,R2,x,0.0,lib\n")
		if err != nil || !res.Failed() || res.Metrics["lib"].Dp != 1.0 || !strings.Contains(res.Report, "zone of pain") {
			t.Fatalf("unexpected zone of pain result: %+v err=%v", res, err)
		}
	})

	t.Run("unknown dep and duplicate errors", func(t *testing.T) {
		if _, err := Analyze(testHeader + "a,R1,x,0.5,ghost\n"); err == nil {
			t.Fatal("expected unknown component error")
		}
		if _, err := Analyze(testHeader + "a,R1,x,0.5,\na,R1,x,0.5,\n"); err == nil {
			t.Fatal("expected duplicate component error")
		}
	})

	t.Run("cli exit codes", func(t *testing.T) {
		var out, errB bytes.Buffer
		if rc := RunCheckCLI([]string{compPath, "--strict"}, &out, &errB); rc != 0 {
			t.Fatalf("expected rc=0, got %d: %s", rc, errB.String())
		}
		bad := filepath.Join(t.TempDir(), "bad.csv")
		_ = os.WriteFile(bad, []byte(testHeader+"a,R1,x,0.5,b\nb,R2,x,0.5,a\n"), 0o644)
		if rc := RunCheckCLI([]string{bad}, &out, &errB); rc != 0 {
			t.Fatalf("report-only expected rc=0, got %d", rc)
		}
		if rc := RunCheckCLI([]string{bad, "--strict"}, &out, &errB); rc != 1 {
			t.Fatalf("strict cycle expected rc=1, got %d", rc)
		}
		if rc := RunCheckCLI([]string{filepath.Join(t.TempDir(), "missing.csv")}, &out, &errB); rc != 2 {
			t.Fatalf("missing expected rc=2, got %d", rc)
		}
	})
}

func TestChangeRulesDepsAndClassify(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "packaging", "components.csv"))
	if err != nil {
		t.Fatal(err)
	}
	compText := string(b)

	t.Run("declared dep passes", func(t *testing.T) {
		d := t.TempDir()
		writeTestFile(t, d, "contracts.lock", "repo=https://github.com/COPUR/EV_PNC_hub-contracts\ncommit=abc\n")
		writeTestFile(t, d, "build.gradle", `implementation("com.evpnc:ocpi-model:0.1.0")`)
		findings, _, err := CheckDeps(compText, "EV_PNC_simulator", d)
		if err != nil || len(findings) != 0 {
			t.Fatalf("unexpected findings: %v err=%v", findings, err)
		}
	})

	t.Run("undeclared repo dep caught", func(t *testing.T) {
		d := t.TempDir()
		writeTestFile(t, d, "go.mod", "module x\n\nrequire github.com/COPUR/EV_PNC_pricing v0.1.0\n")
		findings, _, err := CheckDeps(compText, "EV_PNC_telemetry", d)
		if err != nil || len(findings) != 1 || findings[0].Target != "EV_PNC_pricing" || findings[0].Line != 3 {
			t.Fatalf("unexpected findings: %v err=%v", findings, err)
		}
	})

	t.Run("non-metric repo skipped with note", func(t *testing.T) {
		d := t.TempDir()
		writeTestFile(t, d, "go.mod", "require github.com/COPUR/EV_PNC_pricing v0.1.0\n")
		findings, notes, err := CheckDeps(compText, "EV_PNC_docs", d)
		if err != nil || len(findings) != 0 || len(notes) == 0 {
			t.Fatalf("expected skip note, got findings=%v notes=%v err=%v", findings, notes, err)
		}
	})

	t.Run("classify schema bumps & semver", func(t *testing.T) {
		baseJSON := `{"$defs":{"Tariff":{"type":"object","properties":{"id":{"type":"string","maxLength":36}},"required":["id"]},"Status":{"type":"string","enum":["A","B"]}}}`
		var baseObj, addProp map[string]any
		_ = json.Unmarshal([]byte(baseJSON), &baseObj)
		if got := Classify(baseObj, baseObj); got != "none" {
			t.Fatalf("expected none, got %s", got)
		}
		_ = json.Unmarshal([]byte(`{"$defs":{"Tariff":{"type":"object","properties":{"id":{"type":"string","maxLength":255},"x":{"type":"string"}},"required":["id"]},"Status":{"type":"string","enum":["A","B","C"]}}}`), &addProp)
		if got := Classify(baseObj, addProp); got != "minor" {
			t.Fatalf("expected minor, got %s", got)
		}
		var breaking map[string]any
		_ = json.Unmarshal([]byte(`{"$defs":{"Tariff":{"type":"object","properties":{"id":{"type":"integer"}},"required":["id","extra"]}}}`), &breaking)
		if got := Classify(baseObj, breaking); got != "major" {
			t.Fatalf("expected major, got %s", got)
		}
		ok, _ := BumpedEnough("0.1.4", "0.2.0", "minor")
		if !ok {
			t.Fatal("0.1.4 -> 0.2.0 should satisfy minor")
		}
		bad, _ := BumpedEnough("1.4.0", "1.5.0", "major")
		if bad {
			t.Fatal("1.4.0 -> 1.5.0 should not satisfy major")
		}
	})
}

func TestModelRulesGit(t *testing.T) {
	root := t.TempDir()
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", root}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v (%s)", args, err, string(out))
		}
	}
	runGit("init", "-q", "-b", "main")
	runGit("config", "user.email", "t@example.invalid")
	runGit("config", "user.name", "t")
	writeFiles := func(ver, schema, changelog string) {
		writeTestFile(t, root, "schema/ocpi.schema.json", schema)
		writeTestFile(t, root, "generated/java/build.gradle", "version = '"+ver+"'\n")
		writeTestFile(t, root, "generated/go/VERSION", ver+"\n")
		writeTestFile(t, root, "CHANGELOG.md", "# Changelog\n\n"+changelog)
	}
	writeFiles("0.1.0", `{"$defs":{"Status":{"type":"string","enum":["A"]}}}`, "## 0.1.0\n\nFirst cut. ADR-0001.\n")
	runGit("add", "-A")
	runGit("commit", "-q", "-m", "base")
	runGit("checkout", "-q", "-b", "change")

	writeFiles("0.1.0", `{"$defs":{"Status":{"type":"string","enum":["A","B"]}}}`, "## 0.1.0\n\nAdded B.\n")
	runGit("add", "-A")
	runGit("commit", "-q", "-m", "bump missing")
	probs, _, err := CheckModel(root, "main", "HEAD", "")
	if err != nil || len(probs) < 2 {
		t.Fatalf("expected bump + adr problems, got %v err=%v", probs, err)
	}

	writeFiles("0.2.0", `{"$defs":{"Status":{"type":"string","enum":["A","B"]}}}`, "## 0.2.0\n\nAdded B (ADR-0007).\n\n## 0.1.0\n\nFirst.\n")
	runGit("add", "-A")
	runGit("commit", "-q", "--amend", "-m", "bump ok")
	probs, _, err = CheckModel(root, "main", "HEAD", "")
	if err != nil || len(probs) != 0 {
		t.Fatalf("expected 0 problems, got %v err=%v", probs, err)
	}
}
