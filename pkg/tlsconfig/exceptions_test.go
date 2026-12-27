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
	"crypto/tls"
	"testing"

	"github.com/osac-project/osac/pkg/tlsconfig"
)

func TestExceptionAccessors(t *testing.T) {
	tlsconfig.RegisterException("accessor-test-target",
		tls.VersionTLS12, "accessor test reason", "accessor test owner")

	rec, ok := tlsconfig.Exception("accessor-test-target")
	if !ok {
		t.Fatal("Exception did not find a registered target")
	}
	if rec.Minimum != tls.VersionTLS12 || rec.Reason != "accessor test reason" || rec.Owner != "accessor test owner" {
		t.Errorf("record = %+v", rec)
	}

	if _, ok := tlsconfig.Exception("never-registered"); ok {
		t.Error("Exception reported an unregistered target")
	}

	all := tlsconfig.Exceptions()
	rec2, ok := all["accessor-test-target"]
	if !ok || rec2.Owner != "accessor test owner" {
		t.Errorf("Exceptions() missing the registered entry: %+v", all)
	}
}
