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
	"fmt"
	"log/slog"
	"time"

	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/durationpb"
)

// RateLimitedError is the error returned when a request exceeds the
// rate limit. It carries the retry delay so the gRPC status detail and
// the REST Retry-After header can both cite the exact same number.
type RateLimitedError struct {
	Key        string
	RetryAfter time.Duration
}

func (e *RateLimitedError) Error() string {
	return fmt.Sprintf("rate limit exceeded for %s: retry after %s", e.Key, e.RetryAfter)
}

// GRPCStatus converts the error to a gRPC status with a RetryInfo
// detail containing the retry delay. grpc-gateway maps
// RESOURCE_EXHAUSTED to HTTP 429; the error handler in the REST
// gateway extracts the RetryInfo and sets the Retry-After header.
func (e *RateLimitedError) GRPCStatus() *status.Status {
	st := status.New(codes.ResourceExhausted, e.Error())
	retryInfo := &errdetails.RetryInfo{
		RetryDelay: durationpb.New(e.RetryAfter),
	}
	stWithDetails, err := st.WithDetails(retryInfo)
	if err != nil {
		// If attaching the detail fails, return the plain status —
		// the client still gets 429, just without the retry hint.
		return st
	}
	return stWithDetails
}

// Metrics holds the observability surfaces for the rate limiter.
type Metrics struct {
	// RateLimitedTotal counts rejected requests, labeled by the
	// surface (grpc-unary, grpc-stream, rest) and the result
	// (rejected, allowed, error). Bounded cardinality: the method
	// is NOT a label (unbounded); the key is NOT a label (PII).
	RateLimitedTotal map[string]map[string]int64
	logger           *slog.Logger
}

// NewMetrics creates a Metrics with a logger.
func NewMetrics(logger *slog.Logger) *Metrics {
	return &Metrics{
		RateLimitedTotal: make(map[string]map[string]int64),
		logger:           logger,
	}
}

// RecordRejection logs a rejected request at debug level and
// increments the rejection counter.
func (m *Metrics) RecordRejection(surface, key string, retryAfter time.Duration) {
	if m.logger != nil {
		m.logger.Debug("rate limited request rejected",
			"surface", surface,
			"key_hash", hashKey(key),
			"retry_after", retryAfter.String(),
		)
	}
	m.increment(surface, "rejected")
}

// RecordAllowed increments the allowed counter.
func (m *Metrics) RecordAllowed(surface string) {
	m.increment(surface, "allowed")
}

// RecordError increments the error counter (fail-open path).
func (m *Metrics) RecordError(surface string) {
	m.increment(surface, "error")
}

func (m *Metrics) increment(surface, result string) {
	if _, ok := m.RateLimitedTotal[surface]; !ok {
		m.RateLimitedTotal[surface] = make(map[string]int64)
	}
	m.RateLimitedTotal[surface][result]++
}

// hashKey returns a short non-reversible hash for logging, so the
// client IP is not logged in plaintext.
func hashKey(key string) string {
	// Simple FNV-1a for logging purposes; not a security hash.
	var h uint32 = 2166136261
	for _, c := range key {
		h ^= uint32(c)
		h *= 16777619
	}
	return fmt.Sprintf("%08x", h)
}
