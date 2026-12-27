#!/usr/bin/env python3
"""Render docs/security/tls-compliance.md from tls-policy.yaml (OSAC-8702).

The published table is derived state: this generator reads
docs/security/tls-policy.yaml and rewrites the table section of
tls-compliance.md between the BEGIN/END markers. Hand edits inside the
markers are overwritten; edits outside them are preserved.

Modes:
  render  regenerate the table in place (default)
  check   regenerate in memory and fail if the file would change

Run: python3 tools/render_tls_compliance.py [render|check]
"""

from __future__ import annotations

import pathlib
import sys

import yaml

ROOT = pathlib.Path(__file__).resolve().parents[1]
POLICY = ROOT / "docs/security/tls-policy.yaml"
TABLE = ROOT / "docs/security/tls-compliance.md"

BEGIN = "<!-- tls-compliance:BEGIN (generated from tls-policy.yaml; edit the YAML, not this block) -->"
END = "<!-- tls-compliance:END -->"

HEADER = """# OSAC TLS compliance statement

OSAC enforces a TLS 1.3 floor on every OSAC-owned endpoint and outbound
client. The exceptions below are the complete list: each was approved on
its own evidence, carries its actual minimum, reason and owner, and is
drift-checked in CI against the runtime registrations and the machine-
readable policy (docs/security/tls-policy.yaml).

| Target | Approved minimum | Reason | Owner |
|---|---|---|---|
"""


def render_table() -> str:
    policy = yaml.safe_load(POLICY.read_text())
    lines = [HEADER]
    for entry in policy.get("exceptions") or []:
        lines.append(
            f"| {entry['target']} | {entry['minimum']} | "
            f"{entry['reason'].strip()} | {entry['owner']} |\n"
        )
    return "".join(lines)


def main() -> None:
    mode = sys.argv[1] if len(sys.argv) > 1 else "render"
    block = BEGIN + "\n" + render_table() + END
    if TABLE.exists():
        content = TABLE.read_text()
        if BEGIN in content and END in content:
            before, rest = content.split(BEGIN, 1)
            _, after = rest.split(END, 1)
            rendered = before + block + after
        else:
            rendered = block + "\n"
    else:
        rendered = block + "\n"

    if mode == "check":
        current = TABLE.read_text() if TABLE.exists() else ""
        if current != rendered:
            print("tls-compliance.md is out of date with tls-policy.yaml; "
                  "run tools/render_tls_compliance.py", file=sys.stderr)
            sys.exit(1)
        print("tls-compliance: up to date")
        return

    TABLE.write_text(rendered)
    print(f"tls-compliance: rendered to {TABLE.relative_to(ROOT)}")


if __name__ == "__main__":
    main()
