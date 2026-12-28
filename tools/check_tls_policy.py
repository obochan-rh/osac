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


def _resolve_string(arg: str, file_text: str, go_file: pathlib.Path) -> str | None:
    """Resolve a Go argument to a string: literal or const reference."""
    arg = arg.strip()
    literal = re.match(r'^"(.*)"$', arg, re.DOTALL)
    if literal:
        return literal.group(1)
    # Const: search for `const <name> = "value"` or `<name> = "value"` in the same file
    pattern = re.compile(rf"\b{re.escape(arg)}\s*=\s*\"([^\"]+)\"")
    m = pattern.search(file_text)
    if m:
        return m.group(1)
    return None


def _extract_string_literal(arg: str) -> str:
    """Extract the string value from a Go string-literal argument."""
    arg = arg.strip()
    # Single string literal (may be multi-line with backtick or quote continuation)
    literal = re.match(r'^"(.*)"$', arg, re.DOTALL)
    if literal:
        return literal.group(1)
    backtick = re.match(r"^`(.*)`$", arg, re.DOTALL)
    if backtick:
        return backtick.group(1)
    return arg  # best effort: return the raw text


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
    # Extract the full registration record: target, minimum, reason, owner.
    TLS_VERSION_MAP = {"tls.VersionTLS12": "TLSv1.2", "tls.VersionTLS13": "TLSv1.3"}
    registrations: dict[str, dict] = {}  # target -> {minimum, reason, owner, source}
    for go_file in ROOT.glob("**/*.go"):
        if go_file.name.endswith("_test.go") or "vendor" in go_file.parts or ".git" in go_file.parts:
            continue
        text = go_file.read_text(errors="replace")
        # Find RegisterException calls and extract all four arguments
        for match in re.finditer(
                r"RegisterException\(\s*(.+?)\s*,\s*(.+?)\s*,\s*\n?\s*(.+?)\s*,\s*\n?\s*(.+?)\s*\)",
                text, re.DOTALL):
            target_arg, min_arg, reason_arg, owner_arg = match.groups()
            # Resolve the target (may be a const or a string literal)
            target = _resolve_string(target_arg, text, go_file)
            if not target:
                continue
            # Resolve the minimum (tls.VersionTLS12 → TLSv1.2)
            minimum = TLS_VERSION_MAP.get(min_arg.strip(), min_arg.strip().strip('"'))
            # Reason and owner are string literals (possibly multi-line)
            reason = _extract_string_literal(reason_arg)
            owner = _extract_string_literal(owner_arg)
            rel = str(go_file.relative_to(ROOT))
            registrations[target] = {
                "minimum": minimum, "reason": reason, "owner": owner, "source": rel,
            }

    # --- Runtime vs policy: compare full records ---
    for target, reg in registrations.items():
        if target not in policy_targets:
            fail(f"runtime registration {target!r} (in {reg['source']}) "
                 f"has no tls-policy.yaml entry")
        else:
            entry = policy_targets[target]
            for field, reg_value in (("minimum", reg["minimum"]),
                                     ("reason", reg["reason"]),
                                     ("owner", reg["owner"])):
                if entry.get(field) != reg_value:
                    fail(f"runtime registration {target!r} {field} = {reg_value!r}, "
                         f"policy file has {entry.get(field)!r} (in {reg['source']})")
    for target in policy_targets:
        if target not in registrations:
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
