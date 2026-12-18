package devices

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	goios "github.com/danielpaulus/go-ios/ios"
	"github.com/danielpaulus/go-ios/ios/crashreport"
	"github.com/danielpaulus/go-ios/ios/diagnostics"
	"github.com/danielpaulus/go-ios/ios/installationproxy"
	"github.com/danielpaulus/go-ios/ios/instruments"
	"github.com/danielpaulus/go-ios/ios/ostrace"
	"github.com/danielpaulus/go-ios/ios/testmanagerd"
	"github.com/danielpaulus/go-ios/ios/tunnel"
	"github.com/danielpaulus/go-ios/ios/zipconduit"
	lru "github.com/hashicorp/golang-lru/v2"
	"github.com/mobile-next/mobilecli/internal/devices/devicekit"
	"github.com/mobile-next/mobilecli/internal/devices/devicekit/mjpeg"
	"github.com/mobile-next/mobilecli/internal/devices/ios"
	"github.com/mobile-next/mobilecli/internal/utils"
	log "github.com/sirupsen/logrus"
)

const (
	portRangeStart            = 8100
	portRangeEnd              = 8299
	deviceKitHTTPPort         = 12004 // device-side HTTP server port
	deviceKitStreamPort       = 12005 // device-side H.264 TCP stream port
	deviceKitBroadcastTimeout = 5 * time.Second
	agentRunnerBundleID       = "com.mobilenext.devicekit-iosUITests.xctrunner"
)

// deviceInfoCache caches device name and OS version to avoid expensive GetValues() calls
type deviceInfoCacheEntry struct {
	DeviceName  string
	OSVersion   string
	ProductType string
}

var (
	deviceInfoCache     *lru.Cache[string, deviceInfoCacheEntry]
	deviceInfoCacheOnce sync.Once
)

// getDeviceInfoCache returns the singleton cache instance
func getDeviceInfoCache() *lru.Cache[string, deviceInfoCacheEntry] {
	deviceInfoCacheOnce.Do(func() {
		var err error
		deviceInfoCache, err = lru.New[string, deviceInfoCacheEntry](32)
		if err != nil {
			// should never happen with valid size
			panic(fmt.Sprintf("failed to create device info cache: %v", err))
		}
	})
	return deviceInfoCache
}

type IOSDevice struct {
	Udid        string `json:"UniqueDeviceID"`
	DeviceName  string `json:"DeviceName"`
	OSVersion   string `json:"Version"`
	ProductType string `json:"ProductType"`

	startMu                     sync.Mutex       // serializes StartAgent: connection check, rebuild, launch
	mu                          sync.Mutex       // protects fields below
	flutterCandidate            flutterCandidate // Info.plist verdict for the last foreground process
	tunnelManager               *ios.TunnelManager
	deviceKitClient             *devicekit.DeviceKitClient
	mjpegClient                 *mjpeg.DeviceKitMjpegClient
	deviceKitCancel             context.CancelFunc
	deviceKitDone               chan struct{} // closed when the runner started with deviceKitCancel exits
	agentTunnelAddr             string        // tunnel address the running agent forwarder/runner use, "" for usbmuxd
	agentTunnelPort             int           // local userspace tunnel port that forwarder dials, 0 for usbmuxd
	agentOverUSB                *bool         // connection the agent and tunnel were set up over, nil before the first start
	portForwarderDeviceKitAgent *ios.PortForwarder
	portForwarderMjpeg          *ios.PortForwarder
	portForwarderDeviceKit      *ios.PortForwarder                     // devicekit http forwarder
	portForwarderAvc            *ios.PortForwarder                     // devicekit h264 stream forwarder
	avcStreamConn               net.Conn                               // live h264 stream conn, doubles as the control channel
	locationSimulationService   *instruments.LocationSimulationService // open while an ios 17+ location override is held

	avcWriteMu sync.Mutex // serializes control writes on avcStreamConn
	avcStream  avcHub     // fans the single h264 stream out to every concurrent capture
}

func (d *IOSDevice) ID() string {
	return d.Udid
}

func (d *IOSDevice) Name() string {
	return d.DeviceName
}

func (d *IOSDevice) Version() string {
	return d.OSVersion
}

func (d *IOSDevice) Platform() string {
	return PlatformIOS
}

func (d *IOSDevice) DeviceType() string {
	return DeviceTypeReal
}

func (d *IOSDevice) State() string {
	return StateOnline
}

func getDeviceInfo(deviceEntry goios.DeviceEntry) (*IOSDevice, error) {
	log.SetLevel(log.WarnLevel)

	udid := deviceEntry.Properties.SerialNumber

	// check cache first
	cache := getDeviceInfoCache()
	var deviceName, osVersion, productType string

	if cached, ok := cache.Get(udid); ok {
		deviceName = cached.DeviceName
		osVersion = cached.OSVersion
		productType = cached.ProductType
	} else {
		allValues, err := goios.GetValues(deviceEntry)
		if err != nil {
			return nil, fmt.Errorf("failed getting values for device %s: %w", udid, err)
		}

		deviceName = allValues.Value.DeviceName
		osVersion = allValues.Value.ProductVersion
		productType = allValues.Value.ProductType

		// store in cache
		cache.Add(udid, deviceInfoCacheEntry{
			DeviceName:  deviceName,
			OSVersion:   osVersion,
			ProductType: productType,
		})
	}

	device := &IOSDevice{
		Udid:        udid,
		DeviceName:  deviceName,
		OSVersion:   osVersion,
		ProductType: productType,
	}

	tunnelManager, err := ios.NewTunnelManager(udid)
	if err != nil {
		return nil, fmt.Errorf("failed to create tunnel manager for device %s: %w", udid, err)
	}

	device.tunnelManager = tunnelManager
	device.deviceKitClient = devicekit.NewDeviceKitClient("localhost:8100")

	return device, nil
}

func ListIOSDevices() ([]*IOSDevice, error) {
	log.SetLevel(log.WarnLevel)

	deviceList, err := goios.ListDevices()
	if err != nil {
		return nil, fmt.Errorf("failed getting device list: %w", err)
	}

	// go-ios returns one entry per connection (usb, network), dedupe by udid.
	// a device that fails getDeviceInfo (untrusted, locked) is skipped so it
	// does not hide the remaining devices.
	devices := make([]*IOSDevice, 0, len(deviceList.DeviceList))
	seen := make(map[string]bool)
	for _, deviceEntry := range deviceList.DeviceList {
		udid := deviceEntry.Properties.SerialNumber
		if seen[udid] {
			continue
		}

		device, err := getDeviceInfo(deviceEntry)
		if err != nil {
			utils.Verbose("Warning: skipping device %s: %v", udid, err)
			continue
		}
		seen[udid] = true
		devices = append(devices, device)
	}

	return devices, nil
}

func (d *IOSDevice) TakeScreenshot(opts ScreenshotOptions) ([]byte, error) {
	data, err := d.deviceKitClient.TakeScreenshot()
	if err != nil {
		return nil, err
	}
	return utils.ProcessScreenshot(data, opts.Format, opts.Quality, opts.Scale, opts.MaxSize, opts.Clip, opts.ScreenWidthPoints, opts.ScreenHeightPoints)
}

func (d *IOSDevice) Reboot() error {
	log.SetLevel(log.WarnLevel)

	// ensure tunnel is running for iOS 17+
	err := d.startTunnel()
	if err != nil {
		return fmt.Errorf("failed to start tunnel: %w", err)
	}

	device, err := d.getEnhancedDevice()
	if err != nil {
		return fmt.Errorf("failed to get enhanced device connection: %w", err)
	}

	err = diagnostics.Reboot(device)
	if err != nil {
		return fmt.Errorf("reboot failed: %w", err)
	}

	utils.Verbose("Device %s rebooted successfully", d.Udid)
	return nil
}

func (d *IOSDevice) Boot(_ BootOptions) error {
	return fmt.Errorf("boot is not supported for real iOS devices")
}

func (d *IOSDevice) Shutdown() error {
	return fmt.Errorf("shutdown is not supported for real iOS devices")
}

func (d *IOSDevice) Tap(x, y int) error {
	return d.deviceKitClient.Tap(x, y)
}

func (d *IOSDevice) LongPress(x, y, duration int) error {
	return d.deviceKitClient.LongPress(x, y, duration)
}

// SetPickerValue turns the picker wheel at x,y to value
func (d *IOSDevice) SetPickerValue(x, y int, value string) error {
	return d.deviceKitClient.SetPickerValue(x, y, value)
}

func (d *IOSDevice) Swipe(x1, y1, x2, y2, duration int) error {
	return d.deviceKitClient.Swipe(x1, y1, x2, y2, duration)
}

func (d *IOSDevice) GetClipboard() (string, error) {
	return d.deviceKitClient.GetClipboard()
}

func (d *IOSDevice) SetClipboard(text string) error {
	return d.deviceKitClient.SetClipboard(text)
}

func (d *IOSDevice) Gesture(actions []devicekit.TapAction) error {
	return d.deviceKitClient.Gesture(actions)
}

type Tunnel struct {
	Address          string `json:"address"`
	RsdPort          int    `json:"rsdPort"`
	UDID             string `json:"udid"`
	UserspaceTun     bool   `json:"userspaceTun"`
	UserspaceTunPort int    `json:"userspaceTunPort"`
}

func (d *IOSDevice) ListTunnels() ([]Tunnel, error) {
	log.SetLevel(log.WarnLevel)

	if d.tunnelManager == nil {
		return nil, fmt.Errorf("tunnel manager not initialized")
	}

	// Use the library-based tunnel manager to get tunnels directly
	tunnelMgr := d.tunnelManager.GetTunnelManager()
	tunnels, err := tunnelMgr.ListTunnels()
	if err != nil {
		// ListTunnels only errors on serious internal problems, not "no tunnels"
		return nil, fmt.Errorf("failed to list tunnels: %w", err)
	}

	var result []Tunnel
	for _, t := range tunnels {
		// Only return tunnels for this device
		if t.Udid == d.Udid {
			result = append(result, Tunnel{
				Address:          t.Address,
				RsdPort:          t.RsdPort,
				UDID:             t.Udid,
				UserspaceTun:     t.UserspaceTUN,
				UserspaceTunPort: t.UserspaceTUNPort,
			})
		}
	}

	return result, nil
}

func (d *IOSDevice) StartTunnelWithCallback(onProcessDied func(error)) error {
	return d.tunnelManager.StartTunnelWithCallback(onProcessDied)
}

// Cleanup gracefully cleans up all device resources
func (d *IOSDevice) Cleanup() error {
	if !d.hasResourcesToCleanup() {
		return nil
	}

	utils.Verbose("Starting cleanup for device %s (%s)", d.Udid, d.DeviceName)
	var errs []error

	// cleanup each resource type
	if err := d.cleanupDeviceKit(); err != nil {
		errs = append(errs, err)
	}

	if err := d.cleanupPortForwarders(); err != nil {
		errs = append(errs, err)
	}

	if err := d.cleanupTunnel(); err != nil {
		errs = append(errs, err)
	}

	if len(errs) > 0 {
		return fmt.Errorf("device cleanup failed with %d error(s): %v", len(errs), errs)
	}

	return nil
}

// hasResourcesToCleanup checks if there are any resources that need cleanup
func (d *IOSDevice) hasResourcesToCleanup() bool {
	d.mu.Lock()
	defer d.mu.Unlock()

	hasAgent := d.deviceKitCancel != nil
	hasAgentPort := d.portForwarderDeviceKitAgent != nil && d.portForwarderDeviceKitAgent.IsRunning()
	hasMjpegPort := d.portForwarderMjpeg != nil && d.portForwarderMjpeg.IsRunning()
	hasHTTPPort := d.portForwarderDeviceKit != nil && d.portForwarderDeviceKit.IsRunning()
	hasStreamPort := d.portForwarderAvc != nil && d.portForwarderAvc.IsRunning()
	hasTunnel := d.tunnelManager != nil && d.tunnelManager.IsTunnelRunning()

	return hasAgent || hasAgentPort || hasMjpegPort || hasHTTPPort || hasStreamPort || hasTunnel
}

// cleanupDeviceKit cancels the DeviceKit agent context
func (d *IOSDevice) cleanupDeviceKit() error {
	d.mu.Lock()
	cancel := d.deviceKitCancel
	d.deviceKitCancel = nil
	d.mu.Unlock()

	if cancel != nil {
		utils.Verbose("Canceling DeviceKit agent for device %s", d.Udid)
		cancel()
	}

	return nil
}

// cleanupPortForwarders stops the DeviceKit agent, MJPEG, DeviceKit HTTP and AVC port forwarders
func (d *IOSDevice) cleanupPortForwarders() error {
	d.mu.Lock()
	agentForwarder := d.portForwarderDeviceKitAgent
	mjpegForwarder := d.portForwarderMjpeg
	httpForwarder := d.portForwarderDeviceKit
	streamForwarder := d.portForwarderAvc
	d.mu.Unlock()

	var errs []error

	if agentForwarder != nil && agentForwarder.IsRunning() {
		utils.Verbose("Stopping DeviceKit agent port forwarder for device %s", d.Udid)
		if err := agentForwarder.Stop(); err != nil {
			errs = append(errs, fmt.Errorf("failed to stop DeviceKit agent port forwarder: %w", err))
		}
	}

	if mjpegForwarder != nil && mjpegForwarder.IsRunning() {
		utils.Verbose("Stopping mjpeg port forwarder for device %s", d.Udid)
		if err := mjpegForwarder.Stop(); err != nil {
			errs = append(errs, fmt.Errorf("failed to stop mjpeg port forwarder: %w", err))
		}
	}

	if httpForwarder != nil && httpForwarder.IsRunning() {
		utils.Verbose("Stopping DeviceKit HTTP port forwarder for device %s", d.Udid)
		if err := httpForwarder.Stop(); err != nil {
			errs = append(errs, fmt.Errorf("failed to stop DeviceKit HTTP port forwarder: %w", err))
		}
	}

	if streamForwarder != nil && streamForwarder.IsRunning() {
		utils.Verbose("Stopping DeviceKit AVC stream port forwarder for device %s", d.Udid)
		if err := streamForwarder.Stop(); err != nil {
			errs = append(errs, fmt.Errorf("failed to stop DeviceKit AVC stream port forwarder: %w", err))
		}
	}

	if len(errs) > 0 {
		return fmt.Errorf("port forwarder cleanup errors: %v", errs)
	}

	return nil
}

// cleanupTunnel stops the tunnel manager
func (d *IOSDevice) cleanupTunnel() error {
	d.mu.Lock()
	tunnel := d.tunnelManager
	d.mu.Unlock()

	if tunnel != nil && tunnel.IsTunnelRunning() {
		utils.Verbose("Stopping tunnel manager for device %s", d.Udid)
		if err := tunnel.StopTunnel(); err != nil {
			return fmt.Errorf("failed to stop tunnel: %w", err)
		}
	}

	return nil
}

// agentTunnelAddress returns the device side of the tunnel when the agent must be reached
// through it, that is when usbmuxd lists the device only over the network. It returns ""
// over USB, which keeps the usbmuxd forward to the loopback-bound agent. A device without
// USB whose tunnel cannot be found is an error: the usbmuxd path cannot reach its agent.
func (d *IOSDevice) agentTunnelAddress(overUSB bool) (string, error) {
	if !d.requiresTunnel() || overUSB {
		return "", nil
	}
	// the tunnel loop may still be in its handshake when a second start comes in
	deadline := time.Now().Add(10 * time.Second)
	for {
		tunnelInfo, err := d.tunnelManager.GetTunnelManager().FindTunnel(d.Udid)
		if err == nil && tunnelInfo.Address != "" {
			return tunnelInfo.Address, nil
		}
		if time.Now().After(deadline) {
			if err != nil {
				return "", fmt.Errorf("device %s is connected over the network only, but its tunnel is not available: %w", d.Udid, err)
			}
			return "", fmt.Errorf("device %s is connected over the network only, but its tunnel has no address", d.Udid)
		}
		time.Sleep(150 * time.Millisecond)
	}
}

func (d *IOSDevice) requiresTunnel() bool {
	parts := strings.Split(d.OSVersion, ".")
	if len(parts) == 0 {
		return false
	}

	majorVersion, err := strconv.Atoi(parts[0])
	if err != nil {
		utils.Verbose("failed to parse iOS version %s: %v", d.OSVersion, err)
		return false
	}

	return majorVersion >= 17
}

func (d *IOSDevice) waitForTunnelReady() error {
	tunnelMgr := d.tunnelManager.GetTunnelManager()
	timeout := time.After(10 * time.Second)
	ticker := time.NewTicker(150 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-timeout:
			return fmt.Errorf("timeout waiting for tunnel to be ready for device %s", d.Udid)
		case <-ticker.C:
			tunnelInfo, err := tunnelMgr.FindTunnel(d.Udid)
			if err == nil && tunnelInfo.Udid != "" {
				utils.Verbose("Tunnel ready for device %s", d.Udid)
				return nil
			}
		}
	}
}

func (d *IOSDevice) startTunnel() error {
	if !d.requiresTunnel() {
		return nil
	}

	// start tunnel if not already running
	// TunnelManager.StartTunnel() will return error if already running
	err := d.tunnelManager.StartTunnel()
	if err != nil {
		// check if it's the "already running" error, which is fine

		if errors.Is(err, ios.ErrTunnelAlreadyRunning) {
			utils.Verbose("Tunnel already running for this device")
			return nil
		}
		return fmt.Errorf("failed to start tunnel: %w", err)
	}

	utils.Verbose("Started new tunnel for device %s", d.Udid)
	return d.waitForTunnelReady()
}

// ensureDeveloperServices makes sure the services of the developer disk image are there.
// Before iOS 17 the image depends on the iOS version and is left to Xcode.
func (d *IOSDevice) ensureDeveloperServices(onMount func()) error {
	if !d.requiresTunnel() {
		return nil
	}
	if err := d.startTunnel(); err != nil {
		return fmt.Errorf("failed to start tunnel: %w", err)
	}
	tunneled, err := d.getEnhancedDevice()
	if err != nil {
		return fmt.Errorf("failed to get enhanced device connection: %w", err)
	}
	// mounting does not go through the tunnel
	device, err := ios.GetDevice(d.Udid)
	if err != nil {
		return fmt.Errorf("device not found: %s: %w", d.Udid, err)
	}
	return ios.EnsureDeveloperImage(device, tunneled.Rsd, onMount)
}

func (d *IOSDevice) StartAgent(config StartAgentConfig) error {
	// register cleanup hook for this device
	if config.Hook != nil {
		hookName := fmt.Sprintf("ios-device-%s", d.Udid)
		config.Hook.Register(hookName, d.Cleanup)
	}

	// starting an agent on a real device requires quite a few things to happen in the right order:
	// 1. we check if agent is installed on device (with custom bundle identifier). if we don't have it, this is the process:
	//    a. we download the agent bundle from github
	//    b. we need to unzip it to a temp directory
	//    c. we need to modify the Info.plist to set the correct bundle identifier
	//    d. we need to create an entitlements file
	//    e. we need to sign the bundle
	//    f. we need to install the bundle to the device
	// 2. we need to launch the agent ✅
	// 3. we need to make sure there's a tunnel running for iOS17+ ✅
	// 4. we need to set up a forward proxy to port 8100 on the device ✅
	// 5. we need to set up a forward proxy to port 9100 on the device for MJPEG screencapture
	// 6. we need to wait for the agent to be ready ✅
	// 7. just in case, click HOME button ✅

	d.startMu.Lock()
	defer d.startMu.Unlock()

	if _, err := d.deviceKitClient.GetStatus(); err == nil {
		return nil
	}
	utils.Verbose("DeviceKit agent is not running, starting it")

	// detect the connection once per start: the reset, the forwarder and the runner's
	// listen address must all agree on it
	overUSB := true
	if d.requiresTunnel() {
		var err error
		overUSB, err = ios.HasUSBConnection(d.Udid)
		if err != nil {
			return fmt.Errorf("failed to check how device %s is connected: %w", d.Udid, err)
		}
	}

	// before anything talks to the device through the tunnel, which may be stale
	if err := d.resetIfConnectionChanged(overUSB); err != nil {
		return err
	}

	agentBundleId, err := d.findInstalledAgentBundleID()
	if err != nil {
		return err
	}

	config.reportProgress("Starting tunnel")

	// start tunnel if needed (only for iOS 17+)
	err = d.startTunnel()
	if err != nil {
		return err
	}

	// decide the transport once, so the forwarder and the runner's listen address agree
	tunnelAddr, err := d.agentTunnelAddress(overUSB)
	if err != nil {
		return err
	}
	if err := d.resetAgentIfTransportChanged(tunnelAddr, d.userspaceTunnelPort(tunnelAddr)); err != nil {
		return err
	}

	err = d.ensureDeviceKitAgentForwarder(tunnelAddr)
	if err != nil {
		return err
	}

	// check if the agent is already running, now that we have a port forwarder set up
	status, err := d.deviceKitClient.GetStatus()
	utils.Verbose("DeviceKit agent status %s", status)
	if err == nil {
		utils.Verbose("DeviceKit agent is already running")
		return nil
	}

	return d.launchAgent(agentBundleId, config)
}

// resetIfConnectionChanged rebuilds the tunnel and restarts the agent when the device
// moved between USB and network since the agent was set up: a tunnel built over USB dies
// with the cable while go-ios still reports it running.
func (d *IOSDevice) resetIfConnectionChanged(overUSB bool) error {
	if !d.requiresTunnel() {
		return nil
	}

	d.mu.Lock()
	prev := d.agentOverUSB
	d.mu.Unlock()

	if prev != nil && *prev != overUSB {
		utils.Verbose("Device %s moved to %s, rebuilding the tunnel", d.Udid, map[bool]string{true: "USB", false: "network"}[overUSB])
		d.stopAgent()
		if err := d.tunnelManager.ResetTunnel(); err != nil {
			return err
		}
	}

	// record the connection only once the rebuild succeeded, so a failed one is retried
	d.mu.Lock()
	d.agentOverUSB = &overUSB
	d.mu.Unlock()
	return nil
}

// userspaceTunnelPort returns the local userspace tunnel port the forwarder dials, 0 when the
// agent is not reached through a tunnel or the tunnel is not available.
func (d *IOSDevice) userspaceTunnelPort(tunnelAddr string) int {
	if tunnelAddr == "" {
		return 0
	}
	tunnelInfo, err := d.tunnelManager.GetTunnelManager().FindTunnel(d.Udid)
	if err != nil {
		return 0
	}
	return tunnelInfo.UserspaceTUNPort
}

// resetAgentIfTransportChanged stops the agent forwarder and runner when they were set up
// for another transport (USB vs a tunnel address): a runner launched over USB listens on
// loopback only, and a tunnel address changes whenever the tunnel is rebuilt.
func (d *IOSDevice) resetAgentIfTransportChanged(tunnelAddr string, tunnelPort int) error {
	d.mu.Lock()
	// a rebuilt tunnel may keep its device address but listen on a new local port
	changed := d.agentTunnelAddr != tunnelAddr || d.agentTunnelPort != tunnelPort
	forwarder := d.portForwarderDeviceKitAgent
	cancel := d.deviceKitCancel
	d.mu.Unlock()

	if !changed || (forwarder == nil && cancel == nil) {
		return nil
	}
	utils.Verbose("Agent transport changed for device %s, restarting the agent", d.Udid)
	d.stopAgent()
	return nil
}

// stopAgent stops the agent forwarder and abandons the runner: it is only called after the
// connection or tunnel changed, so the runner's testmanagerd session runs over a dead link
// and may not notice the cancel for a long time. Clearing ownership lets the next launch go
// ahead; the old goroutine leaves the fields alone once it exits (see LaunchTestRunner), and
// testmanagerd ends the old runner on the device when the new session starts.
func (d *IOSDevice) stopAgent() {
	d.mu.Lock()
	forwarder := d.portForwarderDeviceKitAgent
	cancel := d.deviceKitCancel
	d.deviceKitCancel = nil
	d.deviceKitDone = nil
	d.mu.Unlock()

	if forwarder != nil && forwarder.IsRunning() {
		_ = forwarder.Stop()
	}
	if cancel != nil {
		cancel()
	}
}

// userspaceTunnelDevice returns the device entry the tunnel forwarder dials through: only the
// userspace TUN endpoint is needed, read straight from the tunnel. getEnhancedDevice is not
// used because it zeroes those fields when its RSD handshake fails and still returns no error.
func (d *IOSDevice) userspaceTunnelDevice() (goios.DeviceEntry, error) {
	device, err := ios.GetDevice(d.Udid)
	if err != nil {
		return goios.DeviceEntry{}, fmt.Errorf("device not found: %s: %w", d.Udid, err)
	}
	tunnelInfo, err := d.tunnelManager.GetTunnelManager().FindTunnel(d.Udid)
	if err != nil {
		return goios.DeviceEntry{}, fmt.Errorf("tunnel of device %s is not available: %w", d.Udid, err)
	}
	// go-ios reports "not found" as a zero tunnel without an error
	if tunnelInfo.Udid == "" || !tunnelInfo.UserspaceTUN || tunnelInfo.UserspaceTUNPort == 0 {
		return goios.DeviceEntry{}, fmt.Errorf("tunnel of device %s is not available", d.Udid)
	}
	device.UserspaceTUN = tunnelInfo.UserspaceTUN
	device.UserspaceTUNHost = "localhost"
	device.UserspaceTUNPort = tunnelInfo.UserspaceTUNPort
	return device, nil
}

// abandonFailedStart lets the next StartAgent try again after the agent never answered:
// otherwise the runner left behind counts as "already running" and every later start just
// waits for it again. Over a tunnel the tunnel itself may be the broken part, so it is
// rebuilt as well.
func (d *IOSDevice) abandonFailedStart() {
	d.mu.Lock()
	overTunnel := d.agentTunnelAddr != ""
	d.agentTunnelAddr = ""
	d.agentTunnelPort = 0
	d.mu.Unlock()

	d.stopAgent()
	if overTunnel {
		if err := d.tunnelManager.ResetTunnel(); err != nil {
			utils.Verbose("failed to reset tunnel after a failed agent start: %v", err)
		}
	}
}

// findInstalledAgentBundleID returns the bundle id the agent is installed under.
// the runner bundle id can carry a signing/team prefix when re-signed, so match
// on suffix rather than exact equality.
func (d *IOSDevice) findInstalledAgentBundleID() (string, error) {
	apps, err := d.ListApps(true)
	if err != nil {
		return "", fmt.Errorf("failed to list apps: %w", err)
	}

	for _, app := range apps {
		if strings.HasSuffix(app.PackageName, agentRunnerBundleID) {
			utils.Verbose("agent is installed, launching it")
			return app.PackageName, nil
		}
	}

	return "", fmt.Errorf("agent is not installed, use 'mobilecli agent install --device %s --provisioning-profile <path>' to install it", d.ID())
}

// ensureDeviceKitAgentForwarder sets up DeviceKit agent port forwarding if not already running.
func (d *IOSDevice) ensureDeviceKitAgentForwarder(tunnelAddr string) error {
	d.mu.Lock()
	needsPortForwarder := d.portForwarderDeviceKitAgent == nil || !d.portForwarderDeviceKitAgent.IsRunning()
	d.mu.Unlock()

	if !needsPortForwarder {
		d.mu.Lock()
		srcPort, _ := d.portForwarderDeviceKitAgent.GetPorts()
		d.mu.Unlock()
		utils.Verbose("DeviceKit agent port forwarder already running on port %d", srcPort)

		// ensure deviceKitClient is set if not already
		d.mu.Lock()
		if d.deviceKitClient == nil {
			d.deviceKitClient = devicekit.NewDeviceKitClient(fmt.Sprintf("http://localhost:%d", srcPort))
		}
		d.mu.Unlock()
		return nil
	}

	port, err := utils.FindAvailablePortInRange(portRangeStart, portRangeEnd)
	if err != nil {
		return fmt.Errorf("failed to find available port: %w", err)
	}

	forwarder := ios.NewPortForwarder(d.ID())
	forwarderTunnelPort := 0
	if tunnelAddr != "" {
		device, err := d.userspaceTunnelDevice()
		if err != nil {
			return err
		}
		forwarderTunnelPort = device.UserspaceTUNPort
		err = forwarder.ForwardOverTunnel(port, device, tunnelAddr, deviceKitHTTPPort)
		if err != nil {
			return fmt.Errorf("failed to forward port over tunnel: %w", err)
		}
	} else {
		err = forwarder.Forward(port, deviceKitHTTPPort)
		if err != nil {
			return fmt.Errorf("failed to forward port: %w", err)
		}
	}

	d.mu.Lock()
	d.portForwarderDeviceKitAgent = forwarder
	d.agentTunnelAddr = tunnelAddr
	d.agentTunnelPort = forwarderTunnelPort
	d.deviceKitClient = devicekit.NewDeviceKitClient(fmt.Sprintf("http://localhost:%d", port))
	d.mu.Unlock()

	utils.Verbose("DeviceKit agent port forwarder set up on port %d", port)
	return nil
}

// launchAgent launches the agent using testmanagerd and waits for it to answer.
func (d *IOSDevice) launchAgent(agentBundleId string, config StartAgentConfig) error {
	err := d.ensureDeveloperServices(func() { config.reportProgress("Mounting developer disk image") })
	if err != nil {
		return err
	}

	config.reportProgress("Launching agent")

	err = d.LaunchTestRunner(agentBundleId, agentBundleId, "devicekit-iosUITests.xctest")
	if err != nil {
		return fmt.Errorf("failed to launch agent: %w", err)
	}

	config.reportProgress("Waiting for agent to start")

	err = d.deviceKitClient.WaitForAgent()
	if err != nil {
		d.abandonFailedStart()
		return fmt.Errorf("failed to wait for agent: %w", err)
	}

	// background the agent if it's in the foreground
	activeApp, err := d.deviceKitClient.GetActiveAppInfo()
	if err != nil {
		return nil
	}
	utils.Verbose("Active app: %s (%s)", activeApp.Name, activeApp.BundleID)

	if activeApp.BundleID == agentBundleId {
		utils.Verbose("agent is active, pressing HOME to background it")
		if err := d.deviceKitClient.PressButton("HOME"); err != nil {
			utils.Verbose("failed to press HOME: %v", err)
		}
		time.Sleep(1 * time.Second)
	}

	return nil
}

func (d *IOSDevice) LaunchTestRunner(bundleID, testRunnerBundleID, xctestConfig string) error {
	if bundleID == "" && testRunnerBundleID == "" && xctestConfig == "" {
		utils.Verbose("No bundle ids specified, falling back to defaults")
		bundleID, testRunnerBundleID, xctestConfig = agentRunnerBundleID, agentRunnerBundleID, "devicekit-iosUITests.xctest"
	}

	utils.Verbose("Running DeviceKit agent with bundleid: %s, testbundleid: %s, xctestconfig: %s", bundleID, testRunnerBundleID, xctestConfig)

	// ensure tunnel is running for iOS 17+
	err := d.startTunnel()
	if err != nil {
		return fmt.Errorf("failed to start tunnel: %w", err)
	}

	device, err := d.getEnhancedDevice()
	if err != nil {
		return fmt.Errorf("failed to get enhanced device connection: %w", err)
	}

	// check if the agent is already running (thread-safe)
	d.mu.Lock()
	if d.deviceKitCancel != nil {
		d.mu.Unlock()
		utils.Verbose("DeviceKit agent is already running")
		return nil
	}

	// create context and store cancel function
	ctx, cancel := context.WithCancel(context.Background())
	runnerDone := make(chan struct{})
	d.deviceKitCancel = cancel
	d.deviceKitDone = runnerDone
	tunnelAddr := d.agentTunnelAddr
	d.mu.Unlock()

	env := map[string]any{}
	if tunnelAddr != "" {
		// tunnel address only: loopback is unreachable without USB, and an abandoned runner
		// may still hold 127.0.0.1:12004, which would fail the whole server's startup
		env["DEVICEKIT_LISTEN_HOST"] = tunnelAddr
	}

	// start the agent in background using testmanagerd
	go func() {
		_, err := testmanagerd.RunTestWithConfig(ctx, testmanagerd.TestConfig{
			BundleId:           bundleID,
			TestRunnerBundleId: testRunnerBundleID,
			XctestConfigName:   xctestConfig,
			Env:                env,
			Args:               []string{},
			Device:             device,
			Listener:           testmanagerd.NewTestListener(io.Discard, io.Discard, "/tmp"),
		})

		if err != nil {
			utils.Verbose("DeviceKit agent process ended with error: %v", err)
		} else {
			utils.Verbose("DeviceKit agent process ended")
		}

		// clear cancel function when done (thread-safe), unless a newer runner took over
		d.mu.Lock()
		if d.deviceKitDone == runnerDone {
			d.deviceKitCancel = nil
			d.deviceKitDone = nil
		}
		d.mu.Unlock()
		close(runnerDone)
	}()

	utils.Verbose("DeviceKit agent launched in background")
	return nil
}

func (d *IOSDevice) PressButton(key string) error {
	return d.deviceKitClient.PressButton(key)
}

func (d *IOSDevice) IsKeyboardVisible() (bool, error) {
	return d.deviceKitClient.IsKeyboardVisible()
}

// HideKeyboard dismisses the keyboard through the agent mapped into the
// foreground app. The check comes first, so a call with no keyboard showing never
// attaches a debugger to the app.
func (d *IOSDevice) HideKeyboard() (bool, error) {
	visible, err := d.IsKeyboardVisible()
	if err != nil || !visible {
		return false, err
	}
	if _, err := d.agentCall("device.io.keyboard.hide", nil); err != nil {
		return false, err
	}
	return true, nil
}

func deviceWithRsdProvider(device goios.DeviceEntry, address string, rsdPort int) (goios.DeviceEntry, error) {
	rsdService, err := goios.NewWithAddrPortDevice(address, rsdPort, device)
	if err != nil {
		return goios.DeviceEntry{}, fmt.Errorf("could not connect to RSD: %w", err)
	}
	defer func() { _ = rsdService.Close() }()

	rsdProvider, err := rsdService.Handshake()
	if err != nil {
		return goios.DeviceEntry{}, fmt.Errorf("RSD handshake failed: %w", err)
	}

	// keep the entry the caller picked (USB first); looking the UDID up again
	// could hand back the Wi-Fi entry
	device.Address = address
	device.Rsd = rsdProvider

	return device, nil
}

// getEnhancedDevice gets device info enhanced with tunnel/RSD information for iOS 17+
func (d *IOSDevice) getEnhancedDevice() (goios.DeviceEntry, error) {
	const userspaceTunnelHost = "localhost"

	device, err := ios.GetDevice(d.Udid)
	if err != nil {
		return goios.DeviceEntry{}, fmt.Errorf("device not found: %s: %w", d.Udid, err)
	}

	// Get tunnel info directly from our tunnel manager first
	tunnelMgr := d.tunnelManager.GetTunnelManager()
	tunnelInfo, err := tunnelMgr.FindTunnel(d.Udid)
	if err == nil && tunnelInfo.Udid != "" {
		// We have tunnel info from our tunnel manager
		device.UserspaceTUNPort = tunnelInfo.UserspaceTUNPort
		device.UserspaceTUNHost = userspaceTunnelHost
		device.UserspaceTUN = tunnelInfo.UserspaceTUN
		device, err = deviceWithRsdProvider(device, tunnelInfo.Address, tunnelInfo.RsdPort)
		if err != nil {
			utils.Verbose("failed to get device with RSD provider: %v", err)
		}
	} else {
		// Fallback to HTTP API if our tunnel manager doesn't have info
		utils.Verbose("No tunnel info from local tunnel manager, trying HTTP API")
		info, err := tunnel.TunnelInfoForDevice(device.Properties.SerialNumber, "localhost", 60105)
		if err == nil {
			device.UserspaceTUNPort = info.UserspaceTUNPort
			device.UserspaceTUNHost = userspaceTunnelHost
			device.UserspaceTUN = info.UserspaceTUN
			device, err = deviceWithRsdProvider(device, info.Address, info.RsdPort)
			if err != nil {
				utils.Verbose("failed to get device with RSD provider: %v", err)
			}
		} else {
			utils.Verbose("failed to get tunnel info for device %s: %v", d.Udid, err)
			// If both fail, we'll just use the basic device info
			// This will likely fail for iOS 17+ devices that require tunnels
		}
	}

	return device, nil
}

func (d *IOSDevice) LaunchApp(bundleID string, launchOpts LaunchOptions) error {
	if bundleID == "" {
		return fmt.Errorf("bundleID cannot be empty")
	}

	if launchOpts.Activity != "" {
		return fmt.Errorf("--activity is not supported on iOS")
	}

	log.SetLevel(log.WarnLevel)

	err := d.ensureDeveloperServices(func() { utils.Verbose("mounting developer disk image") })
	if err != nil {
		return err
	}

	// ensure tunnel is running for iOS 17+
	err = d.startTunnel()
	if err != nil {
		return fmt.Errorf("failed to start tunnel: %w", err)
	}

	device, err := d.getEnhancedDevice()
	if err != nil {
		return fmt.Errorf("failed to get enhanced device connection: %w", err)
	}

	pControl, err := instruments.NewProcessControl(device)
	if err != nil {
		return fmt.Errorf("processcontrol failed: %w", err)
	}
	defer func() { _ = pControl.Close() }()

	opts := map[string]any{}
	args := []any{}
	envs := map[string]any{}

	if len(launchOpts.Locales) > 0 {
		args = append(args, "-AppleLanguages", "("+strings.Join(launchOpts.Locales, ", ")+")")
	}
	for _, a := range launchOpts.Arguments {
		args = append(args, a)
	}
	for k, v := range launchOpts.Env {
		envs[k] = v
	}

	pid, err := pControl.LaunchAppWithArgs(bundleID, args, envs, opts)
	if err != nil {
		return fmt.Errorf("launch app command failed: %w", err)
	}

	utils.Verbose("Process launched with PID: %d", pid)
	return nil
}

func (d *IOSDevice) TerminateApp(bundleID string) error {
	if bundleID == "" {
		return fmt.Errorf("bundleID cannot be empty")
	}

	log.SetLevel(log.WarnLevel)

	// ensure tunnel is running for iOS 17+
	err := d.startTunnel()
	if err != nil {
		return fmt.Errorf("failed to start tunnel: %w", err)
	}

	device, err := d.getEnhancedDevice()
	if err != nil {
		return fmt.Errorf("failed to get enhanced device connection: %w", err)
	}

	pControl, err := instruments.NewProcessControl(device)
	if err != nil {
		return fmt.Errorf("processcontrol failed: %w", err)
	}
	defer func() { _ = pControl.Close() }()

	svc, err := installationproxy.New(device)
	if err != nil {
		return fmt.Errorf("installationproxy failed: %w", err)
	}
	defer func() { svc.Close() }()

	response, err := svc.BrowseAllApps()
	if err != nil {
		return fmt.Errorf("browsing apps failed: %w", err)
	}

	var processName string
	for _, app := range response {
		if app.CFBundleIdentifier() == bundleID {
			processName = app.CFBundleExecutable()
			break
		}
	}
	if processName == "" {
		return fmt.Errorf("%s not installed", bundleID)
	}

	service, err := instruments.NewDeviceInfoService(device)
	if err != nil {
		return fmt.Errorf("failed opening deviceInfoService for getting process list: %w", err)
	}
	defer func() { service.Close() }()

	processList, err := service.ProcessList()
	if err != nil {
		return fmt.Errorf("failed to get process list: %w", err)
	}

	for _, p := range processList {
		if p.Name == processName {
			err = pControl.KillProcess(p.Pid)
			if err != nil {
				return fmt.Errorf("kill process failed: %w", err)
			}
			utils.Verbose("%s killed, Pid: %d", bundleID, p.Pid)
			return nil
		}
	}

	return fmt.Errorf("process of %s not found", bundleID)
}

func (d *IOSDevice) SendKeys(text string) error {
	return d.deviceKitClient.SendKeys(text)
}

func (d *IOSDevice) PressKeys(combos []KeyCombo) error {
	return d.deviceKitClient.PressKeys(toDeviceKitKeyCombos(combos))
}

// Fill presses the HID clear key, which empties the focused field in one event, then types
func (d *IOSDevice) Fill(text string) error {
	if err := d.PressKeys([]KeyCombo{{Key: "clear"}}); err != nil {
		return err
	}
	if text == "" {
		return nil
	}
	return d.SendKeys(text)
}

func (d *IOSDevice) OpenURL(url string) error {
	return d.deviceKitClient.OpenURL(url)
}

func (d *IOSDevice) ListApps(onlyLaunchable bool) ([]InstalledAppInfo, error) {
	log.SetLevel(log.WarnLevel)

	// Lock to prevent concurrent access to usbmuxd (race condition on ReadPair)
	d.mu.Lock()
	defer d.mu.Unlock()

	// ensure tunnel is running for iOS 17+
	err := d.startTunnel()
	if err != nil {
		return nil, fmt.Errorf("failed to start tunnel: %w", err)
	}

	device, err := d.getEnhancedDevice()
	if err != nil {
		return nil, fmt.Errorf("failed to get enhanced device connection: %w", err)
	}

	svc, err := installationproxy.New(device)
	if err != nil {
		return nil, fmt.Errorf("installationproxy failed: %w", err)
	}
	defer func() { svc.Close() }()

	response, err := svc.BrowseAllApps()
	if err != nil {
		return nil, fmt.Errorf("browsing all apps failed: %w", err)
	}

	var apps []InstalledAppInfo
	for _, app := range response {
		apps = append(apps, installedAppFromProxy(app))
	}

	return apps, nil
}

// installedAppFromProxy maps an installation_proxy entry to the `apps list` shape.
func installedAppFromProxy(app installationproxy.AppInfo) InstalledAppInfo {
	return InstalledAppInfo{
		PackageName: app.CFBundleIdentifier(),
		AppName:     app.CFBundleName(),
		Version:     app.CFBundleShortVersionString(),
		VersionCode: stringValue(app[installationproxy.CFBundleVersion]),
		Executable:  app.CFBundleExecutable(),
	}
}

func (d *IOSDevice) GetForegroundApp() (*ForegroundAppInfo, error) {
	return deviceKitForegroundApp(d.deviceKitClient, d.ListApps)
}

func (d *IOSDevice) Info() (*FullDeviceInfo, error) {
	screenSize, err := readScreenSizeFromLockdown(d.Udid)
	if err != nil {
		return nil, fmt.Errorf("failed to get screen size: %w", err)
	}

	return &FullDeviceInfo{
		DeviceInfo: DeviceInfo{
			ID:       d.ID(),
			Name:     d.Name(),
			Platform: d.Platform(),
			Type:     d.DeviceType(),
			Version:  d.Version(),
			State:    d.State(),
			Model:    d.ProductType,
		},
		ScreenSize: screenSize,
	}, nil
}

// maxAvcControlMessageSize bounds the length-prefixed control messages sent to
// the broadcast extension; real payloads are ~100 bytes.
const maxAvcControlMessageSize = 1 << 20

// sendAvcControl sends a live encoder control message to the broadcast
// extension as length-prefixed JSON-RPC (4-byte big-endian length + payload)
// on the running H.264 stream connection. Fire-and-forget: the extension
// sends no responses on this channel.
func (d *IOSDevice) sendAvcControl(method string, params map[string]any) error {
	d.mu.Lock()
	conn := d.avcStreamConn
	d.mu.Unlock()
	if conn == nil {
		return fmt.Errorf("no active H.264 capture stream")
	}

	msg, err := json.Marshal(map[string]any{
		"jsonrpc": jsonRPCVersion,
		"method":  method,
		"params":  params,
		"id":      1,
	})
	if err != nil {
		return fmt.Errorf("marshal %s: %w", method, err)
	}

	// bound the length before the allocation and uint32 conversion (CodeQL CWE-190)
	if len(msg) > maxAvcControlMessageSize {
		return fmt.Errorf("control message too large: %d bytes", len(msg))
	}

	buf := make([]byte, 4+len(msg))
	binary.BigEndian.PutUint32(buf, uint32(len(msg))) //nolint:gosec // length bounded by maxAvcControlMessageSize above
	copy(buf[4:], msg)

	d.avcWriteMu.Lock()
	defer d.avcWriteMu.Unlock()
	if _, err := conn.Write(buf); err != nil {
		return fmt.Errorf("send %s: %w", method, err)
	}
	return nil
}

// ensureDeviceKitAvcRunning returns the ports of a DeviceKit session ready to
// stream H.264, starting it (and its broadcast) when it is not up yet.
func (d *IOSDevice) ensureDeviceKitAvcRunning(config ScreenCaptureConfig) (*DeviceKitInfo, error) {
	if config.OnProgress != nil {
		config.OnProgress("Checking DeviceKit status")
	}

	// DeviceKit not running, start it normally
	if !d.isDeviceKitRunning() {
		if config.OnProgress != nil {
			config.OnProgress("Starting DeviceKit for H.264 streaming")
		}

		// start DeviceKit
		// Note: passing nil registry since this is internal call from StartScreenCapture
		// ScreenCapture callers should have already registered the device via StartAgent
		deviceKitInfo, err := d.StartDeviceKitAvc(nil)
		if err != nil {
			return nil, fmt.Errorf("failed to start DeviceKit: %w", err)
		}
		return deviceKitInfo, nil
	}

	utils.Verbose("DeviceKit already running, reusing existing session")

	// check if we need to create port forwarders
	d.mu.Lock()
	hasHTTPForwarder := d.portForwarderDeviceKit != nil && d.portForwarderDeviceKit.IsRunning()
	hasStreamForwarder := d.portForwarderAvc != nil && d.portForwarderAvc.IsRunning()
	d.mu.Unlock()

	if !hasHTTPForwarder || !hasStreamForwarder {
		// DeviceKit running but we need to create forwarders
		deviceKitInfo, err := d.ensureDeviceKitPortForwarders()
		if err != nil {
			return nil, fmt.Errorf("failed to create port forwarders: %w", err)
		}
		if config.OnProgress != nil {
			config.OnProgress("Using existing DeviceKit session")
		}
		return deviceKitInfo, nil
	}

	// reuse existing forwarders
	d.mu.Lock()
	httpPort, _ := d.portForwarderDeviceKit.GetPorts()
	streamPort, _ := d.portForwarderAvc.GetPorts()
	d.mu.Unlock()

	if config.OnProgress != nil {
		config.OnProgress("Using existing DeviceKit session")
	}
	return &DeviceKitInfo{HTTPPort: httpPort, StreamPort: streamPort}, nil
}

// startAvcStream starts DeviceKit, dials its H.264 stream and reads it into
// emit until the conn dies. It is the avcHub source for real iOS devices.
func (d *IOSDevice) startAvcStream(config ScreenCaptureConfig, emit func([]byte), ended func(error)) (func(), error) {
	deviceKitInfo, err := d.ensureDeviceKitAvcRunning(config)
	if err != nil {
		return nil, err
	}

	if config.OnProgress != nil {
		config.OnProgress(fmt.Sprintf("Connecting to H.264 stream on localhost:%d", deviceKitInfo.StreamPort))
	}

	// connect to the TCP stream
	conn, err := (&net.Dialer{}).DialContext(context.Background(), "tcp", fmt.Sprintf("localhost:%d", deviceKitInfo.StreamPort))
	if err != nil {
		return nil, fmt.Errorf("failed to connect to stream port: %w", err)
	}

	// Expose the stream conn as the live encoder control channel. Control
	// must ride this exact conn: the extension's TCPServer redirects video
	// output to its newest client, so a separate control connection would
	// steal the stream.
	d.mu.Lock()
	d.avcStreamConn = conn
	d.mu.Unlock()

	// zero keeps the extension's default. a failure is not worth losing the
	// stream over: the encoder simply stays on its current bitrate.
	if config.Bitrate > 0 {
		if err := SetAvcBitrate(d, config.Bitrate); err != nil {
			utils.Verbose("failed to apply initial avc bitrate %d: %v", config.Bitrate, err)
		}
	}

	// closing must be complete by the time the hub's stop() returns, and by the
	// time ended() runs: the hub only ever allows one live stream per device,
	// and a lingering conn would still be the extension's newest client.
	closeStream := sync.OnceFunc(func() {
		_ = conn.Close()
		d.mu.Lock()
		if d.avcStreamConn == conn {
			d.avcStreamConn = nil
		}
		d.mu.Unlock()
	})

	go func() {
		buffer := make([]byte, 65536)
		var readErr error
		for {
			n, err := conn.Read(buffer)
			if n > 0 {
				emit(buffer[:n])
			}
			if err != nil {
				if err != io.EOF {
					readErr = fmt.Errorf("error reading from stream: %w", err)
				}
				break
			}
		}

		closeStream()
		ended(readErr)
	}()

	return closeStream, nil
}

func (d *IOSDevice) StartScreenCapture(config ScreenCaptureConfig) error {
	// handle avc format via DeviceKit. all concurrent captures share one
	// broadcast: dialing a second conn would make the extension's TCPServer
	// redirect the video to it and starve the first one.
	if config.Format == FormatAVC {
		cancel, stopWatching := watchStop(config.StopChan)
		defer stopWatching()

		err := d.avcStream.subscribe(avcSource{
			start: func(emit func([]byte), ended func(error)) (func(), error) {
				return d.startAvcStream(config, emit, ended)
			},
			// DeviceKit is confirmed running (either reused or freshly started and
			// the broadcast picker was clicked) — safe to tell the caller capture
			// is live. a late joiner is live right away.
			ready:           config.OnReady,
			requestKeyFrame: func() error { return RequestAvcKeyFrame(d) },
		}, config.OnData, cancel)

		utils.Verbose("stream ended")
		return err
	}

	// mjpeg is served on the same port as the agent HTTP server at /mjpeg
	d.mu.Lock()
	agentPort := d.deviceKitClient.Port()
	mjpegURL := buildMjpegURL(agentPort, config.FPS, config.Scale)
	d.mjpegClient = mjpeg.NewDeviceKitMjpegClient(mjpegURL)
	d.mu.Unlock()

	if config.OnProgress != nil {
		config.OnProgress("Starting video stream")
	}

	return d.mjpegClient.StartScreenCapture(config.Format, config.OnData)
}

func (d *IOSDevice) DumpSource(opts DumpOptions) ([]ScreenElement, error) {
	// Flutter apps render into an opaque native view, so the accessibility dump
	// misses typed/unlabeled/non-semantic widgets. When the foreground app is a
	// Flutter app with a live Dart VM service, read its render tree instead. Any
	// failure falls through to the accessibility dump.
	if elements, ok := d.tryDumpFlutterSource(); ok {
		return elements, nil
	}
	return d.deviceKitClient.GetSourceElements(devicekit.SourceOptions{StatusBar: opts.Full})
}

func (d *IOSDevice) DumpSourceRaw(opts DumpOptions) (any, error) {
	return d.deviceKitClient.GetSourceRaw(devicekit.SourceOptions{StatusBar: opts.Full})
}

func (d *IOSDevice) InstallApp(path string) error {
	log.SetLevel(log.WarnLevel)

	// ensure tunnel is running for iOS 17+
	err := d.startTunnel()
	if err != nil {
		return fmt.Errorf("failed to start tunnel: %w", err)
	}

	device, err := d.getEnhancedDevice()
	if err != nil {
		return fmt.Errorf("failed to get enhanced device connection: %w", err)
	}

	svc, err := zipconduit.New(device)
	if err != nil {
		return fmt.Errorf("zipconduit failed: %w", err)
	}
	defer func() { _ = svc.Close() }()

	err = svc.SendFile(path)
	if err != nil {
		return fmt.Errorf("failed to install app: %w", err)
	}

	return nil
}

func (d *IOSDevice) ClearApp(bundleID string) error {
	return fmt.Errorf("clearing app data is not supported on real iOS devices")
}

func (d *IOSDevice) UninstallApp(packageName string) (*InstalledAppInfo, error) {
	log.SetLevel(log.WarnLevel)

	// ensure tunnel is running for iOS 17+
	err := d.startTunnel()
	if err != nil {
		return nil, fmt.Errorf("failed to start tunnel: %w", err)
	}

	device, err := d.getEnhancedDevice()
	if err != nil {
		return nil, fmt.Errorf("failed to get enhanced device connection: %w", err)
	}

	svc, err := installationproxy.New(device)
	if err != nil {
		return nil, fmt.Errorf("installationproxy failed: %w", err)
	}
	defer func() { svc.Close() }()

	appInfo := &InstalledAppInfo{
		PackageName: packageName,
	}

	err = svc.Uninstall(packageName)
	if err != nil {
		return nil, fmt.Errorf("failed to uninstall app: %w", err)
	}

	return appInfo, nil
}

// GetOrientation gets the current device orientation
func (d *IOSDevice) GetOrientation() (string, error) {
	return d.deviceKitClient.GetOrientation()
}

// SetOrientation sets the device orientation
func (d *IOSDevice) SetOrientation(orientation string) error {
	return d.deviceKitClient.SetOrientation(orientation)
}

// SetAppearance switches the device between light and dark mode
func (d *IOSDevice) SetAppearance(appearance string) error {
	return d.deviceKitClient.SetAppearance(appearance)
}

// GetVoiceOver reports whether VoiceOver is running (iOS 27+)
func (d *IOSDevice) GetVoiceOver() (bool, error) {
	return d.deviceKitClient.GetVoiceOver()
}

// SetVoiceOver turns VoiceOver on or off (iOS 27+)
func (d *IOSDevice) SetVoiceOver(enabled bool) error {
	return d.deviceKitClient.SetVoiceOver(enabled)
}

// VoiceOverSpeech returns what VoiceOver speaks for the focused element
func (d *IOSDevice) VoiceOverSpeech() (string, error) {
	return d.deviceKitClient.VoiceOverSpeech()
}

// MoveVoiceOver moves the VoiceOver cursor and returns what it speaks
func (d *IOSDevice) MoveVoiceOver(direction string) (string, error) {
	return d.deviceKitClient.MoveVoiceOver(direction)
}

// DeviceKitInfo contains information about the started DeviceKit session
type DeviceKitInfo struct {
	HTTPPort   int `json:"httpPort"`
	StreamPort int `json:"streamPort"`
}

// dumpBroadcastPickerElements reads the accessibility tree directly. DumpSource
// first probes the foreground app for a Flutter VM by injecting an agent over
// LLDB; on the devicekit app that attach succeeds, pauses the app, and takes
// ~20s, longer than the whole picker timeout. the picker is never Flutter.
func (d *IOSDevice) dumpBroadcastPickerElements() ([]ScreenElement, error) {
	return d.deviceKitClient.GetSourceElements(devicekit.SourceOptions{})
}

// clickStartBroadcastButton polls for the "BroadcastUploadExtension" button, taps it,
// then polls for the "Start Broadcast" button and taps it
func (d *IOSDevice) clickStartBroadcastButton() error {
	// Poll until the broadcast picker's "BroadcastUploadExtension" entry shows up,
	// re-tapping the app's record button on every tick where the app screen (and not
	// the picker) is visible. A single up-front dump is not enough: right after launch
	// the dump can error or catch the app before it rendered, and skipping the record
	// tap then means the picker never opens and the old wait loop timed out.
	// the timeout covers the app launch too, which used to have its own 5s foreground wait
	broadcastExtensionButton, err := d.waitForPickerButton([]string{"BroadcastUploadExtension"}, 15*time.Second, d.tapRecordButtonIfVisible)
	if err != nil {
		return err
	}
	if err := d.tapCenter(broadcastExtensionButton, "BroadcastUploadExtension"); err != nil {
		return err
	}

	startBroadcastButton, err := d.waitForPickerButton(startBroadcastButtonNames, 10*time.Second, nil)
	if err != nil {
		return err
	}
	return d.tapCenter(startBroadcastButton, "Start Broadcast")
}

// startBroadcastButtonNames are the names of the button that starts the broadcast: iOS 27
// renamed it.
var startBroadcastButtonNames = []string{"Start Broadcast", "Start Sharing"}

// waitForPickerButton polls the broadcast picker until an element with one of the names
// shows up. whileWaiting, when set, runs on every tick the button is still missing.
func (d *IOSDevice) waitForPickerButton(names []string, wait time.Duration, whileWaiting func([]ScreenElement) error) (*ScreenElement, error) {
	name := strings.Join(names, " or ")
	utils.Verbose("Waiting for %s button to appear...", name)
	timeout := time.After(wait)
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()

	var lastElements []ScreenElement
	for {
		select {
		case <-timeout:
			dump, err := json.Marshal(lastElements)
			if err != nil {
				dump = []byte(err.Error())
			}
			return nil, fmt.Errorf("timeout waiting for %s button to appear, last element dump: %s", name, dump)
		case <-ticker.C:
			elements, err := d.dumpBroadcastPickerElements()
			if err != nil {
				// continue trying on error
				continue
			}
			elements = flattenElements(elements)
			lastElements = elements

			if button := findElementNamed(elements, names); button != nil {
				utils.Verbose("%s button found", *button.Name)
				return button, nil
			}

			if whileWaiting == nil {
				continue
			}
			if err := whileWaiting(elements); err != nil {
				return nil, err
			}
		}
	}
}

// findElementNamed returns the first element with one of the names, or nil.
func findElementNamed(elements []ScreenElement, names []string) *ScreenElement {
	for i := range elements {
		if elements[i].Name != nil && slices.Contains(names, *elements[i].Name) {
			return &elements[i]
		}
	}
	return nil
}

// tapRecordButtonIfVisible opens the picker: it taps the app's record button
// whenever the app screen is up.
func (d *IOSDevice) tapRecordButtonIfVisible(elements []ScreenElement) error {
	if !hasText(elements, "Press to Start Broadcasting") {
		return nil
	}
	recordButton, err := findRecordButton(elements)
	if err != nil {
		return err
	}
	return d.tapCenter(recordButton, "record")
}

func (d *IOSDevice) tapCenter(element *ScreenElement, name string) error {
	centerX := element.Rect.X + element.Rect.Width/2
	centerY := element.Rect.Y + element.Rect.Height/2
	utils.Verbose("Tapping %s button at (%d, %d)", name, centerX, centerY)

	if err := d.Tap(centerX, centerY); err != nil {
		return fmt.Errorf("failed to tap %s button: %w", name, err)
	}
	return nil
}

// flattenElements returns the element tree as a flat depth-first list,
// since DumpSource now returns nested children.
func flattenElements(elements []ScreenElement) []ScreenElement {
	var flat []ScreenElement
	for i := range elements {
		flat = append(flat, elements[i])
		flat = append(flat, flattenElements(elements[i].Children)...)
	}
	return flat
}

func hasText(elements []ScreenElement, text string) bool {
	for i := range elements {
		if elements[i].Label != nil && *elements[i].Label == text {
			return true
		}
		if elements[i].Name != nil && *elements[i].Name == text {
			return true
		}
		if elements[i].Value != nil && *elements[i].Value == text {
			return true
		}
		if elements[i].Text != nil && *elements[i].Text == text {
			return true
		}
	}
	return false
}

// recordButtonName is what RPSystemBroadcastPickerView calls its button.
const recordButtonName = "ModuleIcon"

// findRecordButton picks the button that opens the broadcast picker on the
// devicekit app's screen. the app has only that one, but iOS adds a "Return to
// <app>" button to the status bar when the app was opened from another app, so
// "the only button" is not reliable on its own.
func findRecordButton(elements []ScreenElement) (*ScreenElement, error) {
	var buttons []*ScreenElement
	for i := range elements {
		if elements[i].Type != "Button" {
			continue
		}
		if elements[i].Name != nil && *elements[i].Name == recordButtonName {
			return &elements[i], nil
		}
		buttons = append(buttons, &elements[i])
	}

	if len(buttons) != 1 {
		return nil, fmt.Errorf("expected a %q button or exactly one button on 'Press to Start Broadcasting' screen, found %d", recordButtonName, len(buttons))
	}
	return buttons[0], nil
}

func (d *IOSDevice) ensureDeviceKitPortForwarders() (*DeviceKitInfo, error) {
	var httpPort, streamPort int
	var err error

	// check if HTTP forwarder exists, create if needed
	d.mu.Lock()
	hasHTTPForwarder := d.portForwarderDeviceKit != nil && d.portForwarderDeviceKit.IsRunning()
	d.mu.Unlock()

	if !hasHTTPForwarder {
		httpPort, err = utils.FindAvailablePortInRange(portRangeStart, portRangeEnd)
		if err != nil {
			return nil, fmt.Errorf("failed to find available port for HTTP: %w", err)
		}

		forwarder := ios.NewPortForwarder(d.ID())
		err = forwarder.Forward(httpPort, deviceKitHTTPPort)
		if err != nil {
			return nil, fmt.Errorf("failed to forward HTTP port: %w", err)
		}

		d.mu.Lock()
		d.portForwarderDeviceKit = forwarder
		d.mu.Unlock()
		utils.Verbose("Port forwarding created: localhost:%d -> device:%d (HTTP)", httpPort, deviceKitHTTPPort)
	} else {
		d.mu.Lock()
		httpPort, _ = d.portForwarderDeviceKit.GetPorts()
		d.mu.Unlock()
	}

	// check if stream forwarder exists, create if needed
	d.mu.Lock()
	hasStreamForwarder := d.portForwarderAvc != nil && d.portForwarderAvc.IsRunning()
	d.mu.Unlock()

	if !hasStreamForwarder {
		streamPort, err = utils.FindAvailablePortInRange(portRangeStart, portRangeEnd)
		if err != nil {
			if !hasHTTPForwarder {
				_ = d.portForwarderDeviceKit.Stop()
			}
			return nil, fmt.Errorf("failed to find available port for stream: %w", err)
		}

		d.mu.Lock()
		d.portForwarderAvc = ios.NewPortForwarder(d.ID())
		d.mu.Unlock()

		err = d.portForwarderAvc.Forward(streamPort, deviceKitStreamPort)
		if err != nil {
			if !hasHTTPForwarder {
				_ = d.portForwarderDeviceKit.Stop()
			}
			return nil, fmt.Errorf("failed to forward stream port: %w", err)
		}
		utils.Verbose("Port forwarding created: localhost:%d -> device:%d (H.264 stream)", streamPort, deviceKitStreamPort)
	} else {
		d.mu.Lock()
		streamPort, _ = d.portForwarderAvc.GetPorts()
		d.mu.Unlock()
	}

	return &DeviceKitInfo{
		HTTPPort:   httpPort,
		StreamPort: streamPort,
	}, nil
}

func (d *IOSDevice) isDeviceKitRunning() bool {
	// check if we already have port forwarders running
	d.mu.Lock()
	hasHTTPForwarder := d.portForwarderDeviceKit != nil && d.portForwarderDeviceKit.IsRunning()
	hasStreamForwarder := d.portForwarderAvc != nil && d.portForwarderAvc.IsRunning()
	d.mu.Unlock()

	// if both forwarders exist, DeviceKit is definitely running from our perspective
	if hasHTTPForwarder && hasStreamForwarder {
		utils.Verbose("DeviceKit port forwarders already running")
		return true
	}

	// find an available local port for testing
	testPort, err := utils.FindAvailablePortInRange(portRangeStart, portRangeEnd)
	if err != nil {
		utils.Verbose("Could not find available port for DeviceKit check: %v", err)
		return false
	}

	// create temporary port forwarder to device port 12005 (stream)
	testForwarder := ios.NewPortForwarder(d.ID())
	err = testForwarder.Forward(testPort, deviceKitStreamPort)
	if err != nil {
		utils.Verbose("Could not create test port forwarder: %v", err)
		return false
	}

	// ensure cleanup of test forwarder
	defer func() {
		_ = testForwarder.Stop()
	}()

	// try to connect with timeout
	conn, err := (&net.Dialer{Timeout: 2 * time.Second}).DialContext(context.Background(), "tcp", fmt.Sprintf("localhost:%d", testPort))
	if err != nil {
		utils.Verbose("DeviceKit not responding on port %d: %v", deviceKitStreamPort, err)
		return false
	}
	defer func() { _ = conn.Close() }()

	// set read deadline and try to read 1 byte
	err = conn.SetReadDeadline(time.Now().Add(1 * time.Second))
	if err != nil {
		utils.Verbose("Could not set read deadline: %v", err)
		return false
	}

	buffer := make([]byte, 1)
	_, err = conn.Read(buffer)
	if err != nil {
		utils.Verbose("DeviceKit not serving data on port %d: %v", deviceKitStreamPort, err)
		return false
	}

	utils.Verbose("DeviceKit is already running on device port %d", deviceKitStreamPort)
	return true
}

// findScreenCaptureAppBundleId finds the DeviceKit H.264 screen capture app
// (not the xctrunner) among the device's installed apps.
func findScreenCaptureAppBundleId(apps []InstalledAppInfo) (string, error) {
	for _, app := range apps {
		if strings.Contains(app.PackageName, "com.mobilenext.devicekit-h264") {
			utils.Verbose("DeviceKit main app found, bundle ID: %s", app.PackageName)
			return app.PackageName, nil
		}
	}
	return "", fmt.Errorf("DeviceKit main app not found. Please install devicekit-ios on the device")
}

// startDeviceKitAvcForwarders sets up the HTTP and H.264 stream port forwarders,
// cleaning up any partially created forwarder on failure.
func (d *IOSDevice) startDeviceKitAvcForwarders() (int, int, error) {
	localHTTPPort, err := utils.FindAvailablePortInRange(portRangeStart, portRangeEnd)
	if err != nil {
		return 0, 0, fmt.Errorf("failed to find available port for HTTP: %w", err)
	}

	d.mu.Lock()
	d.portForwarderDeviceKit = ios.NewPortForwarder(d.ID())
	d.mu.Unlock()

	if err := d.portForwarderDeviceKit.Forward(localHTTPPort, deviceKitHTTPPort); err != nil {
		return 0, 0, fmt.Errorf("failed to forward HTTP port: %w", err)
	}
	utils.Verbose("Port forwarding started: localhost:%d -> device:%d (HTTP)", localHTTPPort, deviceKitHTTPPort)

	localStreamPort, err := utils.FindAvailablePortInRange(portRangeStart, portRangeEnd)
	if err != nil {
		_ = d.portForwarderDeviceKit.Stop()
		return 0, 0, fmt.Errorf("failed to find available port for stream: %w", err)
	}

	d.mu.Lock()
	d.portForwarderAvc = ios.NewPortForwarder(d.ID())
	d.mu.Unlock()

	if err := d.portForwarderAvc.Forward(localStreamPort, deviceKitStreamPort); err != nil {
		_ = d.portForwarderDeviceKit.Stop()
		return 0, 0, fmt.Errorf("failed to forward stream port: %w", err)
	}
	utils.Verbose("Port forwarding started: localhost:%d -> device:%d (H.264 stream)", localStreamPort, deviceKitStreamPort)

	return localHTTPPort, localStreamPort, nil
}

// stopDeviceKitAvcForwarders stops the HTTP and H.264 stream port forwarders.
func (d *IOSDevice) stopDeviceKitAvcForwarders() {
	_ = d.portForwarderDeviceKit.Stop()
	_ = d.portForwarderAvc.Stop()
}

// launchDeviceKitApp launches the DeviceKit app. it does not wait for the app to
// reach the foreground: the app opens the system broadcast picker as soon as it
// appears, and SpringBoard owns that picker, so the app itself is often never
// reported as active. clickStartBroadcastButton's poll is the real readiness check.
func (d *IOSDevice) launchDeviceKitApp(bundleId string) error {
	utils.Verbose("Launching DeviceKit app: %s", bundleId)
	if err := d.LaunchApp(bundleId, LaunchOptions{}); err != nil {
		return fmt.Errorf("failed to launch DeviceKit app: %w", err)
	}
	return nil
}

// dismissDeviceKitApp presses HOME a few times to return to the home screen
// after the broadcast has started.
func (d *IOSDevice) dismissDeviceKitApp() {
	for i := 0; i < 3; i++ {
		if err := d.PressButton("HOME"); err != nil {
			utils.Verbose("Failed to press HOME button (attempt %d): %v", i+1, err)
		}
		time.Sleep(500 * time.Millisecond)
	}
}

// StartDeviceKitAvc starts the devicekit-ios XCUITest which provides:
// - An HTTP server for tap/dumpUI commands (port 12004)
// - A broadcast extension for H.264 screen streaming (port 12005)
func (d *IOSDevice) StartDeviceKitAvc(hook *ShutdownHook) (*DeviceKitInfo, error) {
	// register cleanup hook for this device
	if hook != nil {
		hookName := fmt.Sprintf("ios-devicekit-%s", d.Udid)
		hook.Register(hookName, d.Cleanup)
	}

	// Start tunnel if needed (iOS 17+)
	if err := d.startTunnel(); err != nil {
		return nil, fmt.Errorf("failed to start tunnel: %w", err)
	}

	// Broadcast is not running, we need to start it.
	utils.Verbose("Broadcast extension not running, starting DeviceKit app...")

	apps, err := d.ListApps(true)
	if err != nil {
		return nil, fmt.Errorf("failed to list apps: %w", err)
	}

	screenCaptureAppBundleId, err := findScreenCaptureAppBundleId(apps)
	if err != nil {
		return nil, err
	}

	localHTTPPort, localStreamPort, err := d.startDeviceKitAvcForwarders()
	if err != nil {
		return nil, err
	}

	startTime := time.Now()
	if err := d.launchDeviceKitApp(screenCaptureAppBundleId); err != nil {
		d.stopDeviceKitAvcForwarders()
		return nil, err
	}

	// Start DeviceKit agent to be able to tap on the screen
	err = d.StartAgent(StartAgentConfig{
		OnProgress: func(message string) {
			utils.Verbose(message)
		},
	})
	if err != nil {
		d.stopDeviceKitAvcForwarders()
		return nil, fmt.Errorf("failed to start agent: %w", err)
	}

	// find and tap the "Start Broadcast" button
	if err := d.clickStartBroadcastButton(); err != nil {
		d.stopDeviceKitAvcForwarders()
		return nil, fmt.Errorf("failed to click Start Broadcast button: %w", err)
	}

	// log benchmark timing
	elapsed := time.Since(startTime)
	utils.Verbose("DeviceKit startup benchmark: %.2f seconds (from LaunchApp to Start Broadcasting clicked)", elapsed.Seconds())

	// Wait for the TCP server to start listening (takes about 5 seconds)
	utils.Verbose("Waiting %v for broadcast TCP server to start...", deviceKitBroadcastTimeout)
	time.Sleep(deviceKitBroadcastTimeout)

	d.dismissDeviceKitApp()

	utils.Verbose("DeviceKit broadcast started successfully")

	return &DeviceKitInfo{
		HTTPPort:   localHTTPPort,
		StreamPort: localStreamPort,
	}, nil
}

func (d *IOSDevice) ListCrashReports() ([]CrashReport, error) {
	device, err := d.getEnhancedDevice()
	if err != nil {
		return nil, fmt.Errorf("failed to get device: %w", err)
	}

	files, err := crashreport.ListReports(device, "*")
	if err != nil {
		return nil, fmt.Errorf("failed to list crash reports: %w", err)
	}

	return ParseCrashReports(files), nil
}

func (d *IOSDevice) GetCrashReport(id string) ([]byte, error) {
	if strings.Contains(id, "/") || strings.Contains(id, "..") {
		return nil, fmt.Errorf("invalid crash id: %s", id)
	}

	device, err := d.getEnhancedDevice()
	if err != nil {
		return nil, fmt.Errorf("failed to get device: %w", err)
	}

	tmpDir, err := os.MkdirTemp("", "mobilecli-crash-*")
	if err != nil {
		return nil, fmt.Errorf("failed to create temp dir: %w", err)
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	err = crashreport.DownloadReports(device, id, tmpDir)
	if err != nil {
		return nil, fmt.Errorf("failed to download crash report: %w", err)
	}

	content, err := os.ReadFile(filepath.Join(tmpDir, id))
	if err != nil {
		return nil, fmt.Errorf("crash %s not found: %w", id, err)
	}

	return content, nil
}

func logEntryFromOsTrace(raw ostrace.LogEntry) LogEntry {
	entry := LogEntry{
		Timestamp: raw.Timestamp.Format("2006-01-02 15:04:05.000000-0700"),
		Message:   raw.Message,
		Level:     raw.LevelName,
		PID:       int(raw.PID),
		Process:   processNameFromPath(raw.Filename),
	}
	if raw.Label != nil {
		entry.Subsystem = raw.Label.Subsystem
		entry.Category = raw.Label.Category
	}
	return entry
}

func (d *IOSDevice) StreamLogs(ctx context.Context, onLog func(LogEntry) bool) error {
	// ensure tunnel is running for iOS 17+
	err := d.startTunnel()
	if err != nil {
		return fmt.Errorf("failed to start tunnel: %w", err)
	}

	device, err := d.getEnhancedDevice()
	if err != nil {
		return fmt.Errorf("failed to get device: %w", err)
	}

	spec := ostrace.DefaultLevelFilter()
	conn, err := ostrace.New(device, -1, spec.MessageFilter, spec.StreamFlags)
	if err != nil {
		return fmt.Errorf("failed to connect to os_trace_relay: %w", err)
	}

	type readResult struct {
		entry LogEntry
		err   error
	}

	ch := make(chan readResult, 1)
	done := make(chan struct{})
	var closeOnce sync.Once
	stopStreaming := func() {
		closeOnce.Do(func() {
			close(done)
			_ = conn.Close()
		})
	}
	defer stopStreaming()

	go func() {
		for {
			raw, err := conn.ReadEntry()
			result := readResult{err: err}
			if err == nil {
				result.entry = logEntryFromOsTrace(raw)
			}
			select {
			case <-done:
				return
			case ch <- result:
				if err != nil {
					return
				}
			}
		}
	}()

	for {
		select {
		case <-ctx.Done():
			return nil
		case r := <-ch:
			if r.err != nil {
				if errors.Is(r.err, io.EOF) {
					return nil
				}
				return fmt.Errorf("os_trace read error: %w", r.err)
			}
			if !onLog(r.entry) {
				return nil
			}
		}
	}
}

// stringValue returns v as a string when it is one, else "".
func stringValue(v any) string {
	s, _ := v.(string)
	return s
}
