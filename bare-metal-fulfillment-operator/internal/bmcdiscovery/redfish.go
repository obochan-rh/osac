/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package bmcdiscovery

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/stmcginnis/gofish"

	tlsconfig "github.com/osac-project/osac/pkg/tlsconfig"
)

// redfishRequestTimeout bounds each Redfish HTTP request during discovery.
const redfishRequestTimeout = 30 * time.Second

// bmcRedfishTargetID is the approved tls-policy.yaml exception target
// for the Redfish BMC path: fielded BMC firmware includes TLS 1.2-only
// implementations (OSAC-8702, owner: bare-metal team).
const bmcRedfishTargetID = "bmc-redfish"

func init() {
	tlsconfig.RegisterException(bmcRedfishTargetID, tls.VersionTLS12,
		"fielded BMC firmware includes TLS 1.2-only implementations; a BMC below this minimum fails provisioning with firmware-upgrade guidance",
		"bare-metal team")
}

// Discoverer discovers Redfish system paths by querying a BMC's
// Redfish API and matching ethernet interface MAC addresses to the
// host's boot MAC address.
type Discoverer interface {
	DiscoverSystemPath(ctx context.Context, bmcIP, bootMAC, username, password string) (string, error)
}

var _ Discoverer = (*GofishDiscoverer)(nil)

// GofishDiscoverer implements Discoverer using the gofish Redfish
// client library. Set InsecureSkipVerify to true only for
// development or when BMCs use self-signed certificates.
type GofishDiscoverer struct {
	InsecureSkipVerify bool
}

// DiscoverSystemPath connects to the BMC at bmcIP, iterates over
// Redfish Systems and their EthernetInterfaces, and returns the
// system's OData ID path that has an interface matching bootMAC.
func (d *GofishDiscoverer) DiscoverSystemPath(
	ctx context.Context,
	bmcIP, bootMAC, username, password string,
) (string, error) {
	redfishTLSConfig := tlsconfig.NewExceptionTLSConfig(bmcRedfishTargetID)
	redfishTLSConfig.InsecureSkipVerify = d.InsecureSkipVerify //nolint:gosec // user-controlled flag
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSClientConfig = redfishTLSConfig
	config := gofish.ClientConfig{
		Endpoint: "https://" + formatHost(bmcIP),
		Username: username,
		Password: password,
		// An explicit request timeout keeps a hung BMC from stalling
		// discovery indefinitely; gofish's own defaults do not apply to
		// a caller-provided client.
		HTTPClient: &http.Client{Transport: transport, Timeout: redfishRequestTimeout},
	}

	client, err := gofish.ConnectContext(ctx, config)
	if err != nil {
		return "", fmt.Errorf("failed to connect to Redfish at %s: %w%s", bmcIP, err, firmwareUpgradeGuidance(err))
	}
	defer client.Logout()

	service := client.GetService()
	systems, err := service.Systems()
	if err != nil {
		return "", fmt.Errorf("failed to list Redfish systems on %s: %w", bmcIP, err)
	}

	var queryErrors []error
	for _, system := range systems {
		ethInterfaces, err := system.EthernetInterfaces()
		if err != nil {
			queryErrors = append(queryErrors, fmt.Errorf("system %s: %w", system.ODataID, err))
			continue
		}

		for _, eth := range ethInterfaces {
			if strings.EqualFold(eth.MACAddress, bootMAC) {
				return system.ODataID, nil
			}
		}
	}

	if len(queryErrors) > 0 {
		return "", fmt.Errorf("%w: boot MAC %s not found on BMC %s (query errors: %w)",
			ErrNoMACMatch, bootMAC, bmcIP, errors.Join(queryErrors...))
	}

	return "", fmt.Errorf("%w: boot MAC %s not found on BMC %s", ErrNoMACMatch, bootMAC, bmcIP)
}

// firmwareUpgradeGuidance returns the actionable note required by the PRD
// (OSAC-8702 FR-6) when a BMC connection failure indicates the BMC cannot
// negotiate the approved minimum TLS version. A protocol-version
// rejection is direct evidence the BMC lacks TLS 1.2, so the note states
// it firmly; a cipher-suite failure alone does not establish the BMC's
// supported version, so that note stays hedged. Both point at firmware:
// the fix is upgrading the BMC, not a client-side setting.
func firmwareUpgradeGuidance(err error) string {
	msg := err.Error()
	switch {
	case strings.Contains(msg, "protocol version"):
		return "; the BMC does not support TLS 1.2, the approved minimum " +
			"for the Redfish path: upgrade the BMC firmware to a version " +
			"that supports TLS 1.2 or newer"
	case strings.Contains(msg, "no cipher suite"):
		return "; the TLS handshake failed without a shared cipher suite, " +
			"which usually indicates the BMC's TLS version or cipher " +
			"support is below the approved minimum: check and if needed " +
			"upgrade the BMC firmware"
	default:
		return ""
	}
}
