package cli

import (
	"encoding/json"
	"fmt"
	"log"
	"os"

	"github.com/mobile-next/mobilecli/internal/commands"
	"github.com/mobile-next/mobilecli/internal/utils"
	"github.com/spf13/cobra"
)

const logo = "\x1b[92m ███╗   ███╗  ██████╗  ██████╗  ██╗ ██╗      ███████╗  ██████╗ ██╗      ██╗\x1b[39m\n" +
	"\x1b[92m ████╗ ████║ ██╔═══██╗ ██╔══██╗ ██║ ██║      ██╔════╝ ██╔════╝ ██║      ██║\x1b[39m\n" +
	"\x1b[92m ██╔████╔██║ ██║   ██║ ██████╔╝ ██║ ██║      █████╗   ██║      ██║      ██║\x1b[39m\n" +
	"\x1b[92m ██║╚██╔╝██║ ██║   ██║ ██╔══██╗ ██║ ██║      ██╔══╝   ██║      ██║      ██║\x1b[39m\n" +
	"\x1b[92m ██║ ╚═╝ ██║ ╚██████╔╝ ██████╔╝ ██║ ███████╗ ███████  ╚██████╗ ███████╗ ██║\x1b[39m\n" +
	"\x1b[92m ╚═╝     ╚═╝  ╚═════╝  ╚═════╝  ╚═╝ ╚══════╝ ╚══════╝  ╚═════╝ ╚══════╝ ╚═╝\x1b[39m\n"

// rootCmd represents the base command
var rootCmd = &cobra.Command{
	Use:   "mobilecli",
	Short: "A cross-platform iOS/Android device automation tool",
	Long:  logo + "\n\nA universal tool for managing iOS and Android devices",
	Example: `DEVICE MANAGEMENT:
  # List all booted devices
  mobilecli devices

  # List all devices including offline ones
  mobilecli devices --include-offline --platform ios --type simulator

  # Boot an offline emulator/simulator device
  mobilecli device boot --device <device-id>

  # Boot it with a visible window
  mobilecli device boot --device <device-id> --headed

  # Shutdown a running emulator/simulator device
  mobilecli device shutdown --device <device-id>

  # Reboot a device
  mobilecli device reboot --device <device-id>

  # Get device info (OS, version, screen size)
  mobilecli device info --device <device-id>

  # Get/set device orientation
  mobilecli device orientation get --device <device-id>
  mobilecli device orientation set --device <device-id> landscape

APP MANAGEMENT:
  # Launch an app
  mobilecli apps launch --device <device-id> com.example.app

  # Terminate an app
  mobilecli apps terminate --device <device-id> com.example.app

  # List installed apps
  mobilecli apps list --device <device-id>

  # Get currently foreground app
  mobilecli apps foreground --device <device-id>

  # Install an app (.apk for Android, .ipa/.zip for iOS)
  mobilecli apps install --device <device-id> /path/to/app.apk

  # Uninstall an app
  mobilecli apps uninstall --device <device-id> com.example.app

SCREEN & MEDIA:
  # Take a screenshot
  mobilecli screenshot --device <device-id> -o screen.png

  # Take a JPEG screenshot with quality
  mobilecli screenshot --device <device-id> -o screen.jpg -f jpeg -q 85

  # Take a scaled-down screenshot (--scale or --max-size)
  mobilecli screenshot --device <device-id> -o screen.png --max-size 800

  # Stream screen capture (MJPEG)
  mobilecli screencapture --device <device-id> -f mjpeg | ffplay -

INPUT/OUTPUT:
  # Tap at coordinates
  mobilecli io tap --device <device-id> 100,200

  # Double tap at coordinates
  mobilecli io doubletap --device <device-id> 100,200

  # Long press at coordinates
  mobilecli io longpress --device <device-id> 100,200

  # Swipe from one point to another
  mobilecli io swipe --device <device-id> 100,200,300,400

  # Drag from one point or element ref to another, optionally holding before moving
  mobilecli io drag --device <device-id> 100,200,300,400
  mobilecli io drag --device <device-id> @e1,@e2 --hold 500 --duration 1000

  # Pinch around a point (screen center if omitted): --direction out zooms in, --direction in zooms out
  mobilecli io pinch --device <device-id> 500,800 --direction out

  # Press hardware button (see 'mobilecli io button --help' for the names)
  mobilecli io button --device <device-id> HOME

  # Send text input
  mobilecli io text --device <device-id> "Hello World"

  # Read device clipboard
  mobilecli io clipboard get --device <device-id>

  # Write device clipboard
  mobilecli io clipboard set --device <device-id> "Hello World"

WEBVIEW:
  # List embedded webviews in the foreground app
  mobilecli webview list --device <device-id>

  # Navigate a webview to a URL
  mobilecli webview goto <id> https://example.com --device <device-id>

  # Reload, go back or forward
  mobilecli webview reload <id> --device <device-id>
  mobilecli webview back <id> --device <device-id>
  mobilecli webview forward <id> --device <device-id>

  # Get current URL and page title
  mobilecli webview url <id> --device <device-id>
  mobilecli webview title <id> --device <device-id>

  # Dump full HTML content
  mobilecli webview content <id> --device <device-id>

  # Query DOM elements by CSS selector
  mobilecli webview query <id> "button" --device <device-id>
  mobilecli webview query <id> "[data-testid='submit']" --device <device-id>

  # Evaluate arbitrary JavaScript
  mobilecli webview eval <id> "document.querySelectorAll('a').length" --device <device-id>

  # Wait for page load
  mobilecli webview wait <id> --state load --device <device-id>

CRASH REPORTS:
  # List crash reports from a device
  mobilecli device crashes list --device <device-id>

  # Get a specific crash report
  mobilecli device crashes get --device <device-id> <crash-id>

AGENT:
  # Check agent installation status
  mobilecli agent status --device <device-id>

  # Install the on-device agent
  mobilecli agent install --device <device-id>

  # Force reinstall the agent
  mobilecli agent install --device <device-id> --force

  # Install on a real iOS device (requires provisioning profile)
  mobilecli agent install --device <device-id> --provisioning-profile /path/to/profile.mobileprovision

  # Same on Linux and Windows, with the .p12 password in $MOBILECLI_P12_PASSWORD
  mobilecli agent install --device <device-id> --provisioning-profile /path/to/profile.mobileprovision --p12 /path/to/certificate.p12

REMOTE DEVICES:
  # Allocate a remote iOS device
  mobilecli remote allocate --platform ios --version ">=18" --name "Apple iPhone*" --wait

  # List remote device models
  mobilecli remote list-devices

  # Release an allocated remote device
  mobilecli remote release --device <device-id>

FILESYSTEM:
  # List files on the device
  mobilecli fs ls --device <device-id> /sdcard

  # List files in an app's container
  mobilecli fs ls --device <device-id> com.example.app /Documents

  # Pull a file from the device
  mobilecli fs pull --device <device-id> /sdcard/file.txt ./file.txt

  # Push a file to the device
  mobilecli fs push --device <device-id> ./file.txt /sdcard/file.txt

  # Create a directory
  mobilecli fs mkdir --device <device-id> -p /sdcard/a/b/c

  # Remove a file or directory
  mobilecli fs rm --device <device-id> -r /sdcard/myfolder

DEVICE LOGS:
  # Stream logs from a device (Ctrl+C to stop)
  mobilecli device logs --device <device-id>

  # Stop after N entries
  mobilecli device logs --device <device-id> --limit 100

  # Filter (key=value to include, key!=value to exclude; --filter is repeatable)
  mobilecli device logs --device <device-id> --filter process=SpringBoard
  mobilecli device logs --device <device-id> --filter level=Error --filter process!=SpringBoard

  # Filter keys: pid, process, tag, level, subsystem, category, message

UTILITIES:
  # Open a URL or deep link
  mobilecli url --device <device-id> https://example.com

  # Dump UI tree
  mobilecli dump ui --device <device-id>

  # Dump UI tree as text (alias of 'dump ui --format text')
  mobilecli snapshot --device <device-id>

  # Start HTTP server
  mobilecli server start --listen localhost:12000 --cors

COMMON FLAGS:
  --device <id>        Device ID (from 'mobilecli devices' command)
  -v, --verbose        Enable verbose output
  --help               Show help for any command`,
	Version:       utils.Version,
	SilenceUsage:  true,
	SilenceErrors: true,
	PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
		deviceId = resolveDeviceID(deviceId, os.Getenv)

		token, err := getRemoteToken()
		if err != nil {
			utils.Verbose("no remote token: %v", err)
		}
		if token != "" {
			commands.SetFleetConfig(token)
		}
		return nil
	},
}

// resolveDeviceID falls back to MOBILECLI_DEVICE when --device isn't given
func resolveDeviceID(flagValue string, getenv func(string) string) string {
	if flagValue != "" {
		return flagValue
	}
	return getenv("MOBILECLI_DEVICE")
}

func initConfig() {
	utils.SetVerbose(verbose)
}

func init() {
	cobra.OnInitialize(initConfig)
	rootCmd.PersistentFlags().BoolVarP(&verbose, "verbose", "v", false, "enable verbose output")
	rootCmd.PersistentFlags().StringVar(&deviceId, "device", "", "Device ID (get from 'mobilecli devices' command), defaults to $MOBILECLI_DEVICE")
	rootCmd.PersistentFlags().BoolVar(&insecureStorage, "insecure-storage", false, "store the auth token in a plaintext file instead of the OS keyring (for headless hosts with no keyring)")
}

// Execute runs the root command
func Execute() error {
	// enable microseconds in logs
	log.SetFlags(log.LstdFlags | log.Lmicroseconds)

	return rootCmd.Execute()
}

// printJson is a helper function to print JSON responses
func printJson(data any) {
	jsonData, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(string(jsonData))
}
