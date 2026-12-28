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
        # An ambiguous rejection (cipher_suite or None) is NOT proof of a
        # protocol-version floor — treat it as inconclusive.
        tls13 = entry.get("tls13")
        tls12 = entry.get("tls12")
        tls13_rejection = entry.get("tls13_rejection")
        tls12_rejection = entry.get("tls12_rejection")
        if tls13 is None or tls12 is None:
            verdict_rows.append({"id": target_id, "kind": "inconclusive",
                                 "detail": f"{kind} probe: connection-level failure"})
            failures.append(f"{target_id}: inconclusive result ({kind} probe)")
            continue
        # If the target rejects TLS 1.3 for a non-version reason, that is
        # inconclusive — not proof of the floor.
        if tls13 is False and tls13_rejection not in ("protocol_version", None):
            if tls13_rejection == "cipher_suite":
                verdict_rows.append({"id": target_id, "kind": "inconclusive",
                                     "detail": f"TLS 1.3 probe rejected: {tls13_rejection}"})
                failures.append(
                    f"{target_id}: TLS 1.3 handshake failed with cipher-suite "
                    f"mismatch — ambiguous, not proof of the protocol floor")
                continue
        exception = exceptions.get(target_id)
        allowed_min = 0x0303 if exception == "TLSv1.2" else FLOOR_MIN

        # Check the target meets its approved minimum (floor or exception).
        if allowed_min == FLOOR_MIN and not entry.get("tls13"):
            # Non-excepted target must accept TLS 1.3.
            verdict_rows.append({"id": target_id, "kind": "below-floor",
                                 "accepted": "none"})
            failures.append(f"{target_id}: does not accept TLSv1.3 (the floor)")
            continue
        if allowed_min == 0x0303 and not (entry.get("tls12") or entry.get("tls13")):
            # Excepted target (TLS 1.2 approved) must accept at least TLS 1.2.
            verdict_rows.append({"id": target_id, "kind": "below-floor",
                                 "accepted": "below exception minimum"})
            failures.append(
                f"{target_id}: does not accept TLSv1.2 "
                f"(the approved exception minimum)")
            continue

        # Check the target does not go below its approved minimum.
        if exception == "TLSv1.2" and entry.get("tls12"):
            # An excepted target accepting TLS 1.2 is within its approved
            # minimum — pass, not below-floor. The evaluator must NOT
            # require TLS 1.3 for a target whose approved minimum is 1.2.
            pass
        elif not exception and entry.get("tls12"):
            # Non-excepted target accepting TLS 1.2 is below the floor.
            verdict_rows.append({"id": target_id, "kind": "below-floor",
                                 "accepted": "TLSv1.2"})
            failures.append(
                f"{target_id}: accepts TLSv1.2 below the {FLOOR} floor")
            continue

        verdict_rows.append({"id": target_id, "kind": "pass",
                             "exception": exception or None})

    import hashlib
    policy_digest = hashlib.sha256(args.policy.read_bytes()).hexdigest()[:16]
    verdict = {
        "build": args.build_sha,
        "policy_revision": policy_digest,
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
