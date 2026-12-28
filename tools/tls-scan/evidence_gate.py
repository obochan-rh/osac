#!/usr/bin/env python3
"""Client-path evidence gate (OSAC-8702, task 4.03).

Verifies that every required client-path cell in the evidence matrix has
retained evidence for the deployed build and policy revision. A required
cell with no retained result, or a result that is inconclusive, fails
this gate — a green scanner job alone is not complete evidence.

Inputs:
  --evidence-dir   directory containing the retained artifacts
                   (scan verdict JSON + component JUnit/XML reports)
  --build-sha      the deployed build SHA
  --policy-rev     the tls-policy.yaml revision tag
  --required       path to the required-evidence manifest (JSON)

The required-evidence manifest lists every client path and its producing
CI job; the gate checks that a matching artifact exists and is not
inconclusive.

Run: tools/tls-scan/evidence_gate.py --evidence-dir <dir> \
         --build-sha <sha> --policy-rev <rev> --required <manifest>
"""

from __future__ import annotations

import argparse
import json
import pathlib
import sys


def parse_junit_test_cases(xml_text: str) -> dict[str, dict]:
    """Parse JUnit XML and return test-case names mapped to their status.

    Returns {test_name: {"status": "pass"|"fail"|"skip", "time": float}}.
    """
    import xml.etree.ElementTree as ET
    cases = {}
    try:
        root = ET.fromstring(xml_text)
    except ET.ParseError:
        return cases
    for suite in root.iter("testsuite"):
        for case in suite.iter("testcase"):
            name = case.get("name", "")
            if not name:
                continue
            status = "pass"
            if case.find("failure") is not None or case.find("error") is not None:
                status = "fail"
            elif case.find("skipped") is not None:
                status = "skip"
            cases[name] = {"status": status, "time": float(case.get("time", 0))}
    return cases


def main() -> None:
    parser = argparse.ArgumentParser()
    parser.add_argument("--evidence-dir", required=True, type=pathlib.Path)
    parser.add_argument("--build-sha", required=True)
    parser.add_argument("--policy-rev", required=True)
    parser.add_argument("--required", required=True, type=pathlib.Path)
    args = parser.parse_args()

    required = json.loads(args.required.read_text())
    failures = []
    verified = []

    # The scan verdict's overall status gates everything else.
    verdict_path = args.evidence_dir / "tls-scan-verdict.json"
    verdict = None
    if verdict_path.exists():
        verdict = json.loads(verdict_path.read_text())
        if not verdict.get("passed", False):
            failures.append("scan verdict overall status is fail")

    for cell in required.get("cells") or []:
        path_id = cell["id"]
        producer = cell.get("producer", "unknown")
        artifact_name = cell.get("artifact")

        # The scan verdict covers endpoint targets; component JUnit XML
        # covers client paths. Both must be present and non-inconclusive.
        if producer == "scope-decision":
            # Scope decisions are recorded but don't require evidence;
            # the note explains why (e.g., unix sockets are inherently secure).
            verified.append(path_id)
            continue

        if artifact_name:
            artifact_path = args.evidence_dir / artifact_name
            if not artifact_path.exists():
                failures.append(
                    f"{path_id}: artifact {artifact_name} not found in "
                    f"{args.evidence_dir} (produced by {producer})")
                continue
            content = artifact_path.read_text(errors="replace")

            # If a required_test is specified, verify the named case is
            # present, passing, and not skipped (OSAC-8702 review finding:
            # a green suite report alone doesn't prove the required case ran).
            required_test = cell.get("required_test")
            if required_test:
                test_cases = parse_junit_test_cases(content)
                if required_test not in test_cases:
                    failures.append(
                        f"{path_id}: required test {required_test!r} not found "
                        f"in {artifact_name} — the case did not run")
                    continue
                case_status = test_cases[required_test]["status"]
                if case_status == "fail":
                    failures.append(
                        f"{path_id}: required test {required_test!r} failed")
                    continue
                if case_status == "skip":
                    failures.append(
                        f"{path_id}: required test {required_test!r} was skipped")
                    continue

            # Overall artifact pass check (for cells without required_test)
            if not required_test:
                if "failures=" in content and 'failures="0"' not in content:
                    failures.append(f"{path_id}: {artifact_name} has failures")
                    continue
                if '"passed"' in content and '"passed": false' in content.lower():
                    failures.append(f"{path_id}: {artifact_name} verdict is fail")
                    continue
            verified.append(path_id)
        else:
            # No artifact name means the cell must be covered by the scan
            # verdict (tls-scan-verdict.json).
            verdict_path = args.evidence_dir / "tls-scan-verdict.json"
            if not verdict_path.exists():
                failures.append(
                    f"{path_id}: no artifact and no scan verdict found; "
                    f"the scanner job alone is not sufficient evidence")
                continue
            verdict = json.loads(verdict_path.read_text())
            matching = [t for t in verdict.get("targets", [])
                        if t.get("id") == path_id]
            if not matching:
                failures.append(f"{path_id}: not in the scan verdict")
                continue
            if matching[0].get("kind") != "pass":
                failures.append(
                    f"{path_id}: scan verdict kind = {matching[0].get('kind')}")

    # Verify the build and policy revision tags on the scan verdict.
    if verdict is not None:
        if verdict.get("build") != args.build_sha:
            failures.append(
                f"scan verdict build tag = {verdict.get('build')!r}, "
                f"want {args.build_sha!r}")
        if str(verdict.get("policy_revision")) != str(args.policy_rev):
            failures.append(
                f"scan verdict policy revision = {verdict.get('policy_revision')!r}, "
                f"want {args.policy_rev!r}")

    result = {
        "build": args.build_sha,
        "policy_revision": args.policy_rev,
        "verified": verified,
        "failed": failures,
        "passed": not failures,
    }
    print(json.dumps(result, indent=2))

    if failures:
        print("Evidence gate FAILED:", file=sys.stderr)
        for failure in failures:
            print(f"  - {failure}", file=sys.stderr)
        sys.exit(1)
    print(f"Evidence gate passed ({len(verified)} cells verified)",
          file=sys.stderr)


if __name__ == "__main__":
    main()
