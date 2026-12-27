#!/usr/bin/env python3
"""In-cluster TLS probe for the OSAC TLS scan Job (OSAC-8702, task 4.01).

Probes every target in targets.yaml and writes the consolidated results
JSON to stdout. Two probe kinds:

- ``tls-scan``: attempt a TLS 1.3-only handshake and a TLS 1.2-only
  handshake against the target and record which succeed. This is what
  SSLyze does; this stdlib implementation keeps the scan Job dependency-
  free so the pinned SSLyze image is an optional drop-in replacement.
- ``postgres``: send the Postgres SSLRequest startup message
  (length 8, code 80877103), read the single-byte response ('S' means the
  server is willing to negotiate SSL), then attempt the TLS 1.3/1.2
  handshakes over the same socket pattern.

A target is ``reachable`` when TCP connects. Handshake outcomes set
``tls12``/``tls13``; ``null`` marks an inconclusive probe.

Run: python3 tools/tls-scan/probe.py [--targets targets.yaml]
"""

from __future__ import annotations

import argparse
import json
import pathlib
import socket
import ssl
import struct

SSL_REQUEST = struct.pack("!ii", 8, 80877103)


def handshake(address: str, min_version, max_version, *, postgres: bool) -> bool | None:
    """Attempt one TLS handshake. True/False on a completed negotiation
    attempt; None when the probe could not run (connect/procol error
    before the TLS layer)."""
    host, port = address.rsplit(":", 1)
    try:
        raw = socket.create_connection((host, int(port)), timeout=10)
    except OSError:
        return None
    try:
        if postgres:
            raw.sendall(SSL_REQUEST)
            response = raw.recv(1)
            if response != b"S":
                return False  # server unwilling to negotiate SSL at all
        ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT)
        ctx.check_hostname = False
        ctx.verify_mode = ssl.CERT_NONE
        ctx.minimum_version = min_version
        ctx.maximum_version = max_version
        try:
            with ctx.wrap_socket(raw) as tls_sock:
                return tls_sock.version() is not None
        except (ssl.SSLError, OSError):
            return False
    finally:
        try:
            raw.close()
        except OSError:
            pass


def probe_target(target: dict) -> dict:
    address = target["address"]
    postgres = target.get("kind") == "postgres"
    tls13 = handshake(address, ssl.TLSVersion.TLSv1_3, ssl.TLSVersion.TLSv1_3,
                       postgres=postgres)
    tls12 = handshake(address, ssl.TLSVersion.TLSv1_2, ssl.TLSVersion.TLSv1_2,
                       postgres=postgres)
    return {
        "id": target["id"],
        "kind": target.get("kind", "tls-scan"),
        "address": address,
        "reachable": tls13 is not None or tls12 is not None,
        "tls13": tls13,
        "tls12": tls12,
    }


def main() -> None:
    parser = argparse.ArgumentParser()
    parser.add_argument("--targets", type=pathlib.Path,
                        default=pathlib.Path(__file__).parent / "targets.yaml")
    args = parser.parse_args()

    import yaml
    targets = yaml.safe_load(args.targets.read_text()).get("targets") or []

    results = {t["id"]: probe_target(t) for t in targets}
    print(json.dumps({"targets": results}, indent=2))


if __name__ == "__main__":
    main()
