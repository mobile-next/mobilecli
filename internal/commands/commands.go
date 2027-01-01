package commands

import (
	"fmt"
	"strings"
	"sync"

	"github.com/mobile-next/mobilecli/internal/devices"
	"github.com/mobile-next/mobilecli/internal/utils"
)

// CommandResponse represents a standardized response format for all commands
type CommandResponse struct {
	Status string `json:"status"`
	Data   any    `json:"data,omitempty"`
	Error  string `json:"error,omitempty"`
}

// OKResult is returned by commands that produce no meaningful output data.
type OKResult struct {
	Status string `json:"status"`
}

// MessageResult is returned by commands that produce a human-readable message.
type MessageResult struct {
	Message string `json:"message"`
}

// DeviceActionResult is returned by device lifecycle commands (boot, shutdown)
// that include device metadata alongside a message.
type DeviceActionResult struct {
	Message  string `json:"message"`
	Platform string `json:"platform"`
	Type     string `json:"type"`
	Version  string `json:"version"`
}

// OK is the canonical success response for void commands.
var OK = OKResult{Status: "ok"}

// NewSuccessResponse creates a success response
func NewSuccessResponse(data any) *CommandResponse {
	return &CommandResponse{
		Status: "ok",
		Data:   data,
	}
}

// NewErrorResponse creates an error response
func NewErrorResponse(err error) *CommandResponse {
	return &CommandResponse{
		Status: "error",
		Error:  err.Error(),
	}
}

var (
	mu         sync.RWMutex
	fleetToken string
)

func SetFleetConfig(token string) {
	mu.Lock()
	fleetToken = token
	mu.Unlock()
}

func GetFleetToken() string {
	mu.RLock()
	defer mu.RUnlock()
	return fleetToken
}

func getRemoteControllableDevices() []devices.ControllableDevice {
	token := GetFleetToken()
	if token == "" {
		return nil
	}

	remoteInfos, err := FetchRemoteDevices(token)
	if err != nil {
		utils.Verbose("failed to fetch remote devices: %v", err)
		return nil
	}

	var result []devices.ControllableDevice
	for _, info := range remoteInfos {
		result = append(result, devices.NewRemoteDevice(info, token))
	}

	return result
}

// DeviceCache provides a simple cache for devices to avoid repeated lookups
var deviceCache = make(map[string]devices.ControllableDevice)

// A replacement must not reuse a runner its previous owner is still stopping.
// mu protects this map, but cleanup and waiting happen outside the lock.
var deviceCleanups = make(map[string]chan struct{})

// shutdownHook holds the shutdown hook for resource cleanup tracking.
// It is set once at application startup via SetShutdownHook and used by commands
// to register cleanup functions for graceful shutdown.
var shutdownHook *devices.ShutdownHook

// SetShutdownHook sets the global shutdown hook for resource cleanup.
// This should be called once at application startup (main.go or server.go).
// The hook is used to register cleanup functions that will be called
// during graceful shutdown (SIGINT/SIGTERM).
func SetShutdownHook(hook *devices.ShutdownHook) {
	mu.Lock()
	shutdownHook = hook
	mu.Unlock()
}

// GetShutdownHook returns the current shutdown hook.
// Returns nil if SetShutdownHook has not been called yet.
// Commands use this to register cleanup functions.
func GetShutdownHook() *devices.ShutdownHook {
	mu.RLock()
	defer mu.RUnlock()
	return shutdownHook
}

// FindDevice finds a device by ID, using cache when possible
func FindDevice(deviceID string) (devices.ControllableDevice, error) {
	if deviceID == "" {
		return nil, fmt.Errorf("device ID is required")
	}

	if device, _ := cachedDevice(deviceID); device != nil {
		return device, nil
	}

	// get all devices including offline ones and find the one we want
	allDevices, err := devices.GetAllControllableDevices(true)
	if err != nil {
		return nil, fmt.Errorf("error getting devices: %w", err)
	}

	// append remote devices
	allDevices = append(allDevices, getRemoteControllableDevices()...)

	for _, d := range allDevices {
		if d.ID() == deviceID {
			return cacheDevice(d), nil
		}
	}

	return nil, fmt.Errorf("device not found: %s", deviceID)
}

// FindDeviceOrAutoSelect finds a device by ID, or auto-selects if deviceID is empty
func FindDeviceOrAutoSelect(deviceID string) (devices.ControllableDevice, error) {
	// if deviceID is provided, use existing logic
	if deviceID != "" {
		return FindDevice(deviceID)
	}

	// get all devices for auto-selection
	allDevices, err := devices.GetAllControllableDevices(false)
	if err != nil {
		return nil, fmt.Errorf("error getting devices: %w", err)
	}

	// append remote devices
	allDevices = append(allDevices, getRemoteControllableDevices()...)

	// filter to only online devices for auto-selection
	var onlineDevices []devices.ControllableDevice
	for _, d := range allDevices {
		if d.State() == "online" {
			onlineDevices = append(onlineDevices, d)
		}
	}

	if len(onlineDevices) == 0 {
		return nil, fmt.Errorf("no online devices found")
	}

	if len(onlineDevices) > 1 {
		err = fmt.Errorf("multiple devices found (%d), please specify --device or MOBILECLI_DEVICE with one of: %s", len(onlineDevices), getDeviceIDList(onlineDevices))
		return nil, err
	}

	return autoSelectedDevice(onlineDevices[0], FindDevice)
}

func autoSelectedDevice(scanned devices.ControllableDevice, find func(string) (devices.ControllableDevice, error)) (devices.ControllableDevice, error) {
	cached, invalidated := cachedDevice(scanned.ID())
	if invalidated {
		// The scan predates the transport change. Only rescan on eviction.
		return find(scanned.ID())
	}
	if cached != nil {
		return cached, nil
	}
	return cacheDevice(scanned), nil
}

// cachedDevice distinguishes a transport change from an ordinary cache miss.
func cachedDevice(deviceID string) (device devices.ControllableDevice, invalidated bool) {
	mu.RLock()
	device = deviceCache[deviceID]
	recording := nativeRecorders[deviceID] != nil
	cleaning := deviceCleanups[deviceID] != nil
	mu.RUnlock()
	if device == nil || recording {
		return device, cleaning
	}
	moved, ok := device.(interface {
		TransportChanged() bool
		Cleanup() error
	})
	if !ok {
		return device, false
	}
	changed := moved.TransportChanged()
	// Discovery runs outside the lock. A recording may have started or a
	// concurrent lookup may have replaced this instance in the meantime.
	mu.Lock()
	if current := deviceCache[deviceID]; !changed || current != device || nativeRecorders[deviceID] != nil {
		mu.Unlock()
		return current, current == nil
	}
	delete(deviceCache, deviceID)
	done := make(chan struct{})
	deviceCleanups[deviceID] = done
	mu.Unlock()
	defer func() {
		mu.Lock()
		delete(deviceCleanups, deviceID)
		close(done)
		mu.Unlock()
	}()
	utils.Verbose("device %s changed transport, reconnecting", deviceID)
	if err := moved.Cleanup(); err != nil {
		utils.Verbose("cleanup of %s before reconnecting: %v", deviceID, err)
	}
	return nil, true
}

// cacheDevice stores d unless a concurrent lookup already cached the same ID,
// and returns whichever instance is in the cache. Every caller must end up with
// the same instance: a device guards its on-device state with its own mutexes,
// and those protect nothing if each request holds a different copy.
func cacheDevice(d devices.ControllableDevice) devices.ControllableDevice {
	id := d.ID()
	mu.Lock()
	defer mu.Unlock()
	for deviceCleanups[id] != nil {
		done := deviceCleanups[id]
		mu.Unlock()
		<-done
		mu.Lock()
	}
	if cached, exists := deviceCache[id]; exists {
		return cached
	}
	deviceCache[id] = d
	return d
}

// EvictDevicesNotIn drops cached devices that a fresh scan no longer reports,
// so a long-lived daemon does not keep handing out unplugged devices.
func EvictDevicesNotIn(presentIDs []string) {
	present := make(map[string]bool, len(presentIDs))
	for _, id := range presentIDs {
		present[id] = true
	}
	mu.Lock()
	defer mu.Unlock()
	for id := range deviceCache {
		if !present[id] && nativeRecorders[id] == nil {
			delete(deviceCache, id)
		}
	}
}

// getDeviceIDList returns a comma-separated list of device IDs for error messages
func getDeviceIDList(devices []devices.ControllableDevice) string {
	var ids []string
	for _, d := range devices {
		ids = append(ids, d.ID())
	}
	return fmt.Sprintf("[%s]", strings.Join(ids, ", "))
}

// FindDeviceWithAgent finds a device by ID (or auto-selects one) and makes sure
// its agent is running, so callers can immediately drive the device.
func FindDeviceWithAgent(deviceID string) (devices.ControllableDevice, error) {
	targetDevice, err := FindDeviceOrAutoSelect(deviceID)
	if err != nil {
		return nil, fmt.Errorf("error finding device: %w", err)
	}

	err = targetDevice.StartAgent(devices.StartAgentConfig{
		Hook: GetShutdownHook(),
	})
	if err != nil {
		return nil, fmt.Errorf("failed to start agent on device %s: %w", targetDevice.ID(), err)
	}

	return targetDevice, nil
}
