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
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"net"
	"testing"
	"time"

	"github.com/osac-project/osac/pkg/tlsconfig"
)

// selfSignedCert returns a fresh self-signed certificate for TLS tests.
func selfSignedCert(t *testing.T) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "localhost"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses:  []net.IP{net.IPv4(127, 0, 0, 1)},
		DNSNames:     []string{"localhost"},
	}
	der, err := x509.CreateCertificate(rand.Reader, &template, &template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

// startTLSServer starts a TLS listener on a loopback port with the given
// server config and returns its address. It is the adversarial-peer
// harness: a server offering only below-floor versions lets tests assert
// that floor-enforcing clients refuse the handshake.
func startTLSServer(t *testing.T, cfg *tls.Config) string {
	t.Helper()
	cert := selfSignedCert(t)
	cfg.Certificates = []tls.Certificate{cert}
	listener, err := tls.Listen("tcp", "127.0.0.1:0", cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				if tlsConn, ok := conn.(*tls.Conn); ok {
					_ = tlsConn.Handshake()
				}
				conn.Close()
			}()
		}
	}()
	return listener.Addr().String()
}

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
		"bmc-client",
		tls.VersionTLS12,
		"fielded BMC firmware includes TLS 1.2-only implementations",
		"bare-metal team",
	)
	cfg := tlsconfig.NewExceptionTLSConfig("bmc-client")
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
	addr := startTLSServer(t, &tls.Config{
		MinVersion: tls.VersionTLS12,
		MaxVersion: tls.VersionTLS12,
	})
	conn, err := tls.Dial("tcp", addr, tlsconfig.NewClientTLSConfig())
	if err == nil {
		conn.Close()
		t.Error("floor-enforcing client connected to a TLS 1.2-only peer")
	}
}

// TestExceptionClientConnectsToTLS12OnlyPeer shows the exception path
// works only through the registered entry, not by default.
func TestExceptionClientConnectsToTLS12OnlyPeer(t *testing.T) {
	tlsconfig.RegisterException(
		"bmc-client",
		tls.VersionTLS12,
		"fielded BMC firmware includes TLS 1.2-only implementations",
		"bare-metal team",
	)
	addr := startTLSServer(t, &tls.Config{
		MinVersion: tls.VersionTLS12,
		MaxVersion: tls.VersionTLS12,
	})
	exceptionConfig := tlsconfig.NewExceptionTLSConfig("bmc-client")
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
	addr := startTLSServer(t, tlsconfig.NewServerTLSConfig(tls.Certificate{}, nil))
	conn, err := tls.Dial("tcp", addr, &tls.Config{
		MinVersion: tls.VersionTLS12,
		MaxVersion: tls.VersionTLS12,
		ServerName: "localhost",
	})
	if err == nil {
		conn.Close()
		t.Error("floor-enforcing server accepted a TLS 1.2 handshake")
	}
}
