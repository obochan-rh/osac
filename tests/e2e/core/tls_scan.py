# SPDX-License-Identifier: Apache-2.0
"""TLS scan helper (OSAC-8702, task 4.01).

Runs the in-cluster TLS probe Job against the checked-in target list,
collects the results, evaluates them against docs/security/tls-policy.yaml,
and retains the verdict JSON as evidence tagged with the deployed build
and the policy revision.
"""

from __future__ import annotations

import json
import pathlib
import subprocess
from dataclasses import dataclass

from tests.e2e.core.k8s_client import K8sClient
from tests.e2e.core.runner import env, run_unchecked

REPO_ROOT = pathlib.Path(__file__).resolve().parents[3]
SCAN_DIR = REPO_ROOT / "tools" / "tls-scan"
JOB_NAMESPACE = "osac-system"
JOB_NAME = "osac-tls-scan"
CONFIGMAP_NAME = "osac-tls-scan-config"


@dataclass
class ScanVerdict:
    passed: bool
    verdict: dict


def _configmap_manifest(targets_yaml: str, probe_source: str) -> str:
    return f"""---
apiVersion: v1
kind: ConfigMap
metadata:
  name: {CONFIGMAP_NAME}
  namespace: {JOB_NAMESPACE}
data:
  targets.yaml: |
{targets_yaml}
  probe.py: |
{probe_source}
"""


def _job_manifest() -> str:
    return f"""---
apiVersion: batch/v1
kind: Job
metadata:
  name: {JOB_NAME}
  namespace: {JOB_NAMESPACE}
spec:
  backoffLimit: 0
  ttlSecondsAfterFinished: 3600
  template:
    spec:
      restartPolicy: Never
      containers:
        - name: probe
          image: registry.access.redhat.com/ubi10/python-312:latest
          command: ["python3", "/probe/probe.py", "--targets", "/probe/targets.yaml"]
          volumeMounts:
            - name: probe
              mountPath: /probe
      volumes:
        - name: probe
          configMap:
            name: {CONFIGMAP_NAME}
"""


def _indent_block(text: str, indent: str = "    ") -> str:
    return "\n".join(indent + line for line in text.splitlines())


def run_tls_scan(build_sha: str, k8s: K8sClient) -> ScanVerdict:
    """Apply the probe ConfigMap and Job, wait for completion, evaluate."""

    targets_yaml = (SCAN_DIR / "targets.yaml").read_text()
    probe_source = (SCAN_DIR / "probe.py").read_text()

    # Clean up any previous run (idempotent re-runs).
    run_unchecked(*k8s.base_args(), "delete", "job", JOB_NAME,
                  "-n", JOB_NAMESPACE, "--ignore-not-found", "--wait=true")
    run_unchecked(*k8s.base_args(), "delete", "configmap", CONFIGMAP_NAME,
                  "-n", JOB_NAMESPACE, "--ignore-not-found")

    k8s.apply(manifest=_configmap_manifest(_indent_block(targets_yaml, "    "),
                                           _indent_block(probe_source, "    ")))
    k8s.apply(manifest=_job_manifest())

    # Wait for the Job to finish (probe timeout ~2 min worst case).
    subprocess.run(
        [*k8s.base_args(), "wait", "--for=condition=complete", "job", JOB_NAME,
         "-n", JOB_NAMESPACE, "--timeout=300s"],
        check=True, capture_output=True, text=True)

    result = subprocess.run(
        [*k8s.base_args(), "logs", f"job/{JOB_NAME}", "-n", JOB_NAMESPACE],
        check=True, capture_output=True, text=True)
    scan_output = result.stdout

    # Write to a directory the workflow retains: prefer the test-output
    # directory if the e2e framework provides one, else the workspace root.
    output_dir = pathlib.Path(env("TEST_OUTPUT_DIR",
                                  default=env("GITHUB_WORKSPACE",
                                              default=str(REPO_ROOT))))
    output_dir.mkdir(parents=True, exist_ok=True)
    results_path = output_dir / "tls-scan-results.json"
    results_path.write_text(scan_output, encoding="utf-8")

    # results_path is set above
    evaluate = subprocess.run(
        ["python3", str(SCAN_DIR / "evaluate.py"),
         "--results", str(results_path),
         "--policy", str(REPO_ROOT / "docs" / "security" / "tls-policy.yaml"),
         "--build-sha", build_sha],
        check=False, capture_output=True, text=True)

    verdict_path = output_dir / "tls-scan-verdict.json"
    verdict_path.write_text(evaluate.stdout, encoding="utf-8")

    verdict = json.loads(evaluate.stdout) if evaluate.stdout.strip() else {}
    return ScanVerdict(passed=evaluate.returncode == 0, verdict=verdict)
