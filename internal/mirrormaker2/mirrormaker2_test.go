package mirrormaker2_test

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/COPUR/EV_PNC_infra-modules/internal/mirrormaker2"
)

func repoRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot resolve caller path")
	}
	return filepath.Clean(filepath.Join(filepath.Dir(file), "..", ".."))
}

func TestPLT65GherkinStrimziMirrorMaker2ModuleAndX10BaselineGate(t *testing.T) {
	root := repoRoot(t)

	featurePath := filepath.Join(root, "features", "plt", "91_mirrormaker2_cross_dc_strimzi.feature")
	featureBytes, err := os.ReadFile(featurePath)
	if err != nil {
		t.Fatalf("expected Gherkin feature at %s: %v", featurePath, err)
	}
	featureText := string(featureBytes)
	for _, token := range []string{
		"@PLT-65",
		"@INFM-07",
		"@X-10",
		"@UC-PLT-11",
		"@PLT-FS-06",
		"@PLT-F91",
		"/plt/kafka-kraft-durability/evpnc-platform-infra/mvp-1/mirrormaker2-cross-dc/v01/deploy-mirrormaker2-module",
	} {
		if !strings.Contains(featureText, token) {
			t.Errorf("Gherkin feature missing traceability token %q", token)
		}
	}

	profilePath := filepath.Join(root, "observability", "infm-07-mirrormaker2-cross-dc.json")
	profile, err := mirrormaker2.LoadProfile(profilePath)
	if err != nil {
		t.Fatalf("LoadProfile failed: %v", err)
	}
	if err := mirrormaker2.ValidateProfile(profile); err != nil {
		t.Fatalf("ValidateProfile failed: %v", err)
	}

	if err := mirrormaker2.ValidateModuleArtifacts(root); err != nil {
		t.Fatalf("ValidateModuleArtifacts failed: %v", err)
	}

	yaml1, err := mirrormaker2.RenderKafkaMirrorMaker2YAML(profile)
	if err != nil {
		t.Fatalf("RenderKafkaMirrorMaker2YAML failed: %v", err)
	}
	for _, mustContain := range []string{
		"apiVersion: kafka.strimzi.io/v1beta2",
		"kind: KafkaMirrorMaker2",
		"org.apache.kafka.connect.mirror.DefaultReplicationPolicy",
		"sync.group.offsets.enabled: true",
		"ssl.protocol: TLSv1.3",
		"offsets.storage.replication.factor: 3",
		"checkpoints.topic.replication.factor: 3",
		"heartbeats.topic.replication.factor: 3",
	} {
		if !strings.Contains(yaml1, mustContain) {
			t.Errorf("rendered KafkaMirrorMaker2 YAML missing %q:\n%s", mustContain, yaml1)
		}
	}

	// Idempotency: second render and validation produce byte-identical output.
	yaml2, err := mirrormaker2.RenderKafkaMirrorMaker2YAML(profile)
	if err != nil || yaml1 != yaml2 {
		t.Fatalf("RenderKafkaMirrorMaker2YAML not deterministic (err=%v)", err)
	}
}

func TestPLT65FailClosedCases(t *testing.T) {
	root := repoRoot(t)
	base, err := mirrormaker2.LoadProfile(filepath.Join(root, "observability", "infm-07-mirrormaker2-cross-dc.json"))
	if err != nil {
		t.Fatalf("LoadProfile failed: %v", err)
	}

	t.Run("missing or malformed profile JSON fails closed", func(t *testing.T) {
		if _, err := mirrormaker2.LoadProfile(filepath.Join(t.TempDir(), "missing.json")); err == nil {
			t.Fatal("expected missing profile to fail closed")
		}
		bad := filepath.Join(t.TempDir(), "bad.json")
		_ = os.WriteFile(bad, []byte(`{"unknown":1}`), 0o600)
		if _, err := mirrormaker2.LoadProfile(bad); err == nil {
			t.Fatal("expected unknown field in profile JSON to fail closed")
		}
	})

	t.Run("X-10 baseline unvalidated or breached P99 fails closed", func(t *testing.T) {
		unval := base
		unval.X10Baseline.Validated = false
		if err := mirrormaker2.ValidateProfile(unval); err == nil {
			t.Fatal("expected unvalidated X-10 baseline to fail closed")
		}

		slowP99 := base
		slowP99.X10Baseline.MeasuredReplicationP99Ms = 9999
		if err := mirrormaker2.ValidateProfile(slowP99); err == nil {
			t.Fatal("expected P99 above ceiling to fail closed")
		}
	})

	t.Run("same-DC loop, non-KRaft, RF<3, non-TLSv1.3, wildcard topics, or missing tags fail closed", func(t *testing.T) {
		badMeta := base
		badMeta.CardID = "WRONG"
		if err := mirrormaker2.ValidateProfile(badMeta); err == nil {
			t.Fatal("expected wrong CardID to fail closed")
		}

		sameDC := base
		sameDC.TargetCluster = sameDC.SourceCluster
		if err := mirrormaker2.ValidateProfile(sameDC); err == nil {
			t.Fatal("expected identical source and target cluster/region to fail closed")
		}

		noTLS := base
		noTLS.SourceCluster.MTLSRequired = false
		if err := mirrormaker2.ValidateProfile(noTLS); err == nil {
			t.Fatal("expected disabled mTLS to fail closed")
		}

		badTLS := base
		badTLS.TargetCluster.TLSProtocol = "TLSv1.2"
		if err := mirrormaker2.ValidateProfile(badTLS); err == nil {
			t.Fatal("expected non-TLSv1.3 protocol to fail closed")
		}

		lowRF := base
		lowRF.Durability.ReplicationFactor = 2
		if err := mirrormaker2.ValidateProfile(lowRF); err == nil {
			t.Fatal("expected replication_factor < 3 to fail closed")
		}

		unclean := base
		unclean.Durability.UncleanLeaderElection = true
		if err := mirrormaker2.ValidateProfile(unclean); err == nil {
			t.Fatal("expected unclean_leader_election=true to fail closed")
		}

		badPolicy := base
		badPolicy.Replication.PolicyClass = "IdentityReplicationPolicy"
		if err := mirrormaker2.ValidateProfile(badPolicy); err == nil {
			t.Fatal("expected loop-prone IdentityReplicationPolicy without prefix isolation to fail closed")
		}

		wildcardTopics := base
		wildcardTopics.Replication.TopicsAllowlist = []string{".*"}
		if err := mirrormaker2.ValidateProfile(wildcardTopics); err == nil {
			t.Fatal("expected wildcard .* topic allowlist to fail closed")
		}

		noSync := base
		noSync.Replication.SyncGroupOffsetsEnabled = false
		if err := mirrormaker2.ValidateProfile(noSync); err == nil {
			t.Fatal("expected disabled consumer group offset sync to fail closed")
		}

		missingTag := base
		missingTag.Tags = map[string]string{"project": "ev-pnc"}
		if err := mirrormaker2.ValidateProfile(missingTag); err == nil {
			t.Fatal("expected missing mandatory cost tags to fail closed")
		}

		if _, err := mirrormaker2.RenderKafkaMirrorMaker2YAML(unclean); err == nil {
			t.Fatal("expected RenderKafkaMirrorMaker2YAML to fail closed on invalid profile")
		}
	})

	t.Run("missing Terraform or Helm module artifacts fail closed", func(t *testing.T) {
		if err := mirrormaker2.ValidateModuleArtifacts(t.TempDir()); err == nil {
			t.Fatal("expected empty directory to fail ValidateModuleArtifacts")
		}
	})
}
