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
	"errors"
	"strings"
	"testing"
)

func TestFirmwareUpgradeGuidanceProtocolVersion(t *testing.T) {
	err := errors.New("tls: server selected unsupported protocol version 12")
	got := firmwareUpgradeGuidance(err)
	if !strings.Contains(got, "does not support TLS 1.2") {
		t.Errorf("protocol-version guidance = %q, want the firm TLS 1.2 statement", got)
	}
}

func TestFirmwareUpgradeGuidanceCipherSuite(t *testing.T) {
	err := errors.New("tls: no cipher suite supported by both client and server")
	got := firmwareUpgradeGuidance(err)
	if !strings.Contains(got, "usually indicates") {
		t.Errorf("cipher-suite guidance = %q, want the hedged wording that does not claim a version", got)
	}
	if strings.Contains(got, "does not support TLS 1.2") {
		t.Errorf("cipher-suite guidance = %q, must not claim the BMC's supported version", got)
	}
}

func TestFirmwareUpgradeGuidanceUnrelatedError(t *testing.T) {
	got := firmwareUpgradeGuidance(errors.New("connection refused"))
	if got != "" {
		t.Errorf("unrelated error guidance = %q, want empty", got)
	}
}
