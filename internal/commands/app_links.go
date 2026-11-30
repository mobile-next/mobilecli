package commands

import (
	"fmt"
	"strings"

	"github.com/mobile-next/mobilecli/internal/devices"
)

type AppLinksRequest struct {
	DeviceID string `json:"deviceId"`
	BundleID string `json:"bundleId"`
	Domains  string `json:"domains"`
}

// ParseAppLinksApproval reads "all", "none" or a comma-separated list of
// domains. Entries are trimmed and de-duplicated; empty entries, and "all" or
// "none" inside a list or in another case, are rejected.
func ParseAppLinksApproval(s string) (devices.AppLinksApproval, error) {
	switch s {
	case "all":
		return devices.AppLinksApproval{All: true}, nil
	case "none":
		return devices.AppLinksApproval{}, nil
	}

	var domains []string
	seen := make(map[string]bool)
	for _, entry := range strings.Split(s, ",") {
		domain := strings.TrimSpace(entry)
		if domain == "" {
			return devices.AppLinksApproval{}, fmt.Errorf("invalid domains %q, expected all, none or a comma-separated list of domains", s)
		}
		if strings.EqualFold(domain, "all") || strings.EqualFold(domain, "none") {
			return devices.AppLinksApproval{}, fmt.Errorf("invalid domains %q, all and none must be given alone and in lowercase", s)
		}
		if !seen[domain] {
			seen[domain] = true
			domains = append(domains, domain)
		}
	}
	return devices.AppLinksApproval{Domains: domains}, nil
}

// describeAppLinksApproval is the success message for an approval applied to bundleID.
func describeAppLinksApproval(bundleID string, approval devices.AppLinksApproval) string {
	if approval.All {
		return fmt.Sprintf("approved all app-link domains for %s", bundleID)
	}
	if len(approval.Domains) == 0 {
		return fmt.Sprintf("un-approved all app-link domains for %s", bundleID)
	}
	return fmt.Sprintf("approved %s for %s", strings.Join(approval.Domains, ", "), bundleID)
}

func AppLinksCommand(req AppLinksRequest) *CommandResponse {
	if req.BundleID == "" {
		return NewErrorResponse(fmt.Errorf("bundle ID is required"))
	}

	approval, err := ParseAppLinksApproval(req.Domains)
	if err != nil {
		return NewErrorResponse(err)
	}

	approvable, err := findAppLinksApprovableDevice(req.DeviceID)
	if err != nil {
		return NewErrorResponse(err)
	}

	if err := approvable.SetAppLinksApproval(req.BundleID, approval); err != nil {
		return NewErrorResponse(fmt.Errorf("failed to set app links: %w", err))
	}

	return NewSuccessResponse(map[string]any{
		"message": describeAppLinksApproval(req.BundleID, approval),
	})
}

// findAppLinksApprovableDevice resolves a device and asserts it can approve app links
func findAppLinksApprovableDevice(deviceID string) (devices.AppLinksApprovable, error) {
	device, err := FindDeviceOrAutoSelect(deviceID)
	if err != nil {
		return nil, fmt.Errorf("error finding device: %w", err)
	}
	return appLinksApprovable(device)
}

func appLinksApprovable(device devices.ControllableDevice) (devices.AppLinksApprovable, error) {
	approvable, ok := device.(devices.AppLinksApprovable)
	if !ok {
		return nil, fmt.Errorf("app links approval is only supported on Android, not on %s %s devices", device.Platform(), device.DeviceType())
	}
	return approvable, nil
}
