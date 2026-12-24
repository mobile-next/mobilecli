package server

import (
	"encoding/json"
	"fmt"
)

// HandlerFunc is the signature for non-streaming JSON-RPC method handlers
type HandlerFunc func(params json.RawMessage) (any, error)

// GetMethodRegistry returns a map of method names to handler functions
// This is used by both the HTTP server and embedded clients
func GetMethodRegistry() map[string]HandlerFunc {
	return map[string]HandlerFunc{
		"devices.list":                          handleDevicesList,
		"device.resolve":                        handleDeviceResolve,
		"device.screenshot":                     handleScreenshot,
		"device.screencapture":                  handleScreenCaptureSession,
		"device.screencapture.setConfiguration": handleScreenCaptureSetConfiguration,
		"device.screencapture.requestKeyFrame":  handleScreenCaptureRequestKeyFrame,
		"device.io.tap":                         handleIoTap,
		"device.io.doubletap":                   handleIoDoubleTap,
		"device.io.longpress":                   handleIoLongPress,
		"device.io.text":                        handleIoText,
		"device.io.keys":                        handleIoKeys,
		"device.io.fill":                        handleIoFill,
		"device.io.picker.set":                  handleIoPickerSet,
		"device.io.keyboard.status":             handleIoKeyboardStatus,
		"device.io.keyboard.hide":               handleIoKeyboardHide,
		"device.io.button":                      handleIoButton,
		"device.io.swipe":                       handleIoSwipe,
		"device.io.scrollUntil":                 handleIoScrollUntil,
		"device.io.drag":                        handleIoDrag,
		"device.io.pinch":                       handleIoPinch,
		"device.clipboard.get":                  handleClipboardGet,
		"device.clipboard.set":                  handleClipboardSet,
		"device.io.gesture":                     handleIoGesture,
		"device.url":                            handleURL,
		"device.info":                           handleDeviceInfo,
		"device.io.orientation.get":             handleIoOrientationGet,
		"device.io.orientation.set":             handleIoOrientationSet,
		"device.boot":                           handleDeviceBoot,
		"device.fold.set":                       handleFoldSet,
		"device.voiceover.get":                  handleVoiceOverGet,
		"device.voiceover.set":                  handleVoiceOverSet,
		"device.voiceover.speech":               handleVoiceOverSpeech,
		"device.voiceover.move":                 handleVoiceOverMove,
		"device.shutdown":                       handleDeviceShutdown,
		"device.reboot":                         handleDeviceReboot,
		"device.location.set":                   handleLocationSet,
		"device.location.clear":                 handleLocationClear,
		"device.settings.apply":                 handleSettingsApply,
		"device.dump.ui":                        handleDumpUI,
		"device.apps.launch":                    handleAppsLaunch,
		"device.apps.terminate":                 handleAppsTerminate,
		"device.apps.list":                      handleAppsList,
		"device.apps.foreground":                handleAppsForeground,
		"device.apps.install":                   handleAppsInstall,
		"device.apps.uninstall":                 handleAppsUninstall,
		"device.apps.clear":                     handleAppsClear,
		"device.apps.permissions.links":         handleAppsPermissionsLinks,
		"device.screenrecord":                   handleScreenRecord,
		"device.screenrecord.stop":              handleScreenRecordStop,
		"device.logs":                           handleLogsSession,
		"device.crashes.list":                   handleCrashesList,
		"device.crashes.get":                    handleCrashesGet,
		"device.webview.list":                   handleWebViewList,
		"device.webview.content":                handleWebViewContent,
		"device.webview.goto":                   handleWebViewGoto,
		"device.webview.reload":                 handleWebViewReload,
		"device.webview.goBack":                 handleWebViewGoBack,
		"device.webview.goForward":              handleWebViewGoForward,
		"device.webview.url":                    handleWebViewURL,
		"device.webview.title":                  handleWebViewTitle,
		"device.webview.query":                  handleWebViewQuery,
		"device.webview.evaluate":               handleWebViewEvaluate,
		"device.webview.waitForLoadState":       handleWebViewWaitForLoadState,
		"device.network.enable":                 handleNetworkEnable,
		"device.network.poll":                   handleNetworkPoll,
		"device.network.fulfill":                handleNetworkFulfill,
		"device.network.continue":               handleNetworkContinue,
		"device.network.abort":                  handleNetworkAbort,
		"device.network.fetch":                  handleNetworkFetch,
		"device.network.disable":                handleNetworkDisable,
		"server.info":                           handleServerInfo,
		"server.shutdown":                       handleServerShutdown,
		"device.apps.path":                      handleAppsPath,
		"device.fs.ls":                          handleFsLs,
		"device.fs.pull":                        handleFsPull,
		"device.fs.push":                        handleFsPush,
		"device.fs.mkdir":                       handleFsMkdir,
		"device.fs.rm":                          handleFsRm,
	}
}

// Execute dispatches a method call using the registry
// This is the main entry point for embedded clients
func Execute(method string, params json.RawMessage) (any, error) {
	registry := GetMethodRegistry()

	handler, exists := registry[method]
	if !exists {
		return nil, fmt.Errorf("method not found: %s", method)
	}

	return handler(params)
}
