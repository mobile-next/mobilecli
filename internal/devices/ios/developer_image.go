package ios

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	goios "github.com/danielpaulus/go-ios/ios"
	"github.com/danielpaulus/go-ios/ios/imagemounter"
	"github.com/mobile-next/mobilecli/internal/utils"
)

// developerService is one of the services that come with the developer disk image.
const developerService = "com.apple.dt.testmanagerd.remote"

// ErrDeveloperModeOff is returned for a device that does not allow developer services.
var ErrDeveloperModeOff = errors.New("Developer Mode is off on this device: turn it on in Settings > Privacy & Security > Developer Mode, then restart the device") //nolint:staticcheck // starts with the name of the setting

// imageMountMu keeps concurrent commands from downloading or mounting the image twice.
var imageMountMu sync.Mutex

// EnsureDeveloperImage mounts the developer disk image on an iOS 17+ device that has none.
// It holds the services that run tests, launch apps and simulate locations, and a reboot
// unmounts it. Xcode mounts it on a Mac, but nothing does on Linux and Windows.
//
// services are the services the device offers through its tunnel. When the developer ones
// are among them nothing is done, however the image got there. onMount is called before
// the slow part.
func EnsureDeveloperImage(device goios.DeviceEntry, services goios.RsdPortProvider, onMount func()) error {
	if !lacksDeveloperServices(services) {
		return nil
	}

	imageMountMu.Lock()
	defer imageMountMu.Unlock()

	enabled, err := imagemounter.IsDevModeEnabled(device)
	if err != nil {
		utils.Verbose("could not check Developer Mode: %v", err)
	} else if !enabled {
		return ErrDeveloperModeOff
	}

	// another command may have mounted it while this one waited for the lock
	mounted, err := isImageMounted(device)
	if err != nil {
		utils.Verbose("could not check for a developer disk image: %v", err)
	}
	if mounted {
		return nil
	}

	onMount()
	cacheDir, err := os.UserCacheDir()
	if err != nil {
		return err
	}
	imageDir, err := imagemounter.DownloadImageFor(device, filepath.Join(cacheDir, "mobilecli", "developer-images"))
	if err != nil {
		return fmt.Errorf("failed to download the developer disk image: %w", err)
	}
	if err := imagemounter.MountImage(device, imageDir); err != nil {
		return fmt.Errorf("failed to mount the developer disk image: %w", err)
	}
	return nil
}

// lacksDeveloperServices is false when the services are not known, as that is no proof that
// the image is missing.
func lacksDeveloperServices(services goios.RsdPortProvider) bool {
	return services != nil && services.GetPort(developerService) == 0
}

func isImageMounted(device goios.DeviceEntry) (bool, error) {
	mounter, err := imagemounter.NewImageMounter(device)
	if err != nil {
		return false, err
	}
	defer func() { _ = mounter.Close() }()

	images, err := mounter.ListImages()
	return len(images) > 0, err
}
