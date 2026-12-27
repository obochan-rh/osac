# SPDX-License-Identifier: Apache-2.0
"""TLS floor scan against the installed platform (OSAC-8702, task 4.01).

Applies the in-cluster TLS probe Job over the checked-in target list,
evaluates the results against docs/security/tls-policy.yaml, and fails the
run on any below-floor, unreachable, or inconclusive target without a
matching exception entry. The results and verdict JSONs are written to
the workspace root for retention as workflow evidence, tagged with the
deployed build SHA and the policy revision.
"""

from __future__ import annotations

import os

import pytest

from tests.e2e.core.k8s_client import K8sClient
from tests.e2e.core.tls_scan import run_tls_scan

pytestmark = [pytest.mark.sanity, pytest.mark.reference_common]


def test_tls_floor_scan(k8s_hub_client: K8sClient) -> None:
    build_sha = os.environ.get("GITHUB_SHA", "unknown")
    verdict = run_tls_scan(build_sha=build_sha, k8s=k8s_hub_client)
    assert verdict.passed, (
        "TLS floor evaluation failed; see tls-scan-verdict.json:\n"
        f"{verdict.verdict}"
    )
