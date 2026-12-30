/*
Copyright (c) 2026 Red Hat Inc.

Licensed under the Apache License, Version 2.0 (the "License"); you may not use this file except in compliance with the
License. You may obtain a copy of the License at

  http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software distributed under the License is distributed on an
"AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied. See the License for the
specific language governing permissions and limitations under the License.
*/

package ratelimit

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"strings"

	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/peer"
)

// InterceptorConfig holds the interceptor's per-request settings.
type InterceptorConfig struct {
	// DefaultLimiter is the limiter for authenticated endpoints.
	DefaultLimiter Limiter
	// AnonymousLimiter is the limiter for anonymous endpoints
	// (Capabilities, JsonWebKeySet, Health). If nil, the default
	// limiter is used for anonymous methods too.
	AnonymousLimiter Limiter
	// AnonymousMethodPrefixes are gRPC method full names (or prefixes)
	// that route to the anonymous limiter.
	AnonymousMethodPrefixes []string
	// TrustedProxyCIDRs are the CIDR ranges whose X-Forwarded-For
	// header is trusted. Empty = use peer IP directly.
	TrustedProxyCIDRs []netip.Prefix
	// Metrics records rejections, allowances, and errors.
	Metrics *Metrics
}

// Interceptor provides gRPC unary and stream interceptors that
// enforce the rate limit before any other processing (OSAC-4385).
// The interceptors are designed to be FIRST in the chain.
type Interceptor struct {
	config         InterceptorConfig
	trustedProxies []netip.Prefix
}

// NewInterceptor creates the rate-limit interceptor.
func NewInterceptor(config InterceptorConfig) (*Interceptor, error) {
	// Parse trusted proxy CIDRs.
	proxies := make([]netip.Prefix, 0, len(config.TrustedProxyCIDRs))
	proxies = append(proxies, config.TrustedProxyCIDRs...)
	return &Interceptor{
		config:         config,
		trustedProxies: proxies,
	}, nil
}

// UnaryServer returns a gRPC unary server interceptor that checks the
// rate limit before invoking the handler. Insert this FIRST in the
// unary chain — before panic, metrics, logging, validation, tx, authn.
func (i *Interceptor) UnaryServer() grpc.UnaryServerInterceptor {
	return func(
		ctx context.Context,
		req any,
		info *grpc.UnaryServerInfo,
		handler grpc.UnaryHandler,
	) (any, error) {
		key := i.resolveKey(ctx)
		limiter := i.limiterFor(info.FullMethod)
		decision := limiter.Allow(ctx, key)

		if !decision.Allowed {
			if i.config.Metrics != nil {
				i.config.Metrics.RecordRejection("grpc-unary", key, decision.RetryAfter)
			}
			err := &RateLimitedError{Key: key, RetryAfter: decision.RetryAfter}
			return nil, err
		}
		if i.config.Metrics != nil {
			i.config.Metrics.RecordAllowed("grpc-unary")
		}
		return handler(ctx, req)
	}
}

// StreamServer returns a gRPC stream server interceptor that checks
// the rate limit at stream establishment only — established streams
// are never throttled mid-flow. Insert this FIRST in the stream chain.
func (i *Interceptor) StreamServer() grpc.StreamServerInterceptor {
	return func(
		srv any,
		ss grpc.ServerStream,
		info *grpc.StreamServerInfo,
		handler grpc.StreamHandler,
	) error {
		ctx := ss.Context()
		key := i.resolveKey(ctx)
		limiter := i.limiterFor(info.FullMethod)
		decision := limiter.Allow(ctx, key)

		if !decision.Allowed {
			if i.config.Metrics != nil {
				i.config.Metrics.RecordRejection("grpc-stream", key, decision.RetryAfter)
			}
			return &RateLimitedError{Key: key, RetryAfter: decision.RetryAfter}
		}
		if i.config.Metrics != nil {
			i.config.Metrics.RecordAllowed("grpc-stream")
		}
		return handler(srv, ss)
	}
}

// resolveKey determines the client key for rate limiting:
// if the peer is a trusted proxy, use the X-Forwarded-For header;
// otherwise use the peer IP directly.
func (i *Interceptor) resolveKey(ctx context.Context) string {
	p, ok := peer.FromContext(ctx)
	if !ok || p == nil || p.Addr == nil {
		return "unknown"
	}
	peerIP, _, err := net.SplitHostPort(p.Addr.String())
	if err != nil {
		peerIP = p.Addr.String()
	}
	peerAddr, err := netip.ParseAddr(peerIP)
	if err != nil {
		return peerIP
	}

	// If the peer is not a trusted proxy, use the peer IP.
	if !i.isTrustedProxy(peerAddr) {
		return peerIP
	}

	// The peer IS a trusted proxy: honor X-Forwarded-For.
	md, ok := metadata.FromIncomingContext(ctx)
	if !ok {
		return peerIP
	}
	xffValues := md.Get("x-forwarded-for")
	if len(xffValues) == 0 {
		return peerIP
	}
	// Use the LAST XFF entry (closest to the client in a multi-hop
	// proxy chain; the first is spoofable by the client).
	xff := xffValues[len(xffValues)-1]
	// Strip port if present.
	if host, _, err := net.SplitHostPort(xff); err == nil {
		xff = host
	}
	// Validate it looks like an IP.
	if _, err := netip.ParseAddr(xff); err != nil {
		return peerIP // malformed XFF: fall back to peer IP
	}
	return xff
}

// isTrustedProxy reports whether the address is in the trusted-proxy
// CIDR list. An empty list means no proxies are trusted (peer IP used).
func (i *Interceptor) isTrustedProxy(addr netip.Addr) bool {
	if len(i.trustedProxies) == 0 {
		return false
	}
	for _, prefix := range i.trustedProxies {
		if prefix.Contains(addr) {
			return true
		}
	}
	return false
}

// limiterFor selects the limiter for a given gRPC method, routing
// anonymous endpoints to the higher-bucket limiter.
func (i *Interceptor) limiterFor(fullMethod string) Limiter {
	if i.config.AnonymousLimiter == nil {
		return i.config.DefaultLimiter
	}
	for _, prefix := range i.config.AnonymousMethodPrefixes {
		if strings.HasPrefix(fullMethod, prefix) {
			return i.config.AnonymousLimiter
		}
	}
	return i.config.DefaultLimiter
}

// ParseCIDRs parses a comma-separated list of CIDR ranges.
func ParseCIDRs(s string) ([]netip.Prefix, error) {
	if strings.TrimSpace(s) == "" {
		return nil, nil
	}
	parts := strings.Split(s, ",")
	prefixes := make([]netip.Prefix, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		prefix, err := netip.ParsePrefix(part)
		if err != nil {
			return nil, fmt.Errorf("invalid CIDR %q: %w", part, err)
		}
		prefixes = append(prefixes, prefix)
	}
	return prefixes, nil
}
