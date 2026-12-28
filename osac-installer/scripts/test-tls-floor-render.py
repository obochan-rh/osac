#!/usr/bin/env -S uv run --script
# /// script
# requires-python = ">=3.11"
# dependencies = ["pyyaml==6.0.2"]
# ///
"""Offline Helm render checks for the OSAC TLS floor (OSAC-8702).

Renders the osac-infra chart with the bundled services enabled and
asserts each service's TLS-floor setting is present:

- Keycloak: KC_HTTPS_PROTOCOLS=TLSv1.3 (the JRE silently ignores
  unsupported values, so the effective floor is verified by the CI scan;
  this check pins the rendered intent).
- PostgreSQL: ssl_min_protocol_version = 'TLSv1.3' in server.conf.
- OpenBao: tls_min_version = "tls13" in the listener HCL.
- Kafka (Strimzi): ssl.enabled.protocols and ssl.protocol = TLSv1.3 in
  spec.kafka.config (an allowed ssl.* exception in Strimzi).

Run: uv run --script scripts/test-tls-floor-render.py
"""

from __future__ import annotations

import pathlib
import subprocess
import tempfile

import yaml

INSTALLER = pathlib.Path(__file__).resolve().parents[1]
INFRA_CHART = INSTALLER / "charts/osac-infra"


def render(*args: str) -> list[dict]:
    command = ["helm", "template", "osac-infra", *args]
    result = subprocess.run(command, check=False, capture_output=True, text=True)
    if result.returncode:
        raise RuntimeError(f"Helm render failed: {' '.join(command)}\n{result.stderr}")
    return [doc for doc in yaml.safe_load_all(result.stdout) if isinstance(doc, dict)]


def check_keycloak(docs: list[dict]) -> None:
    matches = [d for d in docs if d.get("kind") == "Deployment"
               and d.get("metadata", {}).get("name", "").startswith("keycloak")
               and "database" not in d.get("metadata", {}).get("name", "")]
    assert matches, "expected a Keycloak deployment"
    env = matches[0]["spec"]["template"]["spec"]["containers"][0]["env"]
    protocols = [e for e in env if e["name"] == "KC_HTTPS_PROTOCOLS"]
    assert protocols, "KC_HTTPS_PROTOCOLS missing from the Keycloak deployment"
    assert len(protocols) == 1, (
        f"KC_HTTPS_PROTOCOLS appears {len(protocols)} times — "
        f"keycloak.extraEnv must not override the TLS floor setting")
    assert protocols[0]["value"] == "TLSv1.3", f"KC_HTTPS_PROTOCOLS = {protocols[0]['value']!r}"


def check_postgres(docs: list[dict]) -> None:
    matches = [d for d in docs if d.get("kind") == "ConfigMap"
               and "server.conf" in (d.get("data") or {})]
    assert matches, "expected PostgreSQL server.conf ConfigMaps"
    for cm in matches:
        conf = cm["data"]["server.conf"]
        assert "ssl_min_protocol_version = 'TLSv1.3'" in conf, \
            f"ssl_min_protocol_version missing from {cm['metadata']['name']}:\n{conf}"


def check_openbao(docs: list[dict]) -> None:
    matches = [d for d in docs if d.get("kind") == "ConfigMap"
               and any("listener" in str(v) for v in (d.get("data") or {}).values())]
    bao = [d for d in matches if any('tls_min_version = "tls13"' in str(v)
                                     for v in (d.get("data") or {}).values())]
    assert bao, "expected the bundled OpenBao config with tls_min_version = \"tls13\""


def check_kafka(docs: list[dict]) -> None:
    matches = [d for d in docs if d.get("kind") == "ConfigMap"
               and d.get("metadata", {}).get("name") == "osac-infra-kafka-config"]
    assert matches, "expected the osac-infra-kafka-config ConfigMap"
    cluster_docs = [d for d in yaml.safe_load_all(matches[0]["data"]["kafka-cluster.yaml"])
                    if isinstance(d, dict)]
    kafka = next(d for d in cluster_docs if d.get("kind") == "Kafka")
    assert kafka["kind"] == "Kafka", f"unexpected kind {kafka.get('kind')!r}"
    cfg = kafka["spec"]["kafka"]["config"]
    assert cfg.get("ssl.enabled.protocols") == "TLSv1.3", \
        f"ssl.enabled.protocols = {cfg.get('ssl.enabled.protocols')!r}"
    assert cfg.get("ssl.protocol") == "TLSv1.3", f"ssl.protocol = {cfg.get('ssl.protocol')!r}"


def main() -> None:
    with tempfile.TemporaryDirectory(prefix="tls-floor-chart-") as temp_dir:
        # Stage a minimal chart (the osac-infra chart declares optional
        # dependencies that are not vendored; other render tests stage the
        # needed templates the same way).
        import shutil
        chart = pathlib.Path(temp_dir) / "osac-infra"
        templates = chart / "templates"
        templates.mkdir(parents=True)
        (chart / "Chart.yaml").write_text(
            "apiVersion: v2\nname: osac-infra\ntype: application\nversion: 0.0.1\n",
            encoding="utf-8",
        )
        shutil.copy2(INFRA_CHART / "values.yaml", chart / "values.yaml")
        shutil.copy2(INFRA_CHART / "templates/_helpers.tpl", templates / "_helpers.tpl")
        for name in ("kafka.yaml", "bundled-openbao.yaml", "bundled-postgres.yaml"):
            shutil.copy2(INFRA_CHART / "templates" / name, templates / name)
        kc = templates / "keycloak"
        kc.mkdir()
        shutil.copy2(INFRA_CHART / "templates/keycloak/resources.yaml", kc / "resources.yaml")
        # The Keycloak templates read files/server.conf via .Files.Get
        files_dir = chart / "files"
        files_dir.mkdir()
        shutil.copy2(INFRA_CHART / "files/server.conf", files_dir / "server.conf")

        docs = render(
            str(chart),
            "--set", "keycloak.enabled=true",
            "--set", "keycloak.devFixtures.enabled=true",
            "--set", "keycloak.mcpResourceURL=https://mcp.example/",
            "--set", "bundledPostgres.enabled=true",
            "--set", "bundledVault.enabled=true",
            "--set", "bundledVault.keycloakIssuerUrl=https://keycloak.example/",
            "--set", "kafka.enabled=true",
            "--set", "kafka.replicas=1",
        )
        check_keycloak(docs)
        check_postgres(docs)
        check_openbao(docs)
        check_kafka(docs)
    print("tls-floor-render: OK")


if __name__ == "__main__":
    main()
