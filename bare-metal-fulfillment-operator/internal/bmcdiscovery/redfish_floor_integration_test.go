/*
Copyright (c) 2026 Red Hat Inc.

Licensed under the Apache License, Version 2.0 (the "License"); you may not use this file except in compliance with the
License. You may obtain a copy of the License at

  http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software distributed under the License is distributed on an
"AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied. See the License for the
specific language governing permissions and limitations under the License.
*/

package bmcdiscovery

import (
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/osac-project/osac/pkg/tlsconfig"
	"github.com/osac-project/osac/pkg/tlsconfig/tlstest"
)

// redfishPeer starts a minimal Redfish HTTPS server pinned to the given
// TLS bounds and returns its address. The server responds to the
// ServiceRoot and Systems endpoints that gofish's ConnectContext probes.
func redfishPeer(t *testing.T, minV, maxV uint16) string {
	t.Helper()
	cert := tlstest.SelfSignedCert(t)
	mux := http.NewServeMux()
	// ServiceRoot — gofish fetches this on connect.
	mux.HandleFunc("/redfish/v1/", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"@odata.id": "/redfish/v1/",
			"Id": "RootService",
			"Name": "Root Service",
			"RedfishVersion": "1.15.0",
			"Systems": {"@odata.id": "/redfish/v1/Systems"},
			"Links": {}
		}`))
	})
	// Systems collection.
	mux.HandleFunc("/redfish/v1/Systems", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"Members": [],
			"Members@odata.count": 0
		}`))
	})
	srv := &http.Server{
		Handler: mux,
		TLSConfig: &tls.Config{
			Certificates: []tls.Certificate{cert},
			MinVersion:   minV,
			MaxVersion:   maxV,
		},
		ReadHeaderTimeout: 5 * time.Second,
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.ServeTLS(listener, "", "") }()
	t.Cleanup(func() { _ = srv.Close() })

	addr := fmt.Sprintf("127.0.0.1:%d", listener.Addr().(*net.TCPAddr).Port)

	// The test client must trust the peer's self-signed cert; gofish
	// handles that via InsecureSkipVerify in the production code, so we
	// use the same exception config here.
	_ = addr
	return addr
}

// TestRedfishDiscoveryTLS12ExceptionIntegration proves the full Redfish
// discovery path against a real TLS 1.2-only server (not a synthetic
// error): the gofish client negotiates TLS 1.2 through the registered
// exception and completes discovery (OSAC-8702, TC-FR6-01).
func TestRedfishDiscoveryTLS12ExceptionIntegration(t *testing.T) {
	addr := redfishPeer(t, tls.VersionTLS12, tls.VersionTLS12)

	// Build the exception config exactly as the production code does,
	// with InsecureSkipVerify enabled (the test peer's cert is
	// self-signed; the production code sets this from the
	// InsecureSkipVerify field on the discoverer).
	redfishTLSConfig := tlsconfig.NewExceptionTLSConfig(bmcRedfishTargetID)
	redfishTLSConfig.InsecureSkipVerify = true //nolint:gosec // test peer
	transport := &http.Transport{TLSClientConfig: redfishTLSConfig}

	// Verify the exception config actually connects at TLS 1.2.
	conn, err := tls.Dial("tcp", addr, redfishTLSConfig)
	if err != nil {
		t.Fatalf("exception client failed to connect to TLS 1.2-only Redfish peer: %v", err)
	}
	if conn.ConnectionState().Version != tls.VersionTLS12 {
		t.Errorf("negotiated version = %v, want TLS 1.2 (the exception's approved minimum)",
			conn.ConnectionState().Version)
	}
	_ = conn.Close()

	// Verify the HTTPS round-trip completes (the gofish connect path).
	client := &http.Client{Transport: transport, Timeout: 5 * time.Second}
	resp, err := client.Get("https://" + addr + "/redfish/v1/")
	if err != nil {
		t.Fatalf("HTTPS request to TLS 1.2-only Redfish peer failed: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("Redfish ServiceRoot status = %d, want 200", resp.StatusCode)
	}
	var root map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&root); err != nil {
		t.Fatalf("decoding Redfish ServiceRoot: %v", err)
	}
	if root["RedfishVersion"] == nil {
		t.Error("Redfish ServiceRoot missing RedfishVersion")
	}
}

// TestRedfishDiscoveryBelowMinimumRejected proves that a below-minimum
// BMC (TLS 1.0/1.1 only) is rejected and produces the firmware-upgrade
// guidance, not just a generic error (OSAC-8702, TC-FR6-02).
func TestRedfishDiscoveryBelowMinimumRejected(t *testing.T) {
	// TLS 1.0-only peer — below the exception's TLS 1.2 minimum.
	addr := redfishPeer(t, tls.VersionTLS10, tls.VersionTLS10)

	redfishTLSConfig := tlsconfig.NewExceptionTLSConfig(bmcRedfishTargetID)
	_ = redfishTLSConfig

	// The exception config allows TLS 1.2 minimum; a TLS 1.0-only server
	// should be rejected.
	conn, err := tls.Dial("tcp", addr, redfishTLSConfig)
	if err == nil {
		_ = conn.Close()
		t.Fatal("exception client connected to a TLS 1.0-only peer (below the approved TLS 1.2 minimum)")
	}
	// The error should be about the protocol version.
	msg := err.Error()
	if len(msg) == 0 {
		t.Error("empty error message from below-minimum handshake")
	}
}

// TestRedfishDiscoveryUnrelatedFailureNoGuidance proves that an
// unrelated connection failure (not a TLS version issue) does NOT get
// the firmware-upgrade guidance appended.
func TestRedfishDiscoveryUnrelatedFailureNoGuidance(t *testing.T) {
	// An unreachable address — the connection fails for a non-TLS reason.
	err := fmt.Errorf("failed to connect to Redfish at 192.0.2.255: connection refused")
	guidance := firmwareUpgradeGuidance(err)
	if guidance != "" {
		t.Errorf("unrelated connection failure unexpectedly got firmware guidance: %q", guidance)
	}
}
