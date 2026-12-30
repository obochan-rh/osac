/*
Copyright (c) 2026 Red Hat Inc.

Licensed under the Apache License, Version 2.0 (the "License"); you may not use this file except in compliance with the
License. You may obtain a copy of the License at

  http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software distributed under the License is distributed on an
"AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied. See the License for the
specific language governing permissions and limitations under the License.
*/

package ratelimit_test

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"

	"github.com/osac-project/osac/fulfillment-service/internal/ratelimit"
)

// mockServerStream implements grpc.ServerStream for testing.
type mockServerStream struct {
	ctx context.Context
}

func (s *mockServerStream) Context() context.Context        { return s.ctx }
func (s *mockServerStream) SetHeader(md metadata.MD) error  { return nil }
func (s *mockServerStream) SendHeader(md metadata.MD) error { return nil }
func (s *mockServerStream) SetTrailer(md metadata.MD)       {}
func (s *mockServerStream) SendMsg(any) error               { return nil }
func (s *mockServerStream) RecvMsg(any) error               { return nil }

func ctxWithPeer(ctx context.Context, addr string) context.Context {
	host, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		host = addr
		portStr = "0"
	}
	ip := net.ParseIP(host)
	if ip == nil {
		ip = net.IPv4(0, 0, 0, 0)
	}
	port := 0
	fmt.Sscanf(portStr, "%d", &port)
	return peer.NewContext(ctx, &peer.Peer{Addr: &net.TCPAddr{IP: ip, Port: port}})
}

func ctxWithPeerAndXFF(ctx context.Context, peerAddr, xff string) context.Context {
	ctx = ctxWithPeer(ctx, peerAddr)
	return metadata.NewIncomingContext(ctx, metadata.Pairs("x-forwarded-for", xff))
}

func TestUnaryInterceptorAllowsUnderLimit(t *testing.T) {
	limiter := ratelimit.NewTokenBucketLimiter(ratelimit.Config{
		Rate: 100, Burst: 10,
	})
	intc, err := ratelimit.NewInterceptor(ratelimit.InterceptorConfig{
		DefaultLimiter: limiter,
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx := ctxWithPeer(context.Background(), "10.0.0.1:12345")
	info := &grpc.UnaryServerInfo{FullMethod: "/osac.public.v1.ComputeInstances/Create"}
	handler := func(ctx context.Context, req any) (any, error) { return "ok", nil }
	resp, err := intc.UnaryServer()(ctx, nil, info, handler)
	if err != nil {
		t.Fatalf("expected allowed, got %v", err)
	}
	if resp != "ok" {
		t.Errorf("resp = %v, want 'ok'", resp)
	}
}

func TestUnaryInterceptorRejectsOverLimit(t *testing.T) {
	limiter := ratelimit.NewTokenBucketLimiter(ratelimit.Config{
		Rate: 1, Burst: 1,
	})
	intc, _ := ratelimit.NewInterceptor(ratelimit.InterceptorConfig{
		DefaultLimiter: limiter,
	})
	ctx := ctxWithPeer(context.Background(), "10.0.0.1:12345")
	info := &grpc.UnaryServerInfo{FullMethod: "/test/Method"}
	handler := func(ctx context.Context, req any) (any, error) { return "ok", nil }

	// First request: allowed.
	_, err := intc.UnaryServer()(ctx, nil, info, handler)
	if err != nil {
		t.Fatalf("first request should be allowed: %v", err)
	}

	// Second: rate-limited.
	_, err = intc.UnaryServer()(ctx, nil, info, handler)
	if err == nil {
		t.Fatal("expected rate-limited error")
	}
	if status.Code(err) != codes.ResourceExhausted {
		t.Errorf("code = %v, want ResourceExhausted", status.Code(err))
	}
}

func TestStreamInterceptorAllowsAtEstablishment(t *testing.T) {
	limiter := ratelimit.NewTokenBucketLimiter(ratelimit.Config{
		Rate: 1, Burst: 1,
	})
	intc, _ := ratelimit.NewInterceptor(ratelimit.InterceptorConfig{
		DefaultLimiter: limiter,
	})
	ctx := ctxWithPeer(context.Background(), "10.0.0.1:12345")
	ss := &mockServerStream{ctx: ctx}
	info := &grpc.StreamServerInfo{FullMethod: "/test/Watch"}
	handler := func(srv any, stream grpc.ServerStream) error { return nil }

	// Stream establishment: allowed.
	err := intc.StreamServer()(nil, ss, info, handler)
	if err != nil {
		t.Fatalf("stream establishment should be allowed: %v", err)
	}

	// Second stream from same key: rate-limited at establishment.
	err = intc.StreamServer()(nil, ss, info, handler)
	if err == nil {
		t.Fatal("expected rate-limited stream")
	}
	if status.Code(err) != codes.ResourceExhausted {
		t.Errorf("code = %v, want ResourceExhausted", status.Code(err))
	}
}

func TestXFFTrustedProxy(t *testing.T) {
	limiter := ratelimit.NewTokenBucketLimiter(ratelimit.Config{
		Rate: 1, Burst: 1,
	})
	proxyCIDR := []netip.Prefix{}
	p, _ := netip.ParsePrefix("10.0.0.0/8")
	proxyCIDR = append(proxyCIDR, p)
	intc, _ := ratelimit.NewInterceptor(ratelimit.InterceptorConfig{
		DefaultLimiter:    limiter,
		TrustedProxyCIDRs: proxyCIDR,
	})

	// Request from a trusted proxy with XFF: key is the XFF value.
	ctx := ctxWithPeerAndXFF(context.Background(), "10.0.0.5:12345", "192.168.1.100")
	info := &grpc.UnaryServerInfo{FullMethod: "/test/Method"}
	handler := func(ctx context.Context, req any) (any, error) { return "ok", nil }

	// Client 192.168.1.100 exhausts its bucket.
	_, err := intc.UnaryServer()(ctx, nil, info, handler)
	if err != nil {
		t.Fatalf("first request should be allowed: %v", err)
	}
	_, err = intc.UnaryServer()(ctx, nil, info, handler)
	if err == nil {
		t.Fatal("expected rate-limited (same XFF client)")
	}

	// A different XFF client from the same proxy: not rate-limited.
	ctx2 := ctxWithPeerAndXFF(context.Background(), "10.0.0.5:12345", "192.168.1.200")
	_, err = intc.UnaryServer()(ctx2, nil, info, handler)
	if err != nil {
		t.Fatalf("different XFF client should be allowed: %v", err)
	}
}

func TestXFFUntrustedProxy(t *testing.T) {
	limiter := ratelimit.NewTokenBucketLimiter(ratelimit.Config{
		Rate: 1, Burst: 1,
	})
	intc, _ := ratelimit.NewInterceptor(ratelimit.InterceptorConfig{
		DefaultLimiter: limiter,
		// No trusted proxies configured.
	})

	// XFF from a non-trusted source: ignored, peer IP used.
	ctx := ctxWithPeerAndXFF(context.Background(), "172.16.0.1:12345", "192.168.1.100")
	info := &grpc.UnaryServerInfo{FullMethod: "/test/Method"}
	handler := func(ctx context.Context, req any) (any, error) { return "ok", nil }

	// Key should be the peer IP (172.16.0.1), not the XFF (192.168.1.100).
	_, err := intc.UnaryServer()(ctx, nil, info, handler)
	if err != nil {
		t.Fatalf("first request should be allowed: %v", err)
	}
	// Second from same peer: rate-limited (peer IP bucket exhausted).
	_, err = intc.UnaryServer()(ctx, nil, info, handler)
	if err == nil {
		t.Fatal("expected rate-limited (peer IP bucket)")
	}
}

func TestAnonymousMethodRouting(t *testing.T) {
	defaultLimiter := ratelimit.NewTokenBucketLimiter(ratelimit.Config{
		Rate: 1, Burst: 1,
	})
	anonLimiter := ratelimit.NewTokenBucketLimiter(ratelimit.Config{
		Rate: 100, Burst: 50, // much higher
	})
	intc, _ := ratelimit.NewInterceptor(ratelimit.InterceptorConfig{
		DefaultLimiter:          defaultLimiter,
		AnonymousLimiter:        anonLimiter,
		AnonymousMethodPrefixes: []string{"/osac.public.v1.Capabilities"},
	})

	ctx := ctxWithPeer(context.Background(), "10.0.0.1:12345")
	handler := func(ctx context.Context, req any) (any, error) { return "ok", nil }

	// Anonymous method: high bucket — many requests allowed.
	anonInfo := &grpc.UnaryServerInfo{FullMethod: "/osac.public.v1.Capabilities/Get"}
	for i := 0; i < 10; i++ {
		_, err := intc.UnaryServer()(ctx, nil, anonInfo, handler)
		if err != nil {
			t.Fatalf("anonymous request %d should be allowed (high bucket): %v", i, err)
		}
	}

	// Non-anonymous: default bucket (burst 1) — second is rejected.
	defaultInfo := &grpc.UnaryServerInfo{FullMethod: "/osac.public.v1.ComputeInstances/Create"}
	_, err := intc.UnaryServer()(ctx, nil, defaultInfo, handler)
	if err != nil {
		t.Fatalf("first default request should be allowed: %v", err)
	}
	_, err = intc.UnaryServer()(ctx, nil, defaultInfo, handler)
	if err == nil {
		t.Fatal("expected rate-limited (default bucket)")
	}
}
