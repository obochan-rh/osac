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
	"encoding/pem"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"

	"github.com/osac-project/osac/pkg/tlsconfig/tlstest"
)

// verifiedPeer starts a gRPC health server pinned to the given TLS bounds
// and returns its address and the CA bundle (PEM) trusting its certificate.
func verifiedPeer(t *testing.T, minV, maxV uint16) (string, []byte) {
	t.Helper()
	cert := tlstest.SelfSignedCert(t)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := grpc.NewServer(grpc.Creds(credentials.NewTLS(&tls.Config{
		Certificates: []tls.Certificate{cert},
		MinVersion:   minV,
		MaxVersion:   maxV,
	})))
	healthpb.RegisterHealthServer(server, health.NewServer())
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)

	bundle := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Certificate[0]})
	return listener.Addr().String(), bundle
}

// TestVerifiedFulfillmentRefusesTLS12OnlyPeer proves the verified
// fulfillment connection, driven through its real reload path, refuses a
// TLS 1.2-only gRPC server and completes against a TLS 1.3 server
// (OSAC-8702, TC-FR4-03 operator→fulfillment row).
func TestVerifiedFulfillmentRefusesTLS12OnlyPeer(t *testing.T) {
	// The adversarial peer: TLS 1.2 only, certificate trusted by the bundle.
	addr12, bundle12 := verifiedPeer(t, tls.VersionTLS12, tls.VersionTLS12)
	caFile12 := filepath.Join(t.TempDir(), "bundle.pem")
	if err := os.WriteFile(caFile12, bundle12, 0o600); err != nil {
		t.Fatal(err)
	}

	client12 := &verifiedFulfillmentConn{address: addr12, caFile: caFile12}
	ctx12, cancel12 := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel12()
	err := client12.reload(ctx12)
	if err == nil {
		t.Fatal("floor-enforcing client connected to a TLS 1.2-only gRPC peer")
	}
	if !strings.Contains(err.Error(), "protocol version") &&
		!strings.Contains(err.Error(), "handshake") &&
		!strings.Contains(err.Error(), "tls:") {
		t.Logf("note: reload error does not name the TLS cause directly: %v", err)
	}

	// The success side: same construction path against a TLS 1.3 server.
	addr13, bundle13 := verifiedPeer(t, tls.VersionTLS13, tls.VersionTLS13)
	caFile13 := filepath.Join(t.TempDir(), "bundle.pem")
	if err := os.WriteFile(caFile13, bundle13, 0o600); err != nil {
		t.Fatal(err)
	}
	client13 := &verifiedFulfillmentConn{address: addr13, caFile: caFile13}
	ctx13, cancel13 := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel13()
	if err := client13.reload(ctx13); err != nil {
		t.Fatalf("verified client failed a TLS 1.3 gRPC handshake: %v", err)
	}
	t.Cleanup(client13.close)
}
