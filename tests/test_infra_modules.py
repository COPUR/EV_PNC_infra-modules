import json
import pathlib
import unittest

ROOT = pathlib.Path(__file__).resolve().parents[1]
EXPECTED_MODULES = [
    "k8s-namespace",
    "postgres-ha",
    "redis-cache",
    "kafka-strimzi-topics",
    "worm-object-storage",
    "mtls-gateway",
]


class InfraModulesValidationTest(unittest.TestCase):
    def test_all_terraform_modules_enforce_cost_tags_and_structure(self):
        for mod in EXPECTED_MODULES:
            mdir = ROOT / "terraform" / "modules" / mod
            self.assertTrue(mdir.is_dir(), f"Missing module {mod}")
            for fname in ("main.tf", "variables.tf", "outputs.tf"):
                self.assertTrue((mdir / fname).is_file(), f"Missing {mod}/{fname}")
            vars_txt = (mdir / "variables.tf").read_text()
            for tag in ("project", "component", "env", "owner"):
                self.assertIn(f'"{tag}"', vars_txt, f"Module {mod} missing mandatory tag check {tag}")
            main_txt = (mdir / "main.tf").read_text()
            self.assertNotIn("0.0.0.0/0", main_txt, f"Module {mod} must not hardcode open ingress")

    def test_helm_library_chart_enforces_non_root_and_probes(self):
        chart = ROOT / "helm" / "library" / "ev-pnc-common"
        self.assertIn("type: library", (chart / "Chart.yaml").read_text())
        dep = (chart / "templates" / "_deployment.tpl").read_text()
        self.assertIn("runAsNonRoot: true", dep)
        self.assertIn("readOnlyRootFilesystem: true", dep)
        self.assertIn("livenessProbe:", dep)
        self.assertIn("readinessProbe:", dep)
        for tpl in ("_service.tpl", "_hpa.tpl", "_pdb.tpl", "_networkpolicy.tpl"):
            self.assertTrue((chart / "templates" / tpl).is_file())

    def test_reusable_workflows_present(self):
        for wf in ("reusable-java-ci.yml", "reusable-go-ci.yml", "reusable-python-ci.yml", "packaging-check.yml"):
            p = ROOT / ".github" / "workflows" / wf
            self.assertTrue(p.is_file(), f"Missing workflow {wf}")
            self.assertIn("workflow_call:", p.read_text())


    def test_observability_pack_present(self):
        otel = (ROOT / "observability" / "otel-collector-values.yaml").read_text()
        self.assertIn("otlp/tempo", otel)
        self.assertIn("scrub_secrets", otel)
        dash = json.loads((ROOT / "observability" / "api-gateway-dashboard.json").read_text())
        self.assertGreaterEqual(len(dash["panels"]), 4)

if __name__ == "__main__":
    unittest.main()
