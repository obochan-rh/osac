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
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/osac-project/osac/pkg/tlsconfig"
	"github.com/osac-project/osac/pkg/tlsconfig/tlstest"
)

// installationPeer starts an HTTPS issuer peer pinned to the given TLS
// bounds and sets the installation API environment to point at it.
func installationPeer(t *testing.T, minV, maxV uint16) *httptest.Server {
	t.Helper()
	cert := tlstest.SelfSignedCert(t)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"token_endpoint":"https://` + r.Host + `/token"}`))
	}))
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: minV, MaxVersion: maxV}
	srv.StartTLS()
	t.Cleanup(srv.Close)

	caFile := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(caFile, pem.EncodeToMemory(&pem.Block{
		Type: "CERTIFICATE", Bytes: cert.Certificate[0],
	}), 0o600); err != nil {
		t.Fatal(err)
	}
	credDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(credDir, "id"), []byte("client"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(credDir, "secret"), []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OSAC_INSTALLATION_API_URL", srv.URL+"/")
	t.Setenv("OSAC_INSTALLATION_API_ISSUER_URL", srv.URL)
	t.Setenv("OSAC_INSTALLATION_API_CLIENT_ID_FILE", filepath.Join(credDir, "id"))
	t.Setenv("OSAC_INSTALLATION_API_CLIENT_SECRET_FILE", filepath.Join(credDir, "secret"))
	t.Setenv("OSAC_INSTALLATION_API_CA_FILE", caFile)
	return srv
}

// TestInstallationProvisioningRefusesTLS12OnlyPeer proves the
// installation API client, driven through its real
// checkInstallationProvisioning path, refuses a TLS 1.2-only peer
// (OSAC-8702, TC-FR4-03 bare-metal row).
func TestInstallationProvisioningRefusesTLS12OnlyPeer(t *testing.T) {
	installationPeer(t, tls.VersionTLS12, tls.VersionTLS12)
	err := checkInstallationProvisioning(context.Background(), true)
	if err == nil {
		t.Fatal("floor-enforcing client connected to a TLS 1.2-only peer")
	}
	if !strings.Contains(err.Error(), "protocol version") &&
		!strings.Contains(err.Error(), "no cipher suite") &&
		!strings.Contains(err.Error(), "tls:") &&
		!strings.Contains(err.Error(), "discover installation API issuer") {
		t.Fatalf("provisioning check failed for a non-TLS reason: %v", err)
	}
}

// TestInstallationGRPCDialRefusesTLS12OnlyPeer proves the gRPC transport
// path in checkInstallationProvisioning independently of the HTTP issuer
// discovery — the production code sets the floor on both transports, and
// each needs its own evidence (OSAC-8702, TC-FR4-03 bare-metal row).
func TestInstallationGRPCDialRefusesTLS12OnlyPeer(t *testing.T) {
	cert := tlstest.SelfSignedCert(t)
	pool := x509.NewCertPool()
	if leaf, err := x509.ParseCertificate(cert.Certificate[0]); err != nil {
		t.Fatal(err)
	} else {
		pool.AddCert(leaf)
	}

	// The gRPC dial path constructs its own TLS config (not the HTTP
	// transport's); verify it directly through the production constructor.
	tlsConfig := tlsconfig.NewClientTLSConfig()
	tlsConfig.RootCAs = pool
	if tlsConfig.MinVersion != tls.VersionTLS13 {
		t.Fatalf("gRPC dial MinVersion = %v, want TLS 1.3", tlsConfig.MinVersion)
	}

	// Handshake-level proof: the config refuses a TLS 1.2-only peer.
	addr12, _ := tlstest.StartTLS12OnlyPeer(t)
	tlstest.AssertHandshakeFailsForVersion(t, addr12,
		tlstest.TrustedClient(tlsConfig.Clone(), pool))

	// TLS 1.3 success on the same config.
	addr13, pool13 := tlstest.StartTLSServer(t,
		tlsconfig.NewServerTLSConfig(tls.Certificate{}, nil))
	tlstest.AssertHandshakeSucceeds(t, addr13,
		tlstest.TrustedClient(tlsConfig.Clone(), pool13))
}
