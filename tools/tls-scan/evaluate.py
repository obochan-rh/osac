#!/usr/bin/env python3
"""TLS scan evaluation against the OSAC TLS policy (OSAC-8702, task 4.01).

Consumes the per-target scan results produced by the TLS scan Job and
evaluates them against docs/security/tls-policy.yaml by target ID:

- a target accepting a below-floor version without an exception entry
  fails the run (result kind ``below-floor``);
- a target matching an exception entry passes with the exception
  recorded (``pass``);
- an unreachable or inconclusive target fails (``unreachable`` /
  ``inconclusive``) — a missing result is never treated as compliant;
- every required target must have a result (``missing``).

Writes a verdict JSON to stdout and exits non-zero on any failure. The
verdict is the retained evidence: it embeds the build and policy
revision tags supplied by the caller.

Input format (scan-results.json): {"targets": {"<id>": {"kind":
"tls-scan"|"postgres", "tls12": bool, "tls13": bool, "reachable":
bool}}}

Run: tools/tls-scan/evaluate.py --results results.json \
         [--policy docs/security/tls-policy.yaml] \
         [--build-sha SHA] [--targets-list tools/tls-scan/targets.yaml]
"""

from __future__ import annotations

import argparse
import json
import pathlib
import sys

import yaml

VERSION_NAMES = {0x0303: "TLSv1.2", 0x0304: "TLSv1.3"}
FLOOR = "TLSv1.3"
FLOOR_MIN = 0x0304


def load_policy(path: pathlib.Path) -> dict[str, str]:
    policy = yaml.safe_load(path.read_text())
    if policy.get("floor") != FLOOR:
        raise SystemExit(f"policy floor must be {FLOOR}, got {policy.get('floor')!r}")
    return {e["target"]: e["minimum"] for e in policy.get("exceptions") or []}


def main() -> None:
    parser = argparse.ArgumentParser()
    parser.add_argument("--results", required=True, type=pathlib.Path)
    parser.add_argument("--policy", type=pathlib.Path,
                        default=pathlib.Path("docs/security/tls-policy.yaml"))
    parser.add_argument("--targets-list", type=pathlib.Path,
                        default=pathlib.Path(__file__).parent / "targets.yaml")
    parser.add_argument("--build-sha", default="unknown")
    args = parser.parse_args()

    exceptions = load_policy(args.policy)
    targets_list = yaml.safe_load(args.targets_list.read_text())
    required = [t["id"] for t in targets_list.get("targets") or []]

    raw = json.loads(args.results.read_text())
    results = raw.get("targets") or {}

    verdict_rows = []
    failures = []
    for target_id in required:
        entry = results.get(target_id)
        if entry is None:
            verdict_rows.append({"id": target_id, "kind": "missing"})
            failures.append(f"{target_id}: no scan result (missing)")
            continue
        kind = entry.get("kind", "tls-scan")
        if not entry.get("reachable", False):
            verdict_rows.append({"id": target_id, "kind": "unreachable", "detail": kind})
            failures.append(f"{target_id}: unreachable ({kind} probe)")
            continue
        if entry.get("tls13") is None or entry.get("tls12") is None:
            verdict_rows.append({"id": target_id, "kind": "inconclusive", "detail": kind})
            failures.append(f"{target_id}: inconclusive result ({kind} probe)")
            continue
        exception = exceptions.get(target_id)
        allowed_min = 0x0303 if exception == "TLSv1.2" else FLOOR_MIN
        if entry.get("tls12") and allowed_min > 0x0303:
            verdict_rows.append({"id": target_id, "kind": "below-floor",
                                 "accepted": "TLSv1.2"})
            failures.append(
                f"{target_id}: accepts TLSv1.2 below the {FLOOR} floor"
                + ("" if not exception else " (no exception applies)"))
            continue
        if not entry.get("tls13"):
            verdict_rows.append({"id": target_id, "kind": "below-floor",
                                 "accepted": "none"})
            failures.append(f"{target_id}: does not accept TLSv1.3")
            continue
        verdict_rows.append({"id": target_id, "kind": "pass",
                             "exception": exception or None})

    policy_revision = str(args.policy.stat().st_size) + "-" + str(args.policy.stat().st_mtime_ns)
    verdict = {
        "build": args.build_sha,
        "policy_revision": args.policy.read_text().count("\n"),
        "policy_file": str(args.policy),
        "floor": FLOOR,
        "passed": not failures,
        "targets": verdict_rows,
    }
    print(json.dumps(verdict, indent=2))
    if failures:
        print("TLS floor evaluation FAILED:", file=sys.stderr)
        for failure in failures:
            print(f"  - {failure}", file=sys.stderr)
        sys.exit(1)
    print(f"TLS floor evaluation passed ({len(verdict_rows)} targets)", file=sys.stderr)


if __name__ == "__main__":
    main()
