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
	"os"
	"path/filepath"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/osac-project/osac/pkg/tlsconfig"
)

// policyFile mirrors docs/security/tls-policy.yaml from the repo root.
type policyFile struct {
	Floor     string `yaml:"floor"`
	Exception []struct {
		Target  string `yaml:"target"`
		Minimum string `yaml:"minimum"`
		Reason  string `yaml:"reason"`
		Owner   string `yaml:"owner"`
	} `yaml:"exceptions"`
}

// TestRegistrationMatchesPolicyFile is the Go-side half of the OSAC-8702
// drift check: the bmc-redfish registration performed by this package's
// init must exactly match the entry in docs/security/tls-policy.yaml —
// minimum, reason and owner — so the runtime and the published policy
// cannot drift apart silently.
func TestRegistrationMatchesPolicyFile(t *testing.T) {
	// The test binary's working directory is this package's directory;
	// the policy file lives at the monorepo root's docs/security/.
	candidates := []string{
		filepath.Join("..", "..", "..", "docs", "security", "tls-policy.yaml"),
		filepath.Join("..", "..", "..", "..", "docs", "security", "tls-policy.yaml"),
	}
	var raw []byte
	for _, path := range candidates {
		if data, err := os.ReadFile(path); err == nil {
			raw = data
			break
		}
	}
	if raw == nil {
		t.Skip("tls-policy.yaml not found relative to the test binary (running outside the workspace checkout)")
	}

	var policy policyFile
	if err := yaml.Unmarshal(raw, &policy); err != nil {
		t.Fatalf("parsing tls-policy.yaml: %v", err)
	}
	if policy.Floor != "TLSv1.3" {
		t.Errorf("policy floor = %q, want TLSv1.3", policy.Floor)
	}

	var entry *struct {
		Target  string `yaml:"target"`
		Minimum string `yaml:"minimum"`
		Reason  string `yaml:"reason"`
		Owner   string `yaml:"owner"`
	}
	for i := range policy.Exception {
		if policy.Exception[i].Target == bmcRedfishTargetID {
			entry = &policy.Exception[i]
		}
	}
	if entry == nil {
		t.Fatalf("tls-policy.yaml has no entry for %q", bmcRedfishTargetID)
	}

	rec, ok := tlsconfig.Exception(bmcRedfishTargetID)
	if !ok {
		t.Fatalf("no runtime registration for %q — the init should have registered it", bmcRedfishTargetID)
	}
	if want := uint16(tls.VersionTLS12); rec.Minimum != want {
		t.Errorf("runtime minimum = %v, want %v (TLSv1.2 per policy)", rec.Minimum, want)
	}
	if entry.Minimum != "TLSv1.2" {
		t.Errorf("policy minimum = %q, want TLSv1.2", entry.Minimum)
	}
	if entry.Owner != rec.Owner {
		t.Errorf("policy owner = %q, runtime owner = %q", entry.Owner, rec.Owner)
	}
	// Compare all three fields: a matching target ID alone must not pass
	// the drift check (OSAC-9587).
	if entry.Reason != rec.Reason {
		t.Errorf("policy reason = %q, runtime reason = %q", entry.Reason, rec.Reason)
	}
}
