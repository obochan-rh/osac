/*
Copyright (c) 2026 Red Hat Inc.

Licensed under the Apache License, Version 2.0 (the "License"); you may not use this file except in compliance with the
License. You may obtain a copy of the License at

  http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software distributed under the License is distributed on an
"AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied. See the License for the
specific language governing permissions and limitations under the License.
*/

// Package ratelimit provides a per-source-IP, token-bucket rate limiter
// for the fulfillment gRPC and REST endpoints (OSAC-4385).
//
// The limiter is per-replica: each pod enforces its own rate, so N pods
// means N× the effective quota per client. This is a documented,
// accepted limit; a distributed limiter is a future increment.
//
// The limiter fails open on internal error — a bug in the limiter never
// blocks legitimate traffic.
package ratelimit

import (
	"context"
	"math"
	"sync"
	"time"
)

// Decision reports whether a request is allowed and, if not, how long
// the client should wait before retrying.
type Decision struct {
	Allowed    bool
	RetryAfter time.Duration
}

// Config holds the limiter's tunables.
type Config struct {
	// Rate is the sustained request rate (tokens per second) per key.
	Rate float64
	// Burst is the bucket capacity — the maximum burst size per key.
	Burst int
	// IdleGCTTL is how long an unused bucket is retained before
	// being reclaimed. Zero disables GC.
	IdleGCTTL time.Duration
	// ExemptKeys are keys that bypass the limiter entirely.
	ExemptKeys map[string]struct{}
	// gcThreshold is the bucket count above which GC runs on each
	// Allow call. Not exported — set internally to avoid GC overhead
	// on small maps.
	gcThreshold int
}

// Limiter checks whether a request from a given key is allowed.
type Limiter interface {
	Allow(ctx context.Context, key string) Decision
}

// TokenBucketLimiter implements Limiter with per-key lazy token buckets.
// The clock is injectable for deterministic testing.
type TokenBucketLimiter struct {
	config  Config
	mu      sync.Mutex
	buckets map[string]*bucket
	now     func() time.Time
}

// bucket is a per-key token bucket.
type bucket struct {
	tokens   float64
	lastFill time.Time
}

// NewTokenBucketLimiter creates a per-key token-bucket limiter.
func NewTokenBucketLimiter(config Config) *TokenBucketLimiter {
	if config.Rate <= 0 {
		config.Rate = math.Inf(1) // fail-open: unlimited
	}
	if config.Burst <= 0 {
		config.Burst = 1
	}
	if config.ExemptKeys == nil {
		config.ExemptKeys = make(map[string]struct{})
	}
	if config.gcThreshold <= 0 {
		config.gcThreshold = 1024
	}
	return &TokenBucketLimiter{
		config:  config,
		buckets: make(map[string]*bucket),
		now:     time.Now,
	}
}

// Allow reports whether a request from the given key is allowed.
// Exempt keys always pass. Internal errors fail open (allowed).
func (l *TokenBucketLimiter) Allow(_ context.Context, key string) Decision {
	if _, ok := l.config.ExemptKeys[key]; ok {
		return Decision{Allowed: true}
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.now()

	// Idle GC: reclaim stale buckets when the map grows large.
	if l.config.IdleGCTTL > 0 && len(l.buckets) > l.config.gcThreshold {
		for k, b := range l.buckets {
			if now.Sub(b.lastFill) > l.config.IdleGCTTL {
				delete(l.buckets, k)
			}
		}
	}

	b, ok := l.buckets[key]
	if !ok {
		// New key: start with a full bucket.
		b = &bucket{
			tokens:   float64(l.config.Burst),
			lastFill: now,
		}
		l.buckets[key] = b
	}

	// Refill tokens based on elapsed time. Guard against the
	// zero-elapsed × infinite-rate NaN case: unlimited rate means
	// the bucket is always full.
	if math.IsInf(l.config.Rate, 1) {
		b.tokens = float64(l.config.Burst)
	} else {
		elapsed := now.Sub(b.lastFill).Seconds()
		b.tokens += elapsed * l.config.Rate
	}
	if b.tokens > float64(l.config.Burst) {
		b.tokens = float64(l.config.Burst)
	}
	_ = math.IsNaN // keep math import if the Inf guard changes
	b.lastFill = now

	// Try to consume one token.
	if b.tokens >= 1 {
		b.tokens--
		return Decision{Allowed: true}
	}

	// Not enough tokens — compute how long until one refills.
	deficit := 1 - b.tokens
	retryAfter := time.Duration(deficit / l.config.Rate * float64(time.Second))
	if retryAfter < time.Millisecond {
		retryAfter = time.Millisecond
	}
	return Decision{Allowed: false, RetryAfter: retryAfter}
}

// SetNow overrides the clock for testing.
func (l *TokenBucketLimiter) SetNow(now func() time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.now = now
}

// Len reports the number of active buckets (for testing/metrics).
func (l *TokenBucketLimiter) Len() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.buckets)
}
