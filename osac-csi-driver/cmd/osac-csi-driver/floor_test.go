/*
Copyright (c) 2026 Red Hat Inc.

Licensed under the Apache License, Version 2.0 (the "License"); you may not use this file except in compliance with the
License. You may obtain a copy of the License at

  http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software distributed under the License is distributed on an
"AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied. See the License for the
specific language governing permissions and limitations under the License.
*/

package main

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"testing"

	"github.com/osac-project/osac/pkg/tlsconfig"
	"github.com/osac-project/osac/pkg/tlsconfig/tlstest"
)

// TestFulfillmentTLSConfigHandshakeRefusesTLS12OnlyPeer proves the CSI
// fulfillment client config, built through its real constructor, refuses
// a TLS 1.2-only peer and completes a TLS 1.3 handshake (OSAC-8702,
// TC-FR4-03 CSI row).
func TestFulfillmentTLSConfigHandshakeRefusesTLS12OnlyPeer(t *testing.T) {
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

	cfg, err := fulfillmentTLSConfig(caFile, false)
	if err != nil {
		t.Fatalf("config construction failed: %v", err)
	}

	addr12, _ := tlstest.StartTLS12OnlyPeer(t)
	tlstest.AssertHandshakeFailsForVersion(t, addr12, tlstest.TrustedClient(cfg, pool))

	addr13, pool13 := tlstest.StartTLSServer(t, tlsconfig.NewServerTLSConfig(tls.Certificate{}, nil))
	tlstest.AssertHandshakeSucceeds(t, addr13, tlstest.TrustedClient(cfg, pool13))

	// The vendor config (insecure flag user-controlled) keeps the floor.
	vendorCfg := newTLSConfig(false)
	if vendorCfg.MinVersion != tls.VersionTLS13 {
		t.Errorf("vendor config MinVersion = %v, want TLS 1.3", vendorCfg.MinVersion)
	}
}
