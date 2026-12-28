# SPDX-License-Identifier: Apache-2.0
"""TLS floor scan — VMaaS collection path (OSAC-8702, task 4.01).

The scan test and its helper live in tests/e2e/core/ (shared across all
service profiles via the reference_common marker). This wrapper ensures
the VMaaS full-install workflow collects and runs it: the reusable
workflow selects tests/e2e/vmaas/ paths, and a file in core/ would not
be collected without this wrapper.
"""

from tests.e2e.core.test_tls_scan import test_tls_floor_scan  # noqa: F401

pytestmark = __import__("pytest").mark.sanity
