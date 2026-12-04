import {test, expect} from './fixtures';
import {execFileSync, spawn, spawnSync, type ChildProcessWithoutNullStreams} from 'child_process';
import * as path from 'path';
import {coverageEnv} from './coverage';
import {eventually} from './poll';
import {centerOf, flattenElements} from './webview';
import {expectErrorEnvelope} from './shapes';
import type {InstalledApp, UIElement, UIDumpResponse} from './types';
import {downloadPlayground, PLAYGROUND_PACKAGE} from './playground';

type Device = {id: string; platform: string};

type Platform = 'android' | 'ios';

// the playground buttons a test drives, and the label each one's result starts with
type PlatformButtons = {
	get: string;
	getResult: string;
	post: string;
	postResult: string;
};

// one paused request as emitted by `network listen` (see docs/network-interception.md)
type PausedEvent = {
	type: string;
	requestId: string;
	method: string;
	url: string;
	body?: string | null;
};

// a running `network listen`: the paused events seen so far, what the process
// printed if it exited on its own, and stop() to end it.
type Listener = {
	events: PausedEvent[];
	exitOutput: () => string | null;
	stop: () => Promise<void>;
};

// the json envelope every mobilecli command prints
type CommandEnvelope = {
	status: string;
	error?: string;
	data?: unknown;
};

// execFileSync throws an Error that still carries the child's stdout
type FailedCommand = Error & {stdout: string};

const mobilecliBinary = path.join(__dirname, '..', 'mobilecli');

// the playground Network screen (playground://network) sends HTTP through the
// stacks a real app uses: OkHttp and HttpURLConnection on android, URLSession and
// Alamofire on ios. each button shows the outcome in one on-screen label, so a test can read
// what the app actually received after interception.
const BUTTONS: Record<Platform, PlatformButtons> = {
	android: {get: 'OkHttp GET', getResult: 'okhttp GET', post: 'OkHttp POST', postResult: 'okhttp POST'},
	ios: {get: 'URLSession.shared GET', getResult: 'shared GET', post: 'URLSession.shared POST', postResult: 'shared POST'},
};

// the label every result line starts with, so the on-screen outcome is findable
// regardless of status or body
const RESULT_PREFIXES = ['okhttp', 'urlconnection', 'shared', 'custom', 'session', 'alamofire'];

const TODOS = '**/todos/**';

function firstDevice(platform: Platform, deviceType: string): Device | null {
	try {
		const output = execFileSync(mobilecliBinary, ['devices', '--platform', platform, '--type', deviceType], {
			encoding: 'utf8',
			env: coverageEnv(),
		});
		return JSON.parse(output)?.data?.devices?.[0] ?? null;
	} catch {
		return null;
	}
}

function simulatorPlaygroundPID(deviceId: string): number | null {
	const processes = execFileSync('ps', ['-axo', 'pid=,command='], {encoding: 'utf8'});
	const line = processes.split('\n').find(line =>
		line.includes(`/CoreSimulator/Devices/${deviceId}/`) && line.includes('/playground.app/playground'));
	return line ? Number(line.trim().match(/^\d+/)?.[0]) : null;
}

function runMobilecli(args: string[]): string {
	return execFileSync(mobilecliBinary, args, {encoding: 'utf8', env: coverageEnv()});
}

function isFailedCommand(error: unknown): error is FailedCommand {
	return error instanceof Error && typeof Reflect.get(error, 'stdout') === 'string';
}

// a command that returns an error envelope exits non-zero, so execFileSync
// throws even though it printed valid json on stdout; recover that stdout.
function runMobilecliJson(args: string[]): CommandEnvelope {
	try {
		return JSON.parse(runMobilecli(args));
	} catch (error: unknown) {
		if (!isFailedCommand(error) || error.stdout.trim() === '') {
			throw error;
		}
		return JSON.parse(error.stdout);
	}
}

// the text/label/name/value of an element, so one matcher works on both the
// android dump (text) and the ios dump (label/name)
function elementText(el: UIElement): string {
	return el.text || el.label || el.name || el.value || '';
}

function dumpElements(deviceId: string): UIElement[] {
	const dump: UIDumpResponse = JSON.parse(runMobilecli(['dump', 'ui', '--device', deviceId]));
	return flattenElements(dump.data.elements);
}

function findByText(deviceId: string, text: string): UIElement | undefined {
	return dumpElements(deviceId).find(el => elementText(el) === text);
}

function screenTexts(deviceId: string): string[] {
	return dumpElements(deviceId).map(elementText).filter(text => text !== '');
}

// ios asks "Open in “Playground”?" the first time a freshly installed app
// handles a deep link; this answers Open and returns what was on screen
function screenTextsAcceptingOpenPrompt(deviceId: string): string[] {
	const texts = screenTexts(deviceId);
	if (texts.some(text => text.startsWith('Open in'))) {
		tapButton(deviceId, 'Open');
	}
	return texts;
}

function tapButton(deviceId: string, text: string): void {
	const el = findByText(deviceId, text);
	if (!el) {
		throw new Error(`button "${text}" not found`);
	}
	const {x, y} = centerOf(el);
	runMobilecli(['io', 'tap', `${x},${y}`, '--device', deviceId]);
}

// the on-screen outcome line, once the request has resolved (e.g.
// "okhttp GET 200 {...}" or "shared GET error: ...")
function readNetworkResult(deviceId: string): string {
	const el = dumpElements(deviceId).find(e =>
		RESULT_PREFIXES.some(p => elementText(e).startsWith(p)));
	return el ? elementText(el) : '';
}

async function showNetworkScreen(deviceId: string, button: string): Promise<void> {
	runMobilecli(['url', 'playground://network', '--device', deviceId]);
	// polls the texts on screen rather than a boolean, so a failure shows what was there instead
	await eventually(() => screenTextsAcceptingOpenPrompt(deviceId), `network screen never showed "${button}"`).toContain(button);
}

// `network listen` streams one json object per line on stdout. this starts it,
// parses paused events as they arrive, and remembers what it printed if it exits
// on its own. the daemon releases the previous test's listener asynchronously
// after that one exits, so a refusal ("already running") is retried briefly.
function startListening(deviceId: string, pauses: string[]): Listener {
	const args = ['network', 'listen', '--device', deviceId];
	for (const p of pauses) {
		args.push('--pause', p);
	}
	const events: PausedEvent[] = [];
	const retryUntil = Date.now() + 10000;
	let stopped = false;
	let exited: string | null = null;
	let child: ChildProcessWithoutNullStreams;

	const launch = (): void => {
		exited = null;
		child = spawn(mobilecliBinary, args, {env: coverageEnv()});
		let output = '';
		let buffer = '';
		child.stderr.on('data', chunk => {
			output += chunk.toString();
		});
		child.stdout.on('data', chunk => {
			output += chunk.toString();
			buffer += chunk.toString();
			let newline: number;
			while ((newline = buffer.indexOf('\n')) !== -1) {
				const line = buffer.slice(0, newline).trim();
				buffer = buffer.slice(newline + 1);
				if (line.startsWith('{')) {
					const parsed = JSON.parse(line);
					if (parsed.type === 'paused') {
						events.push(parsed);
					}
				}
			}
		});
		child.on('close', code => {
			if (stopped) {
				return;
			}
			if (output.includes('already running') && Date.now() < retryUntil) {
				setTimeout(() => {
					if (!stopped) {
						launch();
					}
				}, 500);
				return;
			}
			exited = `exit ${code}: ${output.trim()}`;
		});
	};
	launch();

	const stop = () => new Promise<void>(resolve => {
		stopped = true;
		if (child.exitCode !== null || child.signalCode !== null) {
			resolve();
			return;
		}
		child.on('close', () => resolve());
		child.kill('SIGINT');
	});
	return {events, exitOutput: () => exited, stop};
}

// runs the body with a listener on the device, always stopping it afterwards so
// nothing stays paused into the next test.
async function withListener(deviceId: string, pauses: string[], body: (listener: Listener) => Promise<void>): Promise<void> {
	const listener = startListening(deviceId, pauses);
	try {
		await body(listener);
	} finally {
		await listener.stop();
	}
}

// taps the button until the listener reports a new paused request; the first tap
// can land before the listener has enabled interception.
async function pauseByTapping(deviceId: string, button: string, listener: Listener): Promise<PausedEvent> {
	const previousCount = listener.events.length;
	const deadline = Date.now() + 20000;
	while (Date.now() < deadline) {
		const exited = listener.exitOutput();
		if (exited !== null) {
			throw new Error(`network listen exited before ${button} paused (${exited})`);
		}
		tapButton(deviceId, button);
		await new Promise(resolve => setTimeout(resolve, 800));
		if (listener.events.length > previousCount) {
			return listener.events[previousCount];
		}
	}
	throw new Error(`${button} did not pause within 20 seconds`);
}

// runs a second `network listen` to completion (it is expected to be refused
// right away) and returns everything it printed.
function secondListenerOutput(deviceId: string): string {
	const result = spawnSync(mobilecliBinary, ['network', 'listen', '--device', deviceId, '--pause', TODOS],
		{encoding: 'utf8', env: coverageEnv(), timeout: 15000});
	return `${result.stdout}${result.stderr}`;
}

function fulfill(deviceId: string, event: PausedEvent, body: string): void {
	runMobilecli(['network', 'fulfill', '--device', deviceId, '--id', event.requestId, '--status', '200', '--body', body]);
}

// installs over whatever build is there, so the screen the tests drive is the
// one this version of the playground has
function installPlayground(deviceId: string, artifactPath: string): void {
	execFileSync(mobilecliBinary, ['apps', 'install', artifactPath, '--device', deviceId],
		{encoding: 'utf8', env: coverageEnv(), timeout: 150000});
}

// the ios playground release is a simulator build, so a real iphone only has it
// when someone has signed and installed it there by hand
function isPlaygroundInstalled(deviceId: string): boolean {
	const apps: InstalledApp[] = JSON.parse(runMobilecli(['apps', 'list', '--device', deviceId])).data;
	return apps.some(app => app.packageName === PLAYGROUND_PACKAGE);
}

async function expectResultToContain(deviceId: string, text: string): Promise<void> {
	await eventually(() => readNetworkResult(deviceId), `app never showed "${text}"`).toContain(text);
}

for (const platform of ['android', 'ios'] as const) {
	const buttons = BUTTONS[platform];

	test.describe(`network (${platform})`, () => {
		let device: Device | null;
		let skipReason = `no ${platform} device`;
		let isSimulator = false;

		test.beforeAll(async ({deviceType}) => {
			device = firstDevice(platform, deviceType);
			isSimulator = deviceType === 'simulator';
			if (!device) {
				return;
			}
			// the release has no signed build for a real iphone, so there it can only
			// use a playground someone installed by hand
			if (platform === 'ios' && deviceType === 'real') {
				if (!isPlaygroundInstalled(device.id)) {
					skipReason = `playground is not installed on real iphone ${device.id}`;
					device = null;
				}
				return;
			}
			installPlayground(device.id, await downloadPlayground(platform));
		});

		// skips the test unless a device of this platform has the playground app
		function deviceOrSkip(): string {
			if (!device) {
				test.skip(true, skipReason);
				throw new Error('unreachable: test.skip throws');
			}
			return device.id;
		}

		test('continue/fulfill/abort require a requestId', () => {
			const id = deviceOrSkip();
			for (const action of ['continue', 'fulfill', 'abort']) {
				const error = expectErrorEnvelope(runMobilecliJson(['network', action, '--device', id, '--id', '']));
				expect(error).toContain('requestId is required');
			}
		});

		test('listen attaches to a debuggable app and reaches its in-app agent', async () => {
			const id = deviceOrSkip();
			await showNetworkScreen(id, buttons.get);
			await withListener(id, [TODOS], async listener => {
				// only the in-app agent emits paused events, so one arriving proves
				// injection + port-forward + rpc relay + streaming all work.
				const event = await pauseByTapping(id, buttons.get, listener);
				expect(event.type).toBe('paused');
			});
		});

		test('a second listener on the same device is refused', async () => {
			const id = deviceOrSkip();
			await showNetworkScreen(id, buttons.get);
			await withListener(id, [TODOS], async listener => {
				await pauseByTapping(id, buttons.get, listener);
				expect(secondListenerOutput(id)).toContain('already running');
			});
		});

		test.describe('interception', () => {
			test('fulfill replaces the response the app receives', async () => {
				const id = deviceOrSkip();
				await showNetworkScreen(id, buttons.get);
				await withListener(id, [TODOS], async listener => {
					fulfill(id, await pauseByTapping(id, buttons.get, listener), '{"mocked":true}');
					await expectResultToContain(id, 'mocked');
				});
			});

			test('abort makes the request fail in the app', async () => {
				const id = deviceOrSkip();
				await showNetworkScreen(id, buttons.get);
				await withListener(id, [TODOS], async listener => {
					const event = await pauseByTapping(id, buttons.get, listener);
					runMobilecli(['network', 'abort', '--device', id, '--id', event.requestId, '--error', 'failed']);
					await expectResultToContain(id, 'error');
				});
			});

			test('continue with a header override lets the real response through', async () => {
				const id = deviceOrSkip();
				await showNetworkScreen(id, buttons.get);
				await withListener(id, [TODOS], async listener => {
					const event = await pauseByTapping(id, buttons.get, listener);
					runMobilecli(['network', 'continue', '--device', id, '--id', event.requestId,
						'--header', 'X-Mobilecli-Test=1']);
					await expectResultToContain(id, `${buttons.getResult} 200`);
				});
			});

			test('unmatched requests proceed without an event', async () => {
				const id = deviceOrSkip();
				await showNetworkScreen(id, buttons.get);
				await withListener(id, ['**/never-match/**'], async listener => {
					tapButton(id, buttons.get);
					await expectResultToContain(id, `${buttons.getResult} 200`);
					expect(listener.events).toHaveLength(0);
				});
			});

			test('listener exit releases a paused request unchanged', async () => {
				const id = deviceOrSkip();
				await showNetworkScreen(id, buttons.get);
				await withListener(id, [TODOS], async listener => {
					await pauseByTapping(id, buttons.get, listener);
				});
				await expectResultToContain(id, `${buttons.getResult} 200`);
			});

			test('POST body is captured and can be replaced on continue', async () => {
				const id = deviceOrSkip();
				await showNetworkScreen(id, buttons.post);
				await withListener(id, ['POST **/posts'], async listener => {
					const event = await pauseByTapping(id, buttons.post, listener);
					expect(event.method).toBe('POST');
					expect(Buffer.from(event.body ?? '', 'base64').toString()).toContain('playground');
					runMobilecli(['network', 'continue', '--device', id,
						'--id', event.requestId, '--body', '{"title":"overridden","body":"ok","userId":2}']);
					await expectResultToContain(id, 'overridden');
				});
			});

			test('Android HttpURLConnection is not intercepted yet and passes through', async () => {
				const id = deviceOrSkip();
				test.skip(platform !== 'android', 'android only');
				await showNetworkScreen(id, 'HttpURLConnection GET');
				await withListener(id, [TODOS], async listener => {
					tapButton(id, 'HttpURLConnection GET');
					await expectResultToContain(id, 'urlconnection GET 200');
					expect(listener.events).toHaveLength(0);
				});
			});

			test('iOS URLSession and Alamofire HTTP and HTTPS requests can be fulfilled', async () => {
				const id = deviceOrSkip();
				test.skip(platform !== 'ios', 'ios only');
				await showNetworkScreen(id, 'Alamofire HTTP GET');
				await withListener(id, [TODOS], async listener => {
					const iosButtons = [
						'URLSession.shared GET',
						'URLSession HTTP GET',
						'Custom session GET',
						'Alamofire HTTPS GET',
						'Alamofire HTTP GET',
					];
					for (const [index, button] of iosButtons.entries()) {
						const marker = `mock-${index}`;
						const event = await pauseByTapping(id, button, listener);
						const response = runMobilecliJson(['network', 'fulfill', '--device', id,
							'--id', event.requestId, '--status', '200', '--body', marker]);
						expect(response.status).toBe('ok');
						await expectResultToContain(id, marker);
					}
				});
			});

			test('iOS simulator agent is reused after the daemon restarts', async () => {
				const id = deviceOrSkip();
				test.skip(platform !== 'ios' || !isSimulator, 'reads the simulator app pid');
				await showNetworkScreen(id, buttons.get);
				const appPID = simulatorPlaygroundPID(id);
				expect(appPID).toBeTruthy();

				await withListener(id, [TODOS], async listener => {
					fulfill(id, await pauseByTapping(id, buttons.get, listener), 'before-restart');
					await expectResultToContain(id, 'before-restart');
				});

				expect(runMobilecliJson(['daemon', 'stop']).status).toBe('ok');
				expect(simulatorPlaygroundPID(id)).toBe(appPID);

				await withListener(id, [TODOS], async listener => {
					fulfill(id, await pauseByTapping(id, buttons.get, listener), 'after-restart');
					await expectResultToContain(id, 'after-restart');
					expect(simulatorPlaygroundPID(id)).toBe(appPID);
				});
			});
		});
	});
}
