package springtemplate_test

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/COPUR/EV_PNC_infra-modules/internal/springtemplate"
)

func repoRoot(t *testing.T) string {
	t.Helper()
	return filepath.Clean(filepath.Join("..", ".."))
}

func TestGherkinFeatureExistsAndHasNoBoilerplate(t *testing.T) {
	root := repoRoot(t)
	raw, err := os.ReadFile(filepath.Join(root, "features", "backlog", "plt_3.feature"))
	if err != nil {
		t.Fatalf("missing features/backlog/plt_3.feature: %v", err)
	}
	text := string(raw)
	for _, forbidden := range []string{"is implemented as described", "handles that input"} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("boilerplate Gherkin phrase %q is forbidden", forbidden)
		}
	}
	for _, want := range []string{"@PLT-3", "@UC-PLT-13", "@PLT-FS-06", "@PLT-F15", "x-dlt-reason", "denyAll()", "UNIQUE"} {
		if !strings.Contains(text, want) {
			t.Fatalf("plt_3.feature missing %q", want)
		}
	}
}

func TestGenerateGoldenPathServiceAndVerifyAllContracts(t *testing.T) {
	root := repoRoot(t)
	tplDir := filepath.Join(root, "templates", "spring-service")
	outDir := filepath.Join(t.TempDir(), "ocpi-tariff-worker")

	cfg := springtemplate.Config{
		ServiceName:     "ocpi-tariff-worker",
		PackageName:     "com.evpnc.tariff",
		ConsumerGroup:   "tariff-worker-cg",
		TopicPrefix:     "evpnc.tariff",
		RequiredScope:   "tariff.write",
		TemplateVersion: "1.0.0",
	}

	res, err := springtemplate.Generate(tplDir, outDir, cfg)
	if err != nil {
		t.Fatalf("Generate failed: %v", err)
	}
	if !res.Changed || len(res.FilesWritten) < 12 {
		t.Fatalf("expected changed=true and >=12 files written, got changed=%v files=%d", res.Changed, len(res.FilesWritten))
	}

	if err := springtemplate.VerifyGeneratedService(outDir, cfg); err != nil {
		t.Fatalf("VerifyGeneratedService failed: %v", err)
	}

	// 1. Check Flyway migration for Modulith event_publication and UNIQUE (consumer_name, event_id)
	migPath := filepath.Join(outDir, "src", "main", "resources", "db", "migration", "V1__init_outbox_and_idempotent_consumer.sql")
	migRaw, err := os.ReadFile(migPath)
	if err != nil {
		t.Fatalf("read migration: %v", err)
	}
	mig := string(migRaw)
	for _, want := range []string{
		"CREATE TABLE IF NOT EXISTS event_publication",
		"CREATE TABLE IF NOT EXISTS consumed_event_inbox",
		"UNIQUE (consumer_name, event_id)",
	} {
		if !strings.Contains(mig, want) {
			t.Fatalf("Flyway migration missing %q", want)
		}
	}

	// 2. Check SecurityFilterChain ends in .anyRequest().denyAll()
	secPath := filepath.Join(outDir, "src", "main", "java", "com", "evpnc", "tariff", "security", "SecurityChainConfig.java")
	secRaw, err := os.ReadFile(secPath)
	if err != nil {
		t.Fatalf("read SecurityChainConfig.java: %v", err)
	}
	if !strings.Contains(string(secRaw), ".anyRequest().denyAll()") {
		t.Fatalf("SecurityChainConfig must end in .anyRequest().denyAll()")
	}

	// 3. Check DLT per consumer group with x-dlt-reason header and evpnc.kafka.dlt.published.total alarm
	dltPath := filepath.Join(outDir, "src", "main", "java", "com", "evpnc", "tariff", "messaging", "KafkaRetryAndDltConfig.java")
	dltRaw, err := os.ReadFile(dltPath)
	if err != nil {
		t.Fatalf("read KafkaRetryAndDltConfig.java: %v", err)
	}
	for _, want := range []string{
		`"." + consumerGroup + ".dlt"`,
		"x-dlt-reason",
		"evpnc.kafka.dlt.published.total",
		"DLT_ALARM",
	} {
		if !strings.Contains(string(dltRaw), want) {
			t.Fatalf("KafkaRetryAndDltConfig missing %q", want)
		}
	}

	// 4. Check Three-Way Security Test and Testcontainers Kafka Integration Test
	secTestPath := filepath.Join(outDir, "src", "test", "java", "com", "evpnc", "tariff", "security", "SecurityThreeWayTest.java")
	secTestRaw, err := os.ReadFile(secTestPath)
	if err != nil {
		t.Fatalf("read SecurityThreeWayTest.java: %v", err)
	}
	for _, want := range []string{"isUnauthorized()", "isForbidden()", "isAccepted()"} {
		if !strings.Contains(string(secTestRaw), want) {
			t.Fatalf("SecurityThreeWayTest missing %q", want)
		}
	}

	kafkaTestPath := filepath.Join(outDir, "src", "test", "java", "com", "evpnc", "tariff", "messaging", "KafkaOutboxIdempotencyAndDltIntegrationTest.java")
	kafkaTestRaw, err := os.ReadFile(kafkaTestPath)
	if err != nil {
		t.Fatalf("read KafkaOutboxIdempotencyAndDltIntegrationTest.java: %v", err)
	}
	for _, want := range []string{"@Testcontainers", "KafkaContainer", "EventPublicationRegistry", "x-dlt-reason"} {
		if !strings.Contains(string(kafkaTestRaw), want) {
			t.Fatalf("KafkaOutboxIdempotencyAndDltIntegrationTest missing %q", want)
		}
	}

	// 5. Idempotency: re-running Generate with identical config writes 0 changed files
	res2, err := springtemplate.Generate(tplDir, outDir, cfg)
	if err != nil {
		t.Fatalf("second Generate failed: %v", err)
	}
	if res2.Changed {
		t.Fatalf("expected idempotent second Generate to report Changed=false")
	}
}

func TestGenerateAndVerifyFailClosedOnInvalidInputsOrTamperedContracts(t *testing.T) {
	root := repoRoot(t)
	tplDir := filepath.Join(root, "templates", "spring-service")

	invalidCases := []struct {
		name string
		cfg  springtemplate.Config
	}{
		{"blank service", springtemplate.Config{ServiceName: "", PackageName: "com.evpnc.svc", ConsumerGroup: "cg"}},
		{"uppercase service", springtemplate.Config{ServiceName: "Bad_Service", PackageName: "com.evpnc.svc", ConsumerGroup: "cg"}},
		{"invalid java package", springtemplate.Config{ServiceName: "good-svc", PackageName: "123.bad-pkg", ConsumerGroup: "cg"}},
		{"invalid consumer group", springtemplate.Config{ServiceName: "good-svc", PackageName: "com.evpnc.svc", ConsumerGroup: "bad group!"}},
		{"invalid topic prefix", springtemplate.Config{ServiceName: "good-svc", PackageName: "com.evpnc.svc", ConsumerGroup: "cg", TopicPrefix: "bad/topic"}},
		{"invalid scope", springtemplate.Config{ServiceName: "good-svc", PackageName: "com.evpnc.svc", ConsumerGroup: "cg", RequiredScope: "bad scope"}},
	}

	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			target := filepath.Join(t.TempDir(), "should-not-exist")
			if _, err := springtemplate.Generate(tplDir, target, tc.cfg); err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
			if _, err := os.Stat(target); !os.IsNotExist(err) {
				t.Fatalf("expected no partial output directory written on failure for %s", tc.name)
			}
		})
	}

	// Tampering with generated SecurityChainConfig to drop denyAll() must fail VerifyGeneratedService
	validCfg := springtemplate.Config{
		ServiceName:   "ocpi-tariff-worker",
		PackageName:   "com.evpnc.tariff",
		ConsumerGroup: "tariff-worker-cg",
	}
	outDir := filepath.Join(t.TempDir(), "tampered")
	if _, err := springtemplate.Generate(tplDir, outDir, validCfg); err != nil {
		t.Fatalf("setup Generate failed: %v", err)
	}
	secPath := filepath.Join(outDir, "src", "main", "java", "com", "evpnc", "tariff", "security", "SecurityChainConfig.java")
	raw, _ := os.ReadFile(secPath)
	tampered := strings.ReplaceAll(string(raw), ".anyRequest().denyAll()", ".anyRequest().permitAll()")
	_ = os.WriteFile(secPath, []byte(tampered), 0o644)
	if err := springtemplate.VerifyGeneratedService(outDir, validCfg); err == nil {
		t.Fatalf("expected VerifyGeneratedService to fail when denyAll() is replaced with permitAll()")
	}
}

func TestCLIEntryPointsAndSyncTemplatePRScript(t *testing.T) {
	root := repoRoot(t)
	tplDir := filepath.Join(root, "templates", "spring-service")

	// 1. Exercise CLI generate + verify + bad args
	cliTarget := filepath.Join(t.TempDir(), "cli-svc")
	var outBuf, errBuf bytes.Buffer
	rc := springtemplate.RunCLI([]string{
		"generate",
		"--template-dir", tplDir,
		"--output-dir", cliTarget,
		"--service-name", "ocpi-cdr-worker",
		"--package-name", "com.evpnc.cdrworker",
		"--consumer-group", "cdr-worker-cg",
		"--template-version", "1.0.0",
	}, &outBuf, &errBuf)
	if rc != 0 {
		t.Fatalf("RunCLI generate exited %d: %s", rc, errBuf.String())
	}

	rc = springtemplate.RunCLI([]string{
		"verify",
		"--output-dir", cliTarget,
		"--service-name", "ocpi-cdr-worker",
		"--package-name", "com.evpnc.cdrworker",
		"--consumer-group", "cdr-worker-cg",
	}, &outBuf, &errBuf)
	if rc != 0 {
		t.Fatalf("RunCLI verify exited %d: %s", rc, errBuf.String())
	}

	if rc := springtemplate.RunCLI([]string{"unknown-subcommand"}, &outBuf, &errBuf); rc == 0 {
		t.Fatalf("expected non-zero exit code on unknown subcommand")
	}

	// 2. Set up a local bare git repo seeded with template v1.0.0, then test scripts/sync-spring-template-prs.sh
	//    with a stub `gh` binary to verify PR creation, idempotency, DRY_RUN=1, and fail-closed slug checks.
	work := t.TempDir()
	bareRepo := filepath.Join(work, "COPUR", "EV_PNC_sample-svc.git")
	seedWork := filepath.Join(work, "seed")
	mustRunGit(t, work, "init", "--bare", "--initial-branch=main", bareRepo)
	mustRunGit(t, work, "clone", bareRepo, seedWork)
	mustRunGit(t, seedWork, "config", "user.name", "platform-bot")
	mustRunGit(t, seedWork, "config", "user.email", "platform-bot@users.noreply.github.com")

	_, err := springtemplate.Generate(tplDir, seedWork, springtemplate.Config{
		ServiceName:     "sample-svc",
		PackageName:     "com.evpnc.samplesvc",
		ConsumerGroup:   "sample-svc-cg",
		TemplateVersion: "1.0.0",
	})
	if err != nil {
		t.Fatalf("seed Generate failed: %v", err)
	}
	mustRunGit(t, seedWork, "add", ".")
	mustRunGit(t, seedWork, "commit", "-m", "chore: initial template v1.0.0")
	mustRunGit(t, seedWork, "push", "origin", "main")

	// Create stub gh binary that clones from work/<owner>/<repo>.git and records PR creations
	binDir := filepath.Join(work, "bin")
	_ = os.MkdirAll(binDir, 0o755)
	ghLog := filepath.Join(work, "gh.log")
	ghState := filepath.Join(work, "open_prs.txt")
	stubGh := filepath.Join(binDir, "gh")
	stubScript := `#!/usr/bin/env bash
set -euo pipefail
echo "$*" >> "$GH_STUB_LOG"
if [ "$1" = "auth" ]; then exit 0; fi
if [ "$1" = "repo" ] && [ "$2" = "clone" ]; then
  git clone "$GH_BARE_ROOT/$3.git" "$4" >/dev/null 2>&1
  exit 0
fi
if [ "$1" = "pr" ] && [ "$2" = "list" ]; then
  repo=""; head=""
  shift 2
  while [ "$#" -gt 0 ]; do
    case "$1" in
      -R|--repo) repo="$2"; shift 2;;
      --head) head="$2"; shift 2;;
      *) shift;;
    esac
  done
  if [ -f "$GH_PR_STATE" ] && grep -qx "$repo|$head" "$GH_PR_STATE"; then
    echo "https://github.com/$repo/pull/42"
  fi
  exit 0
fi
if [ "$1" = "pr" ] && [ "$2" = "create" ]; then
  repo=""; head=""
  shift 2
  while [ "$#" -gt 0 ]; do
    case "$1" in
      -R|--repo) repo="$2"; shift 2;;
      --head) head="$2"; shift 2;;
      *) shift;;
    esac
  done
  echo "$repo|$head" >> "$GH_PR_STATE"
  echo "CREATE_PR|$repo|$head" >> "$GH_STUB_LOG"
  echo "https://github.com/$repo/pull/42"
  exit 0
fi
exit 1
`
	if err := os.WriteFile(stubGh, []byte(stubScript), 0o755); err != nil {
		t.Fatalf("write stub gh: %v", err)
	}

	syncScript := filepath.Join(root, "scripts", "sync-spring-template-prs.sh")
	baseEnv := append(os.Environ(),
		"PATH="+binDir+":"+os.Getenv("PATH"),
		"GH_STUB_LOG="+ghLog,
		"GH_PR_STATE="+ghState,
		"GH_BARE_ROOT="+work,
		"TEMPLATE_VERSION=1.1.0",
	)

	// Dry run first: must NOT create a PR or push branch
	cmdDry := exec.Command("bash", syncScript, "COPUR/EV_PNC_sample-svc")
	cmdDry.Env = append(baseEnv, "DRY_RUN=1")
	if out, err := cmdDry.CombinedOutput(); err != nil {
		t.Fatalf("DRY_RUN sync failed: %v\n%s", err, string(out))
	}
	if logRaw, _ := os.ReadFile(ghLog); strings.Contains(string(logRaw), "CREATE_PR|") {
		t.Fatalf("DRY_RUN must not create PRs, got log:\n%s", string(logRaw))
	}

	// Real run: opens PR #42 on branch chore/spring-template-sync-v1.1.0
	cmdRun1 := exec.Command("bash", syncScript, "COPUR/EV_PNC_sample-svc")
	cmdRun1.Env = baseEnv
	out1, err := cmdRun1.CombinedOutput()
	if err != nil {
		t.Fatalf("first sync run failed: %v\n%s", err, string(out1))
	}
	log1, _ := os.ReadFile(ghLog)
	if strings.Count(string(log1), "CREATE_PR|COPUR/EV_PNC_sample-svc|chore/spring-template-sync-v1.1.0") != 1 {
		t.Fatalf("expected exactly 1 PR created, got log:\n%s", string(log1))
	}

	// Second real run with same version: idempotent, must NOT open a second duplicate PR
	cmdRun2 := exec.Command("bash", syncScript, "COPUR/EV_PNC_sample-svc")
	cmdRun2.Env = baseEnv
	out2, err := cmdRun2.CombinedOutput()
	if err != nil {
		t.Fatalf("second idempotent sync run failed: %v\n%s", err, string(out2))
	}
	log2, _ := os.ReadFile(ghLog)
	if strings.Count(string(log2), "CREATE_PR|COPUR/EV_PNC_sample-svc|chore/spring-template-sync-v1.1.0") != 1 {
		t.Fatalf("expected idempotent re-run to keep PR creations at 1, got log:\n%s", string(log2))
	}

	// Negative test: invalid repository slug fails closed
	cmdBad := exec.Command("bash", syncScript, "../bad-slug")
	cmdBad.Env = baseEnv
	if err := cmdBad.Run(); err == nil {
		t.Fatalf("expected sync script to fail closed on invalid repo slug")
	}
}

func mustRunGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
	}
}
