package cli

import (
	"fmt"
	"strings"

	"github.com/mobile-next/mobilecli/internal/commands"
	"github.com/spf13/cobra"
)

var appsCmd = &cobra.Command{
	Use:   "apps",
	Short: "Manage applications on devices",
	Long:  `Launch, terminate, and manage applications on connected devices.`,
}

var appsLaunchCmd = &cobra.Command{
	Use:   "launch [bundle_id]",
	Short: "Launch an app on a device",
	Long:  `Launches an app on the specified device using its bundle ID (e.g., "com.example.app").`,
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		var locales []string
		if locale != "" {
			for _, l := range strings.Split(locale, ",") {
				l = strings.TrimSpace(l)
				if l != "" {
					locales = append(locales, l)
				}
			}
		}

		env, err := parseLaunchEnv(launchEnv)
		if err != nil {
			return err
		}

		req := commands.AppRequest{
			DeviceID: deviceId,
			BundleID: args[0],
			Locales:  locales,
			Activity: activity,
			Args:     launchArgs,
			Env:      env,
		}

		return runViaDaemon("cli.apps.launch", req)
	},
}

// parseLaunchEnv turns repeated --env KEY=VALUE flags into a map. The value may
// contain '=' and may be empty.
func parseLaunchEnv(pairs []string) (map[string]string, error) {
	if len(pairs) == 0 {
		return nil, nil
	}

	env := make(map[string]string, len(pairs))
	for _, pair := range pairs {
		key, value, found := strings.Cut(pair, "=")
		if !found || key == "" {
			return nil, fmt.Errorf("invalid --env %q, expected KEY=VALUE", pair)
		}
		env[key] = value
	}
	return env, nil
}

var appsTerminateCmd = &cobra.Command{
	Use:   "terminate [bundle_id]",
	Short: "Terminate an app on a device",
	Long:  `Terminates an app on the specified device using its bundle ID (e.g., "com.example.app").`,
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		req := commands.AppRequest{
			DeviceID: deviceId,
			BundleID: args[0],
		}

		return runViaDaemon("cli.apps.terminate", req)
	},
}

var appsListCmd = &cobra.Command{
	Use:   "list",
	Short: "List installed apps on a device",
	Long:  `Lists all applications installed on the specified device.`,
	RunE: func(cmd *cobra.Command, args []string) error {
		req := commands.ListAppsRequest{
			DeviceID: deviceId,
		}

		return runViaDaemon("cli.apps.list", req)
	},
}

var (
	forceResign         bool
	provisioningProfile string
	signingIdentity     string
	appsP12             string
)

var appsInstallCmd = &cobra.Command{
	Use:   "install [path]",
	Short: "Install an app on a device",
	Long:  `Installs an app on the specified device from the given path (.apk for Android, .hap for HarmonyOS, .zip for iOS Simulator, and .ipa for iOS).`,
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		req := commands.InstallAppRequest{
			DeviceID:            deviceId,
			Path:                absLocalPath(args[0]),
			ForceResign:         forceResign,
			ProvisioningProfile: absLocalPath(provisioningProfile),
			SigningIdentity:     signingIdentity,
			P12:                 absLocalPath(appsP12),
			P12Password:         p12Password(appsP12),
		}

		return runViaDaemon("cli.apps.install", req)
	},
}

var appsUninstallCmd = &cobra.Command{
	Use:   "uninstall [bundle_id]",
	Short: "Uninstall an app from a device",
	Long:  `Uninstalls an app from the specified device using its bundle ID.`,
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		req := commands.UninstallAppRequest{
			DeviceID:    deviceId,
			PackageName: args[0],
		}

		return runViaDaemon("cli.apps.uninstall", req)
	},
}

var appsClearCmd = &cobra.Command{
	Use:   "clear [bundle_id]",
	Short: "Clear app data on a device",
	Long:  `Clears all data (cache, preferences, databases) for an app without uninstalling it. Supported on Android and iOS Simulator.`,
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		req := commands.ClearAppRequest{
			DeviceID: deviceId,
			BundleID: args[0],
		}

		return runViaDaemon("cli.apps.clear", req)
	},
}

var appsPathCmd = &cobra.Command{
	Use:   "path [bundle_id]",
	Short: "Get the container path of an app on a device",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		req := commands.AppPathRequest{
			DeviceID: deviceId,
			BundleID: args[0],
		}

		return runViaDaemon("cli.apps.path", req)
	},
}

var appsForegroundCmd = &cobra.Command{
	Use:   "foreground",
	Short: "Get the currently foreground app on a device",
	Long:  `Returns information about the app currently in the foreground on the specified device.`,
	RunE: func(cmd *cobra.Command, args []string) error {
		req := commands.ForegroundAppRequest{
			DeviceID: deviceId,
		}

		return runViaDaemon("cli.apps.foreground", req)
	},
}

var appsPermissionsCmd = &cobra.Command{
	Use:   "permissions",
	Short: "Manage app permissions on a device",
	Long:  `Change what an app is allowed to do on the specified device.`,
}

var appsPermissionsLinksCmd = &cobra.Command{
	Use:   "links [bundle_id] [all | none | domain1,domain2,...]",
	Short: "Approve an app's app-link domains",
	Long: `Replaces the set of approved app-link domains of an app, so links to those domains open in the app instead of the browser. Supported on Android 12 and later.

  all                    approve every app-link domain the app declares
  none                   approve none of them
  domain1,domain2,...    approve exactly these domains; every other declared domain is un-approved

Listed domains must be declared by the app with autoVerify, otherwise nothing is changed.

Links still open in the browser if "Open supported links" is turned off for the app in the device's settings; this command does not change that setting.`,
	Example: `  mobilecli apps permissions links --device <device-id> com.example.app all
  mobilecli apps permissions links --device <device-id> com.example.app example.com,www.example.com`,
	Args: cobra.ExactArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		req := commands.AppLinksRequest{
			DeviceID: deviceId,
			BundleID: args[0],
			Domains:  args[1],
		}

		return runViaDaemon("cli.apps.permissions.links", req)
	},
}

func init() {
	rootCmd.AddCommand(appsCmd)

	appsCmd.AddCommand(appsLaunchCmd)
	appsCmd.AddCommand(appsTerminateCmd)
	appsCmd.AddCommand(appsListCmd)
	appsCmd.AddCommand(appsInstallCmd)
	appsCmd.AddCommand(appsUninstallCmd)
	appsCmd.AddCommand(appsClearCmd)
	appsCmd.AddCommand(appsForegroundCmd)
	appsCmd.AddCommand(appsPathCmd)
	appsCmd.AddCommand(appsPermissionsCmd)

	appsPermissionsCmd.AddCommand(appsPermissionsLinksCmd)

	appsLaunchCmd.Flags().StringVar(&deviceId, "device", "", "ID of the device to launch app on")
	appsLaunchCmd.Flags().StringVar(&locale, "locale", "", "Comma-separated BCP 47 locale tags (e.g., fr-FR,en-GB)")
	appsLaunchCmd.Flags().StringVar(&activity, "activity", "", "Android activity to launch (e.g. .DebugActivity or com.example/.DebugActivity)")
	appsLaunchCmd.Flags().StringArrayVar(&launchArgs, "arg", nil, "Argument to pass to the app, repeat for more. On Android it must be key=value and is passed as a string intent extra")
	appsLaunchCmd.Flags().StringArrayVar(&launchEnv, "env", nil, "Environment variable KEY=VALUE to set for the app, repeat for more (iOS only)")
	appsTerminateCmd.Flags().StringVar(&deviceId, "device", "", "ID of the device to terminate app on")
	appsListCmd.Flags().StringVar(&deviceId, "device", "", "ID of the device to list apps from")
	appsInstallCmd.Flags().StringVar(&deviceId, "device", "", "ID of the device to install app on")
	appsInstallCmd.Flags().BoolVar(&forceResign, "force-resign", false, "Re-sign the IPA with a local provisioning profile before installing")
	appsInstallCmd.Flags().StringVar(&provisioningProfile, "provisioning-profile", "", "Path to a .mobileprovision file to use for re-signing")
	appsInstallCmd.Flags().StringVar(&signingIdentity, "signing-identity", "", "Signing identity name to use for re-signing (macOS only)")
	appsInstallCmd.Flags().StringVar(&appsP12, "p12", "", p12FlagUsage)
	appsUninstallCmd.Flags().StringVar(&deviceId, "device", "", "ID of the device to uninstall app from")
	appsClearCmd.Flags().StringVar(&deviceId, "device", "", "ID of the device to clear app data on")
	appsForegroundCmd.Flags().StringVar(&deviceId, "device", "", "ID of the device to get foreground app from")
	appsPathCmd.Flags().StringVar(&deviceId, "device", "", "ID of the device")
	appsPermissionsLinksCmd.Flags().StringVar(&deviceId, "device", "", "ID of the device to approve app links on")
}
