/*
Copyright (c) 2026 Red Hat Inc.

Licensed under the Apache License, Version 2.0 (the "License"); you may not use this file except in compliance with the
License. You may obtain a copy of the License at

  http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software distributed under the License is distributed on an
"AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied. See the License for the
specific language governing permissions and limitations under the License.
*/

// Package tlstest provides the adversarial TLS 1.2-only peer harness that
// OSAC component test suites reuse to prove their floor-enforcing clients
// (OSAC-8702, testplan TC-FR4-03): a loopback TLS server offering only
// below-floor versions, whose certificate the client-under-test trusts, so
// a handshake failure can only be about the protocol version.
package tlstest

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
)

// SelfSignedCert returns a fresh self-signed certificate for TLS tests.
func SelfSignedCert(t *testing.T) tls.Certificate {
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
		// The certificate serves both as the server leaf and as the trust
		// root for pools built from a PEM file, so it must be a valid CA
		// as well as a server certificate.
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
		IPAddresses:           []net.IP{net.IPv4(127, 0, 0, 1)},
		DNSNames:              []string{"localhost"},
	}
	der, err := x509.CreateCertificate(rand.Reader, &template, &template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

// StartTLSServer starts a TLS listener on a loopback port with the given
// server config and returns its address and a cert pool that trusts the
// server's certificate. Pass MinVersion/MaxVersion TLS 1.2 for the
// adversarial peer, or a floor config for the success case.
func StartTLSServer(t *testing.T, cfg *tls.Config) (string, *x509.CertPool) {
	t.Helper()
	cert := SelfSignedCert(t)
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
	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(leaf)
	return listener.Addr().String(), pool
}

// StartTLS12OnlyPeer starts the adversarial peer: a loopback TLS server
// offering ONLY TLS 1.2. It returns the address and a cert pool trusting
// its certificate.
func StartTLS12OnlyPeer(t *testing.T) (string, *x509.CertPool) {
	t.Helper()
	return StartTLSServer(t, &tls.Config{
		MinVersion: tls.VersionTLS12,
		MaxVersion: tls.VersionTLS12,
	})
}

// TrustedClient wraps cfg with trust for a harness peer's certificate so
// handshake failures can only be about the protocol version.
func TrustedClient(cfg *tls.Config, pool *x509.CertPool) *tls.Config {
	cfg.RootCAs = pool
	cfg.ServerName = "localhost"
	return cfg
}

// AssertHandshakeFailsForVersion dials addr with cfg and asserts the
// handshake fails specifically because the server does not support the
// requested protocol version (not trust, not connectivity, not a
// cipher-suite mismatch). Use after TrustedClient.
func AssertHandshakeFailsForVersion(t *testing.T, addr string, cfg *tls.Config) {
	t.Helper()
	conn, err := tls.Dial("tcp", addr, cfg)
	if err == nil {
		conn.Close()
		t.Fatal("floor-enforcing client connected to a TLS 1.2-only peer")
	}
	msg := err.Error()
	if !contains(msg, "protocol version") {
		t.Fatalf("handshake failed, but not for a protocol-version reason: %v", err)
	}
}

// AssertHandshakeFailsForCipherSuite dials addr with cfg and asserts the
// handshake fails because no cipher suite is shared — a separate category
// from a protocol-version rejection. A cipher-only failure does not prove
// the protocol floor; it indicates a TLS version or cipher incompatibility
// that may or may not be about versions (OSAC-8702 review finding).
func AssertHandshakeFailsForCipherSuite(t *testing.T, addr string, cfg *tls.Config) {
	t.Helper()
	conn, err := tls.Dial("tcp", addr, cfg)
	if err == nil {
		conn.Close()
		t.Fatal("client connected to a cipher-incompatible peer")
	}
	msg := err.Error()
	if !contains(msg, "no cipher suite") {
		t.Fatalf("handshake failed, but not for a cipher-suite reason: %v", err)
	}
}

// AssertHandshakeSucceeds dials addr with cfg and asserts a TLS 1.3
// handshake completes.
func AssertHandshakeSucceeds(t *testing.T, addr string, cfg *tls.Config) {
	t.Helper()
	conn, err := tls.Dial("tcp", addr, cfg)
	if err != nil {
		t.Fatalf("floor client failed a TLS 1.3 handshake with a trusted peer: %v", err)
	}
	if conn.ConnectionState().Version != tls.VersionTLS13 {
		t.Errorf("negotiated version = %v, want TLS 1.3", conn.ConnectionState().Version)
	}
	conn.Close()
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
