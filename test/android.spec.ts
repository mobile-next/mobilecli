import {test, expect} from './fixtures';
import {execFileSync, spawn} from 'child_process';
import * as path from 'path';
import * as fs from 'fs';
import * as os from 'os';
import type {Device, InstalledApp, Point, UIElement, UIDumpResponse, ForegroundAppResponse} from './types';
import {adb, adbSerialOf, adbShell, avdNameOf, isDeviceAwake, runningEmulatorSerials, wakeDeviceAndDismissKeyguard, withSlowNetwork} from './adb';
import {coverageEnv} from './coverage';
import {describeFsEdgeCases, type FsCommands} from './fs-edge-cases';
import {eventually} from './poll';
import {
	expectAppShape,
	expectFsListingShape,
	expectForegroundAppShape,
	expectErrorEnvelope,
	expectInstallResultShape,
	expectInstalledAppShape,
	expectOkEnvelope,
	expectUIDumpShape,
} from './shapes';
import {
	centerOf,
	expectWebViewShape,
	expectWebViewUrlToBecome,
	findWebViewButton,
	flattenElements,
	WEBVIEW_COMMANDS_TAKING_AN_ID,
	WEBVIEW_DONE_GREETING,
	WEBVIEW_DONE_URL,
	WEBVIEW_MISSING_ID,
	WEBVIEW_SAMPLE_TITLE,
	WEBVIEW_SAMPLE_URL,
} from './webview';
import type {WebViewInfo, WebViewQueryResult} from './webview';
import {
	downloadPlayground,
	PLAYGROUND_APP_NAME,
	PLAYGROUND_APP_VERSION,
	PLAYGROUND_APP_VERSION_CODE,
	PLAYGROUND_PACKAGE,
} from './playground';

// an `apps` command up to and including the package name, given that name
type AppsCommandFor = (packageName: string) => string[];

const mobilecliBinary = path.join(__dirname, '..', 'mobilecli');

// settings is present on every android image, unlike chrome or play store
const SETTINGS_PACKAGE = 'com.android.settings';

// no app registers this scheme, so the VIEW intent cannot resolve
const UNHANDLED_URL = 'notascheme://foo';

// the settings search ui is a separate package that joins the settings task via
// taskAffinity=com.android.settings.root. force-stopping settings alone leaves its
// activity on top of that task, so `am start` resumes a task settings no longer owns
const SETTINGS_SEARCH_PACKAGE = 'com.google.android.settings.intelligence';

// google_apis images use com.google.android.apps.nexuslauncher, aosp images use
// com.android.launcher3 — match on the shared substring instead of pinning one
const LAUNCHER_PACKAGE_PATTERN = /launcher/i;

// every `apps` subcommand that hands its package name to the device shell
const APPS_COMMANDS_TAKING_A_PACKAGE = ['launch', 'terminate', 'path', 'clear'];

// the hosts playground's AppLinkActivity declares with autoVerify
const PLAYGROUND_LINK_DOMAIN_A = 'playground-a.mobilenext.ai';
const PLAYGROUND_LINK_DOMAIN_B = 'playground-b.mobilenext.ai';
const UNDECLARED_LINK_DOMAIN = 'undeclared.mobilenext.ai';

// not installed anywhere, so the commands under test have nothing real to stop or clear
const ABSENT_PACKAGE = 'com.mobilenext.notinstalled';

// world-writable for the shell user, which is who a smuggled command would run as
const SMUGGLED_MARKER_DIR = '/sdcard/Download';

// the on-device server mobilecli talks to (agents/android/java/DeviceServer.java)
const DEVICE_SERVER_CLASS = 'com.mobilenext.mobilecli.DeviceServer';

// well inside the poll window of eventually(), with room for the server to notice
const DEVICE_SERVER_SHORT_IDLE_SECONDS = 2;

const UIAUTOMATOR_DUMP_FILE = '/sdcard/mobilecli-test-uiautomator.xml';

// macOS's os.tmpdir() is too long for a unix socket path
const DAEMON_HOME_ROOT = process.platform === 'darwin' ? '/tmp' : os.tmpdir();

type DragTiming = {
	holdMs: number;
	durationMs: number;
};

type DragSeenByPage = {
	touches: number;
	moves: number;
	ended: boolean;
	startX: number;
	startY: number;
	endX: number;
	endY: number;
};

type Dimensions = {
	width: number;
	height: number;
};

// this spec is written against an emulator: it force-stops apps, writes to
// /sdcard, and leaves the device on arbitrary screens. a physical android device
// reports type "real" and is left alone.
function getFirstAndroidDevice(deviceType: string): Device | null {
	try {
		const output = execFileSync(mobilecliBinary, ['devices', '--platform', 'android', '--type', deviceType], {
			encoding: 'utf8',
			env: coverageEnv(),
		});
		return JSON.parse(output)?.data?.devices?.[0] ?? null;
	} catch (error) {
		return null;
	}
}

test.describe('Android Tests', () => {
	let device: Device | null;

	test.beforeAll(async ({deviceType}) => {
		device = getFirstAndroidDevice(deviceType);
		if (!device) {
			console.log(`No Android ${deviceType} device found. See test/README.md for setup instructions.`);
			return;
		}

		const serial = adbSerialOf(device);
		wakeDeviceAndDismissKeyguard(serial);
		await eventually(() => isDeviceAwake(serial), 'the device never woke up').toBe(true);
	});

	test('should take screenshot', ({deviceType}) => {
		test.skip(!device, 'No Android device found');
		// a locked or sleeping handset produces a near-empty png well under this floor
		test.skip(deviceType === 'real', 'screenshot size assumes a known screen state');

		const screenshotPath = `/tmp/screenshot-android-${Date.now()}.png`;
		mobilecli(['screenshot', '--device', device!.id, '--format', 'png', '--output', screenshotPath]);

		const fileExists = fs.existsSync(screenshotPath);
		expect(fileExists).toBe(true);

		const stats = fs.statSync(screenshotPath);
		expect(stats.size).toBeGreaterThan(64 * 1024);
	});

	test.describe('screenrecord', () => {
		test('should record with --time-limit 5 and produce a playable mp4', () => {
			test.skip(!device, 'No Android device found');

			const videoPath = path.join(os.tmpdir(), `mobilecli-rec-timelimit-${Date.now()}.mp4`);
			recordScreenWithTimeLimit(device!.id, videoPath, 5);

			assertVideoIsPlayable(videoPath);
			fs.unlinkSync(videoPath);
		});

		test('should record without time limit and finalize a playable mp4 on Ctrl-C', async () => {
			test.skip(!device, 'No Android device found');

			const videoPath = path.join(os.tmpdir(), `mobilecli-rec-ctrlc-${Date.now()}.mp4`);
			await recordThenInterruptWithCtrlC(device!.id, videoPath, 5);

			assertVideoIsPlayable(videoPath);
			fs.unlinkSync(videoPath);
		});
	});

	test('should open URL https://example.com', () => {
		test.skip(!device, 'No Android device found');

		mobilecli(['url', 'https://example.com', '--device', device!.id]);
	});

	test('should report that no app can open a URL with an unknown scheme', () => {
		test.skip(!device, 'No Android device found');

		const error = openUrlError(device!.id, UNHANDLED_URL);

		expect(error).toContain('unable to resolve Intent');
	});

	test('should report that a URL without a scheme needs one', () => {
		test.skip(!device, 'No Android device found');

		const error = openUrlError(device!.id, 'example.com');

		expect(error).toContain('needs a scheme');
	});

	test('should get device info', () => {
		test.skip(!device, 'No Android device found');

		mobilecli(['device', 'info', '--device', device!.id]);
	});

	test('should give the density of the screen in device info, as wm density says', () => {
		test.skip(!device, 'No Android device found');

		const info = mobilecliJson(['device', 'info', '--device', device!.id]).data.device;
		const wmDensity = adbShell(adbSerialOf(device!), 'wm density').output;
		const dpi = Number((/Override density: (\d+)/.exec(wmDensity) ?? /Physical density: (\d+)/.exec(wmDensity))![1]);

		expect(info.screenSize.scale).toBe(1);
		expect(info.screenSize.density).toBe(dpi / 160);
	});

	test('should list installed apps', () => {
		test.skip(!device, 'No Android device found');

		const apps = listApps(device!.id);
		apps.forEach(expectAppShape);
		expect(apps.map(app => app.packageName)).toContain(SETTINGS_PACKAGE);
	});

	test('should launch Settings app and verify it is in foreground', async () => {
		test.skip(!device, 'No Android device found');

		clearSettingsTask(device!.id);
		launchApp(device!.id, SETTINGS_PACKAGE);

		await expectForegroundAppToBecome(device!.id, SETTINGS_PACKAGE);
	});

	test('should terminate Settings app and verify launcher is in foreground', async () => {
		test.skip(!device, 'No Android device found');

		// tear down any existing settings task so the launch below builds a fresh one
		clearSettingsTask(device!.id);

		// force-stop returns to whatever task sits below the app, so start from the
		// launcher — otherwise an app left running by an earlier test surfaces instead
		pressButton(device!.id, 'HOME');
		await expectLauncherToBeInForeground(device!.id);

		launchApp(device!.id, SETTINGS_PACKAGE);
		await expectForegroundAppToBecome(device!.id, SETTINGS_PACKAGE);

		clearSettingsTask(device!.id);
		await expectLauncherToBeInForeground(device!.id);
	});

	test('should report that a package which is not installed cannot be terminated', () => {
		test.skip(!device, 'No Android device found');

		const error = appsCommandError(device!.id, 'terminate', ABSENT_PACKAGE);

		expect(error).toContain(`${ABSENT_PACKAGE} not installed`);
	});

	test('should terminate an installed app that is not running without an error', () => {
		test.skip(!device, 'No Android device found');

		// force-stop is idempotent, and callers stop an app before relaunching it
		terminateApp(device!.id, SETTINGS_PACKAGE);
		terminateApp(device!.id, SETTINGS_PACKAGE);
	});

	test('should report that a package which is not installed cannot be uninstalled', () => {
		test.skip(!device, 'No Android device found');

		const error = appsCommandError(device!.id, 'uninstall', ABSENT_PACKAGE);

		expect(error).toContain(`${ABSENT_PACKAGE} not installed`);
		// the package manager's own code for this case says nothing about the cause
		expect(error).not.toContain('DELETE_FAILED_INTERNAL_ERROR');
	});

	test('should handle launching app twice (idempotency)', async () => {
		test.skip(!device, 'No Android device found');

		launchApp(device!.id, SETTINGS_PACKAGE);
		await expectForegroundAppToBecome(device!.id, SETTINGS_PACKAGE);

		// launching again should resume the app, not fail
		launchApp(device!.id, SETTINGS_PACKAGE);
		await expectForegroundAppToBecome(device!.id, SETTINGS_PACKAGE);
	});

	test('should press HOME button and return to launcher from Settings', async () => {
		test.skip(!device, 'No Android device found');

		launchApp(device!.id, SETTINGS_PACKAGE);
		await expectForegroundAppToBecome(device!.id, SETTINGS_PACKAGE);

		pressButton(device!.id, 'HOME');
		await expectLauncherToBeInForeground(device!.id);
	});

	test('should accept the HOME button regardless of case', async () => {
		test.skip(!device, 'No Android device found');

		// the help documents button names as case-insensitive
		for (const name of ['home', 'Home', 'hOmE']) {
			launchApp(device!.id, SETTINGS_PACKAGE);
			await expectForegroundAppToBecome(device!.id, SETTINGS_PACKAGE);

			pressButton(device!.id, name);
			await expectLauncherToBeInForeground(device!.id);
		}
	});

	test('should tap on Network & internet in Settings and navigate to that screen', async ({deviceType}) => {
		test.skip(!device, 'No Android device found');
		// matches on english settings labels, so it only holds for a known locale
		test.skip(deviceType === 'real', 'asserts english ui labels');

		// `am start` resumes an existing task, so clear it first to guarantee we
		// land on the settings root screen rather than wherever a previous test left it
		clearSettingsTask(device!.id);
		launchApp(device!.id, SETTINGS_PACKAGE);
		await expectForegroundAppToBecome(device!.id, SETTINGS_PACKAGE);
		await expectTextOnScreen(device!.id, 'Network & internet');

		const entry = findElementByText(dumpUI(device!.id), 'Network & internet');
		tap(device!.id, centerOf(entry).x, centerOf(entry).y);

		await expectTextOnScreen(device!.id, 'Airplane mode');
	});

	test.describe('fs operations on /sdcard/Download', () => {
		const remoteDir = '/sdcard/Download/mobilecli-test';
		const remoteFile = `${remoteDir}/hello.txt`;

		test('should create a nested directory with mkdir -p', () => {
			test.skip(!device, 'No Android device found');
			fsMkdir(device!.id, remoteDir, true);
		});

		test('should push a file into /sdcard/Download', () => {
			test.skip(!device, 'No Android device found');
			const localFile = writeTempFile('hello from mobilecli');
			fsPush(device!.id, localFile, remoteFile);
			fs.unlinkSync(localFile);
		});

		test('should list the pushed file in /sdcard/Download', () => {
			test.skip(!device, 'No Android device found');
			const entries = fsList(device!.id, remoteDir);
			const names = entries.map((e: any) => e.name);
			expect(names).toContain('hello.txt');
		});

		test('should pull the file back and verify contents match', () => {
			test.skip(!device, 'No Android device found');
			const localDest = path.join(os.tmpdir(), `mobilecli-pull-${Date.now()}.txt`);
			fsPull(device!.id, remoteFile, localDest);
			const contents = fs.readFileSync(localDest, 'utf8');
			expect(contents.trim()).toBe('hello from mobilecli');
			fs.unlinkSync(localDest);
		});

		test('should remove the test directory recursively', () => {
			test.skip(!device, 'No Android device found');
			fsRm(device!.id, remoteDir, true);
			const entries = fsList(device!.id, '/sdcard/Download');
			const names = entries.map((e: any) => e.name);
			expect(names).not.toContain('mobilecli-test');
		});
	});

	describeFsEdgeCases({
		commands: () => device ? fsCommandsFor(device.id) : null,
		writableDir: () => '/sdcard/Download',
	});

	test.describe('a package name carrying a shell command', () => {
		for (const subcommand of APPS_COMMANDS_TAKING_A_PACKAGE) {
			test(`apps ${subcommand} should not run the command on the device`, () => {
				test.skip(!device, 'No Android device found');

				const smuggledCommandRan = commandSmuggledIntoThePackageNameRan(device!.id, `mobilecli-smuggled-by-apps-${subcommand}`,
					packageName => ['apps', subcommand, packageName]);

				expect(smuggledCommandRan, `apps ${subcommand} ran a command smuggled into the package name`).toBe(false);
			});
		}

		// the package is not installed, so this only reaches the `pm path` check;
		// the quoting of `pm get-app-links` and `pm set-app-links` is unit-tested
		// in internal/devices/android_app_links_test.go
		test('apps permissions links should not run the command on the device', () => {
			test.skip(!device, 'No Android device found');

			const smuggledCommandRan = commandSmuggledIntoThePackageNameRan(device!.id, 'mobilecli-smuggled-by-apps-permissions-links',
				packageName => ['apps', 'permissions', 'links', packageName, 'none']);

			expect(smuggledCommandRan, 'apps permissions links ran a command smuggled into the package name').toBe(false);
		});
	});

	test.describe('device server lifetime', () => {
		// the DeviceServer mobilecli keeps on the device holds its only UiAutomation,
		// and every other UiAutomator client is killed while it does. it must not
		// outlive the daemon that uses it, or stay around forever when nothing does.
		let serial: string;

		test.beforeAll(() => {
			if (device) serial = adbSerialOf(device);
		});

		test.afterEach(() => {
			if (device) removeUiautomatorDumpFile(serial);
		});

		test('uiautomator dump should succeed after daemon stop', () => {
			test.skip(!device, 'No Android device found');

			dumpUI(device!.id);
			expect(isDeviceServerRunning(serial), 'dump ui left no device server behind').toBe(true);

			mobilecliWithEnv(['daemon', 'stop'], {});

			expect(isDeviceServerRunning(serial), 'the device server outlived the daemon').toBe(false);
			expect(uiautomatorDumpSucceeds(serial), 'uiautomator dump was killed after daemon stop').toBe(true);
		});

		test('device server should finish a request that outlasts its idle timeout', async () => {
			test.skip(!device, 'No Android device found');

			// a slow, short scroll of the settings list: the one gesture that can be
			// stretched over seconds without opening or pulling down anything
			clearSettingsTask(device!.id);
			launchApp(device!.id, SETTINGS_PACKAGE);
			await expectForegroundAppToBecome(device!.id, SETTINGS_PACKAGE);
			const {width, height} = screenSizeOf(device!.id);
			const x = Math.floor(width / 2);
			const from = Math.floor(height * 0.7);
			const to = Math.floor(height * 0.6);

			const home = makePrivateDaemonHome();
			try {
				const env = {MOBILECLI_HOME: home, MOBILECLI_DEVICE_SERVER_IDLE_TIMEOUT: `${DEVICE_SERVER_SHORT_IDLE_SECONDS}s`};
				startDeviceServerWithShortIdle(device!.id, serial, env);

				// three times the idle timeout, so the watchdog is sure to look while the
				// request runs: the server must not count a request it is still serving
				// as idle time and exit in the middle of it, which would also leave the
				// finger down in the input dispatcher. mobilecli relaunches a vanished
				// server and retries, so the proof is the server's pid, not the outcome
				const serverBefore = deviceServerPid(serial);
				const swipeMs = DEVICE_SERVER_SHORT_IDLE_SECONDS * 3 * 1000;
				mobilecliWithEnv(['io', 'swipe', `${x},${from},${x},${to}`, '--duration', String(swipeMs), '--device', device!.id], env);
				expect(deviceServerPid(serial), 'the device server was replaced during the request').toBe(serverBefore);
			} finally {
				mobilecliWithEnv(['daemon', 'stop'], {MOBILECLI_HOME: home});
				fs.rmSync(home, {recursive: true, force: true});
			}
		});

		test('device server should exit on its own once idle', async () => {
			test.skip(!device, 'No Android device found');

			const home = makePrivateDaemonHome();
			try {
				const env = {MOBILECLI_HOME: home, MOBILECLI_DEVICE_SERVER_IDLE_TIMEOUT: `${DEVICE_SERVER_SHORT_IDLE_SECONDS}s`};
				startDeviceServerWithShortIdle(device!.id, serial, env);

				await eventually(() => isDeviceServerRunning(serial), 'the device server never went idle').toBe(false);
				expect(uiautomatorDumpSucceeds(serial)).toBe(true);
			} finally {
				mobilecliWithEnv(['daemon', 'stop'], {MOBILECLI_HOME: home});
				fs.rmSync(home, {recursive: true, force: true});
			}
		});
	});

	test.describe('agent commands', () => {
		const NO_AGENT_MESSAGE = 'no agent needed for android devices';

		for (const subcommand of ['status', 'install', 'uninstall']) {
			test(`${subcommand} should report that no agent is needed`, () => {
				test.skip(!device, 'No Android device found');

				const response = runAgentCommand(device!.id, subcommand);
				expect(response.status).toBe('ok');
				expect(response.data.message).toBe(NO_AGENT_MESSAGE);
			});
		}
	});

	test.describe.serial('install and uninstall playground', () => {
		// installs an app we own rather than anything already on the image, so the
		// uninstall half is safe to run for real. also leaves playground installed
		// for the app-container fs group below.

		let apkPath: string;

		test.beforeAll(async () => {
			apkPath = await downloadPlayground('android');
		});

		test('should uninstall playground and no longer list it', () => {
			test.skip(!device, 'No Android device found');

			uninstallPlaygroundIfPresent(device!.id);
			expect(installedPackageNames(device!.id)).not.toContain(PLAYGROUND_PACKAGE);
		});

		test('should install playground from a local apk', () => {
			test.skip(!device, 'No Android device found');

			const result: unknown = mobilecliJson(['apps', 'install', apkPath, '--device', device!.id]).data;
			expectInstallResultShape(result);
			expect(result.app.packageName).toBe(PLAYGROUND_PACKAGE);
			expect(result.app.version).toBe(PLAYGROUND_APP_VERSION);
			expect(result.app.versionCode).toBe(PLAYGROUND_APP_VERSION_CODE);
		});

		test('should list playground with every field it reports today', () => {
			test.skip(!device, 'No Android device found');

			const app = findInstalledApp(device!.id, PLAYGROUND_PACKAGE);
			expect(app, `${PLAYGROUND_PACKAGE} missing after install`).toBeDefined();
			expectInstalledAppShape(app);
			expect(app!.appName).toBe(PLAYGROUND_APP_NAME);
			expect(app!.version).toBe(PLAYGROUND_APP_VERSION);
			expect(app!.versionCode).toBe(PLAYGROUND_APP_VERSION_CODE);
		});
	});

	test.describe('url with more than one query parameter', () => {
		// playground owns this deep link and prints its `name` parameter on screen, so
		// what the device received is readable without a browser or the network

		test('should deliver every query parameter, not only the first', async () => {
			test.skip(!device, 'No Android device found');

			// a greeting left on screen by an earlier run must not satisfy this one
			terminateApp(device!.id, PLAYGROUND_PACKAGE);

			mobilecli(['url', playgroundLoginLinkFor('Alice'), '--device', device!.id]);

			await expectTextOnScreen(device!.id, playgroundGreetingFor('Alice'));
		});
	});

	test.describe.serial('apps permissions links', () => {
		// playground declares both domains with autoVerify, and neither serves an
		// assetlinks.json, so only an explicit approval lets their links open the app

		test.beforeAll(async () => {
			if (!device) return;
			await installExpectedPlayground(device.id);
		});

		test.afterAll(() => {
			if (!device) return;
			approveAppLinks(device.id, 'none');
			terminateApp(device.id, PLAYGROUND_PACKAGE);
			clearSettingsTask(device.id);
		});

		test('all should approve every domain playground declares, so its links open playground', async () => {
			test.skip(!device, 'No Android device found');

			const message = approveAppLinks(device!.id, 'all');

			expect(message).toBe(`approved all app-link domains for ${PLAYGROUND_PACKAGE}`);
			expect(approvedAppLinkDomains(device!)).toEqual([PLAYGROUND_LINK_DOMAIN_A, PLAYGROUND_LINK_DOMAIN_B]);
			terminateApp(device!.id, PLAYGROUND_PACKAGE);
			mobilecli(['url', appLinkTo(PLAYGROUND_LINK_DOMAIN_A), '--device', device!.id]);
			await expectForegroundAppToBecome(device!.id, PLAYGROUND_PACKAGE);
		});

		test('none should un-approve every domain, so its links no longer open playground', async () => {
			test.skip(!device, 'No Android device found');

			const message = approveAppLinks(device!.id, 'none');

			expect(message).toBe(`un-approved all app-link domains for ${PLAYGROUND_PACKAGE}`);
			expect(approvedAppLinkDomains(device!)).toEqual([]);
			terminateApp(device!.id, PLAYGROUND_PACKAGE);
			const appThatOpened = await appThatOpensUrlFromSettings(device!.id, appLinkTo(PLAYGROUND_LINK_DOMAIN_A));
			expect(appThatOpened).not.toBe(PLAYGROUND_PACKAGE);
		});

		test('a list should approve exactly the listed domains', () => {
			test.skip(!device, 'No Android device found');
			approveAppLinks(device!.id, 'all');

			const message = approveAppLinks(device!.id, PLAYGROUND_LINK_DOMAIN_B);

			expect(message).toBe(`approved ${PLAYGROUND_LINK_DOMAIN_B} for ${PLAYGROUND_PACKAGE}`);
			expect(approvedAppLinkDomains(device!)).toEqual([PLAYGROUND_LINK_DOMAIN_B]);
		});

		test('a domain playground does not declare should fail, name it and change nothing', () => {
			test.skip(!device, 'No Android device found');
			approveAppLinks(device!.id, PLAYGROUND_LINK_DOMAIN_B);

			const error = appLinksError(device!.id, PLAYGROUND_PACKAGE, `${PLAYGROUND_LINK_DOMAIN_A},${UNDECLARED_LINK_DOMAIN}`);

			expect(error).toContain(`does not declare app-link domain ${UNDECLARED_LINK_DOMAIN}`);
			expect(approvedAppLinkDomains(device!)).toEqual([PLAYGROUND_LINK_DOMAIN_B]);
		});

		test('a package that is not installed should fail', () => {
			test.skip(!device, 'No Android device found');

			const error = appLinksError(device!.id, ABSENT_PACKAGE, 'all');

			expect(error).toContain(`${ABSENT_PACKAGE} not installed`);
		});
	});

	test.describe.serial('webview', () => {
		// the playground webview screen is the one embedded webview we control on
		// both platforms.

		let webViewId: string;

		test.beforeAll(async () => {
			if (!device) return;
			const deviceId = device.id;

			await openPlaygroundWebViewScreen(deviceId);
			await expectWebViewToAppear(deviceId);
			webViewId = firstWebView(deviceId).id;

			// the app restores whatever url the webview last showed, so start every
			// run from the sample page instead of inheriting the previous run's state
			webViewGoto(deviceId, webViewId, WEBVIEW_SAMPLE_URL);
			webViewWait(deviceId, webViewId, 'load');

			// the webview is listed as soon as it exists, before its page has a title,
			// so settle it here rather than leaving every test to race the load
			await expectWebViewUrlToBecome(() => webViewUrl(deviceId, webViewId), WEBVIEW_SAMPLE_URL);
			await eventually(() => webViewTitle(deviceId, webViewId), 'sample page never finished loading')
				.toBe(WEBVIEW_SAMPLE_TITLE);
		});

		test('should list the playground webview', () => {
			test.skip(!device, 'No Android device found');

			const webView = firstWebView(device!.id);
			expect(webView.url).toBe(WEBVIEW_SAMPLE_URL);
			expect(webView.title).toBe(WEBVIEW_SAMPLE_TITLE);
			expect(webView.bundleId).toBe(PLAYGROUND_PACKAGE);
			expect(webView.isVisible).toBe(true);
		});

		test('should report the url and title of the webview', () => {
			test.skip(!device, 'No Android device found');

			expect(webViewUrl(device!.id, webViewId)).toBe(WEBVIEW_SAMPLE_URL);
			expect(webViewTitle(device!.id, webViewId)).toBe(WEBVIEW_SAMPLE_TITLE);
		});

		test('should evaluate javascript inside the webview', () => {
			test.skip(!device, 'No Android device found');

			expect(webViewEval(device!.id, webViewId, 'document.title')).toBe(WEBVIEW_SAMPLE_TITLE);
		});

		test('should dump the html content of the webview', () => {
			test.skip(!device, 'No Android device found');

			const html = webViewContent(device!.id, webViewId);
			expect(html).toContain('<form id="loginForm"');
			expect(html).toContain(WEBVIEW_SAMPLE_TITLE);
		});

		test('should query dom elements by css selector', () => {
			test.skip(!device, 'No Android device found');

			const inputs = webViewQuery(device!.id, webViewId, 'input#name');
			expect(inputs.length).toBe(1);
			expect(inputs[0].tag).toBe('input');
			expect(inputs[0].id).toBe('name');
		});

		test('should wait for the webview to finish loading', () => {
			test.skip(!device, 'No Android device found');

			webViewWait(device!.id, webViewId, 'domcontentloaded');
			webViewWait(device!.id, webViewId, 'load');
		});

		test('should double tap as two separate one-finger taps', async () => {
			test.skip(!device, 'No Android device found');

			// a double tap is two fingers in the gesture contract; pressed together
			// they would reach the page as one two-finger tap instead
			recordTouchesInWebView(device!.id, webViewId);
			const screen = screenSizeOf(device!.id);

			doubleTap(device!.id, Math.floor(screen.width / 2), Math.floor(screen.height / 2));

			await eventually(() => fingersPerTouchInWebView(device!.id, webViewId), 'the double tap never reached the page')
				.toEqual([1, 1]);
		});

		test('should drag one finger across the webview', async () => {
			test.skip(!device, 'No Android device found');

			recordDragInWebView(device!.id, webViewId);
			const screen = screenSizeOf(device!.id);
			const y = Math.floor(screen.height / 2);
			const fromX = Math.floor(screen.width / 4);
			const toX = Math.floor(screen.width * 3 / 4);

			drag(device!.id, `${fromX},${y},${toX},${y}`, {holdMs: 100, durationMs: 400});

			await eventually(() => dragSeenByWebView(device!.id, webViewId).ended, 'the drag never reached the page').toBe(true);
			const seen = dragSeenByWebView(device!.id, webViewId);
			expect(seen.touches, 'a drag is one touch, not several').toBe(1);
			expect(seen.moves, 'the finger travels through points on the way').toBeGreaterThan(2);
			expect(seen.endX - seen.startX, 'the finger ends to the right of where it started').toBeGreaterThan(0);
			expect(seen.endY, 'a horizontal drag stays on its row').toBeCloseTo(seen.startY, 0);
		});

		test('should navigate the webview to another url', async () => {
			test.skip(!device, 'No Android device found');

			webViewGoto(device!.id, webViewId, WEBVIEW_DONE_URL);
			webViewWait(device!.id, webViewId, 'load');

			await expectWebViewUrlToBecome(() => webViewUrl(device!.id, webViewId), WEBVIEW_DONE_URL);
			expect(webViewQuery(device!.id, webViewId, 'h1')[0].text).toBe(WEBVIEW_DONE_GREETING);
		});

		test('should go back to the page it navigated away from', async () => {
			test.skip(!device, 'No Android device found');

			webViewGoBack(device!.id, webViewId);

			await expectWebViewUrlToBecome(() => webViewUrl(device!.id, webViewId), WEBVIEW_SAMPLE_URL);
		});

		test('should go forward again', async () => {
			test.skip(!device, 'No Android device found');

			webViewGoForward(device!.id, webViewId);

			await expectWebViewUrlToBecome(() => webViewUrl(device!.id, webViewId), WEBVIEW_DONE_URL);
		});

		test('should report an error for every command given an unknown webview id', () => {
			test.skip(!device, 'No Android device found');

			for (const [subcommand, ...args] of WEBVIEW_COMMANDS_TAKING_AN_ID) {
				const message = webViewCommandError(device!.id, [subcommand, WEBVIEW_MISSING_ID, ...args]);
				expect(message, `${subcommand} accepted an unknown webview id`).toContain(WEBVIEW_MISSING_ID);
			}
		});

		test('should report an error when the device does not exist', () => {
			test.skip(!device, 'No Android device found');

			for (const [subcommand, ...args] of WEBVIEW_COMMANDS_TAKING_AN_ID) {
				const message = webViewCommandError('no-such-device', [subcommand, WEBVIEW_MISSING_ID, ...args]);
				expect(message, `${subcommand} accepted an unknown device`).toContain('error finding device');
			}
			expect(webViewCommandError('no-such-device', ['list'])).toContain('error finding device');
		});

		test('should reload the webview and stay on the same url', async () => {
			test.skip(!device, 'No Android device found');

			webViewReload(device!.id, webViewId);
			webViewWait(device!.id, webViewId, 'load');

			await expectWebViewUrlToBecome(() => webViewUrl(device!.id, webViewId), WEBVIEW_DONE_URL);
		});

		test('should wait for the new page after a reload, and after going to the same url', ({deviceType}) => {
			test.skip(!device, 'No Android device found');
			test.skip(deviceType === 'real', 'only an emulator can slow its network down');

			for (const navigate of [
				() => webViewReload(device!.id, webViewId),
				() => webViewGoto(device!.id, webViewId, webViewUrl(device!.id, webViewId)),
			]) {
				webViewEval(device!.id, webViewId, '(() => { window.__isPageBefore = true; return true; })()');

				// the page before the navigation stays on screen for as long as the next one
				// takes to arrive, which is too short to notice on a fast network
				withSlowNetwork(adbSerialOf(device!), () => {
					navigate();
					webViewWait(device!.id, webViewId, 'load');
				});

				// asked once, right away: a wait that ends on the page before the navigation
				// is the bug this test is for
				expect(webViewEval(device!.id, webViewId, 'String(window.__isPageBefore)')).toBe('undefined');
			}
		});
	});

	// a person typing on the on-screen keyboard never takes the device out of touch
	// mode. out of it, android behaves as if a hardware keyboard is in use: the next
	// screen gives focus to a view, and a scroll view jumps to that view.
	test.describe.serial('touch mode while typing', () => {
		let serial: string;

		test.beforeAll(async () => {
			if (!device) return;
			serial = adbSerialOf(device);
			await openPlaygroundBasicUIScreen(device.id);
		});

		test.afterAll(() => {
			if (!device) return;
			terminateApp(device.id, PLAYGROUND_PACKAGE);
		});

		// before a field is tapped there is no on-screen keyboard to take the keys
		// first, so they reach the app, which is where touch mode is decided
		test('should stay in touch mode when the typed keys reach the app', () => {
			test.skip(!device, 'No Android device found');
			expect(isInTouchMode(serial), 'the tap that opened the screen put the device in touch mode').toBe(true);

			typeText(device!.id, 'a');

			expect(isInTouchMode(serial)).toBe(true);
		});

		test('should type text into a field and stay in touch mode', async () => {
			test.skip(!device, 'No Android device found');
			tapFieldToEnterTouchMode(device!.id, serial);

			typeText(device!.id, 'Hello World 123!');

			await eventually(() => textOfElementLabelled(device!.id, PLAYGROUND_TEXT_FIELD), 'the text never reached the field')
				.toContain('Hello World 123!');
			expect(isInTouchMode(serial)).toBe(true);
		});

		test('should stay in touch mode when the text is a line break', () => {
			test.skip(!device, 'No Android device found');
			tapFieldToEnterTouchMode(device!.id, serial);

			typeText(device!.id, '\n');

			expect(isInTouchMode(serial)).toBe(true);
		});

		// the enter button is a hardware key, and those are meant to leave touch mode:
		// keyboard and tv navigation depend on it
		test('should leave touch mode when the enter button is pressed', async () => {
			test.skip(!device, 'No Android device found');
			tapFieldToEnterTouchMode(device!.id, serial);

			pressButton(device!.id, 'ENTER');

			await eventually(() => isInTouchMode(serial), 'the enter button kept the device in touch mode').toBe(false);
		});
	});

	// its own describe: it puts another screen on top of the webview screen, which would
	// break the shared state the playground tests above set up once in their beforeAll
	test.describe('webview behind another screen of the app', () => {
		test.beforeAll(async () => {
			if (!device) return;
			// a relaunch resumes whatever screen the app was left on, so start it afresh
			terminateApp(device.id, PLAYGROUND_PACKAGE);
			await openPlaygroundWebViewScreen(device.id);
			await expectWebViewToAppear(device.id);
			expect(visibleWebViews(device.id), 'the webview on screen is visible').not.toHaveLength(0);
		});

		test.afterAll(() => {
			if (!device) return;
			// drop the screens stacked here, so the next launch starts from the menu alone
			terminateApp(device.id, PLAYGROUND_PACKAGE);
		});

		test('should report a webview covered by another screen as not visible', async () => {
			test.skip(!device, 'No Android device found');

			await coverWebViewScreenWithLoginSuccessfulScreen(device!.id);

			// the screen underneath is hidden a moment after the new one has drawn over it
			await eventually(() => visibleWebViews(device!.id).length, 'the covered webview stayed visible').toBe(0);
			expect(listWebViews(device!.id).length, 'the covered webview is still alive').toBeGreaterThan(0);
		});
	});

	// its own describe, not a test inside the playground group above: `webview list`
	// reads the foreground app, so this launches a different app and would break the
	// shared state the playground tests set up once in their beforeAll
	test.describe('webview on an app that cannot be inspected', () => {
		test.beforeAll(async () => {
			if (!device) return;
			launchApp(device.id, SETTINGS_PACKAGE);
			await expectForegroundAppToBecome(device.id, SETTINGS_PACKAGE);
		});

		test.afterAll(() => {
			if (!device) return;
			clearSettingsTask(device.id);
		});

		test('should fail to list webviews in an app that is not debuggable', () => {
			test.skip(!device, 'No Android device found');

			const message = webViewCommandError(device!.id, ['list']);
			expect(message).toContain('webview list failed');
			expect(message).toContain(SETTINGS_PACKAGE);
		});
	});

	test.describe('fs operations on app container (com.mobilenext.playground)', () => {
		// reading an app sandbox needs a debuggable build installed, which the
		// install group above leaves behind

		const packageName = PLAYGROUND_PACKAGE;
		let containerPath: string;
		let remoteDir: string;
		let remoteFile: string;

		test.beforeAll(() => {
			if (!device) return;
			containerPath = getAppContainerPath(device.id, packageName);
			remoteDir = `${containerPath}/files/mobilecli-test`;
			remoteFile = `${remoteDir}/data.txt`;
		});

		test('should return a valid container path for com.mobilenext.playground', () => {
			test.skip(!device, 'No Android device found');
			expect(containerPath).toMatch(/^\/data\/user\/\d+\/com\.mobilenext\.playground/);
		});

		test('should list the app container root', () => {
			test.skip(!device, 'No Android device found');
			const entries = fsList(device!.id, containerPath);
			expect(Array.isArray(entries)).toBe(true);
		});

		test('should create a directory inside the app container', () => {
			test.skip(!device, 'No Android device found');
			fsMkdir(device!.id, remoteDir, true);
		});

		test('should push a file into the app container', () => {
			test.skip(!device, 'No Android device found');
			const localFile = writeTempFile('app container test');
			fsPush(device!.id, localFile, remoteFile);
			fs.unlinkSync(localFile);
		});

		test('should list the file inside the app container', () => {
			test.skip(!device, 'No Android device found');
			const entries = fsList(device!.id, remoteDir);
			const names = entries.map((e: any) => e.name);
			expect(names).toContain('data.txt');
		});

		test('should pull the file from the app container and verify contents', () => {
			test.skip(!device, 'No Android device found');
			const localDest = path.join(os.tmpdir(), `mobilecli-pull-app-${Date.now()}.txt`);
			fsPull(device!.id, remoteFile, localDest);
			const contents = fs.readFileSync(localDest, 'utf8');
			expect(contents.trim()).toBe('app container test');
			fs.unlinkSync(localDest);
		});

		test('should remove the test directory from the app container', () => {
			test.skip(!device, 'No Android device found');
			fsRm(device!.id, remoteDir, true);
			const entries = fsList(device!.id, `${containerPath}/files`);
			const names = entries.map((e: any) => e.name);
			expect(names).not.toContain('mobilecli-test');
		});

		// the documented form: `fs ls <bundle-id> <path>` with a path relative to
		// the container, rather than the absolute /data/user/0/<pkg>/... path
		test('should address the container by bundle id and a relative path', () => {
			test.skip(!device, 'No Android device found');

			// a bundle id with no path lists the container root, not the device root
			// (android's mobilecli() helper already returns the data payload)
			const rootNames = mobilecli(['fs', 'ls', packageName, '--device', device!.id]).map((e: any) => e.name);
			expect(rootNames).toContain('files');
			expect(rootNames).not.toContain('sdcard'); // that would be the device root

			// <bundle> /files matches the absolute container listing
			const byBundle = mobilecli(['fs', 'ls', packageName, '/files', '--device', device!.id]);
			const byPath = fsList(device!.id, `${containerPath}/files`);
			expect(byBundle.map((e: any) => e.name).sort()).toEqual(byPath.map((e: any) => e.name).sort());

			// create and remove a directory through the bundle+relative form
			const relName = `mobilecli-rel-${Date.now()}`;
			mobilecli(['fs', 'mkdir', packageName, `/files/${relName}`, '--device', device!.id]);
			expect(fsList(device!.id, `${containerPath}/files`).map((e: any) => e.name)).toContain(relName);
			mobilecli(['fs', 'rm', packageName, `/files/${relName}`, '-r', '--device', device!.id]);
		});

		test('should fail to list a container for an uninstalled package', () => {
			test.skip(!device, 'No Android device found');
			expect(() => mobilecli(['fs', 'ls', 'com.mobilecli.does.not.exist', '/files', '--device', device!.id])).toThrow();
		});
	});
});

// apart from 'Android Tests', whose beforeAll needs the adb serial of the device:
// this only asks mobilecli, so it also runs when that lookup fails
test.describe('Android emulator discovery', () => {
	// mobilecli names an emulator by its avd. A running emulator listed under its adb
	// serial (emulator-5554) is also listed as an offline avd, and 'device boot' never
	// finds the emulator it started. Android 11 (api 30) images give the avd name only
	// in ro.kernel.qemu.avd_name, not in ro.boot.qemu.avd_name.
	test('lists every running emulator once, by its avd name', ({deviceType}) => {
		test.skip(deviceType !== 'emulator', 'only an emulator has an avd');

		// what adb sees, so an emulator that discovery leaves out fails the test. An
		// emulator that gives no avd name at all is listed under its serial.
		const serials = runningEmulatorSerials();
		test.skip(serials.length === 0, 'No running Android emulator found');
		const expected = serials.map(serial => avdNameOf(serial) || serial).sort();

		const devices: Device[] = mobilecli(['devices', '--platform', 'android', '--type', 'emulator', '--include-offline']).devices;
		const running = devices.filter(device => device.state === 'online').map(device => device.id).sort();

		expect(running).toEqual(expected);
		const ids = devices.map(device => device.id);
		expect(new Set(ids).size).toBe(ids.length);
	});
});

// every command routed through here answers with a json envelope; asserting it
// centrally means a change to the output format fails these tests instead of
// silently passing because only the exit code was checked
function mobilecli(args: string[]): any {
	const output = execFileSync(mobilecliBinary, args, {
		encoding: 'utf8',
		timeout: 180000,
		stdio: ['pipe', 'pipe', 'pipe'],
		env: coverageEnv(),
	});
	return expectOkEnvelope(JSON.parse(output));
}

// for the few tests that need a daemon of their own, or a setting that only an
// environment variable carries into the daemon. daemon commands answer with a
// bare ok envelope, so unlike mobilecli() this does not insist on data
function mobilecliWithEnv(args: string[], extraEnv: NodeJS.ProcessEnv): any {
	const output = execFileSync(mobilecliBinary, args, {
		encoding: 'utf8',
		timeout: 180000,
		stdio: ['pipe', 'pipe', 'pipe'],
		env: {...coverageEnv(), ...extraEnv},
	});
	const parsed = JSON.parse(output);
	expect(parsed.status, `${args.join(' ')}: ${output}`).toBe('ok');
	return parsed;
}

function screenSizeOf(deviceId: string): Dimensions {
	const info = mobilecliJson(['device', 'info', '--device', deviceId]).data.device;
	return {width: info.screenSize.width, height: info.screenSize.height};
}

// an earlier test may already have stopped it, which is not a failure here
function stopSharedDaemonIfRunning(): void {
	try {
		mobilecliWithEnv(['daemon', 'stop'], {});
	} catch {
		// not running
	}
}

function makePrivateDaemonHome(): string {
	return fs.mkdtempSync(path.join(DAEMON_HOME_ROOT, 'mcli-idle-'));
}

// a daemon of its own, started with env, launches the server the test wants. the
// shared daemon's server must be gone first, or the new daemon adopts it instead,
// and that one was started with the default idle timeout
function startDeviceServerWithShortIdle(deviceId: string, serial: string, env: NodeJS.ProcessEnv): void {
	stopSharedDaemonIfRunning();
	expect(isDeviceServerRunning(serial), 'daemon stop left the device server behind').toBe(false);

	mobilecliWithEnv(['dump', 'ui', '--device', deviceId], env);
	expect(deviceServerCommandLine(serial)).toContain(`--idle-timeout-ms=${DEVICE_SERVER_SHORT_IDLE_SECONDS * 1000}`);
}

function isDeviceServerRunning(serial: string): boolean {
	return deviceServerPid(serial) !== undefined;
}

function deviceServerPid(serial: string): number | undefined {
	const result = adbShell(serial, `pgrep -f '${pgrepPatternFor(DEVICE_SERVER_CLASS)}'`);
	return result.ok ? Number(result.output.trim()) : undefined;
}

// read from /proc rather than `pgrep -a`: the toybox on android 14 and older has
// no -a and prints nothing for it
function deviceServerCommandLine(serial: string): string {
	const pid = deviceServerPid(serial);
	if (pid === undefined) {
		return '';
	}
	return adbShell(serial, `tr '\\0' ' ' < /proc/${pid}/cmdline`).output;
}

// brackets around the first letter keep pgrep from matching its own command line
function pgrepPatternFor(name: string): string {
	return `[${name[0]}]${name.slice(1)}`;
}

// uiautomator is the client an outside tool would be: it is killed (137) while
// another process holds the device's UiAutomation
function uiautomatorDumpSucceeds(serial: string): boolean {
	const result = adbShell(serial, `uiautomator dump ${UIAUTOMATOR_DUMP_FILE}`);
	return result.ok && result.output.includes('dumped to');
}

function removeUiautomatorDumpFile(serial: string): void {
	adbShell(serial, `rm -f ${UIAUTOMATOR_DUMP_FILE}`);
}

function mobilecliJson(args: string[]): any {
	const result = execFileSync(mobilecliBinary, args, {
		encoding: 'utf8',
		timeout: 60000,
		stdio: ['pipe', 'pipe', 'pipe'],
		env: coverageEnv(),
	});
	const parsed = JSON.parse(result);
	expectOkEnvelope(parsed);
	return parsed;
}

// screenrecord streams progress to stderr and prints no json envelope, so it
// bypasses mobilecli() entirely
function recordScreenWithTimeLimit(deviceId: string, videoPath: string, timeLimitSeconds: number): void {
	execFileSync(mobilecliBinary, ['screenrecord', '--device', deviceId, '--time-limit', String(timeLimitSeconds), '--output', videoPath], {
		encoding: 'utf8',
		timeout: 180000,
		stdio: ['pipe', 'pipe', 'pipe'],
		env: coverageEnv(),
	});
}

function sleep(ms: number): Promise<void> {
	return new Promise(resolve => setTimeout(resolve, ms));
}

function listApps(deviceId: string): InstalledApp[] {
	return mobilecliJson(['apps', 'list', '--device', deviceId]).data as InstalledApp[];
}

function installedPackageNames(deviceId: string): string[] {
	return listApps(deviceId).map(app => app.packageName);
}

function findInstalledApp(deviceId: string, packageName: string): InstalledApp | undefined {
	return listApps(deviceId).find(app => app.packageName === packageName);
}

// installs over any build already there: every playground build reports the same
// version, so an older one that lacks what a test needs cannot be told apart
async function installExpectedPlayground(deviceId: string): Promise<void> {
	const apkPath = await downloadPlayground('android');
	mobilecliJson(['apps', 'install', apkPath, '--device', deviceId]);
}

// uninstalling an app that is not installed is not an error worth failing on: the
// point of this call is only to reach a known-clean starting state
function uninstallPlaygroundIfPresent(deviceId: string): void {
	try {
		mobilecliJson(['apps', 'uninstall', PLAYGROUND_PACKAGE, '--device', deviceId]);
	} catch {
		// already absent
	}
}

// a package name that ends the intended command and starts another one, the way
// an unquoted argument would be read by the device shell
function packageNameSmuggling(command: string): string {
	return `${ABSENT_PACKAGE}; ${command}`;
}

// runs the command with a package name that carries `touch <marker>`, and tells
// whether that touch ran on the device
function commandSmuggledIntoThePackageNameRan(deviceId: string, marker: string, appsCommandFor: AppsCommandFor): boolean {
	const packageName = packageNameSmuggling(`touch ${SMUGGLED_MARKER_DIR}/${marker}`);
	runIgnoringItsOutcome([...appsCommandFor(packageName), '--device', deviceId]);

	const smuggledCommandRan = fileNamesIn(deviceId, SMUGGLED_MARKER_DIR).includes(marker);
	if (smuggledCommandRan) {
		// a leftover marker would fail the next run even once the bug is gone
		fsRm(deviceId, `${SMUGGLED_MARKER_DIR}/${marker}`, false);
	}
	return smuggledCommandRan;
}

// some commands reject a bogus package and others accept it; either is fine for a
// test that only cares about what reached the device shell
function runIgnoringItsOutcome(args: string[]): void {
	try {
		mobilecliJson(args);
	} catch {
		// the outcome is asserted on the device, not on the envelope
	}
}

function fileNamesIn(deviceId: string, remoteDir: string): string[] {
	return fsList(deviceId, remoteDir).map((entry: any) => entry.name);
}

function launchApp(deviceId: string, packageName: string): void {
	mobilecli(['apps', 'launch', packageName, '--device', deviceId]);
}

function terminateApp(deviceId: string, packageName: string): void {
	mobilecli(['apps', 'terminate', packageName, '--device', deviceId]);
}

// runs a command that is expected to fail and returns its error message
function failingCommandError(args: string[]): string {
	try {
		mobilecliJson(args);
	} catch (error: unknown) {
		// a timeout or a missing binary fails without printing an envelope, and
		// parsing that as json would bury the real cause
		const stdout = (error as {stdout?: string}).stdout ?? '';
		if (stdout.trim() === '') {
			throw error;
		}
		return expectErrorEnvelope(JSON.parse(stdout));
	}

	throw new Error(`${args.join(' ')} unexpectedly succeeded`);
}

function appsCommandError(deviceId: string, subcommand: string, packageName: string): string {
	return failingCommandError(['apps', subcommand, packageName, '--device', deviceId]);
}

function openUrlError(deviceId: string, url: string): string {
	return failingCommandError(['url', url, '--device', deviceId]);
}

// force-stops every package that can hold an activity in the settings task, so the
// next launch starts from a clean root instead of resuming whatever was left open
// agent subcommands report a missing agent with status "fail" and still exit 0, so
// they cannot go through mobilecli(), which asserts an ok envelope
function runAgentCommand(deviceId: string, subcommand: string): any {
	const args = ['agent', subcommand, '--device', deviceId];
	const output = execFileSync(mobilecliBinary, args, {
		encoding: 'utf8',
		timeout: 180000,
		stdio: ['pipe', 'pipe', 'pipe'],
		env: coverageEnv(),
	});
	return JSON.parse(output);
}

// returns the success message of `apps permissions links`
function approveAppLinks(deviceId: string, domains: string): string {
	return mobilecli(['apps', 'permissions', 'links', PLAYGROUND_PACKAGE, domains, '--device', deviceId]).message;
}

function appLinksError(deviceId: string, packageName: string, domains: string): string {
	return failingCommandError(['apps', 'permissions', 'links', packageName, domains, '--device', deviceId]);
}

// the playground domains the device reports as approved, read straight from the
// package manager. a domain that is not approved reads as none or, once the device
// failed to verify it, a failure code, so only approved is asserted on
function approvedAppLinkDomains(device: Device): string[] {
	const output = adb(['-s', adbSerialOf(device)], ['shell', 'pm', 'get-app-links', PLAYGROUND_PACKAGE]);
	return output.split('\n')
		.map(line => line.trim().split(': '))
		.filter(([domain, state]) => domain.endsWith('.mobilenext.ai') && state === 'approved')
		.map(([domain]) => domain)
		.sort();
}

function appLinkTo(domain: string): string {
	return `https://${domain}/hello`;
}

// opens the url on top of settings and returns the app that took settings' place
async function appThatOpensUrlFromSettings(deviceId: string, url: string): Promise<string> {
	launchApp(deviceId, SETTINGS_PACKAGE);
	await expectForegroundAppToBecome(deviceId, SETTINGS_PACKAGE);
	mobilecli(['url', url, '--device', deviceId]);
	await eventually(() => getForegroundApp(deviceId).data.packageName,
		'nothing opened the url').not.toBe(SETTINGS_PACKAGE);
	return await foregroundAppOnceItSettles(deviceId);
}

// a url can pass through a transient screen on its way to the app that opens it,
// so the foreground app only counts once two polls in a row agree on it
async function foregroundAppOnceItSettles(deviceId: string): Promise<string> {
	let previous = '';
	await eventually(() => {
		const current = getForegroundApp(deviceId).data.packageName;
		const sameAsLastPoll = current === previous;
		previous = current;
		return sameAsLastPoll;
	}, 'the foreground app never settled').toBe(true);
	return previous;
}

function clearSettingsTask(deviceId: string): void {
	terminateApp(deviceId, SETTINGS_PACKAGE);
	terminateApp(deviceId, SETTINGS_SEARCH_PACKAGE);
}

function getForegroundApp(deviceId: string): ForegroundAppResponse {
	const response = mobilecliJson(['apps', 'foreground', '--device', deviceId]);
	expectForegroundAppShape(response.data);
	return response;
}

function dumpUI(deviceId: string): UIDumpResponse {
	const response = mobilecliJson(['dump', 'ui', '--device', deviceId]);
	expectUIDumpShape(response.data.elements);
	return response;
}

function tap(deviceId: string, x: number, y: number): void {
	mobilecli(['io', 'tap', `${x},${y}`, '--device', deviceId]);
}

function doubleTap(deviceId: string, x: number, y: number): void {
	mobilecli(['io', 'doubletap', `${x},${y}`, '--device', deviceId]);
}

function drag(deviceId: string, fromTo: string, timing: DragTiming): void {
	mobilecli(['io', 'drag', fromTo, '--hold', String(timing.holdMs), '--duration', String(timing.durationMs), '--device', deviceId]);
}

function pressButton(deviceId: string, button: string): void {
	mobilecli(['io', 'button', button, '--device', deviceId]);
}

// the accessibility labels of the playground basic ui screen
const PLAYGROUND_BASIC_UI_BUTTON = 'Basic UI';
const PLAYGROUND_TEXT_FIELD = 'text_field';

async function openPlaygroundBasicUIScreen(deviceId: string): Promise<void> {
	// a relaunch resumes whatever screen the app was left on, so start it afresh
	terminateApp(deviceId, PLAYGROUND_PACKAGE);
	launchApp(deviceId, PLAYGROUND_PACKAGE);
	await eventually(() => allTextsIn(dumpUI(deviceId)), 'playground menu never appeared').toContain(PLAYGROUND_BASIC_UI_BUTTON);

	const button = findElementByText(dumpUI(deviceId), PLAYGROUND_BASIC_UI_BUTTON);
	tap(deviceId, centerOf(button).x, centerOf(button).y);
	await eventually(() => hasElementLabelled(deviceId, PLAYGROUND_TEXT_FIELD), 'basic ui screen never appeared').toBe(true);
}

function elementsLabelled(deviceId: string, label: string): UIElement[] {
	return flattenElements(dumpUI(deviceId).data.elements).filter(element => element.label === label);
}

function hasElementLabelled(deviceId: string, label: string): boolean {
	return elementsLabelled(deviceId, label).length > 0;
}

// a tap is what puts the device in touch mode, and on the field it gives it focus
function tapFieldToEnterTouchMode(deviceId: string, serial: string): void {
	const [field] = elementsLabelled(deviceId, PLAYGROUND_TEXT_FIELD);
	expect(field, 'no text field on screen').toBeDefined();
	tap(deviceId, centerOf(field).x, centerOf(field).y);
	expect(isInTouchMode(serial), 'a tap puts the device in touch mode').toBe(true);
}

function textOfElementLabelled(deviceId: string, label: string): string {
	return elementsLabelled(deviceId, label)[0]?.text ?? '';
}

function typeText(deviceId: string, text: string): void {
	mobilecli(['io', 'text', text, '--device', deviceId]);
}

// android reports whether the device is in touch mode in its window dump
function isInTouchMode(serial: string): boolean {
	const touchMode = adb(['-s', serial], ['shell', 'dumpsys', 'window']).match(/mInTouchMode=(true|false)/);
	if (!touchMode) {
		throw new Error('the window dump does not report the touch mode');
	}
	return touchMode[1] === 'true';
}

function findElementByText(uiDump: UIDumpResponse, text: string): UIElement {
	const element = flattenElements(uiDump.data.elements).find(el => el.text === text);
	if (!element) {
		throw new Error(`Element with text "${text}" not found. Available texts: ${allTextsIn(uiDump).join(', ')}`);
	}

	return element;
}

function verifyElementWithTextExists(uiDump: UIDumpResponse, text: string): void {
	const exists = flattenElements(uiDump.data.elements).some(el => el.text === text);
	expect(exists, `Expected an element with text "${text}". Available texts: ${allTextsIn(uiDump).join(', ')}`).toBe(true);
}

function allTextsIn(uiDump: UIDumpResponse): string[] {
	return flattenElements(uiDump.data.elements).map(el => el.text).filter(Boolean) as string[];
}

async function openPlaygroundWebViewScreen(deviceId: string): Promise<void> {
	launchApp(deviceId, PLAYGROUND_PACKAGE);

	// wait for the main menu to draw before looking for the button on it
	await eventually(() => hasWebViewButton(deviceId), 'playground menu never appeared').toBe(true);

	const button = findWebViewButton(dumpUI(deviceId));
	tap(deviceId, centerOf(button).x, centerOf(button).y);
}

function hasWebViewButton(deviceId: string): boolean {
	try {
		findWebViewButton(dumpUI(deviceId));
		return true;
	} catch {
		return false;
	}
}

// tapping the menu entry starts the webview activity, which loads its page before
// the agent can report it
async function expectWebViewToAppear(deviceId: string): Promise<void> {
	await eventually(() => listWebViews(deviceId).length, 'no webview appeared in the playground app')
		.toBeGreaterThan(0);
}

function webViewCommandError(deviceId: string, args: string[]): string {
	return failingCommandError(['webview', ...args, '--device', deviceId]);
}

// the deep link opens its screen on top of whatever the app is showing, and the
// webview screen stays alive underneath it
async function coverWebViewScreenWithLoginSuccessfulScreen(deviceId: string): Promise<void> {
	mobilecli(['url', playgroundLoginLinkFor('Alice'), '--device', deviceId]);
	await expectTextOnScreen(deviceId, playgroundGreetingFor('Alice'));
}

function visibleWebViews(deviceId: string): WebViewInfo[] {
	return (listWebViews(deviceId) as WebViewInfo[]).filter(webView => webView.isVisible);
}

function listWebViews(deviceId: string): unknown[] {
	return mobilecliJson(['webview', 'list', '--device', deviceId]).data as unknown[];
}

function firstWebView(deviceId: string): WebViewInfo {
	const webViews = listWebViews(deviceId);
	expect(webViews.length, 'no webview reported by the playground app').toBeGreaterThan(0);
	expectWebViewShape(webViews[0]);
	return webViews[0];
}

function webViewUrl(deviceId: string, webViewId: string): string {
	return mobilecliJson(['webview', 'url', webViewId, '--device', deviceId]).data as string;
}

function webViewTitle(deviceId: string, webViewId: string): string {
	return mobilecliJson(['webview', 'title', webViewId, '--device', deviceId]).data as string;
}

function webViewContent(deviceId: string, webViewId: string): string {
	return mobilecliJson(['webview', 'content', webViewId, '--device', deviceId]).data as string;
}

function webViewEval(deviceId: string, webViewId: string, expression: string): unknown {
	return mobilecliJson(['webview', 'eval', webViewId, expression, '--device', deviceId]).data;
}

// keeps, for every touch that starts on the page, how many fingers were down
function recordTouchesInWebView(deviceId: string, webViewId: string): void {
	webViewEval(deviceId, webViewId,
		'(() => { window.__fingersPerTouch = []; document.addEventListener("touchstart", e => window.__fingersPerTouch.push(e.touches.length)); return true; })()');
}

function fingersPerTouchInWebView(deviceId: string, webViewId: string): number[] {
	return JSON.parse(webViewEval(deviceId, webViewId, 'JSON.stringify(window.__fingersPerTouch)') as string);
}

// follows one drag through the page: where it starts, how often it moves and
// where it lifts. touchmove is cancelled so the page does not scroll instead,
// which would end the touch early.
function recordDragInWebView(deviceId: string, webViewId: string): void {
	webViewEval(deviceId, webViewId, `(() => {
		const seen = window.__drag = {touches: 0, moves: 0, ended: false, startX: 0, startY: 0, endX: 0, endY: 0};
		document.addEventListener('touchstart', e => { seen.touches++; seen.startX = e.touches[0].clientX; seen.startY = e.touches[0].clientY; });
		document.addEventListener('touchmove', e => { seen.moves++; e.preventDefault(); }, {passive: false});
		document.addEventListener('touchend', e => { seen.ended = true; seen.endX = e.changedTouches[0].clientX; seen.endY = e.changedTouches[0].clientY; });
		return true;
	})()`);
}

function dragSeenByWebView(deviceId: string, webViewId: string): DragSeenByPage {
	return JSON.parse(webViewEval(deviceId, webViewId, 'JSON.stringify(window.__drag)') as string);
}

function webViewQuery(deviceId: string, webViewId: string, selector: string): WebViewQueryResult[] {
	return mobilecliJson(['webview', 'query', webViewId, selector, '--device', deviceId]).data as WebViewQueryResult[];
}

function webViewGoto(deviceId: string, webViewId: string, url: string): void {
	mobilecliJson(['webview', 'goto', webViewId, url, '--device', deviceId]);
}

function webViewReload(deviceId: string, webViewId: string): void {
	mobilecliJson(['webview', 'reload', webViewId, '--device', deviceId]);
}

function webViewGoBack(deviceId: string, webViewId: string): void {
	mobilecliJson(['webview', 'back', webViewId, '--device', deviceId]);
}

function webViewGoForward(deviceId: string, webViewId: string): void {
	mobilecliJson(['webview', 'forward', webViewId, '--device', deviceId]);
}

function webViewWait(deviceId: string, webViewId: string, state: string): void {
	mobilecliJson(['webview', 'wait', webViewId, '--state', state, '--timeout', '15000', '--device', deviceId]);
}

// the device settles on its own schedule, so these read it until it agrees
// rather than sleeping for a guessed duration
async function expectForegroundAppToBecome(deviceId: string, packageName: string): Promise<void> {
	await eventually(() => getForegroundApp(deviceId).data.packageName,
		`${packageName} never came to the foreground`).toBe(packageName);
}

async function expectLauncherToBeInForeground(deviceId: string): Promise<void> {
	await eventually(() => getForegroundApp(deviceId).data.packageName,
		'launcher never came to the foreground').toMatch(LAUNCHER_PACKAGE_PATTERN);
}

async function expectTextOnScreen(deviceId: string, text: string): Promise<void> {
	await eventually(() => allTextsIn(dumpUI(deviceId)),
		`"${text}" never appeared on screen`).toContain(text);
}

// `name` deliberately comes second: the device shell used to cut the url at the
// first `&`, which left the app greeting its default guest
function playgroundLoginLinkFor(name: string): string {
	return `playground://login-successful?source=mobilecli&name=${name}`;
}

function playgroundGreetingFor(name: string): string {
	return `You have successfully logged in to the native app, ${name}!`;
}

function getAppContainerPath(deviceId: string, packageName: string): string {
	return mobilecliJson(['apps', 'path', packageName, '--device', deviceId]).data.path;
}

function fsList(deviceId: string, remotePath: string): any[] {
	const response = mobilecliJson(['fs', 'ls', '--device', deviceId, remotePath]);
	expectFsListingShape(response.data);
	return response.data;
}

function fsPush(deviceId: string, localPath: string, remotePath: string): void {
	mobilecli(['fs', 'push', '--device', deviceId, localPath, remotePath]);
}

function fsPull(deviceId: string, remotePath: string, localPath: string): void {
	mobilecli(['fs', 'pull', '--device', deviceId, remotePath, localPath]);
}

function fsMkdir(deviceId: string, remotePath: string, parents: boolean): void {
	mobilecli(['fs', 'mkdir', '--device', deviceId, ...(parents ? ['-p'] : []), remotePath]);
}

function fsRm(deviceId: string, remotePath: string, recursive: boolean): void {
	mobilecli(['fs', 'rm', '--device', deviceId, ...(recursive ? ['-r'] : []), remotePath]);
}

// records the screen with no time limit, lets it run for recordSeconds, then
// sends SIGINT (Ctrl-C). mobilecli is expected to catch the signal, finalize
// the mp4, and exit cleanly. resolves once the process has fully exited.
function recordThenInterruptWithCtrlC(deviceId: string, outputPath: string, recordSeconds: number): Promise<void> {
	return new Promise((resolve, reject) => {
		const child = spawn(mobilecliBinary, ['screenrecord', '--device', deviceId, '--output', outputPath], {
			stdio: ['pipe', 'pipe', 'pipe'],
			env: coverageEnv(),
		});

		child.on('error', reject);
		child.on('close', () => resolve());

		setTimeout(() => child.kill('SIGINT'), recordSeconds * 1000);
	});
}

// verifies the recording is a non-empty, well-formed mp4 that ffprobe can
// decode and report real video dimensions for (a corrupt file makes ffprobe
// exit non-zero, which throws and fails the test).
function assertVideoIsPlayable(videoPath: string): void {
	expect(fs.existsSync(videoPath)).toBe(true);
	expect(fs.statSync(videoPath).size).toBeGreaterThan(0);

	const {width, height} = probeVideoDimensions(videoPath);
	expect(width).toBeGreaterThan(0);
	expect(height).toBeGreaterThan(0);
}

function probeVideoDimensions(videoPath: string): Dimensions {
	const output = execFileSync('ffprobe', [
		'-v', 'error',
		'-select_streams', 'v:0',
		'-show_entries', 'stream=width,height',
		'-of', 'csv=s=x:p=0',
		videoPath,
	], {encoding: 'utf8'}).trim();

	const [width, height] = output.split('x').map(Number);
	return {width, height};
}

function fsCommandsFor(deviceId: string): FsCommands {
	return {
		push: (localPath, remotePath) => fsPush(deviceId, localPath, remotePath),
		pull: (remotePath, localPath) => fsPull(deviceId, remotePath, localPath),
		mkdir: (remotePath, parents) => fsMkdir(deviceId, remotePath, parents),
		rm: (remotePath, recursive) => fsRm(deviceId, remotePath, recursive),
		ls: remotePath => fsList(deviceId, remotePath),
	};
}

function writeTempFile(content: string): string {
	const tmpPath = path.join(os.tmpdir(), `mobilecli-push-${Date.now()}.txt`);
	fs.writeFileSync(tmpPath, content, 'utf8');
	return tmpPath;
}
