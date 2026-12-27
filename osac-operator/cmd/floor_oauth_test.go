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
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/osac-project/osac/pkg/tlsconfig/tlstest"
)

// oauthPeer starts an HTTPS peer with the given TLS bounds that serves
// OIDC discovery and token endpoints.
func oauthPeer(t *testing.T, minV, maxV uint16) *httptest.Server {
	cert := tlstest.SelfSignedCert(t)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			_, _ = w.Write([]byte(`{"issuer":"https://` + r.Host + `","token_endpoint":"https://` + r.Host + `/token"}`))
		case "/token":
			_, _ = w.Write([]byte(`{"access_token":"t","token_type":"Bearer","expires_in":3600}`))
		}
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
	t.Setenv("OSAC_FULFILLMENT_OAUTH_CA_FILE", caFile)
	return srv
}

// TestFulfillmentOAuthRefusesTLS12OnlyPeer proves the fulfillment OAuth
// token source, built through newFulfillmentTokenSource with a CA file
// (the strictest path), refuses a TLS 1.2-only peer and completes token
// discovery against a TLS 1.3 peer (OSAC-8702, TC-FR4-03
// operator→fulfillment row).
func TestFulfillmentOAuthRefusesTLS12OnlyPeer(t *testing.T) {
	peer13 := oauthPeer(t, tls.VersionTLS13, tls.VersionTLS13)

	cfg := fulfillmentOAuthConfig{
		IssuerURL:    peer13.URL,
		ClientID:     "client",
		ClientSecret: "secret",
		CAFile:       os.Getenv("OSAC_FULFILLMENT_OAUTH_CA_FILE"),
	}
	source, err := newFulfillmentTokenSource(cfg)
	if err != nil {
		t.Fatalf("token source construction failed: %v", err)
	}

	// The success path: discovery and token exchange over TLS 1.3.
	token, err := source.Token()
	if err != nil {
		t.Fatalf("token exchange over TLS 1.3 failed: %v", err)
	}
	if token.AccessToken != "t" {
		t.Errorf("access token = %q, want the peer's token", token.AccessToken)
	}

	// The adversarial peer: same CA, TLS 1.2 only. The no-CA path is
	// covered by the unconditional floor in newFulfillmentTokenSource.
	peer12 := oauthPeer(t, tls.VersionTLS12, tls.VersionTLS12)
	cfg12 := fulfillmentOAuthConfig{
		IssuerURL:    peer12.URL,
		ClientID:     "client",
		ClientSecret: "secret",
		CAFile:       os.Getenv("OSAC_FULFILLMENT_OAUTH_CA_FILE"),
	}
	source12, err := newFulfillmentTokenSource(cfg12)
	if err != nil {
		t.Fatalf("token source construction failed: %v", err)
	}
	_, err = source12.Token()
	if err == nil {
		t.Fatal("floor-enforcing client connected to a TLS 1.2-only peer")
	}
	if !strings.Contains(err.Error(), "protocol version") &&
		!strings.Contains(err.Error(), "no cipher suite") &&
		!strings.Contains(err.Error(), "tls:") {
		t.Fatalf("token exchange failed for a non-TLS reason: %v", err)
	}
}
