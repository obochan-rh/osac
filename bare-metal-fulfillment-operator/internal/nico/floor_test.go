/*
Copyright (c) 2026 Red Hat Inc.

Licensed under the Apache License, Version 2.0 (the "License"); you may not use this file except in compliance with the
License. You may obtain a copy of the License at

  http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software distributed under the License is distributed on an
"AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied. See the License for the
specific language governing permissions and limitations under the License.
*/

package nico

import (
	"crypto/tls"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/osac-project/osac/pkg/tlsconfig/tlstest"
)

// TestClientRefusesTLS12OnlyPeer proves the nico client, built through
// its real constructor (New), enforces the floor with and without a
// custom CA (OSAC-8702, TC-FR4-03 bare-metal row).
func TestClientRefusesTLS12OnlyPeer(t *testing.T) {
	newPeer := func(minV, maxV uint16) *httptest.Server {
		cert := tlstest.SelfSignedCert(t)
		srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNoContent)
		}))
		srv.TLS = &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: minV, MaxVersion: maxV}
		srv.StartTLS()
		t.Cleanup(srv.Close)
		// A CA file trusting this peer, so failures are about the version.
		caFile := filepath.Join(t.TempDir(), "ca.pem")
		if err := os.WriteFile(caFile, pem.EncodeToMemory(&pem.Block{
			Type: "CERTIFICATE", Bytes: cert.Certificate[0],
		}), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("OSAC_TEST_NICO_CA_FILE", caFile)
		return srv
	}

	// With a custom CA: the floor applies (RootCAs conditional, minimum not).
	peer13 := newPeer(tls.VersionTLS13, tls.VersionTLS13)
	c13, err := New(Config{
		URL:          peer13.URL,
		TokenURL:     peer13.URL,
		Org:          "org",
		ClientID:     "id",
		ClientSecret: "secret",
		CAFile:       os.Getenv("OSAC_TEST_NICO_CA_FILE"),
	})
	if err != nil {
		t.Fatalf("client construction failed: %v", err)
	}
	if _, err := c13.http.Get(peer13.URL); err != nil {
		t.Fatalf("floor client failed a TLS 1.3 request: %v", err)
	}

	peer12 := newPeer(tls.VersionTLS12, tls.VersionTLS12)
	c12, err := New(Config{
		URL:          peer12.URL,
		TokenURL:     peer12.URL,
		Org:          "org",
		ClientID:     "id",
		ClientSecret: "secret",
		CAFile:       os.Getenv("OSAC_TEST_NICO_CA_FILE"),
	})
	if err != nil {
		t.Fatalf("client construction failed: %v", err)
	}
	_, err = c12.http.Get(peer12.URL)
	if err == nil {
		t.Fatal("floor-enforcing client connected to a TLS 1.2-only peer")
	}
	if !strings.Contains(err.Error(), "protocol version") &&
		!strings.Contains(err.Error(), "no cipher suite") {
		t.Fatalf("request failed for a non-version reason: %v", err)
	}
}
