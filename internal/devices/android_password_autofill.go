package devices

import (
	"fmt"
	"strings"

	"github.com/mobile-next/mobilecli/internal/utils"
)

const (
	autofillServiceSetting = "autofill_service"
	// noAutofillService is how Android prints, and accepts, an unset service
	noAutofillService = "null"
	// without --user, settings reads and writes the system user, not the one
	// in front when a secondary user is running
	foregroundUser = "current"
)

// DisablePasswordAutoFill clears the system autofill service, which offers to
// fill and save passwords. It reads the setting first and does nothing when
// no service is set. No root is needed.
func (d *AndroidDevice) DisablePasswordAutoFill() error {
	service, err := d.autofillService()
	if err != nil {
		return err
	}

	if isNoAutofillService(service) {
		utils.Verbose("password autofill is already off")
		return nil
	}

	_, err = d.runAdbCommand("shell", "settings", "put", "--user", foregroundUser, "secure", autofillServiceSetting, noAutofillService)
	if err != nil {
		return fmt.Errorf("failed to clear the autofill service: %w", err)
	}

	service, err = d.autofillService()
	if err != nil {
		return err
	}

	if !isNoAutofillService(service) {
		return fmt.Errorf("the autofill service is still %s after clearing it", service)
	}

	return nil
}

func (d *AndroidDevice) autofillService() (string, error) {
	output, err := d.runAdbCommand("shell", "settings", "get", "--user", foregroundUser, "secure", autofillServiceSetting)
	if err != nil {
		return "", fmt.Errorf("failed to read the autofill service: %w", err)
	}

	return strings.TrimSpace(string(output)), nil
}

func isNoAutofillService(service string) bool {
	return service == "" || service == noAutofillService
}
