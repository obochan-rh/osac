#!/usr/bin/env python3
"""OSAC TLS policy drift check (OSAC-8702).

Compares the three surfaces that must never disagree and fails loudly on
any mismatch:

1. docs/security/tls-policy.yaml — schema-validated: fixed TLSv1.3 floor,
   every exception entry complete (target, minimum, reason, owner).
2. Runtime RegisterException call sites in Go sources — every policy
   entry must have a matching call, and every call's target must have a
   policy entry (an orphan registration is a drift the CI gate rejects).
3. docs/security/tls-compliance.md — the published table must list every
   policy entry (rendered by the generator; a hand edit that diverges
   fails here).

Run: python3 tools/check_tls_policy.py  (from the repo root)
"""

from __future__ import annotations

import pathlib
import re
import sys

import yaml

ROOT = pathlib.Path(__file__).resolve().parents[1]
POLICY = ROOT / "docs/security/tls-policy.yaml"
TABLE = ROOT / "docs/security/tls-compliance.md"

VALID_MINIMA = {"TLSv1.3", "TLSv1.2"}


def fail(msg: str) -> None:
    print(f"tls-policy drift: {msg}", file=sys.stderr)
    sys.exit(1)


def main() -> None:
    policy = yaml.safe_load(POLICY.read_text())

    # --- Schema validation ---
    if policy.get("floor") != "TLSv1.3":
        fail(f"floor must be TLSv1.3, got {policy.get('floor')!r}")
    entries = policy.get("exceptions") or []
    policy_targets: dict[str, dict] = {}
    for entry in entries:
        for field in ("target", "minimum", "reason", "owner"):
            value = (entry.get(field) or "").strip() if isinstance(entry.get(field), str) else entry.get(field)
            if not value:
                fail(f"exception entry {entry.get('target')!r} missing {field}")
        if entry["minimum"] not in VALID_MINIMA:
            fail(f"entry {entry['target']!r} minimum {entry['minimum']!r} not in {sorted(VALID_MINIMA)}")
        if entry["target"] in policy_targets:
            fail(f"duplicate policy entry for target {entry['target']!r}")
        policy_targets[entry["target"]] = entry

    # --- Runtime call sites (registration is string-literal keyed) ---
    call_sites: dict[str, str] = {}
    for go_file in ROOT.glob("**/*.go"):
        if any(part in go_file.parts for part in ("_test.go", "vendor", ".git")):
            continue
        if go_file.name.endswith("_test.go"):
            continue
        text = go_file.read_text(errors="replace")
        for match in re.finditer(r"RegisterException\(\s*([\w.]+)\s*,", text):
            arg = match.group(1)
            literal = re.match(r'^"(.*)"$', arg)
            target = literal.group(1) if literal else arg  # const: resolved below
            call_sites.setdefault(target, str(go_file.relative_to(ROOT)))

    # Resolve const-referenced targets via their defining line.
    resolved: dict[str, str] = {}
    for target, path in call_sites.items():
        if target.startswith('"'):
            resolved[target.strip('"')] = path
        else:
            pattern = re.compile(
                rf"\b(?:const\s+)?{re.escape(target)}\s*=\s*\"([^\"]+)\"")
            for go_file in ROOT.glob("**/*.go"):
                if go_file.name.endswith("_test.go") or "vendor" in go_file.parts:
                    continue
                m = pattern.search(go_file.read_text(errors="replace"))
                if m:
                    resolved[m.group(1)] = path
                    break

    # --- Runtime vs policy ---
    for target in resolved:
        if target not in policy_targets:
            fail(f"runtime registration {target!r} (registered in {resolved[target]}) "
                 f"has no tls-policy.yaml entry")
    for target in policy_targets:
        if target not in resolved:
            fail(f"tls-policy.yaml entry {target!r} has no runtime RegisterException call")

    # --- Published table ---
    if TABLE.exists():
        table = TABLE.read_text()
        for target in policy_targets:
            if target not in table:
                fail(f"published table tls-compliance.md does not list {target!r}")
    # A missing table is not a drift here: the renderer (2.02) creates it.

    print(f"tls-policy check: OK ({len(policy_targets)} exception(s), floor TLSv1.3)")


if __name__ == "__main__":
    main()
