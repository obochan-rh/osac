<!-- tls-compliance:BEGIN (generated from tls-policy.yaml; edit the YAML, not this block) -->
# OSAC TLS compliance statement

OSAC enforces a TLS 1.3 floor on every OSAC-owned endpoint and outbound
client. The exceptions below are the complete list: each was approved on
its own evidence, carries its actual minimum, reason and owner, and is
drift-checked in CI against the runtime registrations and the machine-
readable policy (docs/security/tls-policy.yaml).

| Target | Approved minimum | Reason | Owner |
|---|---|---|---|
| bmc-redfish | TLSv1.2 | fielded BMC firmware includes TLS 1.2-only implementations; a BMC below this minimum fails provisioning with firmware-upgrade guidance | bare-metal team |
<!-- tls-compliance:END -->
