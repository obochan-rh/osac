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
	"github.com/osac-project/osac/pkg/tlsconfig/tlstest"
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
		"bmc-redfish",
		tls.VersionTLS12,
		"fielded BMC firmware includes TLS 1.2-only implementations",
		"bare-metal team",
	)
	cfg := tlsconfig.NewExceptionTLSConfig("bmc-redfish")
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

// TestClientRefusesTLS12OnlyPeer is the adversarial-peer assertion the
// component test suites reuse (testplan TC-FR4-03): a client built with
// the shared package must refuse a server offering only TLS 1.2.
func TestClientRefusesTLS12OnlyPeer(t *testing.T) {
	addr, pool := tlstest.StartTLS12OnlyPeer(t)
	tlstest.AssertHandshakeFailsForVersion(t, addr,
		tlstest.TrustedClient(tlsconfig.NewClientTLSConfig(), pool))
}

// TestClientSucceedsTLS13WithTrust proves the refusal above is about the
// version: the same client completes a TLS 1.3 handshake against a
// trusted peer at the floor.
func TestClientSucceedsTLS13WithTrust(t *testing.T) {
	addr, pool := tlstest.StartTLSServer(t, tlsconfig.NewServerTLSConfig(tls.Certificate{}, nil))
	tlstest.AssertHandshakeSucceeds(t, addr,
		tlstest.TrustedClient(tlsconfig.NewClientTLSConfig(), pool))
}

// TestExceptionClientConnectsToTLS12OnlyPeer shows the exception path
// works only through the registered entry, not by default.
func TestExceptionClientConnectsToTLS12OnlyPeer(t *testing.T) {
	tlsconfig.RegisterException(
		"bmc-redfish",
		tls.VersionTLS12,
		"fielded BMC firmware includes TLS 1.2-only implementations",
		"bare-metal team",
	)
	addr, _ := tlstest.StartTLS12OnlyPeer(t)
	tlsconfig.RegisterException(
		"test-exception-target",
		tls.VersionTLS12,
		"test-local exception; production registrations live in their owning components",
		"test",
	)
	exceptionConfig := tlsconfig.NewExceptionTLSConfig("test-exception-target")
	exceptionConfig.InsecureSkipVerify = true //nolint:gosec // self-signed test peer
	conn, err := tls.Dial("tcp", addr, exceptionConfig)
	if err != nil {
		t.Fatalf("excepted client failed to connect to TLS 1.2-only peer: %v", err)
	}
	conn.Close()
}

// TestServerRefusesTLS12Handshake asserts the shared server config
// rejects a below-floor handshake attempt.
func TestServerRefusesTLS12Handshake(t *testing.T) {
	addr, pool := tlstest.StartTLSServer(t, tlsconfig.NewServerTLSConfig(tls.Certificate{}, nil))
	tlstest.AssertHandshakeFailsForVersion(t, addr, tlstest.TrustedClient(&tls.Config{
		MinVersion: tls.VersionTLS12,
		MaxVersion: tls.VersionTLS12,
	}, pool))
}
