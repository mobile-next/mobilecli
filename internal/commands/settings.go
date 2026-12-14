package commands

import (
	"fmt"

	"github.com/mobile-next/mobilecli/internal/devices"
	"github.com/mobile-next/mobilecli/internal/utils"
)

// values the on/off settings accept
const (
	settingOn  = "on"
	settingOff = "off"
)

// ApplySettingsRequest applies device-level settings to a device. Pointer
// fields distinguish "not provided" from a zero value, so only the settings
// explicitly set are touched (PATCH semantics).
type ApplySettingsRequest struct {
	DeviceID   string  `json:"deviceId"`
	Animations *string `json:"animations,omitempty"` // "on" or "off"
	Appearance *string `json:"appearance,omitempty"` // "light" or "dark"
	// PasswordAutoFill is "off". iOS and Android devices, simulators and emulators.
	PasswordAutoFill *string `json:"passwordAutoFill,omitempty"`
}

// ApplySettingsCommand applies the provided device settings. Animations and
// appearance are skipped with a debug log where a platform cannot honor them.
// Password AutoFill fails instead: a test that relies on it would otherwise
// meet the "Save Password?" sheet with no hint why. Turning it on is not
// offered: the Settings app also changes related switches when it comes back on.
func ApplySettingsCommand(req ApplySettingsRequest) *CommandResponse {
	if req.PasswordAutoFill != nil && *req.PasswordAutoFill != settingOff {
		return NewErrorResponse(fmt.Errorf("invalid value for password autofill '%s', must be 'off'", *req.PasswordAutoFill))
	}

	device, err := findDeviceForSettings(req)
	if err != nil {
		return NewErrorResponse(err)
	}

	if req.PasswordAutoFill != nil {
		err = applyPasswordAutoFill(device)
		if err != nil {
			return NewErrorResponse(err)
		}
	}

	if req.Animations != nil {
		err = applyAnimations(device, *req.Animations)
		if err != nil {
			return NewErrorResponse(err)
		}
	}

	if req.Appearance != nil {
		err = applyAppearance(device, *req.Appearance)
		if err != nil {
			return NewErrorResponse(err)
		}
	}

	return NewSuccessResponse(OK)
}

// findDeviceForSettings starts the device agent only when a setting needs it:
// appearance and password autofill go through DeviceKit on iOS, while
// animations are plain adb.
func findDeviceForSettings(req ApplySettingsRequest) (devices.ControllableDevice, error) {
	if req.Appearance != nil || req.PasswordAutoFill != nil {
		return FindDeviceWithAgent(req.DeviceID)
	}

	return FindDeviceOrAutoSelect(req.DeviceID)
}

func applyAnimations(device devices.ControllableDevice, animations string) error {
	if animations != settingOn && animations != settingOff {
		return fmt.Errorf("invalid value for animations '%s', must be 'on' or 'off'", animations)
	}

	configurable, ok := device.(devices.AnimationConfigurable)
	if !ok {
		utils.Verbose("animations not supported on %s (%s), skipping", device.ID(), device.Platform())
		return nil
	}

	err := configurable.SetAnimationsEnabled(animations == settingOn)
	if err != nil {
		return fmt.Errorf("failed to apply animations setting: %v", err)
	}

	return nil
}

func applyPasswordAutoFill(device devices.ControllableDevice) error {
	disabler, ok := device.(devices.PasswordAutoFillDisabler)
	if !ok {
		return fmt.Errorf("password autofill can only be turned off on iOS and Android devices, not on %s (%s %s)", device.ID(), device.Platform(), device.DeviceType())
	}

	err := disabler.DisablePasswordAutoFill()
	if err != nil {
		return fmt.Errorf("failed to turn off password autofill: %v", err)
	}

	return nil
}

func applyAppearance(device devices.ControllableDevice, appearance string) error {
	if appearance != "light" && appearance != "dark" {
		return fmt.Errorf("invalid value for appearance '%s', must be 'light' or 'dark'", appearance)
	}

	configurable, ok := device.(devices.AppearanceConfigurable)
	if !ok {
		utils.Verbose("appearance not supported on %s (%s), skipping", device.ID(), device.Platform())
		return nil
	}

	err := configurable.SetAppearance(appearance)
	if err != nil {
		return fmt.Errorf("failed to apply appearance setting: %v", err)
	}

	return nil
}
