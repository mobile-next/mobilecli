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

	approval, err := devices.ParseAppLinksApproval(req.Domains)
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
		return nil, err
	}
	return appLinksApprovable(device)
}

func appLinksApprovable(device devices.ControllableDevice) (devices.AppLinksApprovable, error) {
	approvable, ok := device.(devices.AppLinksApprovable)
	if !ok {
		return nil, fmt.Errorf("app links approval is not supported on %s %s devices", device.Platform(), device.DeviceType())
	}
	return approvable, nil
}
