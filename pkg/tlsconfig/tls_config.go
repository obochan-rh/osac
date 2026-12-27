/*
Copyright (c) 2026 Red Hat Inc.

Licensed under the Apache License, Version 2.0 (the "License"); you may not use this file except in compliance with the
License. You may obtain a copy of the License at

  http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software distributed under the License is distributed on an
"AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied. See the License for the
specific language governing permissions and limitations under the License.
*/

// Package tlsconfig provides the shared TLS floor for OSAC network clients
// and servers. Every OSAC-owned tls.Config must take its minimum version
// from this package; hand-rolled MinVersion values are a compliance drift
// the CI policy gate rejects.
package tlsconfig

import "crypto/tls"

// MinTLSVersion is the minimum TLS version accepted by OSAC network clients
// and servers.
const MinTLSVersion = tls.VersionTLS13

// exceptionEntry is the approved exception record for one target. The
// registry is the Go-side view of docs/security/tls-policy.yaml; CI
// drift-checks the runtime settings, the policy file, and the published
// compliance table against each other.
type exceptionEntry struct {
	minimum uint16
	reason  string
	owner   string
}

// registry maps approved target IDs to their exception entries. Entries
// are added via RegisterException at package init time from the target's
// owning component; NewExceptionTLSConfig refuses unregistered targets.
// The CI drift check against the planned tls-policy.yaml is delivered by
// the exception-policy story (OSAC-8702).
var registry = map[string]exceptionEntry{}

// RegisterException records an approved exception for one target ID. It
// must match the target's entry in tls-policy.yaml; there is no fallback:
// an unregistered ID passed to NewExceptionTLSConfig panics so the drift
// surfaces in tests instead of silently lowering the floor at runtime.
func RegisterException(targetID string, minimum uint16, reason, owner string) {
	registry[targetID] = exceptionEntry{minimum: minimum, reason: reason, owner: owner}
}

// ExceptionRecord is one approved exception as check tooling sees it.
type ExceptionRecord struct {
	Minimum uint16
	Reason  string
	Owner   string
}

// Exception returns one approved exception entry. It exists so check
// tooling and tests can introspect the registry; ok is false when the
// target has no registered exception.
func Exception(targetID string) (record ExceptionRecord, ok bool) {
	entry, ok := registry[targetID]
	return ExceptionRecord{Minimum: entry.minimum, Reason: entry.reason, Owner: entry.owner}, ok
}

// Exceptions returns a copy of every approved exception entry. It exists
// so the CI drift check can compare the runtime registrations against
// tls-policy.yaml without reaching into private state.
func Exceptions() map[string]ExceptionRecord {
	out := make(map[string]ExceptionRecord, len(registry))
	for k, v := range registry {
		out[k] = ExceptionRecord{Minimum: v.minimum, Reason: v.reason, Owner: v.owner}
	}
	return out
}

// NewServerTLSConfig returns a tls.Config for terminating TLS on a listener.
func NewServerTLSConfig(cert tls.Certificate, nextProtos []string) *tls.Config {
	return &tls.Config{
		Certificates: []tls.Certificate{cert},
		NextProtos:   nextProtos,
		MinVersion:   MinTLSVersion,
	}
}

// NewServerTLSConfigFromLoader returns a tls.Config for a listener whose
// certificate is resolved lazily by getCertificate (e.g. loaded from disk
// per connection). The static certificate list stays unset so Go always
// consults the loader — with an entry in Certificates, connections that
// carry no server name would serve that entry and never call the loader.
func NewServerTLSConfigFromLoader(
	getCertificate func(*tls.ClientHelloInfo) (*tls.Certificate, error),
	nextProtos []string,
) *tls.Config {
	return &tls.Config{
		GetCertificate: getCertificate,
		NextProtos:     nextProtos,
		MinVersion:     MinTLSVersion,
	}
}

// NewClientTLSConfig returns a tls.Config for outbound TLS connections.
func NewClientTLSConfig() *tls.Config {
	return &tls.Config{
		MinVersion: MinTLSVersion,
	}
}

// NewExceptionTLSConfig returns a client tls.Config whose minimum version
// is the approved exception for targetID. It changes the minimum only for
// that target and is never a fallback after a failed connection: the
// caller must use it from the start when talking to the excepted target.
func NewExceptionTLSConfig(targetID string) *tls.Config {
	entry, ok := registry[targetID]
	if !ok {
		panic("tlsconfig: no approved exception for target " + targetID)
	}
	return &tls.Config{
		MinVersion: entry.minimum,
	}
}
