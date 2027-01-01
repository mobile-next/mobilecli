import {test, expect} from './fixtures';
import {execFileSync} from 'child_process';
import * as path from 'path';
import * as fs from 'fs';
import type {Device, UIElement} from './types';
import {adbSerialOf, adbShell, wakeDeviceAndDismissKeyguard} from './adb';
import {coverageEnv} from './coverage';
import {eventually} from './poll';
import {expectOkEnvelope, expectUIDumpShape} from './shapes';
import {keepsPreinstalledAgent} from './simctl';
import {flattenElements} from './webview';

// the demo app of mobilewright-examples, built by build-flutter-demo.sh
type FlutterDemo = {
	appId: string;
	artifact: string;
};

const FLUTTER_DEMO: Record<string, FlutterDemo> = {
	android: {appId: 'com.example.flutter_demo', artifact: 'flutter-demo.apk'},
	ios: {appId: 'com.example.flutterDemo', artifact: 'flutter-demo-simulator.zip'},
};

// a button of the app with its text. flutter publishes the text to the
// accessibility tree, so every kind of dump has it
const BUTTON_TEXT = 'Key only';

// the widget Key of that button. it exists in the flutter tree alone
const BUTTON_KEY = 'key-only-button';

// the bar chart of the app draws on a canvas and has no semantics, so only the
// flutter tree knows that it is there
const CHART_TYPE = 'CustomPaint';

// a debug build compiles its code when it starts, which takes a slow device longer
// than eventually() waits by default
const FIRST_LAUNCH_TIMEOUT_MS = 60000;

const UIAUTOMATOR_DUMP_FILE = '/sdcard/mobilecli-test-flutter.xml';

const mobilecliBinary = path.join(__dirname, '..', 'mobilecli');

test.describe('Flutter app', () => {
	let device: Device;
	let demo: FlutterDemo;

	test.beforeAll(async ({deviceType}) => {
		const found = firstDeviceOfType(deviceType);
		// a handset may be unplugged, but an emulator or a simulator can always be
		// booted: a run without one must not look like one that passed
		test.skip(!found && deviceType === 'real', 'No Android device found');
		if (!found) {
			throw new Error(`No booted ${deviceType} found. See test/README.md for setup instructions.`);
		}

		device = found;
		demo = FLUTTER_DEMO[device.platform];
		if (device.platform === 'android') {
			wakeDeviceAndDismissKeyguard(adbSerialOf(device));
		} else if (!keepsPreinstalledAgent()) {
			mobilecli(['agent', 'install', '--device', device.id]);
		}

		mobilecli(['apps', 'install', artifactPath(demo), '--device', device.id]);
		mobilecli(['apps', 'launch', demo.appId, '--device', device.id]);
		await eventually(() => rawDump(device.id), 'the flutter app never appeared', FIRST_LAUNCH_TIMEOUT_MS).toContain(BUTTON_TEXT);
	});

	test.afterAll(() => {
		if (device) {
			mobilecli(['apps', 'uninstall', demo.appId, '--device', device.id]);
		}
	});

	test('dump ui should report what only the flutter tree has', async () => {
		await eventually(() => dumpUI(device.id).map(element => element.key), 'no element has the key of the button').toContain(BUTTON_KEY);

		const elements = dumpUI(device.id);
		const button = elements.find(element => element.key === BUTTON_KEY);
		expect(button?.label ?? button?.text).toBe(BUTTON_TEXT);
		expect(elements.map(element => element.type)).toContain(CHART_TYPE);
	});

	// the two tests below keep the one above honest: if another dump had these
	// elements too, finding them would not prove that the flutter tree was read

	test('the accessibility dump should not have it', () => {
		expectNothingFromFlutterTree(rawDump(device.id));
	});

	test('the uiautomator dump should not have it', () => {
		test.skip(device.platform !== 'android', 'uiautomator is android only');

		expectNothingFromFlutterTree(uiautomatorDump(adbSerialOf(device)));
	});
});

function firstDeviceOfType(deviceType: string): Device | undefined {
	// a plugged-in iphone is "real" too, and this app is not signed for one
	const platform = deviceType === 'simulator' ? 'ios' : 'android';
	return mobilecli(['devices', '--platform', platform, '--type', deviceType]).data.devices[0];
}

function artifactPath(demo: FlutterDemo): string {
	const artifact = path.join(__dirname, 'flutter-demo', demo.artifact);
	if (!fs.existsSync(artifact)) {
		throw new Error(`${artifact} is missing, build it with test/build-flutter-demo.sh`);
	}
	return artifact;
}

function dumpUI(deviceId: string): UIElement[] {
	const elements = mobilecli(['dump', 'ui', '--device', deviceId]).data.elements;
	expectUIDumpShape(elements);
	return flattenElements(elements);
}

// the accessibility tree as the device reports it, which never goes through flutter
function rawDump(deviceId: string): string {
	return JSON.stringify(mobilecli(['dump', 'ui', '--format', 'raw', '--device', deviceId]));
}

function uiautomatorDump(serial: string): string {
	// uiautomator is killed while the device server of mobilecli is running, and
	// the server goes away with the daemon
	execFileSync(mobilecliBinary, ['daemon', 'stop'], {env: coverageEnv()});
	try {
		const dump = adbShell(serial, `uiautomator dump ${UIAUTOMATOR_DUMP_FILE} && cat ${UIAUTOMATOR_DUMP_FILE}`);
		expect(dump.ok, dump.output).toBe(true);
		return dump.output;
	} finally {
		adbShell(serial, `rm -f ${UIAUTOMATOR_DUMP_FILE}`);
	}
}

function expectNothingFromFlutterTree(dump: string): void {
	// an empty dump, or one of another app, would not have them either
	expect(dump).toContain(BUTTON_TEXT);
	expect(dump).not.toContain(BUTTON_KEY);
	expect(dump).not.toContain(CHART_TYPE);
}

function mobilecli(args: string[]): any {
	const output = execFileSync(mobilecliBinary, args, {
		encoding: 'utf8',
		timeout: 180000,
		stdio: ['pipe', 'pipe', 'pipe'],
		env: coverageEnv(),
	});
	const response = JSON.parse(output);
	expectOkEnvelope(response);
	return response;
}
