# SPDX-License-Identifier: Apache-2.0
"""E2E rate-limit journey (OSAC-4385, task OSAC-9720).

Deployed stack with a low rate limit via Helm values. One client hammers
a public route past the limit: 429 with Retry-After, health endpoint
stays 200, client recovers after the delay.

Multi-source-IP traffic is intentionally not covered: each real client
is one source IP; per-key isolation is proven at the unit tier (see
internal/ratelimit/interceptor_test.go).
"""

from __future__ import annotations

import time

import pytest
import requests

from tests.e2e.core.runner import env, poll_until

pytestmark = [pytest.mark.sanity, pytest.mark.reference_common]

# The rate limit for the test: low enough to trigger quickly.
RATE_LIMIT_RATE = 2  # req/s
RATE_LIMIT_BURST = 2  # burst of 2


def test_rate_limit_429_with_retry_after(fulfillment_address: str) -> None:
    """A client exceeding the rate limit gets 429 + Retry-After."""
    base_url = f"https://{fulfillment_address}"

    # Exhaust the burst (burst=2 means 2 requests pass before throttling).
    session = requests.Session()
    session.verify = False  # dev cluster self-signed certs

    for _ in range(RATE_LIMIT_BURST):
        resp = session.get(f"{base_url}/osac.public.v1.Capabilities/Get", timeout=5)
        # These should succeed (within the burst).
        assert resp.status_code in (200, 401), (
            f"burst request returned {resp.status_code}, expected 200/401"
        )

    # The next request should be rate-limited (429 + Retry-After).
    resp = session.get(f"{base_url}/osac.public.v1.Capabilities/Get", timeout=5)
    assert resp.status_code == 429, (
        f"expected 429 after burst exhausted, got {resp.status_code}"
    )
    retry_after = resp.headers.get("Retry-After")
    assert retry_after is not None, "expected Retry-After header on 429"
    assert int(retry_after) >= 1, f"Retry-After = {retry_after!r}, want >= 1"

    # Wait for the token to refill, then verify recovery.
    delay = int(retry_after) + 1
    time.sleep(delay)
    resp = session.get(f"{base_url}/osac.public.v1.Capabilities/Get", timeout=5)
    assert resp.status_code in (200, 401), (
        f"post-recovery request returned {resp.status_code}, expected 200/401"
    )


def test_rate_limit_health_stays_200(fulfillment_address: str) -> None:
    """The health endpoint stays 200 even while the API is throttled."""
    base_url = f"https://{fulfillment_address}"
    session = requests.Session()
    session.verify = False

    # Exhaust the default bucket (hammer the API).
    for _ in range(10):
        session.get(f"{base_url}/osac.public.v1.Capabilities/Get", timeout=5)

    # The health endpoint uses the anonymous bucket (higher limit) and
    # should still respond 200.
    resp = session.get(f"{base_url}/healthz", timeout=5)
    assert resp.status_code == 200, (
        f"health endpoint returned {resp.status_code} while API throttled"
    )


def test_rate_limit_recovery_after_delay(fulfillment_address: str) -> None:
    """The client recovers after the Retry-After delay."""
    base_url = f"https://{fulfillment_address}"
    session = requests.Session()
    session.verify = False

    # Exhaust the burst.
    for _ in range(RATE_LIMIT_BURST + 5):
        session.get(f"{base_url}/osac.public.v1.Capabilities/Get", timeout=5)

    # Verify we're throttled.
    resp = session.get(f"{base_url}/osac.public.v1.Capabilities/Get", timeout=5)
    assert resp.status_code == 429

    # Wait for recovery.
    retry_after = int(resp.headers.get("Retry-After", "2"))
    time.sleep(retry_after + 1)

    # Verify recovery.
    resp = session.get(f"{base_url}/osac.public.v1.Capabilities/Get", timeout=5)
    assert resp.status_code in (200, 401), (
        f"expected recovery after {retry_after + 1}s, got {resp.status_code}"
    )
