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
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/IBM/sarama"

	"github.com/osac-project/osac/fulfillment-service/internal/trust"
	"github.com/osac-project/osac/pkg/tlsconfig"
	"github.com/osac-project/osac/pkg/tlsconfig/tlstest"
)

// TestConfigureTLSRefusesTLS12OnlyPeer proves the kafka tool's sarama TLS
// config, built through the real builder path (SetCAPool -> configureTLS),
// refuses a TLS 1.2-only peer and completes a TLS 1.3 handshake
// (OSAC-8702, TC-FR4-03 fulfillment row; broker-level rejection is covered
// by the real-broker component integration suites).
func TestConfigureTLSRefusesTLS12OnlyPeer(t *testing.T) {
	cert := tlstest.SelfSignedCert(t)
	der := cert.Certificate[0]
	pool := x509.NewCertPool()
	if leaf, err := x509.ParseCertificate(der); err != nil {
		t.Fatal(err)
	} else {
		pool.AddCert(leaf)
	}

	caFile := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(caFile, pem.EncodeToMemory(&pem.Block{
		Type: "CERTIFICATE", Bytes: der,
	}), 0o600); err != nil {
		t.Fatal(err)
	}
	caPool, err := trust.NewCertPool().SetLogger(slog.Default()).AddFile(caFile).Build()
	if err != nil {
		t.Fatal(err)
	}

	builder := NewTool().SetLogger(slog.Default()).SetCAPool(caPool)
	sc := sarama.NewConfig()
	builder.configureTLS(sc)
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
