/*
Copyright (c) 2026 Red Hat Inc.

Licensed under the Apache License, Version 2.0 (the "License"); you may not use this file except in compliance with the
License. You may obtain a copy of the License at

  http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software distributed under the License is distributed on an
"AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied. See the License for the
specific language governing permissions and limitations under the License.
*/

package m360

import (
	"crypto/tls"
	"crypto/x509"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/osac-project/osac/fulfillment-service/internal/billing"
	"github.com/osac-project/osac/pkg/tlsconfig/tlstest"
)

// TestClientRefusesTLS12OnlyPeer proves the m360 client, built through
// its real constructor, refuses a TLS 1.2-only peer and completes a TLS
// 1.3 request (OSAC-8702, TC-FR4-03 fulfillment row).
func TestClientRefusesTLS12OnlyPeer(t *testing.T) {
	cert := tlstest.SelfSignedCert(t)
	pool := x509.NewCertPool()
	if leaf, err := x509.ParseCertificate(cert.Certificate[0]); err != nil {
		t.Fatal(err)
	} else {
		pool.AddCert(leaf)
	}

	newPeer := func(minV, maxV uint16) *httptest.Server {
		srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNoContent)
		}))
		srv.TLS = &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: minV, MaxVersion: maxV}
		srv.StartTLS()
		t.Cleanup(srv.Close)
		return srv
	}
	peer12 := newPeer(tls.VersionTLS12, tls.VersionTLS12)
	peer13 := newPeer(tls.VersionTLS13, tls.VersionTLS13)

	cfg := billing.Config{RootCAs: pool}
	c := newClient(cfg, slog.Default())

	resp, err := c.http.Get(peer13.URL)
	if err != nil {
		t.Fatalf("floor client failed a TLS 1.3 request: %v", err)
	}
	resp.Body.Close()

	_, err = c.http.Get(peer12.URL)
	if err == nil {
		t.Fatal("floor-enforcing client connected to a TLS 1.2-only peer")
	}
	if !strings.Contains(err.Error(), "protocol version") &&
		!strings.Contains(err.Error(), "no cipher suite") {
		t.Fatalf("request failed for a non-version reason: %v", err)
	}

}
