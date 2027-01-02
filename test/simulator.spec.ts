import {test, expect} from '@playwright/test';
import {execFileSync, spawn, type ChildProcess} from 'child_process';
import * as path from 'path';
import * as fs from 'fs';
import * as os from 'os';
import {
	AGENT_BUNDLE_ID,
	grantPrivacyPermission,
	isAgentInstalled,
	printAllLogsFromSimulator,
	privacyServicesDecidedFor,
	shutdownSimulator,
	simulatorAppPid,
	terminateSimulatorApp,
} from './simctl';
import {randomUUID} from "node:crypto";
import {createServer, type Server} from 'node:http';
import type {AddressInfo} from 'node:net';
import {coverageEnv} from './coverage';
import {describeFsEdgeCases, type FsCommands} from './fs-edge-cases';
import {eventually} from './poll';
import {
	expectAppShape,
	expectDeviceShape,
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
import type {AppsListResponse, InstalledApp, UIElement, UIDumpResponse, DeviceInfoResponse, ForegroundAppResponse} from './types';

type Dimensions = {
	width: number;
	height: number;
};

type EvalExample = {
	expression: string;
	result: string | null;
};

const TEST_SERVER_URL = 'http://localhost:12001';

// ships on every simulator image and is never a debug build
const IOS_SETTINGS_BUNDLE_ID = 'com.apple.Preferences';
const SAFARI_BUNDLE_ID = 'com.apple.mobilesafari';
const CONTACTS_BUNDLE_ID = 'com.apple.MobileAddressBook';
// what the year wheel of a date shows when the date has no year
const NO_YEAR = '----';

const H264_KEY_FRAME = 5;
const H264_SPS = 7;
const H264_PPS = 8;
const H264_ACCESS_UNIT_DELIMITER = 9;

// webkit hands each of these back as a value a json writer refuses. the expected
// result is what JSON.stringify makes of it, which is what the android agent answers.
const EVAL_RESULTS_JSON_CANNOT_REPRESENT: EvalExample[] = [
	{expression: '1/0', result: null},
	{expression: 'NaN', result: null},
	{expression: 'new Date(0)', result: '1970-01-01T00:00:00.000Z'},
	{expression: 'new Date(NaN)', result: null},
];

test.describe('iOS Simulator Tests', () => {
	[/*'16',*/ /*'17', '18',*/ '26'].forEach((iosVersion) => {
		test.describe(`iOS ${iosVersion}`, () => {
			let simulatorId: string;

			test.beforeAll(() => {
				simulatorId = findFirstSimulatorId();
				installDeviceKitAgent(simulatorId);
			});

			test.afterAll(() => {
				if (simulatorId) {
					printAllLogsFromSimulator(simulatorId);
				}
			});

			test('should take screenshot', async () => {
				const screenshotPath = `/tmp/screenshot-ios${iosVersion}-${Date.now()}.png`;

				takeScreenshot(simulatorId, screenshotPath);
				verifyScreenshotFileWasCreated(screenshotPath);
				verifyScreenshotFileHasValidContent(screenshotPath);

				// console.log(`Screenshot saved at: ${screenshotPath}`);
			});

			test('should open URL https://example.com', async () => {
				openUrl(simulatorId, 'https://example.com');
			});

			test.describe('screenrecord', () => {
				test('should record with --time-limit 5 and produce a playable mp4', () => {
					const videoPath = path.join(os.tmpdir(), `mobilecli-rec-timelimit-${Date.now()}.mp4`);
					recordScreenWithTimeLimit(simulatorId, videoPath, 5);

					verifyVideoIsPlayable(videoPath);
					verifyVideoMatchesScreenshotDimensions(videoPath, simulatorId);
					fs.unlinkSync(videoPath);
				});

				test('should record without time limit and finalize a playable mp4 on Ctrl-C', async () => {
					const videoPath = path.join(os.tmpdir(), `mobilecli-rec-ctrlc-${Date.now()}.mp4`);
					await recordScreenThenInterruptWithCtrlC(simulatorId, videoPath, 5);

					verifyVideoIsPlayable(videoPath);
					verifyVideoMatchesScreenshotDimensions(videoPath, simulatorId);
					fs.unlinkSync(videoPath);
				});
			});

			test('should stream h264 video of a still screen, and stop on Ctrl-C', async () => {
				const video = await captureAvcThenInterruptWithCtrlC(simulatorId, 4);
				const unitTypes = h264UnitTypes(video);

				// parameter sets first, then the key frame, complete without any later frame
				expect(unitTypes.slice(0, 2)).toEqual([H264_SPS, H264_PPS]);
				expect(unitTypes).toContain(H264_KEY_FRAME);
				expect(unitTypes[unitTypes.length - 1]).toBe(H264_ACCESS_UNIT_DELIMITER);
			});

			test.describe('h264 video of a moving screen', () => {
				let page: Server;
				let server: ChildProcess;

				test.beforeAll(async () => {
					page = await serveAnimations();
					server = await startMobilecliServer();
				});

				const showAnimation = async (name: 'scroll' | 'noise') => {
					openUrl(simulatorId, `http://localhost:${(page.address() as AddressInfo).port}/${name}`);
					await sleep(5000);
				};

				test.afterAll(() => {
					page?.closeAllConnections();
					page?.close();
					server?.kill('SIGTERM');
					terminateApp(simulatorId, SAFARI_BUNDLE_ID);
				});

				// the limits are wide because ci machines are busy; a broken frame
				// timer gave 8 fps where 30 were asked for
				for (const {args, min, max} of [
					{args: [], min: 40, max: 63},
					{args: ['--fps', '30'], min: 24, max: 32},
					{args: ['--fps', '2'], min: 1, max: 2.6},
				]) {
					test(`should keep to the frame rate with ${args.join(' ') || 'no --fps'}`, async () => {
						await showAnimation('scroll');
						const video = await captureAvcThenInterruptWithCtrlC(simulatorId, 7, args);
						const fps = framesPerSecond(h264Frames(video));

						expect(fps).toBeGreaterThan(min);
						expect(fps).toBeLessThan(max);
						// one every 2 seconds, for a reader that missed the first
						expect(h264UnitTypes(video).filter(type => type === H264_KEY_FRAME).length).toBeGreaterThanOrEqual(3);
					});
				}

				test('should follow the bitrate up as well as down', async () => {
					// does not compress, so it takes all the bits it is allowed
					await showAnimation('noise');
					const capture = captureAvcThenInterruptWithCtrlC(simulatorId, 16, ['--bitrate', '4000000']);
					await sleep(6000);
					await setBitrate(simulatorId, 1000000);
					await sleep(5000);
					await setBitrate(simulatorId, 4000000);
					const frames = h264Frames(await capture);

					const end = frames[frames.length - 1].seconds;
					const low = megabitsPerSecond(frames, end - 7, end - 5.5);
					const raised = megabitsPerSecond(frames, end - 2.5, end - 0.5);
					expect(low).toBeLessThan(2);
					expect(raised).toBeGreaterThan(2.5);
				});
			});

			test('should list all devices', async () => {
				const devices = listDevices(false);
				verifyDeviceListContainsSimulator(devices, simulatorId);
			});

			test('should get device info', async () => {
				const info = getDeviceInfo(simulatorId);
				verifyDeviceInfo(info, simulatorId);
			});

			test('should list installed apps', async () => {
				const apps = listApps(simulatorId);
				verifyAppsListContainsSafari(apps);
			});

			test('should launch Safari app and verify it is in foreground', async () => {
				launchApp(simulatorId, 'com.apple.mobilesafari');

				// Wait for Safari to fully launch
				await new Promise(resolve => setTimeout(resolve, 10000));

				const foregroundApp = getForegroundApp(simulatorId);
				verifySafariIsForeground(foregroundApp);
			});

			test('should terminate Safari app and verify SpringBoard is in foreground', async () => {
				// First launch Safari
				launchApp(simulatorId, 'com.apple.mobilesafari');
				await new Promise(resolve => setTimeout(resolve, 10000));

				// Now terminate it
				terminateApp(simulatorId, 'com.apple.mobilesafari');
				await new Promise(resolve => setTimeout(resolve, 3000));

				const foregroundApp = getForegroundApp(simulatorId);
				verifySpringBoardIsForeground(foregroundApp);
			});

			test('should handle launching app twice (idempotency)', async () => {
				launchApp(simulatorId, 'com.apple.mobilesafari');
				await new Promise(resolve => setTimeout(resolve, 10000));

				// Launch again - should not fail
				launchApp(simulatorId, 'com.apple.mobilesafari');
				await new Promise(resolve => setTimeout(resolve, 3000));

				const foregroundApp = getForegroundApp(simulatorId);
				verifySafariIsForeground(foregroundApp);
			});

			test('should handle launch-terminate-launch cycle', async () => {
				// Launch
				launchApp(simulatorId, 'com.apple.mobilesafari');
				await new Promise(resolve => setTimeout(resolve, 10000));

				// Terminate
				terminateApp(simulatorId, 'com.apple.mobilesafari');
				await new Promise(resolve => setTimeout(resolve, 3000));

				// Launch again
				launchApp(simulatorId, 'com.apple.mobilesafari');
				await new Promise(resolve => setTimeout(resolve, 10000));

				const foregroundApp = getForegroundApp(simulatorId);
				verifySafariIsForeground(foregroundApp);
			});

			test('should tap on General button in Settings and navigate to General settings', async () => {
				// Launch Settings app
				launchApp(simulatorId, 'com.apple.Preferences');
				await new Promise(resolve => setTimeout(resolve, 5000));

				// Dump UI to find General button
				const uiDump = dumpUI(simulatorId);
				const generalElement = findElementByName(uiDump, 'General');

				// Calculate center coordinates for tap
				const centerX = generalElement.rect.x + Math.floor(generalElement.rect.width / 2);
				const centerY = generalElement.rect.y + Math.floor(generalElement.rect.height / 2);

				// Tap on General button
				tap(simulatorId, centerX, centerY);
				await new Promise(resolve => setTimeout(resolve, 3000));

				// Verify we're in General settings by checking for About element
				const generalUiDump = dumpUI(simulatorId);
				verifyElementExists(generalUiDump, 'About');
			});

			test('should press HOME button and return to home screen from Safari', async () => {
				// Launch Safari
				launchApp(simulatorId, 'com.apple.mobilesafari');
				await new Promise(resolve => setTimeout(resolve, 10000));

				// Verify Safari is in foreground
				const foregroundApp = getForegroundApp(simulatorId);
				verifySafariIsForeground(foregroundApp);

				// Press HOME button
				pressButton(simulatorId, 'HOME');
				await new Promise(resolve => setTimeout(resolve, 3000));

				// Verify SpringBoard (home screen) is now in foreground
				const foregroundAfterHome = getForegroundApp(simulatorId);
				verifySpringBoardIsForeground(foregroundAfterHome);
			});

			test('should name the home screen SpringBoard, as a real device does', async () => {
				pressButton(simulatorId, 'HOME');
				await eventually(
					() => getForegroundApp(simulatorId).data.packageName,
					'the home screen never came to the front',
				).toBe('com.apple.springboard');

				// the agent reports springboard's name as a single space
				expect(getForegroundApp(simulatorId).data.appName).toBe('SpringBoard');
			});

			test('should keep the app in front when a command has to start the agent', async () => {
				launchApp(simulatorId, IOS_SETTINGS_BUNDLE_ID);
				await eventually(
					() => getForegroundApp(simulatorId).data.packageName,
					'settings never came to the front',
				).toBe(IOS_SETTINGS_BUNDLE_ID);
				const settingsPid = simulatorAppPid(simulatorId, IOS_SETTINGS_BUNDLE_ID);
				expect(settingsPid, 'settings is not running').toBeDefined();

				stopDaemon();
				terminateSimulatorApp(simulatorId, AGENT_BUNDLE_ID);

				expect(getForegroundApp(simulatorId).data.packageName).toBe(IOS_SETTINGS_BUNDLE_ID);
				expect(simulatorAppPid(simulatorId, IOS_SETTINGS_BUNDLE_ID), 'settings was restarted').toBe(settingsPid);
			});

			test('should set and read back clipboard text', async () => {
				const text = `mobilecli-${randomUUID()}`;
				setClipboard(simulatorId, text);
				expect(getClipboard(simulatorId)).toBe(text);
			});

			test('should clear the clipboard when set to an empty string', async () => {
				setClipboard(simulatorId, 'not empty');
				setClipboard(simulatorId, '');
				expect(getClipboard(simulatorId)).toBe('');
			});

			test('should reject clipboard set without a text argument', async () => {
				expect(() => mobilecli(['io', 'clipboard', 'set', '--device', simulatorId])).toThrow();
			});

			test('should reject a long press with a negative duration', async () => {
				// the agent used to be handed the negative duration and crash on it, which
				// surfaced here as a dropped connection instead of an explanation
				expect(longPressError(simulatorId, 200, 400, -100)).toContain('duration must not be negative');
			});

			test('should list only this simulator\'s crash reports, not the host\'s', async () => {
				// ~/Library/Logs/DiagnosticReports is shared with the host, so the
				// listing must include simulator reports (platform 7 + this UDID) and
				// exclude host-process crashes. Plant one of each and check.
				const reportsDir = path.join(os.homedir(), 'Library', 'Logs', 'DiagnosticReports');
				fs.mkdirSync(reportsDir, {recursive: true});
				// crash report filenames must be <process>-YYYY-MM-DD-HHMMSS.ips
				const d = new Date();
				const pad = (n: number) => String(n).padStart(2, '0');
				const stamp = `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}-${pad(d.getHours())}${pad(d.getMinutes())}${pad(d.getSeconds())}`;
				const rnd = Math.floor(Math.random() * 1e6);
				const simReport = path.join(reportsDir, `mobilecliSim${rnd}-${stamp}.ips`);
				const hostReport = path.join(reportsDir, `mobilecliHost${rnd}-${stamp}.ips`);
				fs.writeFileSync(simReport,
					`{"app_name":"mobilecli-sim-${stamp}","platform":7,"bug_type":"309"}\n` +
					`{"coalitionName":"com.apple.CoreSimulator.SimDevice.${simulatorId}"}`);
				fs.writeFileSync(hostReport,
					`{"app_name":"mobilecli-host-${stamp}","platform":1,"bug_type":"309"}\n{"coalitionName":"mobilecli-host"}`);

				try {
					const ids = mobilecli(['device', 'crashes', 'list', '--device', simulatorId])
						.data.map((c: any) => c.id);
					expect(ids).toContain(path.basename(simReport));
					expect(ids).not.toContain(path.basename(hostReport));
				} finally {
					fs.rmSync(simReport, {force: true});
					fs.rmSync(hostReport, {force: true});
				}
			});

			test('should double tap at coordinates', async () => {
				const response = mobilecli(['io', 'doubletap', '200,400', '--device', simulatorId]);

				expect(response.status).toBe('ok');
				expect(response.data.message).toContain('Double tapped');
			});

			test('should drag between two points', async () => {
				const response = mobilecli(['io', 'drag', '100,400,300,400', '--hold', '100', '--duration', '300', '--device', simulatorId]);

				expect(response.status).toBe('ok');
				expect(response.data.message).toContain('from (100,400) to (300,400)');
			});

			test('should reject a drag that does not name two points', async () => {
				expect(() => mobilecli(['io', 'drag', '100,400,300', '--device', simulatorId])).toThrow(/invalid drag format/);
			});

			test('should pinch at the screen center with the default distance', async () => {
				// the default distance used to overflow a narrow screen's left edge
				// ("would put the left finger at x=-29"); it now scales to the center
				mobilecli(['io', 'pinch', '--direction', 'out', '--device', simulatorId]);
				mobilecli(['io', 'pinch', '--direction', 'in', '--device', simulatorId]);
			});

			test.skip('should test device lifecycle: boot, reboot, shutdown', async () => {
				// shutdown simulator using simctl to get it offline
				shutdownSimulator(simulatorId);
				await new Promise(resolve => setTimeout(resolve, 3000));

				// list offline devices - verify simulator is there and offline
				const offlineDevices = listDevices(true);
				verifyDeviceIsOffline(offlineDevices, simulatorId);

				// boot the simulator using mobilecli
				bootDevice(simulatorId);
				await new Promise(resolve => setTimeout(resolve, 5000));

				// verify simulator is now online
				const devicesAfterBoot = listDevices(false);
				verifyDeviceIsOnline(devicesAfterBoot, simulatorId);

				// reboot the simulator
				rebootDevice(simulatorId);

				// immediately check - should be offline (or at least not in the online list during reboot)
				await new Promise(resolve => setTimeout(resolve, 2000));
				const devicesDuringReboot = listDevices(true);
				// during reboot, state might be "Booting" or "Shutdown"
				// we just verify it exists in the full list
				verifyDeviceExists(devicesDuringReboot, simulatorId);

				// wait a bit more for reboot to complete
				await new Promise(resolve => setTimeout(resolve, 15000));

				// verify simulator came back online
				const devicesAfterReboot = listDevices(false);
				verifyDeviceIsOnline(devicesAfterReboot, simulatorId);

				// shutdown the simulator
				shutdownDevice(simulatorId);
				await new Promise(resolve => setTimeout(resolve, 3000));

				// verify simulator is offline
				const devicesAfterShutdown = listDevices(true);
				verifyDeviceIsOffline(devicesAfterShutdown, simulatorId);

				// boot it again for cleanup and other tests
				bootDevice(simulatorId);
				await new Promise(resolve => setTimeout(resolve, 5000));
			});

			test('should dump UI source in raw format', async () => {
				const rawDump = dumpUIRaw(simulatorId);
				verifyRawViewtreeDump(rawDump);
			});

			test.describe.serial('install and uninstall playground', () => {
				// installs an app we own rather than anything on the simulator image, so
				// the uninstall half is safe. also leaves playground installed for the
				// app-container fs group below.
				let zipPath: string;

				test.beforeAll(async () => {
					zipPath = await downloadPlayground('ios');
				});

				test('should uninstall playground and no longer list it', async () => {
					uninstallPlaygroundIfPresent(simulatorId);
					expect(installedPackageNames(simulatorId)).not.toContain(PLAYGROUND_PACKAGE);
				});

				test('should install playground from a local zip', async () => {
					const result: unknown = mobilecli(['apps', 'install', zipPath, '--device', simulatorId]).data;
					expectInstallResultShape(result);
					expect(result.app.packageName).toBe(PLAYGROUND_PACKAGE);
					expect(result.app.version).toBe(PLAYGROUND_APP_VERSION);
					expect(result.app.versionCode).toBe(PLAYGROUND_APP_VERSION_CODE);
				});

				test('should list playground with every field it reports today', async () => {
					const app = findInstalledApp(simulatorId, PLAYGROUND_PACKAGE);
					expect(app, `${PLAYGROUND_PACKAGE} missing after install`).toBeDefined();
					expectInstalledAppShape(app);
					expect(app!.appName).toBe(PLAYGROUND_APP_NAME);
					expect(app!.version).toBe(PLAYGROUND_APP_VERSION);
					expect(app!.versionCode).toBe(PLAYGROUND_APP_VERSION_CODE);
				});
			});

			// safari cannot take the injected agent, so its tabs are driven through the
			// web inspector of the simulator instead. its own describe: `webview list`
			// reads the foreground app, and the playground group below needs its own.
			test.describe.serial('webview on safari', () => {
				let tabId: string;

				test.beforeAll(async () => {
					await eventually(() => foregroundAppAfterLaunching(simulatorId, SAFARI_BUNDLE_ID), 'safari never came to the front')
						.toBe(SAFARI_BUNDLE_ID);
					await eventually(() => visibleSafariTabs(simulatorId).length, 'safari shows no tab').toBe(1);
					tabId = visibleSafariTabs(simulatorId)[0].id;

					webViewGoto(simulatorId, tabId, WEBVIEW_SAMPLE_URL);
					webViewWait(simulatorId, tabId, 'load');
					await expectWebViewUrlToBecome(() => webViewUrl(simulatorId, tabId), WEBVIEW_SAMPLE_URL);
				});

				test('should list the tab safari is showing', () => {
					const tab = visibleSafariTabs(simulatorId)[0];
					expect(tab.id).toBe(tabId);
					expect(tab.url).toBe(WEBVIEW_SAMPLE_URL);
					expect(tab.title).toBe(WEBVIEW_SAMPLE_TITLE);
					expect(tab.bundleId).toBe(SAFARI_BUNDLE_ID);
				});

				test('should report the url and title of the tab', () => {
					expect(webViewUrl(simulatorId, tabId)).toBe(WEBVIEW_SAMPLE_URL);
					expect(webViewTitle(simulatorId, tabId)).toBe(WEBVIEW_SAMPLE_TITLE);
				});

				test('should evaluate javascript in the tab and await the promise it returns', () => {
					expect(webViewEval(simulatorId, tabId, '1 + 2')).toBe(3);
					expect(webViewEval(simulatorId, tabId, 'new Promise(resolve => setTimeout(() => resolve(document.title), 100))'))
						.toBe(WEBVIEW_SAMPLE_TITLE);
				});

				test('should report the error javascript throws in the tab', () => {
					const message = webViewCommandError(simulatorId, ['eval', tabId, '(() => { throw new Error("boom") })()']);
					expect(message).toContain('Error: boom');
				});

				test('should dump the html content and query the dom of the tab', () => {
					expect(webViewContent(simulatorId, tabId)).toContain(`<title>${WEBVIEW_SAMPLE_TITLE}</title>`);
					expect(webViewQuery(simulatorId, tabId, 'input').length).toBeGreaterThan(0);
				});

				test('should navigate the tab to another url, then back and forward', async () => {
					webViewGoto(simulatorId, tabId, WEBVIEW_DONE_URL);
					webViewWait(simulatorId, tabId, 'load');
					await expectWebViewUrlToBecome(() => webViewUrl(simulatorId, tabId), WEBVIEW_DONE_URL);

					webViewGoBack(simulatorId, tabId);
					await expectWebViewUrlToBecome(() => webViewUrl(simulatorId, tabId), WEBVIEW_SAMPLE_URL);

					webViewGoForward(simulatorId, tabId);
					await expectWebViewUrlToBecome(() => webViewUrl(simulatorId, tabId), WEBVIEW_DONE_URL);
				});

				test('should reload the tab and stay on the same url', async () => {
					const urlBeforeReload = webViewUrl(simulatorId, tabId);
					webViewReload(simulatorId, tabId);
					webViewWait(simulatorId, tabId, 'load');
					await expectWebViewUrlToBecome(() => webViewUrl(simulatorId, tabId), urlBeforeReload);
				});

				test('should report an error for a tab safari does not have', () => {
					const message = webViewCommandError(simulatorId, ['url', WEBVIEW_MISSING_ID]);
					expect(message).toContain('webview not found');
					expect(message).toContain(WEBVIEW_MISSING_ID);
				});
			});

			test.describe.serial('webview', () => {
				// the playground webview screen is the one embedded webview we control on
				// both platforms. a real handset would be left on an arbitrary screen.
				let webViewId: string;

				test.beforeAll(async () => {
					await openPlaygroundWebViewScreen(simulatorId);
					await expectWebViewToAppear(simulatorId);
					webViewId = firstWebView(simulatorId).id;

					// the app restores whatever url the webview last showed, so start every
					// run from the sample page instead of inheriting the previous run's state
					webViewGoto(simulatorId, webViewId, WEBVIEW_SAMPLE_URL);
					webViewWait(simulatorId, webViewId, 'load');

					// the webview is listed as soon as it exists, before its page has a title,
					// so settle it here rather than leaving every test to race the load
					await expectWebViewUrlToBecome(() => webViewUrl(simulatorId, webViewId), WEBVIEW_SAMPLE_URL);
					await eventually(() => webViewTitle(simulatorId, webViewId), 'sample page never finished loading')
						.toBe(WEBVIEW_SAMPLE_TITLE);
				});

				test('should list the playground webview', () => {
					const webView = firstWebView(simulatorId);
					expect(webView.url).toBe(WEBVIEW_SAMPLE_URL);
					expect(webView.title).toBe(WEBVIEW_SAMPLE_TITLE);
					// ios reports no owning bundle for an inspected webview
					expect(webView.bundleId).toBe('');
					expect(webView.isVisible).toBe(true);
				});

				test('should report the url and title of the webview', () => {
					expect(webViewUrl(simulatorId, webViewId)).toBe(WEBVIEW_SAMPLE_URL);
					expect(webViewTitle(simulatorId, webViewId)).toBe(WEBVIEW_SAMPLE_TITLE);
				});

				test('should evaluate javascript inside the webview', () => {
					expect(webViewEval(simulatorId, webViewId, 'document.title')).toBe(WEBVIEW_SAMPLE_TITLE);
				});

				test('should dump the html content of the webview', () => {
					const html = webViewContent(simulatorId, webViewId);
					expect(html).toContain('<form id="loginForm"');
					expect(html).toContain(WEBVIEW_SAMPLE_TITLE);
				});

				test('should query dom elements by css selector', () => {
					const inputs = webViewQuery(simulatorId, webViewId, 'input#name');
					expect(inputs.length).toBe(1);
					expect(inputs[0].tag).toBe('input');
					expect(inputs[0].id).toBe('name');
				});

				test('should wait for the webview to finish loading', () => {
					webViewWait(simulatorId, webViewId, 'domcontentloaded');
					webViewWait(simulatorId, webViewId, 'load');
				});

				test('should navigate the webview to another url', async () => {
					webViewGoto(simulatorId, webViewId, WEBVIEW_DONE_URL);
					webViewWait(simulatorId, webViewId, 'load');

					await expectWebViewUrlToBecome(() => webViewUrl(simulatorId, webViewId), WEBVIEW_DONE_URL);
					expect(webViewQuery(simulatorId, webViewId, 'h1')[0].text).toBe(WEBVIEW_DONE_GREETING);
				});

				test('should go back to the page it navigated away from', async () => {
					webViewGoBack(simulatorId, webViewId);
					await sleep(2000);

					await expectWebViewUrlToBecome(() => webViewUrl(simulatorId, webViewId), WEBVIEW_SAMPLE_URL);
				});

				test('should go forward again', async () => {
					webViewGoForward(simulatorId, webViewId);
					await sleep(2000);

					await expectWebViewUrlToBecome(() => webViewUrl(simulatorId, webViewId), WEBVIEW_DONE_URL);
				});

				test('should report an error for every command given an unknown webview id', () => {
					for (const [subcommand, ...args] of WEBVIEW_COMMANDS_TAKING_AN_ID) {
						const message = webViewCommandError(simulatorId, [subcommand, WEBVIEW_MISSING_ID, ...args]);
						expect(message, `${subcommand} accepted an unknown webview id`).toContain(WEBVIEW_MISSING_ID);
					}
				});

				test('should turn animations off and on without restarting the app', () => {
					const pidBefore = simulatorAppPid(simulatorId, PLAYGROUND_PACKAGE);
					expect(pidBefore, 'playground is not running').toBeDefined();

					setAnimations(simulatorId, 'off');
					setAnimations(simulatorId, 'on');

					expect(simulatorAppPid(simulatorId, PLAYGROUND_PACKAGE), 'playground was restarted').toBe(pidBefore);
				});

				test('should report an error when the device does not exist', () => {
					const message = webViewCommandError('no-such-device', ['list']);
					expect(message).toContain('error finding device');
				});

				test('should reload the webview and stay on the same url', async () => {
					webViewReload(simulatorId, webViewId);
					webViewWait(simulatorId, webViewId, 'load');

					await expectWebViewUrlToBecome(() => webViewUrl(simulatorId, webViewId), WEBVIEW_DONE_URL);
				});

				test('should wait for the new page after a reload, and after going to the same url', () => {
					for (const navigate of [
						() => webViewReload(simulatorId, webViewId),
						() => webViewGoto(simulatorId, webViewId, webViewUrl(simulatorId, webViewId)),
					]) {
						webViewEval(simulatorId, webViewId, '(() => { window.__isPageBefore = true; return true; })()');

						navigate();
						webViewWait(simulatorId, webViewId, 'load');

						// asked once, right away: a wait that ends on the page before the navigation
						// is the bug this test is for
						expect(webViewEval(simulatorId, webViewId, 'String(window.__isPageBefore)')).toBe('undefined');
					}
				});

				test('should wait for the new page after going to the same url again, when it has a #fragment', async () => {
					// answers only while this test awaits something: mobilecli() blocks the process they share
					const server = createServer((_, response) => response.setHeader('Content-Type', 'text/html').end('<title>Fragment</title>'));
					await new Promise<void>(resolve => server.listen(0, '127.0.0.1', resolve));
					const pageUrl = `http://localhost:${(server.address() as AddressInfo).port}/`;

					try {
						webViewGoto(simulatorId, webViewId, `${pageUrl}#a`);
						await eventually(() => webViewUrl(simulatorId, webViewId), `webview never navigated to ${pageUrl}#a`, 30000)
							.toBe(`${pageUrl}#a`);
						webViewWait(simulatorId, webViewId, 'load');
						webViewEval(simulatorId, webViewId, '(() => { window.__isPageBefore = true; return true; })()');

						// 500 ms is shorter than the second that wait gives a page it takes for an old one
						webViewGoto(simulatorId, webViewId, `${pageUrl}#b|c`);
						mobilecli(['webview', 'wait', webViewId, '--timeout', '500', '--device', simulatorId]);
						await expectWebViewUrlToBecome(() => webViewUrl(simulatorId, webViewId), `${pageUrl}#b%7Cc`);
						expect(webViewEval(simulatorId, webViewId, 'String(window.__isPageBefore)')).toBe('true');

						webViewGoto(simulatorId, webViewId, `${pageUrl}#b|c`);
						expect(webViewCommandError(simulatorId, ['wait', webViewId, '--timeout', '2000'])).toContain('timed out');
						await eventually(() => webViewEval(simulatorId, webViewId, 'String(window.__isPageBefore)'), 'the page was never reloaded', 30000)
							.toBe('undefined');
					} finally {
						server.closeAllConnections();
						server.close();
					}

					webViewGoto(simulatorId, webViewId, WEBVIEW_DONE_URL);
					webViewWait(simulatorId, webViewId, 'load');
				});

				test('should wait for a new page after a goto that stays on the page only while a load is pending', async () => {
					let status = 200;
					// answers only while this test awaits something: mobilecli() blocks the process they share
					const server = createServer((_, response) => response.writeHead(status, {'Content-Type': 'text/html'}).end());
					await new Promise<void>(resolve => server.listen(0, '127.0.0.1', resolve));
					const pageUrl = `http://localhost:${(server.address() as AddressInfo).port}/`;

					try {
						webViewGoto(simulatorId, webViewId, `${pageUrl}#a`);
						await eventually(() => webViewUrl(simulatorId, webViewId), `webview never navigated to ${pageUrl}#a`, 30000)
							.toBe(`${pageUrl}#a`);
						webViewWait(simulatorId, webViewId, 'load');
						webViewEval(simulatorId, webViewId, '(() => { window.__isPageBefore = true; return true; })()');

						status = 204;
						webViewGoto(simulatorId, webViewId, `${pageUrl}#a`);
						webViewGoto(simulatorId, webViewId, `${pageUrl}#b`);
						expect(webViewCommandError(simulatorId, ['wait', webViewId, '--timeout', '500'])).toContain('timed out');

						// no wait of 500 ms gets past an old page, so only the jump can end this
						let jumps = 0;
						await eventually(() => {
							webViewGoto(simulatorId, webViewId, `${pageUrl}#c${++jumps}`);
							return mobilecli(['webview', 'wait', webViewId, '--timeout', '500', '--device', simulatorId]).status;
						}, 'the wait after a jump still took the page for an old one', 30000).toBe('ok');

						// webkit calls a webview loading after a script, so every script comes after a load that is over
						let tries = 0;
						await eventually(() => {
							if (++tries % 2 === 1) {
								webViewGoto(simulatorId, webViewId, `${pageUrl}#c${jumps}`);
								return 'no script yet';
							}
							webViewGoto(simulatorId, webViewId, 'javascript:void(0)');
							return mobilecli(['webview', 'wait', webViewId, '--timeout', '500', '--device', simulatorId]).status;
						}, 'the wait after a script still took the page for an old one', 30000).toBe('ok');
						expect(webViewEval(simulatorId, webViewId, 'String(window.__isPageBefore)')).toBe('true');
					} finally {
						server.closeAllConnections();
						server.close();
					}

					webViewGoto(simulatorId, webViewId, WEBVIEW_DONE_URL);
					webViewWait(simulatorId, webViewId, 'load');
				});

				// last in the group: the agent runs inside the app, so a crash here would
				// take the webview down with it and fail every test placed after this one
				test('should evaluate values json cannot represent without crashing the app', () => {
					// each value travels inside an array: a bare null result is left out of
					// the envelope altogether, and mobilecli() rejects an ok envelope without data
					for (const {expression, result} of EVAL_RESULTS_JSON_CANNOT_REPRESENT) {
						expect(webViewEval(simulatorId, webViewId, `[${expression}]`), `webview eval ${expression}`).toEqual([result]);
					}
				});
			});

			// its own describe, not a test inside the playground group above: `webview list`
			// reads the foreground app, so this launches a different app and would break the
			// shared state the playground tests set up once in their beforeAll
			test.describe('webview on an app that cannot be inspected', () => {
				test.beforeAll(async () => {
					launchApp(simulatorId, IOS_SETTINGS_BUNDLE_ID);
					await eventually(() => getForegroundApp(simulatorId).data.packageName,
						'settings never came to the foreground').toBe(IOS_SETTINGS_BUNDLE_ID);
				});

				test.afterAll(() => {
					terminateApp(simulatorId, IOS_SETTINGS_BUNDLE_ID);
				});

				test('should fail to list webviews in an app that is not debuggable', () => {
					const message = webViewCommandError(simulatorId, ['list']);
					expect(message).toContain('webview list failed');
					expect(message).toContain(IOS_SETTINGS_BUNDLE_ID);
				});
			});

			test.describe('fs operations on app container (com.mobilenext.playground)', () => {
				const packageName = PLAYGROUND_PACKAGE;
				let containerPath: string;
				let remoteDir: string;
				let remoteFile: string;

				test.beforeAll(() => {
					containerPath = getAppContainerPath(simulatorId, packageName);
					remoteDir = `${containerPath}/Documents/mobilecli-test-` + (+new Date());
					remoteFile = `${remoteDir}/data.txt`;
				});

				test('should return a valid container path for com.mobilenext.playground', async () => {
					expect(typeof containerPath).toBe('string');
					expect(containerPath).toMatch(/^\/Users\//);
				});

				test('should list the app container root', async () => {
					const entries = fsList(simulatorId, containerPath);
					expect(Array.isArray(entries)).toBe(true);
					const known = entries.filter(e => e.name === "Documents" || e.name === "Library");
					expect(known.length).toBe(2);
				});

				test('should create a directory inside the app container', async () => {
					fsMkdir(simulatorId, remoteDir, true);
				});

				test('should push a file into the app container', async () => {
					const localFile = writeTempFile('app container test');
					fsPush(simulatorId, localFile, remoteFile);
					fs.unlinkSync(localFile);
				});

				test('should list the file inside the app container', async () => {
					const entries = fsList(simulatorId, remoteDir);
					const names = entries.map((e: any) => e.name);
					expect(names).toContain('data.txt');
				});

				test('should pull the file from the app container and verify contents match', async () => {
					const localDest = path.join(os.tmpdir(), `mobilecli-pull-app-${Date.now()}.txt`);
					fsPull(simulatorId, remoteFile, localDest);
					const contents = fs.readFileSync(localDest, 'utf8');
					expect(contents.trim()).toBe('app container test');
					fs.unlinkSync(localDest);
				});

				test('should remove the test directory from the app container', async () => {
					fsRm(simulatorId, remoteDir, true);
					const entries = fsList(simulatorId, `${containerPath}/Documents`);
					const names = entries.map((e: any) => e.name);
					expect(names).not.toContain('mobilecli-test');
				});

				test('should prevent escaping the app container sandbox', async () => {
					const localDest = path.join(os.tmpdir(), `mobilecli-pull-app-${Date.now()}.txt`);
					for (let depth=1; depth<32; depth++) {
						try {
							const remoteFile = remoteDir + "/..".repeat(depth) + "/etc/hosts";
							fsPull(simulatorId, remoteFile, localDest);
						} catch {
							// ignored, expected fsPull tof ail
						}

						expect(fs.existsSync(localDest)).toBe(false);
					}
				});

				// A simulator's filesystem is the Mac's filesystem, so a symlink planted
				// inside the container (as any app under test could do) points at a real
				// host path. The sandbox check must resolve symlinks, not just compare the
				// textual path, or fs becomes an arbitrary host read/write primitive.
				test('should prevent escaping the sandbox through a symlink', async () => {
					const linkDir = `${containerPath}/Documents/mobilecli-symlink-${Date.now()}`;
					const etcLink = `${linkDir}/etc`;   // -> /etc (read escape)
					const tmpLink = `${linkDir}/tmp`;   // -> /tmp (write escape)
					fs.mkdirSync(linkDir, {recursive: true});
					fs.symlinkSync('/etc', etcLink);
					fs.symlinkSync(os.tmpdir(), tmpLink);

					const localDest = path.join(os.tmpdir(), `mobilecli-symlink-pull-${Date.now()}.txt`);
					const escapedWrite = path.join(os.tmpdir(), `mobilecli-symlink-write-${Date.now()}.txt`);
					const localSrc = writeTempFile('should never land outside the sandbox');

					try {
						// read escape: pull a host file through a symlinked leaf and parent
						for (const remote of [etcLink, `${etcLink}/hosts`]) {
							expect(() => fsPull(simulatorId, remote, localDest)).toThrow();
							expect(fs.existsSync(localDest)).toBe(false);
						}

						// read escape via ls through the symlink
						expect(() => fsList(simulatorId, etcLink)).toThrow();

						// write escape: push to a host path through a symlinked parent
						expect(() => fsPush(simulatorId, localSrc, `${tmpLink}/${path.basename(escapedWrite)}`)).toThrow();
						expect(fs.existsSync(escapedWrite)).toBe(false);

						// a legitimate file that lives inside the container still works
						const insideFile = `${linkDir}/inside.txt`;
						fsPush(simulatorId, localSrc, insideFile);
						const names = fsList(simulatorId, linkDir).map((e: any) => e.name);
						expect(names).toContain('inside.txt');
					} finally {
						fs.rmSync(linkDir, {recursive: true, force: true});
						fs.rmSync(localSrc, {force: true});
						fs.rmSync(localDest, {force: true});
						fs.rmSync(escapedWrite, {force: true});
					}
				});
			});

			describeFsEdgeCases({
				commands: () => fsCommandsFor(simulatorId),
				writableDir: () => `${getAppContainerPath(simulatorId, PLAYGROUND_PACKAGE)}/Documents`,
			});

			test.describe.serial('keys in the search field of Contacts', () => {
				const ALPHABET = 'abcdefghijklmnopqrstuvwxyz';

				test.beforeAll(async () => {
					terminateAppIfRunning(simulatorId, CONTACTS_BUNDLE_ID);
					launchApp(simulatorId, CONTACTS_BUNDLE_ID);
					await eventually(() => findElementsByType(dumpUI(simulatorId), 'SearchField').length, 'contacts never showed its search field').toBe(1);
					tapElement(simulatorId, findElementsByType(dumpUI(simulatorId), 'SearchField')[0]);
					await eventually(() => isKeyboardVisible(simulatorId), 'the keyboard never came up').toBe(true);
				});

				test.afterAll(() => {
					terminateAppIfRunning(simulatorId, CONTACTS_BUNDLE_ID);
				});

				test('should delete the character after the cursor with forwarddelete', () => {
					fill(simulatorId, 'abcd');
					pressKeys(simulatorId, ['left', 'left']);

					pressKeys(simulatorId, ['forwarddelete']);
					expect(searchFieldText(simulatorId)).toBe('abd');

					pressKeys(simulatorId, ['forwarddelete']);
					expect(searchFieldText(simulatorId)).toBe('ab');
				});

				test('should delete the character before the cursor with backspace', () => {
					fill(simulatorId, 'abcd');
					pressKeys(simulatorId, ['left', 'left', 'backspace']);
					expect(searchFieldText(simulatorId)).toBe('acd');
				});

				test('should press a run of characters, space and backspace in order', () => {
					fill(simulatorId, '');
					pressKeys(simulatorId, ['h', 'e', 'space', 'y', 'x', 'backspace', 'o']);
					expect(searchFieldText(simulatorId)).toBe('he yo');
				});

				// one key took about 0.3 s when every key was an event of its own, so 16
				// took more than 5 s; in one event they take under a second
				test('should press 16 backspaces in one event', () => {
					fill(simulatorId, ALPHABET);

					const start = Date.now();
					pressKeys(simulatorId, new Array(16).fill('backspace'));
					const elapsedMs = Date.now() - start;

					expect(searchFieldText(simulatorId)).toBe(ALPHABET.slice(0, 10));
					expect(elapsedMs).toBeLessThan(3000);
				});

				test('should keep the order of the keys around arrows, a shortcut and forwarddelete', () => {
					fill(simulatorId, 'abcd');
					pressKeys(simulatorId, ['x', 'left', 'left', 'y', 'cmd+a', 'z']);
					expect(searchFieldText(simulatorId)).toBe('z');

					fill(simulatorId, 'abcd');
					pressKeys(simulatorId, ['x', 'forwarddelete', 'left', 'forwarddelete', 'y']);
					expect(searchFieldText(simulatorId)).toBe('abcdy');
				});

				test('should empty the field with clear', () => {
					fill(simulatorId, 'abcd');
					pressKeys(simulatorId, ['clear']);
					expect(searchFieldText(simulatorId)).toBe('');
				});
			});

			test.describe.serial('picker wheels of a birthday in Contacts', () => {
				// which of the three wheels of the date is the year: it reads the same in
				// every language, unlike the day and the month
				let yearWheelIndex: number;
				const yearWheel = () => findElementsByType(dumpUI(simulatorId), 'PickerWheel')[yearWheelIndex];

				test.beforeAll(async () => {
					terminateAppIfRunning(simulatorId, CONTACTS_BUNDLE_ID);
					launchApp(simulatorId, CONTACTS_BUNDLE_ID);
					await eventually(() => findElementsByName(dumpUI(simulatorId), 'Add').length, 'contacts never showed its add button').toBeGreaterThan(0);
					tapElement(simulatorId, findElementsByName(dumpUI(simulatorId), 'Add')[0]);
					await eventually(() => findElementsByName(dumpUI(simulatorId), 'add birthday').length, 'the new contact form never opened').toBeGreaterThan(0);

					await swipeUpUntilOnScreen(simulatorId, 'add birthday');
					tapElement(simulatorId, cellOnScreen(simulatorId, 'add birthday')!);
					await eventually(() => findElementsByType(dumpUI(simulatorId), 'PickerWheel').length, 'the birthday wheels never opened').toBe(3);

					// a new birthday has no year yet
					yearWheelIndex = findElementsByType(dumpUI(simulatorId), 'PickerWheel').findIndex(wheel => wheel.value === NO_YEAR);
					expect(yearWheelIndex, 'no wheel of the birthday shows a year').toBeGreaterThanOrEqual(0);
				});

				// the form is never saved, so ending the app leaves no contact behind
				test.afterAll(() => {
					terminateAppIfRunning(simulatorId, CONTACTS_BUNDLE_ID);
				});

				test('should turn the year wheel to a value, up and down', () => {
					for (const year of ['1990', '2005', '1950']) {
						setPickerWheel(simulatorId, yearWheel(), year);
						expect(yearWheel().value).toBe(year);
					}
				});

				// the wheel is turned to look for the value, and stays where the search ended
				test('should fail for a value the wheel does not have, and still turn after that', () => {
					expect(pickerSetError(simulatorId, center(yearWheel()), 'not a year')).toContain("The picker wheel has no value 'not a year'");

					// a year close by: the search ends far from the years above, and the
					// wheel turns one row at a time
					const nearbyYear = String(Number(yearWheel().value) + 2);
					setPickerWheel(simulatorId, yearWheel(), nearbyYear);
					expect(yearWheel().value).toBe(nearbyYear);
				});

				test('should fail where the screen has no picker wheel', () => {
					expect(pickerSetError(simulatorId, '10,100', '1990')).toContain('No picker wheel at (10,100), 3 picker wheel(s) on the screen');
				});
			});

			test.describe('apps clear (com.mobilenext.playground)', () => {
				test('should reset privacy permissions so the app asks again', async () => {
					grantPrivacyPermission(simulatorId, 'camera', PLAYGROUND_PACKAGE);
					grantPrivacyPermission(simulatorId, 'microphone', PLAYGROUND_PACKAGE);
					expect(privacyServicesDecidedFor(simulatorId, PLAYGROUND_PACKAGE)).toEqual(
						expect.arrayContaining(['kTCCServiceCamera', 'kTCCServiceMicrophone']));

					mobilecli(['apps', 'clear', PLAYGROUND_PACKAGE, '--device', simulatorId]);

					expect(privacyServicesDecidedFor(simulatorId, PLAYGROUND_PACKAGE)).toEqual([]);
				});
			});
		});
	});
});

function mobilecli(args: string[]): any {
	const mobilecliBinary = path.join(__dirname, '..', 'mobilecli');

	const result = execFileSync(mobilecliBinary, [...args, '--verbose'], {
		encoding: 'utf8',
		timeout: 180000,
		stdio: ['pipe', 'pipe', 'pipe'],
		env: coverageEnv(),
	});

	// every command routed through here answers with a json envelope; asserting it
	// centrally means a change to the output format fails these tests instead of
	// slipping past whichever test only reads its own payload field
	const parsed = JSON.parse(result);
	expectOkEnvelope(parsed);
	return parsed;
}

// answers without data, so it cannot go through mobilecli()
function stopDaemon(): void {
	execFileSync(path.join(__dirname, '..', 'mobilecli'), ['daemon', 'stop'], {env: coverageEnv()});
}

// asks mobilecli rather than simctl so the tests exercise the same discovery path
// users do. `devices` omits offline entries unless --include-offline is passed, so
// this is the first *booted* simulator; nothing booted fails the tests, because a
// run that skipped them all would look like one that passed. --type simulator keeps a plugged-in iphone out of it.
function findFirstSimulatorId(): string {
	const response = mobilecli(['devices', '--platform', 'ios', '--type', 'simulator']);
	const simulator = response.data.devices[0];
	if (!simulator) {
		throw new Error('No booted iOS simulator found. See test/README.md for setup instructions.');
	}
	return simulator.id;
}

function installDeviceKitAgent(simulatorId: string): void {
	if (!isAgentInstalled(simulatorId)) {
		mobilecli(['agent', 'install', '--device', simulatorId]);
	}
}

// fails unless the capture is still running when Ctrl-C comes, and then ends cleanly
function captureAvcThenInterruptWithCtrlC(simulatorId: string, seconds: number, args: string[] = []): Promise<Buffer> {
	const mobilecliBinary = path.join(__dirname, '..', 'mobilecli');
	return new Promise((resolve, reject) => {
		const child = spawn(mobilecliBinary, ['screencapture', '--device', simulatorId, '--format', 'avc', '--scale', '0.5', ...args], {
			stdio: ['ignore', 'pipe', 'pipe'],
			env: coverageEnv(),
		});
		const chunks: Buffer[] = [];
		const errors: Buffer[] = [];
		const failure = (why: string) => new Error(`${why}; stderr: ${Buffer.concat(errors).toString().trim()}`);
		let interrupted = false;
		child.stdout.on('data', chunk => chunks.push(chunk));
		child.stderr.on('data', chunk => errors.push(chunk));
		child.on('error', reject);
		child.on('close', (code, signal) => {
			if (!interrupted) {
				reject(failure(`capture ended by itself before Ctrl-C (code ${code}, signal ${signal})`));
			} else if (code !== 0) {
				reject(failure(`capture exited with code ${code} after Ctrl-C`));
			} else {
				resolve(Buffer.concat(chunks));
			}
		});
		setTimeout(() => {
			interrupted = true;
			child.kill('SIGINT');
			setTimeout(() => child.kill('SIGKILL'), 5000);
		}, seconds * 1000);
	});
}

// the type of every unit in an Annex B stream, in order
function h264UnitTypes(video: Buffer): number[] {
	const startCode = Buffer.from([0, 0, 0, 1]);
	const types: number[] = [];
	for (let at = video.indexOf(startCode); at >= 0; at = video.indexOf(startCode, at + 4)) {
		types.push(video[at + 4] & 0x1f);
	}
	return types;
}

type H264Frame = {
	seconds: number;
	bytes: number;
};

// every frame starts with a MOBILENXTIMECODE unit holding its time in microseconds
function h264Frames(video: Buffer): H264Frame[] {
	const marker = Buffer.from('MOBILENXTIMECODE');
	const starts: number[] = [];
	for (let at = video.indexOf(marker); at >= 0; at = video.indexOf(marker, at + marker.length)) {
		starts.push(at);
	}
	return starts.map((start, i) => {
		// undo the emulation prevention: 00 00 03 stands for 00 00
		const time: number[] = [];
		for (let at = start + marker.length, zeros = 0; time.length < 8; at++) {
			if (zeros >= 2 && video[at] === 3) {
				zeros = 0;
				continue;
			}
			zeros = video[at] === 0 ? zeros + 1 : 0;
			time.push(video[at]);
		}
		const end = starts[i + 1] ?? video.length;
		return {seconds: Number(Buffer.from(time).readBigUInt64BE()) / 1e6, bytes: end - start};
	});
}

function framesPerSecond(frames: H264Frame[]): number {
	return (frames.length - 1) / (frames[frames.length - 1].seconds - frames[0].seconds);
}

function megabitsPerSecond(frames: H264Frame[], from: number, to: number): number {
	const bytes = frames.filter(f => f.seconds >= from && f.seconds < to).reduce((sum, f) => sum + f.bytes, 0);
	return bytes * 8 / 1e6 / (to - from);
}

// changes to a running capture go through the server only, there is no command for them
async function startMobilecliServer(): Promise<ChildProcess> {
	const mobilecliBinary = path.join(__dirname, '..', 'mobilecli');
	const server = spawn(mobilecliBinary, ['server', 'start', '--listen', new URL(TEST_SERVER_URL).host], {
		stdio: 'ignore',
		env: coverageEnv(),
	});
	for (let attempt = 0; attempt < 50; attempt++) {
		if (await fetch(TEST_SERVER_URL).then(() => true, () => false)) {
			return server;
		}
		await sleep(200);
	}
	server.kill('SIGTERM');
	throw new Error(`mobilecli server did not start on ${TEST_SERVER_URL}`);
}

async function setBitrate(simulatorId: string, bitrate: number): Promise<void> {
	const response = await fetch(`${TEST_SERVER_URL}/rpc`, {
		method: 'POST',
		headers: {'Content-Type': 'application/json'},
		body: JSON.stringify({
			jsonrpc: '2.0',
			id: 1,
			method: 'device.screencapture.setConfiguration',
			params: {deviceId: simulatorId, bitrate},
		}),
	});
	expect(await response.json()).toMatchObject({result: {bitrate}});
}

// pages that never stand still: /scroll moves a pattern, /noise is new noise every frame
function serveAnimations(): Promise<Server> {
	const html = `<!doctype html><meta name="viewport" content="width=device-width">
<body style="margin:0;overflow:hidden"><canvas width="200" height="400" style="width:100vw;height:100vh;image-rendering:pixelated"></canvas>
<script>
const context = document.querySelector('canvas').getContext('2d');
const image = context.createImageData(200, 400);
const pixels = new Uint32Array(image.data.buffer);
const frames = {
	'/scroll': (i, frame) => ((i / 200 | 0) + frame) % 40 < 20 ? 0xffffffff : 0xff804020,
	'/noise': () => 0xff000000 | Math.random() * 0xffffff,
};
const color = frames[location.pathname];
(function draw(frame) {
	for (let i = 0; i < pixels.length; i++) pixels[i] = color(i, frame);
	context.putImageData(image, 0, 0);
	requestAnimationFrame(() => draw(frame + 1));
})(0);
</script>`;
	const server = createServer((_, response) => response.setHeader('Content-Type', 'text/html').end(html));
	return new Promise(resolve => server.listen(0, '127.0.0.1', () => resolve(server)));
}

function takeScreenshot(simulatorId: string, screenshotPath: string): void {
	mobilecli(['screenshot', '--device', simulatorId, '--format', 'png', '--output', screenshotPath]);
}

function verifyScreenshotFileWasCreated(screenshotPath: string): void {
	const fileExists = fs.existsSync(screenshotPath);
	expect(fileExists).toBe(true);
	// console.log(`✓ Screenshot file was created: ${screenshotPath}`);
}

function verifyScreenshotFileHasValidContent(screenshotPath: string): void {
	const stats = fs.statSync(screenshotPath);
	const fileSizeInBytes = stats.size;

	expect(fileSizeInBytes).toBeGreaterThan(100 * 1024);
}

function openUrl(simulatorId: string, url: string): void {
	mobilecli(['url', url, '--device', simulatorId]);
}

function listDevices(includeOffline: boolean): any {
	const args = ['devices'];
	if (includeOffline) {
		args.push('--include-offline');
	}

	return mobilecli(args);
}

function verifyDeviceListContainsSimulator(response: any, simulatorId: string): void {
	response.data.devices.forEach(expectDeviceShape);
	expect(response.data.devices.map((d: any) => d.id)).toContain(simulatorId);
}

function getDeviceInfo(simulatorId: string): DeviceInfoResponse {
	return mobilecli(['device', 'info', '--device', simulatorId]);
}

function verifyDeviceInfo(info: DeviceInfoResponse, simulatorId: string): void {
	expectDeviceShape(info.data.device);
	expect(info.data.device.id).toBe(simulatorId);
	expect(info.data.device.platform).toBe('ios');
	expect(info.data.device.type).toBe('simulator');
	expect(info.data.device.state).toBe('online');
}

function listApps(simulatorId: string): AppsListResponse {
	return mobilecli(['apps', 'list', '--device', simulatorId]) as AppsListResponse;
}

function verifyAppsListContainsSafari(response: AppsListResponse): void {
	response.data.forEach(expectAppShape);
	expect(response.data.map(app => app.packageName)).toContain('com.apple.mobilesafari');
}

function installedApps(simulatorId: string): InstalledApp[] {
	return listApps(simulatorId).data as InstalledApp[];
}

function installedPackageNames(simulatorId: string): string[] {
	return installedApps(simulatorId).map(app => app.packageName);
}

function findInstalledApp(simulatorId: string, packageName: string): InstalledApp | undefined {
	return installedApps(simulatorId).find(app => app.packageName === packageName);
}

// uninstalling an app that is not installed is not an error worth failing on: the
// point of this call is only to reach a known-clean starting state
function uninstallPlaygroundIfPresent(simulatorId: string): void {
	try {
		mobilecli(['apps', 'uninstall', PLAYGROUND_PACKAGE, '--device', simulatorId]);
	} catch {
		// already absent
	}
}

function launchApp(simulatorId: string, packageName: string): void {
	mobilecli(['apps', 'launch', '--device', simulatorId, packageName]);
}

function terminateApp(simulatorId: string, packageName: string): void {
	mobilecli(['apps', 'terminate', '--device', simulatorId, packageName]);
}

function getForegroundApp(simulatorId: string): ForegroundAppResponse {
	return mobilecli(['apps', 'foreground', '--device', simulatorId]);
}

function verifySafariIsForeground(foregroundApp: ForegroundAppResponse): void {
	expectForegroundAppShape(foregroundApp.data);
	expect(foregroundApp.data.packageName).toBe('com.apple.mobilesafari');
	expect(foregroundApp.data.appName).toBe('Safari');
}

function verifySpringBoardIsForeground(foregroundApp: ForegroundAppResponse): void {
	expectForegroundAppShape(foregroundApp.data);
	expect(foregroundApp.data.packageName).toBe('com.apple.springboard');
}

function dumpUI(simulatorId: string): UIDumpResponse {
	const response = mobilecli(['dump', 'ui', '--device', simulatorId]);
	expectUIDumpShape(response.data.elements);
	return response;
}

function verifySafariIsRunning(uiDump: UIDumpResponse): void {
	// Safari can show either:
	// 1. Home screen with Favorites, Privacy Report, Reading List
	// 2. A web page (if it was previously viewing one)
	const elements = uiDump?.data?.elements;

	if (!elements) {
		throw new Error(`No UI elements found in response. Status: ${uiDump?.status}, Response: ${JSON.stringify(uiDump)}`);
	}

	// Debug: log some labels
	const labels = elements.map(el => el.label || el.name).filter(Boolean).slice(0, 10);
	console.log(`Found ${elements.length} UI elements. First 10 labels:`, labels);

	// Check for Safari home screen elements OR Safari-specific UI elements
	const hasSafariHomeElements = elements.some(el =>
		el.label === 'Favorites' ||
		el.label === 'Privacy Report' ||
		el.label === 'Reading List' ||
		el.name === 'Favorites' ||
		el.name === 'Privacy Report' ||
		el.name === 'Reading List'
	);

	// Check for Safari toolbar elements that appear on any page
	const hasSafariToolbar = elements.some(el =>
		el.label === 'Address' ||
		el.label === 'Back' ||
		el.label === 'Page Menu' ||
		el.name === 'Address' ||
		el.name === 'Back' ||
		el.name === 'Page Menu'
	);

	const isSafariRunning = hasSafariHomeElements || hasSafariToolbar;
	expect(isSafariRunning, `Expected to find Safari UI elements (home screen or toolbar). Sample labels found: ${labels.join(', ')}`).toBe(true);
}

/*
function verifyHomeScreenIsVisible(uiDump: UIDumpResponse): void {
	// Home screen shows app icons - just check if we have any Icon elements
	const elements = uiDump?.data?.elements;

	if (!elements) {
		throw new Error(`No UI elements found in response. Status: ${uiDump?.status}, Response: ${JSON.stringify(uiDump)}`);
	}

	// Debug: log element types
	const elementTypes = elements.map(el => el.type);
	console.log(`Found ${elements.length} UI elements with types:`, [...new Set(elementTypes)]);

	const hasIcons = elements.some(el => el.type === 'Icon');
	expect(hasIcons, `Expected to find Icon elements on home screen, but found types: ${[...new Set(elementTypes)].join(', ')}`).to.be.true;
}
*/

function findElementByName(uiDump: UIDumpResponse, name: string): UIElement {
	const elements = uiDump?.data?.elements;

	if (!elements) {
		throw new Error(`No UI elements found in response. Status: ${uiDump?.status}`);
	}

	const element = elements.find(el => el.name === name || el.label === name);

	if (!element) {
		const availableNames = elements.map(el => el.name || el.label).filter(Boolean).slice(0, 20);
		throw new Error(`Element with name "${name}" not found. Available elements: ${availableNames.join(', ')}`);
	}

	return element;
}

function tap(simulatorId: string, x: number, y: number): void {
	mobilecli(['io', 'tap', `${x},${y}`, '--device', simulatorId]);
}

function pressButton(simulatorId: string, button: string): void {
	mobilecli(['io', 'button', button, '--device', simulatorId]);
}

// runs a long press that is expected to fail and returns the error message
function longPressError(simulatorId: string, x: number, y: number, durationMs: number): string {
	try {
		mobilecli(['io', 'longpress', `${x},${y}`, `--duration=${durationMs}`, '--device', simulatorId]);
	} catch (error: unknown) {
		// a timeout or a missing binary fails without printing an envelope, and
		// parsing that as json would bury the real cause
		const stdout = (error as {stdout?: string}).stdout ?? '';
		if (stdout.trim() === '') {
			throw error;
		}
		return expectErrorEnvelope(JSON.parse(stdout));
	}

	throw new Error(`long press for ${durationMs}ms unexpectedly succeeded`);
}

function terminateAppIfRunning(simulatorId: string, bundleId: string): void {
	if (simulatorAppPid(simulatorId, bundleId) !== undefined) {
		terminateApp(simulatorId, bundleId);
	}
}

// a dump is a tree: every element in it, parents before their children
function allElements(uiDump: UIDumpResponse): UIElement[] {
	const flatten = (elements: UIElement[]): UIElement[] => elements.flatMap(element => [element, ...flatten(element.children ?? [])]);
	return flatten(uiDump.data.elements);
}

function findElementsByType(uiDump: UIDumpResponse, type: string): UIElement[] {
	return allElements(uiDump).filter(element => element.type === type);
}

function findElementsByName(uiDump: UIDumpResponse, name: string): UIElement[] {
	return allElements(uiDump).filter(element => element.name === name || element.label === name);
}

// the middle of an element as a command takes it: "x,y"
function center(element: UIElement): string {
	const {x, y} = centerOf(element);
	return `${x},${y}`;
}

function tapElement(simulatorId: string, element: UIElement): void {
	mobilecli(['io', 'tap', center(element), '--device', simulatorId]);
}

function isKeyboardVisible(simulatorId: string): boolean {
	return mobilecli(['io', 'keyboard', 'status', '--device', simulatorId]).data.visible;
}

function fill(simulatorId: string, text: string): void {
	mobilecli(['io', 'fill', text, '--device', simulatorId]);
}

function pressKeys(simulatorId: string, keys: string[]): void {
	mobilecli(['io', 'keys', ...keys, '--device', simulatorId]);
}

// an empty search field has no value in the dump
function searchFieldText(simulatorId: string): string {
	return findElementsByType(dumpUI(simulatorId), 'SearchField')[0].value ?? '';
}

// the cell with this label when all of it is on the screen, above the keyboard.
// the form also lists the cells that are scrolled away, below the screen
function cellOnScreen(simulatorId: string, label: string): UIElement | undefined {
	const uiDump = dumpUI(simulatorId);
	const keyboardTop = Math.min(...findElementsByName(uiDump, 'inputView').map(element => element.rect.y), getDeviceInfo(simulatorId).data.device.screenSize.height);
	return allElements(uiDump).find(element => element.type === 'Cell' && element.label === label
		&& element.rect.y > 0 && element.rect.y + element.rect.height <= keyboardTop);
}

async function swipeUpUntilOnScreen(simulatorId: string, label: string): Promise<void> {
	const {width, height} = getDeviceInfo(simulatorId).data.device.screenSize;
	const x = Math.floor(width / 2);
	for (let swipes = 0; swipes < 6 && !cellOnScreen(simulatorId, label); swipes++) {
		mobilecli(['io', 'swipe', `${x},${Math.floor(height * 0.5)},${x},${Math.floor(height * 0.2)}`, '--device', simulatorId]);
		await sleep(1000);
	}
	expect(cellOnScreen(simulatorId, label), `"${label}" never came onto the screen`).toBeDefined();
}

function setPickerWheel(simulatorId: string, wheel: UIElement, value: string): void {
	mobilecli(['io', 'picker', 'set', center(wheel), value, '--device', simulatorId]);
}

// runs a picker set that is expected to fail and returns the error message
function pickerSetError(simulatorId: string, point: string, value: string): string {
	try {
		mobilecli(['io', 'picker', 'set', point, value, '--device', simulatorId]);
	} catch (error: unknown) {
		// a timeout or a missing binary fails without printing an envelope, and
		// parsing that as json would bury the real cause
		const stdout = (error as {stdout?: string}).stdout ?? '';
		if (stdout.trim() === '') {
			throw error;
		}
		return expectErrorEnvelope(JSON.parse(stdout));
	}

	throw new Error(`picker set to "${value}" at ${point} unexpectedly succeeded`);
}

function setClipboard(simulatorId: string, text: string): void {
	mobilecli(['io', 'clipboard', 'set', text, '--device', simulatorId]);
}

function getClipboard(simulatorId: string): string {
	const response = mobilecli(['io', 'clipboard', 'get', '--device', simulatorId]);
	return response.data.text;
}

function verifyElementExists(uiDump: UIDumpResponse, name: string): void {
	const elements = uiDump?.data?.elements;

	if (!elements) {
		throw new Error(`No UI elements found in response. Status: ${uiDump?.status}`);
	}

	const exists = elements.some(el => el.name === name || el.label === name);

	if (!exists) {
		const availableNames = elements.map(el => el.name || el.label).filter(Boolean).slice(0, 20);
		throw new Error(`Element with name "${name}" not found. Available elements: ${availableNames.join(', ')}`);
	}
}

function bootDevice(simulatorId: string): void {
	mobilecli(['device', 'boot', '--device', simulatorId]);
}

function rebootDevice(simulatorId: string): void {
	mobilecli(['device', 'reboot', '--device', simulatorId]);
}

function shutdownDevice(simulatorId: string): void {
	mobilecli(['device', 'shutdown', '--device', simulatorId]);
}

function verifyDeviceIsOnline(response: any, simulatorId: string): void {
	const jsonString = JSON.stringify(response);
	expect(jsonString).toContain(simulatorId);

	// verify device has state "online"
	const devices = response.data?.devices || [];
	const device = devices.find((d: any) => d.id === simulatorId);
	expect(device).toBeDefined();
	expect(device.state).toBe('online');
}

function verifyDeviceIsOffline(response: any, simulatorId: string): void {
	const jsonString = JSON.stringify(response);
	expect(jsonString).toContain(simulatorId);

	// verify device has state "offline"
	const devices = response.data?.devices || [];
	const device = devices.find((d: any) => d.id === simulatorId);
	expect(device).toBeDefined();
	expect(device.state).toBe('offline');
}

function verifyDeviceExists(response: any, simulatorId: string): void {
	const jsonString = JSON.stringify(response);
	expect(jsonString).toContain(simulatorId);

	// just verify device exists in the list
	const devices = response.data?.devices || [];
	const device = devices.find((d: any) => d.id === simulatorId);
	expect(device).toBeDefined();
}

function dumpUIRaw(simulatorId: string): any {
	return mobilecli(['dump', 'ui', '--device', simulatorId, '--format', 'raw']);
}

function verifyRawViewtreeDump(response: any): void {
	// verify it's a valid response
	expect(response).toBeDefined();
	expect(response.status).toBe('ok');

	// raw format returns rawData field
	const data = response.data;
	expect(data).toBeDefined();
	expect(data.rawData).toBeDefined();

	// rawData should contain the tree structure directly from the agent
	const rawData = data.rawData;
	expect(Array.isArray(rawData.children)).toBe(true);
}

function setAnimations(simulatorId: string, state: 'on' | 'off'): void {
	const response = mobilecli(['device', 'settings', 'apply', '--device', simulatorId, `--animations=${state}`]);
	expect(response.status).toBe('ok');
}

async function openPlaygroundWebViewScreen(simulatorId: string): Promise<void> {
	launchApp(simulatorId, PLAYGROUND_PACKAGE);

	// wait for the main menu to draw before looking for the button on it
	await eventually(() => hasWebViewButton(simulatorId), 'playground menu never appeared').toBe(true);

	const button = findWebViewButton(dumpUI(simulatorId));
	tap(simulatorId, centerOf(button).x, centerOf(button).y);
}

function hasWebViewButton(simulatorId: string): boolean {
	try {
		findWebViewButton(dumpUI(simulatorId));
		return true;
	} catch {
		return false;
	}
}

// tapping the menu entry starts the webview activity, which loads its page before
// the agent can report it
async function expectWebViewToAppear(simulatorId: string): Promise<void> {
	await eventually(() => listWebViews(simulatorId).length, 'no webview appeared in the playground app')
		.toBeGreaterThan(0);
}

// runs a webview command that is expected to fail and returns the error message
function webViewCommandError(simulatorId: string, args: string[]): string {
	try {
		mobilecli(['webview', ...args, '--device', simulatorId]);
	} catch (error: unknown) {
		// a timeout or a missing binary fails without printing an envelope, and
		// parsing that as json would bury the real cause
		const stdout = (error as {stdout?: string}).stdout ?? '';
		if (stdout.trim() === '') {
			throw error;
		}
		return expectErrorEnvelope(JSON.parse(stdout));
	}

	throw new Error(`webview ${args.join(' ')} unexpectedly succeeded`);
}

// the devicekit agent comes to the front itself when it starts, which can land
// after a launch, so the launch is repeated until the app is the one in front
function foregroundAppAfterLaunching(simulatorId: string, bundleId: string): string {
	launchApp(simulatorId, bundleId);
	return getForegroundApp(simulatorId).data.packageName;
}

function visibleSafariTabs(simulatorId: string): WebViewInfo[] {
	return (listWebViews(simulatorId) as WebViewInfo[]).filter(tab => tab.isVisible);
}

function listWebViews(simulatorId: string): unknown[] {
	return mobilecli(['webview', 'list', '--device', simulatorId]).data as unknown[];
}

function firstWebView(simulatorId: string): WebViewInfo {
	const webViews = listWebViews(simulatorId);
	expect(webViews.length, 'no webview reported by the playground app').toBeGreaterThan(0);
	expectWebViewShape(webViews[0]);
	return webViews[0];
}

function webViewUrl(simulatorId: string, webViewId: string): string {
	return mobilecli(['webview', 'url', webViewId, '--device', simulatorId]).data as string;
}

function webViewTitle(simulatorId: string, webViewId: string): string {
	return mobilecli(['webview', 'title', webViewId, '--device', simulatorId]).data as string;
}

function webViewContent(simulatorId: string, webViewId: string): string {
	return mobilecli(['webview', 'content', webViewId, '--device', simulatorId]).data as string;
}

function webViewEval(simulatorId: string, webViewId: string, expression: string): unknown {
	return mobilecli(['webview', 'eval', webViewId, expression, '--device', simulatorId]).data;
}

function webViewQuery(simulatorId: string, webViewId: string, selector: string): WebViewQueryResult[] {
	return mobilecli(['webview', 'query', webViewId, selector, '--device', simulatorId]).data as WebViewQueryResult[];
}

function webViewGoto(simulatorId: string, webViewId: string, url: string): void {
	mobilecli(['webview', 'goto', webViewId, url, '--device', simulatorId]);
}

function webViewReload(simulatorId: string, webViewId: string): void {
	mobilecli(['webview', 'reload', webViewId, '--device', simulatorId]);
}

function webViewGoBack(simulatorId: string, webViewId: string): void {
	mobilecli(['webview', 'back', webViewId, '--device', simulatorId]);
}

function webViewGoForward(simulatorId: string, webViewId: string): void {
	mobilecli(['webview', 'forward', webViewId, '--device', simulatorId]);
}

function webViewWait(simulatorId: string, webViewId: string, state: string): void {
	mobilecli(['webview', 'wait', webViewId, '--state', state, '--timeout', '15000', '--device', simulatorId]);
}

// playwright has no sleep of its own and these waits are for device settling
function sleep(ms: number): Promise<void> {
	return new Promise(resolve => setTimeout(resolve, ms));
}

function getAppContainerPath(simulatorId: string, packageName: string): string {
	return mobilecli(['apps', 'path', packageName, '--device', simulatorId]).data.path;
}

function fsList(simulatorId: string, remotePath: string): any[] {
	const response = mobilecli(['fs', 'ls', '--device', simulatorId, remotePath]);
	expectFsListingShape(response.data);
	return response.data;
}

function fsPush(simulatorId: string, localPath: string, remotePath: string): void {
	mobilecli(['fs', 'push', '--device', simulatorId, localPath, remotePath]);
}

function fsPull(simulatorId: string, remotePath: string, localPath: string): void {
	mobilecli(['fs', 'pull', '--device', simulatorId, remotePath, localPath]);
}

function fsMkdir(simulatorId: string, remotePath: string, parents: boolean): void {
	mobilecli(['fs', 'mkdir', '--device', simulatorId, ...(parents ? ['-p'] : []), remotePath]);
}

function fsRm(simulatorId: string, remotePath: string, recursive: boolean): void {
	mobilecli(['fs', 'rm', '--device', simulatorId, ...(recursive ? ['-r'] : []), remotePath]);
}

function fsCommandsFor(simulatorId: string): FsCommands {
	return {
		push: (localPath, remotePath) => fsPush(simulatorId, localPath, remotePath),
		pull: (remotePath, localPath) => fsPull(simulatorId, remotePath, localPath),
		mkdir: (remotePath, parents) => fsMkdir(simulatorId, remotePath, parents),
		rm: (remotePath, recursive) => fsRm(simulatorId, remotePath, recursive),
		ls: remotePath => fsList(simulatorId, remotePath),
	};
}

function writeTempFile(content: string): string {
	const tmpPath = path.join(os.tmpdir(), `mobilecli-push-${Date.now()}.txt`);
	fs.writeFileSync(tmpPath, content, 'utf8');
	return tmpPath;
}

// screenrecord emits progress on stderr (not JSON on stdout), so it can't use
// the JSON-parsing mobilecli() helper. these runners drive the binary directly
// while keeping the GOCOVERDIR env so coverage data is still collected.
function recordScreenWithTimeLimit(simulatorId: string, videoPath: string, timeLimitSeconds: number): void {
	const mobilecliBinary = path.join(__dirname, '..', 'mobilecli');
	execFileSync(mobilecliBinary, ['screenrecord', '--device', simulatorId, '--time-limit', String(timeLimitSeconds), '--output', videoPath], {
		encoding: 'utf8',
		timeout: 180000,
		stdio: ['pipe', 'pipe', 'pipe'],
		env: coverageEnv(),
	});
}

// records with no time limit, lets it run for recordSeconds, then sends SIGINT
// (Ctrl-C). mobilecli is expected to catch the signal, finalize the mp4, and
// exit cleanly. resolves once the process has fully exited.
function recordScreenThenInterruptWithCtrlC(simulatorId: string, videoPath: string, recordSeconds: number): Promise<void> {
	const mobilecliBinary = path.join(__dirname, '..', 'mobilecli');
	return new Promise((resolve, reject) => {
		const child = spawn(mobilecliBinary, ['screenrecord', '--device', simulatorId, '--output', videoPath], {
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
function verifyVideoIsPlayable(videoPath: string): void {
	expect(fs.existsSync(videoPath)).toBe(true);
	expect(fs.statSync(videoPath).size).toBeGreaterThan(0);

	const {width, height} = probeVideoDimensions(videoPath);
	expect(width).toBeGreaterThan(0);
	expect(height).toBeGreaterThan(0);
}

// the simulator records at native resolution, so the recording dimensions
// should match what a screenshot reports.
function verifyVideoMatchesScreenshotDimensions(videoPath: string, simulatorId: string): void {
	const video = probeVideoDimensions(videoPath);
	const screenshot = getScreenshotDimensions(simulatorId);
	expect(video).toEqual(screenshot);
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

function getScreenshotDimensions(simulatorId: string): Dimensions {
	const screenshotPath = path.join(os.tmpdir(), `mobilecli-screenshot-${Date.now()}.png`);
	takeScreenshot(simulatorId, screenshotPath);
	const dimensions = readPngDimensions(screenshotPath);
	fs.unlinkSync(screenshotPath);
	return dimensions;
}

// reads width/height straight from the PNG IHDR chunk (big-endian uint32 at
// byte offsets 16 and 20) to avoid pulling in an image-decoding dependency.
function readPngDimensions(pngPath: string): Dimensions {
	const buffer = fs.readFileSync(pngPath);
	return {
		width: buffer.readUInt32BE(16),
		height: buffer.readUInt32BE(20),
	};
}
