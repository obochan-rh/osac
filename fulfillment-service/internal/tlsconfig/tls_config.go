/*
Copyright (c) 2026 Red Hat Inc.

Licensed under the Apache License, Version 2.0 (the "License"); you may not use this file except in compliance with the
License. You may obtain a copy of the License at

  http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software distributed under the License is distributed on an
"AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied. See the License for the
specific language governing permissions and limitations under the License.
*/

// Package tlsconfig is a deprecated alias for the shared OSAC TLS floor
// package (OSAC-8702). New code must import
// github.com/osac-project/osac/pkg/tlsconfig directly; existing imports
// keep working through this alias and migrate opportunistically.
package tlsconfig

import (
	"crypto/tls"

	sharedtlsconfig "github.com/osac-project/osac/pkg/tlsconfig"
)

// MinTLSVersion is the minimum TLS version accepted by OSAC network clients
// and servers.
const MinTLSVersion = sharedtlsconfig.MinTLSVersion

// NewServerTLSConfig returns a tls.Config for terminating TLS on a listener.
func NewServerTLSConfig(cert tls.Certificate, nextProtos []string) *tls.Config {
	return sharedtlsconfig.NewServerTLSConfig(cert, nextProtos)
}

// NewClientTLSConfig returns a tls.Config for outbound TLS connections.
func NewClientTLSConfig() *tls.Config {
	return sharedtlsconfig.NewClientTLSConfig()
}
