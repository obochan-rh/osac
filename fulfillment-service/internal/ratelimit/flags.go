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
	"strings"

	"github.com/spf13/pflag"
)

// Flag names (unexported; use the Add* and *FromFlags functions).
const (
	flagEnable            = "rate-limit-enable"
	flagRate              = "rate-limit-rate"
	flagBurst             = "rate-limit-burst"
	flagAnonymousRate     = "rate-limit-anonymous-rate"
	flagAnonymousBurst    = "rate-limit-anonymous-burst"
	flagTrustedProxyCIDRs = "rate-limit-trusted-proxy-cidrs"
	flagExemptKeys        = "rate-limit-exempt-keys"
)

// FlagDefaults are the provisional defaults. Production defaults must
// cite load-test measurements (task S1).
const (
	defaultRate           = 10.0 // requests/sec per client
	defaultBurst          = 20
	defaultAnonymousRate  = 100.0
	defaultAnonymousBurst = 200
)

// AddFlags adds the rate-limit flags to the given flag set.
// All flags default to disabled (--rate-limit-enable=false).
func AddFlags(flags *pflag.FlagSet) {
	_ = flags.Bool(flagEnable, false,
		"Enable per-source-IP rate limiting on the gRPC server (default false)")
	_ = flags.Float64(flagRate, defaultRate,
		"Sustained request rate (req/s) per client IP when rate limiting is enabled")
	_ = flags.Int(flagBurst, defaultBurst,
		"Maximum burst size per client IP when rate limiting is enabled")
	_ = flags.Float64(flagAnonymousRate, defaultAnonymousRate,
		"Sustained request rate (req/s) for anonymous endpoints (Capabilities, JWKS, Health)")
	_ = flags.Int(flagAnonymousBurst, defaultAnonymousBurst,
		"Maximum burst size for anonymous endpoints")
	_ = flags.String(flagTrustedProxyCIDRs, "",
		"Comma-separated CIDR ranges whose X-Forwarded-For header is trusted (e.g. \"10.0.0.0/8\")")
	_ = flags.String(flagExemptKeys, "",
		"Comma-separated client keys exempt from rate limiting (e.g. internal service IPs)")
}

// FlagsConfig holds the resolved flag values.
type FlagsConfig struct {
	Enabled            bool
	Rate               float64
	Burst              int
	AnonymousRate      float64
	AnonymousBurst     int
	TrustedProxyCIDRs  string
	ExemptKeys         string
}

// FlagsFromFlags reads the rate-limit flags and returns a populated config.
func FlagsFromFlags(flags *pflag.FlagSet) (FlagsConfig, error) {
	enabled, err := flags.GetBool(flagEnable)
	if err != nil {
		return FlagsConfig{}, err
	}
	rate, err := flags.GetFloat64(flagRate)
	if err != nil {
		return FlagsConfig{}, err
	}
	burst, err := flags.GetInt(flagBurst)
	if err != nil {
		return FlagsConfig{}, err
	}
	anonRate, err := flags.GetFloat64(flagAnonymousRate)
	if err != nil {
		return FlagsConfig{}, err
	}
	anonBurst, err := flags.GetInt(flagAnonymousBurst)
	if err != nil {
		return FlagsConfig{}, err
	}
	proxyCIDRs, err := flags.GetString(flagTrustedProxyCIDRs)
	if err != nil {
		return FlagsConfig{}, err
	}
	exemptKeys, err := flags.GetString(flagExemptKeys)
	if err != nil {
		return FlagsConfig{}, err
	}
	return FlagsConfig{
		Enabled:           enabled,
		Rate:              rate,
		Burst:             burst,
		AnonymousRate:     anonRate,
		AnonymousBurst:    anonBurst,
		TrustedProxyCIDRs: proxyCIDRs,
		ExemptKeys:        exemptKeys,
	}, nil
}

// ParseExemptKeys parses a comma-separated exempt-keys string into a set.
func ParseExemptKeys(s string) map[string]struct{} {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	result := make(map[string]struct{})
	for _, key := range strings.Split(s, ",") {
		key = strings.TrimSpace(key)
		if key != "" {
			result[key] = struct{}{}
		}
	}
	return result
}
