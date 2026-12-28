#!/usr/bin/env python3
"""Tests for the evidence gate (OSAC-8702 task 4.03).
Run: uv run --script tools/tls-scan/test_evidence_gate.py
"""

from __future__ import annotations

import json
import pathlib
import subprocess
import sys
import tempfile

GATE = pathlib.Path(__file__).resolve().parent / "evidence_gate.py"
REQUIRED = pathlib.Path(__file__).resolve().parent / "required_evidence.json"


_JUNIT_CASES = {
    "junit-osac-operator.xml": ["TestFulfillmentOAuthRefusesTLS12OnlyPeer",
                                 "TestVerifiedFulfillmentRefusesTLS12OnlyPeer"],
    "junit-osac-csi-driver.xml": ["TestFulfillmentTLSConfigHandshakeRefusesTLS12OnlyPeer"],
    "junit-osac-metering.xml": ["TestConfigureRefusesTLS12OnlyPeer"],
    "junit-osac-notifications.xml": ["TestConfigureRefusesTLS12OnlyPeer",
                                      "TestWebhookDeliveryTLS13", "TestGRPCDialTLS13"],
    "junit-fulfillment-service.xml": ["TestClientRefusesTLS12OnlyPeer",
                                       "TestConfigureTLSRefusesTLS12OnlyPeer"],
    "junit-bare-metal.xml": ["TestClientRefusesTLS12OnlyPeer",
                              "TestNewTLSConfigRefusesTLS12OnlyPeer",
                              "TestInstallationGRPCDialRefusesTLS12OnlyPeer"],
}


def run_gate(evidence_dir: pathlib.Path, build_sha: str = "abc123",
             policy_rev: str = "30") -> subprocess.CompletedProcess:
    return subprocess.run(
        [sys.executable, str(GATE),
         "--evidence-dir", str(evidence_dir),
         "--build-sha", build_sha,
         "--policy-rev", policy_rev,
         "--required", str(REQUIRED)],
        capture_output=True, text=True)


def make_evidence(td: pathlib.Path, *, verdict_pass: bool = True,
                  missing_artifact: bool = False) -> None:
    """Create a minimal evidence directory."""
    verdict = {
        "build": "abc123", "policy_revision": 30, "floor": "TLSv1.3",
        "passed": verdict_pass,
        "targets": [
            {"id": t, "kind": "pass"} for t in
            ["fulfillment-grpc", "fulfillment-internal-api", "keycloak",
             "openbao", "kafka-broker", "bundled-postgres", "keycloak-database"]
        ] + ([{"id": "operator-fulfillment-oauth", "kind": "below-floor"}]
             if not verdict_pass else []),
    }
    (td / "tls-scan-verdict.json").write_text(json.dumps(verdict))

    for name in ("junit-osac-operator.xml", "junit-osac-csi-driver.xml",
                 "junit-osac-metering.xml", "junit-osac-notifications.xml",
                 "junit-fulfillment-service.xml", "junit-bare-metal.xml"):
        if missing_artifact and name == "junit-bare-metal.xml":
            continue  # simulate a missing artifact
        cases = _JUNIT_CASES.get(name, [])
        case_xml = "".join(
            f'<testcase name="{c}" classname="floor" time="0.001"/>\n' for c in cases)
        (td / name).write_text(
            f'<?xml version="1.0" encoding="UTF-8"?>\n'
            f'<testsuites tests="{len(cases)}" failures="0" errors="0">\n'
            f'<testsuite name="floor" tests="{len(cases)}" failures="0" errors="0">\n'
            f'{case_xml}</testsuite>\n</testsuites>\n')

def test_pass() -> None:
    with tempfile.TemporaryDirectory() as td:
        td = pathlib.Path(td)
        make_evidence(td)
        proc = run_gate(td)
        assert proc.returncode == 0, proc.stderr
        result = json.loads(proc.stdout)
        assert result["passed"] is True
        print("gate pass: OK")


def test_missing_artifact() -> None:
    with tempfile.TemporaryDirectory() as td:
        td = pathlib.Path(td)
        make_evidence(td, missing_artifact=True)
        proc = run_gate(td)
        assert proc.returncode == 1
        assert "junit-bare-metal.xml" in proc.stderr
        print("gate missing-artifact: OK")


def test_scan_verdict_below_floor() -> None:
    with tempfile.TemporaryDirectory() as td:
        td = pathlib.Path(td)
        make_evidence(td, verdict_pass=False)
        proc = run_gate(td)
        assert proc.returncode == 1
        assert "verdict overall status is fail" in proc.stderr or "below-floor" in proc.stderr
        print("gate below-floor: OK")


def test_build_tag_mismatch() -> None:
    with tempfile.TemporaryDirectory() as td:
        td = pathlib.Path(td)
        make_evidence(td)
        proc = run_gate(td, build_sha="wrong-sha")
        assert proc.returncode == 1
        assert "build tag" in proc.stderr
        print("gate build-tag-mismatch: OK")


def test_required_test_missing() -> None:
    """The gate must reject a cell whose required_test is absent from the JUnit report."""
    with tempfile.TemporaryDirectory() as td:
        td = pathlib.Path(td)
        make_evidence(td)
        # Overwrite one JUnit file with a report that lacks the required test
        junit_no_case = '''<?xml version="1.0" encoding="UTF-8"?>
<testsuites tests="1" failures="0" errors="0">
  <testsuite name="other" tests="1" failures="0" errors="0">
    <testcase name="TestSomethingElse" classname="other" time="0.001"/>
  </testsuite>
</testsuites>'''
        (td / "junit-osac-notifications.xml").write_text(junit_no_case)
        proc = run_gate(td)
        assert proc.returncode == 1
        assert "not found" in proc.stderr or "did not run" in proc.stderr
        print("gate required-test-missing: OK")


def test_required_test_skipped() -> None:
    """The gate must reject a cell whose required_test was skipped."""
    with tempfile.TemporaryDirectory() as td:
        td = pathlib.Path(td)
        make_evidence(td)
        junit_skipped = '''<?xml version="1.0" encoding="UTF-8"?>
<testsuites tests="1" failures="0" errors="0">
  <testsuite name="ssrf" tests="1" failures="0" errors="0">
    <testcase name="TestWebhookDeliveryTLS13" classname="ssrf" time="0.001">
      <skipped/>
    </testcase>
  </testsuite>
</testsuites>'''
        (td / "junit-osac-notifications.xml").write_text(junit_skipped)
        proc = run_gate(td)
        assert proc.returncode == 1
        assert "skipped" in proc.stderr
        print("gate required-test-skipped: OK")


def main() -> None:
    test_pass()
    test_missing_artifact()
    test_scan_verdict_below_floor()
    test_build_tag_mismatch()
    test_required_test_missing()
    test_required_test_skipped()
    print("evidence-gate: all tests OK")


if __name__ == "__main__":
    main()
