/*
Copyright (c) 2026 Red Hat Inc.

Licensed under the Apache License, Version 2.0 (the "License"); you may not use this file except in compliance with the
License. You may obtain a copy of the License at

  http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software distributed under the License is distributed on an
"AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied. See the License for the
specific language governing permissions and limitations under the License.
*/

package tlsconfig_test

import (
	"crypto/tls"
	"testing"

	"github.com/osac-project/osac/pkg/tlsconfig"
)

func TestServerConfigEnforcesFloor(t *testing.T) {
	cfg := tlsconfig.NewServerTLSConfig(tls.Certificate{}, []string{"h2"})
	if cfg.MinVersion != tls.VersionTLS13 {
		t.Errorf("server MinVersion = %v, want TLS 1.3", cfg.MinVersion)
	}
}

func TestClientConfigEnforcesFloor(t *testing.T) {
	cfg := tlsconfig.NewClientTLSConfig()
	if cfg.MinVersion != tls.VersionTLS13 {
		t.Errorf("client MinVersion = %v, want TLS 1.3", cfg.MinVersion)
	}
}

func TestExceptionConfigUsesApprovedMinimum(t *testing.T) {
	tlsconfig.RegisterException(
		"bmc-client",
		tls.VersionTLS12,
		"fielded BMC firmware includes TLS 1.2-only implementations",
		"bare-metal team",
	)
	cfg := tlsconfig.NewExceptionTLSConfig("bmc-client")
	if cfg.MinVersion != tls.VersionTLS12 {
		t.Errorf("exception MinVersion = %v, want TLS 1.2", cfg.MinVersion)
	}
	// The floor itself is unchanged by the exception.
	if tlsconfig.MinTLSVersion != tls.VersionTLS13 {
		t.Errorf("floor = %v, want TLS 1.3", tlsconfig.MinTLSVersion)
	}
}

func TestExceptionConfigPanicsWithoutApprovedEntry(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("NewExceptionTLSConfig without a registered entry did not panic")
		}
	}()
	_ = tlsconfig.NewExceptionTLSConfig("unregistered-target")
}
