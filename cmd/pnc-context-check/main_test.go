package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fixture(t *testing.T, extra map[string]string) string {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{
		".github/CODEOWNERS": "* @COPUR\n",
		"VERSION":            "1.0.0\n",
		"build.gradle":       "java { toolchain { languageVersion = JavaLanguageVersion.of(25) } }\n",
		"src/main/java/com/evpnc/payments/domain/Payment.java":                "package com.evpnc.payments.domain; class Payment {}\n",
		"src/main/java/com/evpnc/payments/application/port/PaymentStore.java": "package com.evpnc.payments.application.port; interface PaymentStore {}\n",
		"src/main/java/com/evpnc/payments/adapters/out/Store.java":            "package com.evpnc.payments.adapters.out; class Store {}\n",
		"schemas/payment.schema.json":                                         "{\"type\":\"object\",\"properties\":{\"email\":{\"type\":\"string\",\"pii\":true},\"amount\":{\"type\":\"integer\"}}}",
	}
	for k, v := range extra {
		files[k] = v
	}
	for k, v := range files {
		if v == "<delete>" {
			continue
		}
		p := filepath.Join(root, filepath.FromSlash(k))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(v), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestRepositoryStandard(t *testing.T) {
	type tc struct {
		name, profile, tag, want string
		extra                    map[string]string
	}
	cases := []tc{
		{name: "valid service", profile: "service", tag: "v1.0.0"},
		{name: "missing owners", profile: "service", want: "CODEOWNERS", extra: map[string]string{".github/CODEOWNERS": "<delete>"}},
		{name: "owners without default", profile: "service", want: "CODEOWNERS", extra: map[string]string{".github/CODEOWNERS": "# none\n/docs @COPUR\n"}},
		{name: "invalid version", profile: "service", want: "semantic version", extra: map[string]string{"VERSION": "01.0"}},
		{name: "tag mismatch", profile: "service", tag: "v1.0.1", want: "does not match"},
		{name: "missing adapter", profile: "service", want: "adapters", extra: map[string]string{"src/main/java/com/evpnc/payments/adapters/out/Store.java": "<delete>"}},
		{name: "wrong java", profile: "service", want: "Java 26", extra: map[string]string{"build.gradle": "languageVersion = JavaLanguageVersion.of(26)\n"}},
		{name: "maven", profile: "service", extra: map[string]string{"build.gradle": "<delete>", "pom.xml": "<project><maven.compiler.release>25</maven.compiler.release></project>"}},
		{name: "domain dependency", profile: "service", want: "domain must not import", extra: map[string]string{"src/main/java/com/evpnc/payments/domain/Payment.java": "import org.springframework.stereotype.Service;\n"}},
		{name: "application dependency", profile: "service", want: "application must not import", extra: map[string]string{"src/main/java/com/evpnc/payments/application/port/PaymentStore.java": "import com.evpnc.payments.adapters.out.Store;\n"}},
		{name: "unmarked pii", profile: "service", want: "must be marked pii: true", extra: map[string]string{"schemas/a.schema.json": "{ \"properties\": { \"vin\": { \"type\": \"string\" } } }"}},
		{name: "non boolean", profile: "service", want: "pii must be a boolean", extra: map[string]string{"schemas/a.schema.json": "{ \"properties\": { \"note\": { \"pii\": \"yes\" } } }"}},
		{name: "yaml reference", profile: "contracts", extra: map[string]string{"openapi/a.yaml": "components:\n  schemas:\n    Driver:\n      type: string\n      pii: true\n    Request:\n      properties:\n        driverRef:\n          $ref: '#/components/schemas/Driver'\n"}},
		{name: "yaml unmarked", profile: "contracts", want: "driver_id", extra: map[string]string{"openapi/a.yaml": "properties:\n  driver_id:\n    type: string\n"}},
		{name: "avro unmarked", profile: "contracts", want: "emaid", extra: map[string]string{"avro/a.avsc": "{ \"type\": \"record\", \"fields\": [ { \"name\": \"emaid\", \"type\": [\"null\", \"string\"] } ] }"}},
		{name: "avro marked", profile: "contracts", extra: map[string]string{"avro/a.avsc": "{ \"type\": \"record\", \"fields\": [ { \"name\": \"emaid\", \"type\": [\"null\", \"string\"], \"pii\": true } ] }"}},
		{name: "invalid contract", profile: "contracts", want: "invalid contract", extra: map[string]string{"schemas/a.schema.json": "{"}},
		{name: "docs", profile: "docs", extra: map[string]string{"build.gradle": "<delete>"}},
		{name: "unknown profile", profile: "other", want: "unknown profile"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			errs := strings.Join(check(fixture(t, c.extra), c.profile, c.tag), "\n")
			if c.want == "" && errs != "" {
				t.Fatalf("unexpected errors: %s", errs)
			}
			if c.want != "" && !strings.Contains(errs, c.want) {
				t.Fatalf("want error containing %q, got %q", c.want, errs)
			}
		})
	}
}
