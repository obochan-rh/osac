/*
Copyright (c) 2026 Red Hat Inc.

Licensed under the Apache License, Version 2.0 (the "License"); you may not use this file except in compliance with the
License. You may obtain a copy of the License at

  http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software distributed under the License is distributed on an
"AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied. See the License for the
specific language governing permissions and limitations under the License.
*/

package kafka

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"testing"

	"github.com/IBM/sarama"

	"github.com/osac-project/osac/pkg/tlsconfig"
	"github.com/osac-project/osac/pkg/tlsconfig/tlstest"
)

// TestConfigureRefusesTLS12OnlyPeer proves the notifications Kafka
// config, applied through its real entry point (Config.ApplyTo), refuses
// a TLS 1.2-only peer and completes a TLS 1.3 handshake (OSAC-8702,
// TC-FR4-03 metering/notifications row; broker-level rejection is
// covered by the real-broker component integration suites).
func TestConfigureRefusesTLS12OnlyPeer(t *testing.T) {
	cert := tlstest.SelfSignedCert(t)
	pool := x509.NewCertPool()
	if leaf, err := x509.ParseCertificate(cert.Certificate[0]); err != nil {
		t.Fatal(err)
	} else {
		pool.AddCert(leaf)
	}
	caFile := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(caFile, pem.EncodeToMemory(&pem.Block{
		Type: "CERTIFICATE", Bytes: cert.Certificate[0],
	}), 0o600); err != nil {
		t.Fatal(err)
	}

	sc := sarama.NewConfig()
	cfg := Config{TLSEnabled: true, TLSCACert: caFile}
	if err := cfg.ApplyTo(sc); err != nil {
		t.Fatalf("config application failed: %v", err)
	}
	if sc.Net.TLS.Config == nil {
		t.Fatal("expected the sarama TLS config to be set")
	}

	addr12, _ := tlstest.StartTLS12OnlyPeer(t)
	tlstest.AssertHandshakeFailsForVersion(t, addr12,
		tlstest.TrustedClient(sc.Net.TLS.Config.Clone(), pool))

	addr13, pool13 := tlstest.StartTLSServer(t, tlsconfig.NewServerTLSConfig(tls.Certificate{}, nil))
	tlstest.AssertHandshakeSucceeds(t, addr13,
		tlstest.TrustedClient(sc.Net.TLS.Config.Clone(), pool13))
}
