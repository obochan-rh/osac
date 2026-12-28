#!/usr/bin/env python3
"""Tests for the TLS scan evaluation (OSAC-8702). Run from repo root:
uv run --script tools/tls-scan/test_evaluate.py
"""

from __future__ import annotations

import json
import pathlib
import subprocess
import sys
import tempfile

ROOT = pathlib.Path(__file__).resolve().parents[2]
EVALUATE = pathlib.Path(__file__).resolve().parent / "evaluate.py"

POLICY = """
floor: TLSv1.3
exceptions:
  - target: bmc-redfish
    minimum: TLSv1.2
    reason: test
    owner: test owner
"""

TARGETS = """
targets:
  - id: good-target
    kind: tls-scan
    address: good.example:443
  - id: excepted-target
    kind: tls-scan
    address: excepted.example:443
  - id: below-floor-target
    kind: tls-scan
    address: bad.example:443
  - id: unreachable-target
    kind: tls-scan
    address: down.example:443
  - id: missing-target
    kind: tls-scan
    address: missing.example:443
  - id: inconclusive-target
    kind: postgres
    address: odd.example:5432
"""

RESULTS = {
    "targets": {
        "good-target": {"reachable": True, "tls13": True, "tls12": False},
        "excepted-target": {"reachable": True, "tls13": True, "tls12": True},
        "below-floor-target": {"reachable": True, "tls13": True, "tls12": True},
        "unreachable-target": {"reachable": False},
        # missing-target intentionally absent
        "inconclusive-target": {"reachable": True, "tls13": None, "tls12": True},
    }
}


def run_evaluate(results: dict, policy: str, targets: str):
    with tempfile.TemporaryDirectory() as td:
        td = pathlib.Path(td)
        (td / "policy.yaml").write_text(policy)
        (td / "targets.yaml").write_text(targets)
        (td / "results.json").write_text(json.dumps(results))
        return subprocess.run(
            [sys.executable, str(EVALUATE), "--results", str(td / "results.json"),
             "--policy", str(td / "policy.yaml"),
             "--targets-list", str(td / "targets.yaml")],
            capture_output=True, text=True)


def test_pass() -> None:
    results = {"targets": {
        "good-target": {"reachable": True, "tls13": True, "tls12": False},
    }}
    targets = "targets:\n  - id: good-target\n    kind: tls-scan\n    address: a:1\n"
    proc = run_evaluate(results, POLICY, targets)
    assert proc.returncode == 0, proc.stderr
    verdict = json.loads(proc.stdout)
    assert verdict["passed"] is True
    assert verdict["targets"][0]["kind"] == "pass"
    print("pass: OK")


def test_exception_entry_passes_with_tls12() -> None:
    results = {"targets": {
        "excepted-target": {"reachable": True, "tls13": True, "tls12": True},
    }}
    policy = POLICY.replace("bmc-redfish", "excepted-target")
    targets = "targets:\n  - id: excepted-target\n    kind: tls-scan\n    address: a:1\n"
    proc = run_evaluate(results, policy, targets)
    assert proc.returncode == 0, proc.stderr
    verdict = json.loads(proc.stdout)
    assert verdict["targets"][0]["kind"] == "pass"
    assert verdict["targets"][0]["exception"] == "TLSv1.2"
    print("exception: OK")


def test_below_floor_fails() -> None:
    results = {"targets": {
        "below-floor-target": {"reachable": True, "tls13": True, "tls12": True},
    }}
    targets = "targets:\n  - id: below-floor-target\n    kind: tls-scan\n    address: a:1\n"
    proc = run_evaluate(results, POLICY, targets)
    assert proc.returncode == 1
    assert "below-floor-target" in proc.stderr
    print("below-floor: OK")


def test_full_failure_matrix() -> None:
    matrix_policy = POLICY.replace("bmc-redfish", "excepted-target")
    proc = run_evaluate(RESULTS, matrix_policy, TARGETS)
    assert proc.returncode == 1
    verdict = json.loads(proc.stdout)
    kinds = {row["id"]: row["kind"] for row in verdict["targets"]}
    assert kinds["good-target"] == "pass"
    assert kinds["excepted-target"] == "pass"          # no exception entry for it → but accepts 1.3 only? no: tls12 True and no entry...
    assert kinds["below-floor-target"] == "below-floor"
    assert kinds["unreachable-target"] == "unreachable"
    assert kinds["missing-target"] == "missing"
    assert kinds["inconclusive-target"] == "inconclusive"
    print("failure matrix: OK")


def test_exception_target_passes_without_tls13() -> None:
    """A TLS 1.2-only target with an approved exception must pass,
    even though it doesn't accept TLS 1.3 (review finding: the evaluator
    used to require TLS 1.3 for excepted targets)."""
    results = {"targets": {
        "excepted-target": {"reachable": True, "tls13": False,
                            "tls13_rejection": "protocol_version",
                            "tls12": True, "tls12_rejection": None},
    }}
    policy = POLICY.replace("bmc-redfish", "excepted-target")
    targets = "targets:\n  - id: excepted-target\n    kind: tls-scan\n    address: a:1\n"
    proc = run_evaluate(results, policy, targets)
    assert proc.returncode == 0, proc.stderr
    verdict = json.loads(proc.stdout)
    assert verdict["passed"] is True
    assert verdict["targets"][0]["kind"] == "pass"
    assert verdict["targets"][0]["exception"] == "TLSv1.2"
    print("exception-without-tls13: OK")


def test_cipher_mismatch_is_inconclusive() -> None:
    """A cipher-suite rejection is not proof of the protocol floor —
    the evaluator must treat it as inconclusive."""
    results = {"targets": {
        "cipher-target": {"reachable": True, "tls13": False,
                          "tls13_rejection": "cipher_suite",
                          "tls12": True, "tls12_rejection": None},
    }}
    targets = "targets:\n  - id: cipher-target\n    kind: tls-scan\n    address: a:1\n"
    proc = run_evaluate(results, POLICY, targets)
    assert proc.returncode == 1
    assert "ambiguous" in proc.stderr or "inconclusive" in proc.stderr
    print("cipher-mismatch-inconclusive: OK")


def main() -> None:
    test_pass()
    test_exception_entry_passes_with_tls12()
    test_below_floor_fails()
    test_full_failure_matrix()
    test_exception_target_passes_without_tls13()
    test_cipher_mismatch_is_inconclusive()
    print("evaluate: all tests OK")


if __name__ == "__main__":
    main()
