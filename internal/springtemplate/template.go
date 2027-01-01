package springtemplate

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

const MetadataFileName = ".spring-template.json"

var (
	serviceNameRe     = regexp.MustCompile(`^[a-z][a-z0-9-]{1,62}$`)
	packageNameRe     = regexp.MustCompile(`^[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)+$`)
	consumerGroupRe   = regexp.MustCompile(`^[a-zA-Z0-9._-]{2,128}$`)
	topicPrefixRe     = regexp.MustCompile(`^[a-zA-Z0-9._-]{2,128}$`)
	requiredScopeRe   = regexp.MustCompile(`^[a-zA-Z0-9._:-]{2,64}$`)
	templateVersionRe = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(-[a-zA-Z0-9.]+)?$`)
	unreplacedTokenRe = regexp.MustCompile(`\{\{[A-Z0-9_]+\}\}|__PACKAGE_PATH__`)
)

type Config struct {
	ServiceName     string `json:"service_name"`
	PackageName     string `json:"package_name"`
	ConsumerGroup   string `json:"consumer_group"`
	TopicPrefix     string `json:"topic_prefix"`
	RequiredScope   string `json:"required_scope"`
	TemplateVersion string `json:"template_version"`
}

type GenerateResult struct {
	FilesWritten []string
	Changed      bool
}

func (c Config) WithDefaults() Config {
	out := c
	out.ServiceName = strings.TrimSpace(out.ServiceName)
	out.PackageName = strings.TrimSpace(out.PackageName)
	out.ConsumerGroup = strings.TrimSpace(out.ConsumerGroup)
	out.TopicPrefix = strings.TrimSpace(out.TopicPrefix)
	out.RequiredScope = strings.TrimSpace(out.RequiredScope)
	out.TemplateVersion = strings.TrimSpace(out.TemplateVersion)

	if out.TopicPrefix == "" && out.ServiceName != "" {
		out.TopicPrefix = "evpnc." + strings.ReplaceAll(out.ServiceName, "-", ".")
	}
	if out.RequiredScope == "" && out.ServiceName != "" {
		out.RequiredScope = out.ServiceName + ".write"
	}
	if out.TemplateVersion == "" {
		out.TemplateVersion = "1.0.0"
	}
	return out
}

func (c Config) Validate() error {
	if !serviceNameRe.MatchString(c.ServiceName) {
		return fmt.Errorf("invalid service_name %q: must match %s", c.ServiceName, serviceNameRe.String())
	}
	if !packageNameRe.MatchString(c.PackageName) {
		return fmt.Errorf("invalid package_name %q: must be a valid lowercase Java package", c.PackageName)
	}
	if !consumerGroupRe.MatchString(c.ConsumerGroup) {
		return fmt.Errorf("invalid consumer_group %q: must match %s", c.ConsumerGroup, consumerGroupRe.String())
	}
	if !topicPrefixRe.MatchString(c.TopicPrefix) {
		return fmt.Errorf("invalid topic_prefix %q: must match %s", c.TopicPrefix, topicPrefixRe.String())
	}
	if !requiredScopeRe.MatchString(c.RequiredScope) {
		return fmt.Errorf("invalid required_scope %q: must match %s", c.RequiredScope, requiredScopeRe.String())
	}
	if !templateVersionRe.MatchString(c.TemplateVersion) {
		return fmt.Errorf("invalid template_version %q: must be semver X.Y.Z", c.TemplateVersion)
	}
	return nil
}

func (c Config) PackagePath() string {
	return strings.ReplaceAll(c.PackageName, ".", "/")
}

type renderedFile struct {
	relPath string
	content []byte
}

func resolveSkeletonDir(templateDir string) (string, error) {
	if strings.TrimSpace(templateDir) == "" {
		return "", errors.New("templateDir must not be blank")
	}
	cand := filepath.Join(templateDir, "skeleton")
	if st, err := os.Stat(cand); err == nil && st.IsDir() {
		return cand, nil
	}
	if st, err := os.Stat(templateDir); err == nil && st.IsDir() {
		return templateDir, nil
	}
	return "", fmt.Errorf("template directory %q does not exist", templateDir)
}

func Generate(templateDir, outputDir string, rawCfg Config) (GenerateResult, error) {
	cfg := rawCfg.WithDefaults()
	if err := cfg.Validate(); err != nil {
		return GenerateResult{}, err
	}
	if strings.TrimSpace(outputDir) == "" {
		return GenerateResult{}, errors.New("outputDir must not be blank")
	}
	skeletonDir, err := resolveSkeletonDir(templateDir)
	if err != nil {
		return GenerateResult{}, err
	}

	dbName := strings.ReplaceAll(cfg.ServiceName, "-", "_")
	replacer := strings.NewReplacer(
		"{{SERVICE_NAME}}", cfg.ServiceName,
		"{{SERVICE_DB_NAME}}", dbName,
		"{{PACKAGE_NAME}}", cfg.PackageName,
		"{{PACKAGE_PATH}}", cfg.PackagePath(),
		"{{CONSUMER_GROUP}}", cfg.ConsumerGroup,
		"{{TOPIC_PREFIX}}", cfg.TopicPrefix,
		"{{REQUIRED_SCOPE}}", cfg.RequiredScope,
		"{{TEMPLATE_VERSION}}", cfg.TemplateVersion,
	)

	var planned []renderedFile
	err = filepath.WalkDir(skeletonDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(skeletonDir, path)
		if err != nil {
			return err
		}
		relSlash := filepath.ToSlash(rel)
		targetRel := strings.ReplaceAll(relSlash, "__PACKAGE_PATH__", cfg.PackagePath())
		targetRel = strings.TrimSuffix(targetRel, ".tmpl")

		rawBytes, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rendered := replacer.Replace(string(rawBytes))
		if m := unreplacedTokenRe.FindString(rendered); m != "" {
			return fmt.Errorf("unreplaced template token %q in %s", m, relSlash)
		}
		if m := unreplacedTokenRe.FindString(targetRel); m != "" {
			return fmt.Errorf("unreplaced path token %q in %s", m, targetRel)
		}
		planned = append(planned, renderedFile{
			relPath: targetRel,
			content: []byte(rendered),
		})
		return nil
	})
	if err != nil {
		return GenerateResult{}, err
	}
	if len(planned) == 0 {
		return GenerateResult{}, fmt.Errorf("no template files found under %s", skeletonDir)
	}

	sort.Slice(planned, func(i, j int) bool {
		return planned[i].relPath < planned[j].relPath
	})

	var written []string
	changed := false
	for _, item := range planned {
		dest := filepath.Join(outputDir, filepath.FromSlash(item.relPath))
		existing, readErr := os.ReadFile(dest)
		if readErr == nil && bytes.Equal(existing, item.content) {
			written = append(written, item.relPath)
			continue
		}
		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			return GenerateResult{}, err
		}
		if err := os.WriteFile(dest, item.content, 0o644); err != nil {
			return GenerateResult{}, err
		}
		written = append(written, item.relPath)
		changed = true
	}

	return GenerateResult{
		FilesWritten: written,
		Changed:      changed,
	}, nil
}

func LoadMetadata(repoDir string) (Config, error) {
	raw, err := os.ReadFile(filepath.Join(repoDir, MetadataFileName))
	if err != nil {
		return Config{}, fmt.Errorf("read %s: %w", MetadataFileName, err)
	}
	var cfg Config
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return Config{}, fmt.Errorf("parse %s: %w", MetadataFileName, err)
	}
	cfg = cfg.WithDefaults()
	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func SyncExistingRepo(templateDir, repoDir, newVersion string) (GenerateResult, Config, error) {
	cfg, err := LoadMetadata(repoDir)
	if err != nil {
		return GenerateResult{}, Config{}, err
	}
	if strings.TrimSpace(newVersion) != "" {
		cfg.TemplateVersion = strings.TrimSpace(newVersion)
	}
	res, err := Generate(templateDir, repoDir, cfg)
	if err != nil {
		return GenerateResult{}, Config{}, err
	}
	if err := VerifyGeneratedService(repoDir, cfg); err != nil {
		return GenerateResult{}, Config{}, err
	}
	return res, cfg, nil
}

func VerifyGeneratedService(outputDir string, rawCfg Config) error {
	cfg := rawCfg.WithDefaults()
	if err := cfg.Validate(); err != nil {
		return err
	}

	// 1. Ensure zero unreplaced tokens across all files in outputDir
	err := filepath.WalkDir(outputDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if d.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		if m := unreplacedTokenRe.FindString(path); m != "" {
			return fmt.Errorf("unreplaced path token %q in %s", m, path)
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if m := unreplacedTokenRe.FindString(string(raw)); m != "" {
			return fmt.Errorf("unreplaced token %q in %s", m, path)
		}
		return nil
	})
	if err != nil {
		return err
	}

	pkgDir := filepath.FromSlash(cfg.PackagePath())
	checks := []struct {
		relPath   string
		mustHave  []string
		forbidAny []string
	}{
		{
			relPath: "src/main/resources/db/migration/V1__init_outbox_and_idempotent_consumer.sql",
			mustHave: []string{
				"CREATE TABLE IF NOT EXISTS event_publication",
				"CREATE TABLE IF NOT EXISTS consumed_event_inbox",
				"UNIQUE (consumer_name, event_id)",
			},
		},
		{
			relPath: "src/main/resources/application.yml",
			mustHave: []string{
				"SPRING_DATASOURCE_URL",
				"SPRING_KAFKA_BOOTSTRAP_SERVERS",
				"OTEL_EXPORTER_OTLP_ENDPOINT",
				"livenessstate:",
				"readinessstate:",
				"republish-outstanding-events-on-restart: true",
			},
		},
		{
			relPath: filepath.ToSlash(filepath.Join("src/main/java", pkgDir, "events/SampleDomainEvent.java")),
			mustHave: []string{
				"@Externalized(",
				cfg.TopicPrefix + ".events",
			},
		},
		{
			relPath: filepath.ToSlash(filepath.Join("src/main/java", pkgDir, "events/OutboxEventPublisher.java")),
			mustHave: []string{
				"@Transactional",
				"ApplicationEventPublisher",
			},
		},
		{
			relPath: filepath.ToSlash(filepath.Join("src/main/java", pkgDir, "messaging/IdempotentConsumerInbox.java")),
			mustHave: []string{
				"INSERT INTO consumed_event_inbox (consumer_name, event_id",
				"ON CONFLICT (consumer_name, event_id) DO NOTHING",
			},
		},
		{
			relPath: filepath.ToSlash(filepath.Join("src/main/java", pkgDir, "messaging/KafkaRetryAndDltConfig.java")),
			mustHave: []string{
				`"." + consumerGroup + ".dlt"`,
				"x-dlt-reason",
				"evpnc.kafka.dlt.published.total",
				"DLT_ALARM",
			},
		},
		{
			relPath: filepath.ToSlash(filepath.Join("src/main/java", pkgDir, "security/SecurityChainConfig.java")),
			mustHave: []string{
				"/actuator/health/liveness",
				"/actuator/health/readiness",
				".anyRequest().denyAll()",
			},
			forbidAny: []string{
				".anyRequest().permitAll()",
				".anyRequest().authenticated()",
			},
		},
		{
			relPath: filepath.ToSlash(filepath.Join("src/test/java", pkgDir, "security/SecurityThreeWayTest.java")),
			mustHave: []string{
				"isUnauthorized()",
				"isForbidden()",
				"isAccepted()",
			},
		},
		{
			relPath: filepath.ToSlash(filepath.Join("src/test/java", pkgDir, "messaging/KafkaOutboxIdempotencyAndDltIntegrationTest.java")),
			mustHave: []string{
				"@Testcontainers",
				"KafkaContainer",
				"EventPublicationRegistry",
				"x-dlt-reason",
			},
		},
		{
			relPath: "observability/dlt-alert-rules.yaml",
			mustHave: []string{
				"KafkaConsumerGroupDeadLetterPublished",
				"evpnc_kafka_dlt_published_total",
				cfg.ConsumerGroup,
			},
		},
	}

	for _, chk := range checks {
		full := filepath.Join(outputDir, filepath.FromSlash(chk.relPath))
		raw, err := os.ReadFile(full)
		if err != nil {
			return fmt.Errorf("missing required generated artifact %s: %w", chk.relPath, err)
		}
		text := string(raw)
		for _, want := range chk.mustHave {
			if !strings.Contains(text, want) {
				return fmt.Errorf("generated artifact %s missing contract %q", chk.relPath, want)
			}
		}
		for _, bad := range chk.forbidAny {
			if strings.Contains(text, bad) {
				return fmt.Errorf("generated artifact %s contains forbidden pattern %q", chk.relPath, bad)
			}
		}
	}
	return nil
}

func RunCLI(argv []string, stdout, stderr io.Writer) int {
	if len(argv) == 0 {
		fmt.Fprintln(stderr, "usage: pnc-spring-template <generate|verify|sync-dir> [flags]")
		return 2
	}
	sub := argv[0]
	args := argv[1:]

	switch sub {
	case "generate":
		fs := flag.NewFlagSet("generate", flag.ContinueOnError)
		fs.SetOutput(stderr)
		tplDir := fs.String("template-dir", "templates/spring-service", "template root directory")
		outDir := fs.String("output-dir", "", "target output directory")
		svc := fs.String("service-name", "", "lowercase hyphenated service name")
		pkg := fs.String("package-name", "", "Java root package name")
		cg := fs.String("consumer-group", "", "Kafka consumer group ID")
		topic := fs.String("topic-prefix", "", "Kafka topic prefix")
		scope := fs.String("required-scope", "", "required OAuth2 scope")
		ver := fs.String("template-version", "1.0.0", "template semver")
		if err := fs.Parse(args); err != nil {
			return 2
		}
		cfg := Config{
			ServiceName:     *svc,
			PackageName:     *pkg,
			ConsumerGroup:   *cg,
			TopicPrefix:     *topic,
			RequiredScope:   *scope,
			TemplateVersion: *ver,
		}
		res, err := Generate(*tplDir, *outDir, cfg)
		if err != nil {
			fmt.Fprintf(stderr, "generate failed: %v\n", err)
			return 1
		}
		if err := VerifyGeneratedService(*outDir, cfg); err != nil {
			fmt.Fprintf(stderr, "post-generation contract verification failed: %v\n", err)
			return 1
		}
		fmt.Fprintf(stdout, "generated %d file(s) in %s (changed=%v)\n", len(res.FilesWritten), *outDir, res.Changed)
		return 0

	case "verify":
		fs := flag.NewFlagSet("verify", flag.ContinueOnError)
		fs.SetOutput(stderr)
		outDir := fs.String("output-dir", "", "generated service directory")
		svc := fs.String("service-name", "", "service name (optional if .spring-template.json exists)")
		pkg := fs.String("package-name", "", "Java package (optional if .spring-template.json exists)")
		cg := fs.String("consumer-group", "", "consumer group (optional if .spring-template.json exists)")
		topic := fs.String("topic-prefix", "", "topic prefix")
		scope := fs.String("required-scope", "", "required scope")
		ver := fs.String("template-version", "1.0.0", "template semver")
		if err := fs.Parse(args); err != nil {
			return 2
		}
		var cfg Config
		if *svc == "" && *pkg == "" && *cg == "" {
			loaded, err := LoadMetadata(*outDir)
			if err != nil {
				fmt.Fprintf(stderr, "verify failed loading metadata: %v\n", err)
				return 1
			}
			cfg = loaded
		} else {
			cfg = Config{
				ServiceName:     *svc,
				PackageName:     *pkg,
				ConsumerGroup:   *cg,
				TopicPrefix:     *topic,
				RequiredScope:   *scope,
				TemplateVersion: *ver,
			}
		}
		if err := VerifyGeneratedService(*outDir, cfg); err != nil {
			fmt.Fprintf(stderr, "verify failed: %v\n", err)
			return 1
		}
		fmt.Fprintf(stdout, "verified golden-path contracts for %s\n", cfg.ServiceName)
		return 0

	case "sync-dir":
		fs := flag.NewFlagSet("sync-dir", flag.ContinueOnError)
		fs.SetOutput(stderr)
		tplDir := fs.String("template-dir", "templates/spring-service", "template root directory")
		repoDir := fs.String("repo-dir", "", "existing generated repository directory")
		ver := fs.String("template-version", "", "target template semver")
		if err := fs.Parse(args); err != nil {
			return 2
		}
		res, cfg, err := SyncExistingRepo(*tplDir, *repoDir, *ver)
		if err != nil {
			fmt.Fprintf(stderr, "sync-dir failed: %v\n", err)
			return 1
		}
		fmt.Fprintf(stdout, "synced %s to template v%s (changed=%v)\n", cfg.ServiceName, cfg.TemplateVersion, res.Changed)
		return 0

	default:
		fmt.Fprintf(stderr, "unknown subcommand %q (expected generate, verify, or sync-dir)\n", sub)
		return 2
	}
}
