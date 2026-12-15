package ios

import (
	"testing"

	goios "github.com/danielpaulus/go-ios/ios"
	"github.com/stretchr/testify/assert"
)

func servicesOf(ports map[string]uint32) goios.RsdPortProvider {
	services := goios.RsdHandshakeResponse{Services: map[string]goios.RsdServiceEntry{}}
	for name, port := range ports {
		services.Services[name] = goios.RsdServiceEntry{Port: port}
	}
	return services
}

// the device entry is empty, so doing anything with the device would fail
func TestADeviceWithDeveloperServicesIsLeftAlone(t *testing.T) {
	services := servicesOf(map[string]uint32{developerService: 49233})
	assert.NoError(t, EnsureDeveloperImage(goios.DeviceEntry{}, services, func() { t.Error("nothing to mount") }))
}

func TestADeviceWithUnknownServicesIsLeftAlone(t *testing.T) {
	assert.NoError(t, EnsureDeveloperImage(goios.DeviceEntry{}, nil, func() { t.Error("nothing to mount") }))
}

func TestADeviceWithoutDeveloperServicesNeedsTheImage(t *testing.T) {
	assert.True(t, lacksDeveloperServices(servicesOf(map[string]uint32{"com.apple.mobile.installation_proxy.shim.remote": 49153})))
}
