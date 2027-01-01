import {test, expect} from './fixtures';
import {execFileSync, spawn, spawnSync, type ChildProcessWithoutNullStreams} from 'child_process';
import * as http from 'http';
import type {AddressInfo} from 'net';
import * as path from 'path';
import {gzipSync} from 'zlib';
import {coverageEnv} from './coverage';
import {eventually} from './poll';
import {centerOf, flattenElements} from './webview';
import {expectErrorEnvelope} from './shapes';
import type {JSONRPCResponse} from './jsonrpc';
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
	type: 'paused';
	requestId: string;
	method: string;
	url: string;
	body?: string | null;
};

// the result of a device.network.fetch: a response, or an error
type FetchedEvent = {
	type: 'fetched';
	requestId: string;
	fetchId: string;
	url?: string;
	status?: number;
	statusText?: string;
	headers?: Record<string, string>;
	body?: string;
	error?: string;
	canceled?: boolean;
};

type NetworkEvent = PausedEvent | FetchedEvent;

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

// each ktor request has a result line of its own
const KTOR_GET = 'ktor GET';
const KTOR_POST = 'ktor POST';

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
function readNetworkResult(deviceId: string, prefixes = RESULT_PREFIXES): string {
	const el = dumpElements(deviceId).find(e =>
		prefixes.some(p => elementText(e).startsWith(p)));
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

const RPC_PORT = 12002;

type RpcParams = Record<string, unknown>;

// `mobilecli server` and one websocket to it, the way an api client connects
type RpcClient = {
	call: (method: string, params: RpcParams) => Promise<JSONRPCResponse>;
	stop: () => void;
};

async function openSocket(): Promise<WebSocket> {
	const socket = new WebSocket(`ws://localhost:${RPC_PORT}/ws`);
	await new Promise<void>((resolve, reject) => {
		socket.addEventListener('open', () => resolve());
		socket.addEventListener('error', () => reject(new Error('websocket did not open')));
	});
	return socket;
}

async function startRpcClient(): Promise<RpcClient> {
	const server = spawn(mobilecliBinary, ['server', 'start', '--listen', `localhost:${RPC_PORT}`], {env: coverageEnv()});
	// unread output would block the server once the pipe is full
	server.stdout.resume();
	server.stderr.resume();
	try {
		await expect.poll(() => fetch(`http://localhost:${RPC_PORT}/`).then(response => response.status, String),
			{message: 'server never started', timeout: 10000}).toBe(200);
		const socket = await openSocket();
		const waiting = new Map<number, (response: JSONRPCResponse) => void>();
		socket.addEventListener('message', message => {
			const response: JSONRPCResponse = JSON.parse(String(message.data));
			waiting.get(Number(response.id))?.(response);
			waiting.delete(Number(response.id));
		});
		let lastId = 0;
		return {
			call: (method, params) => new Promise(resolve => {
				const id = ++lastId;
				waiting.set(id, resolve);
				socket.send(JSON.stringify({jsonrpc: '2.0', id, method, params}));
			}),
			stop: () => {
				socket.close();
				server.kill();
			},
		};
	} catch (error: unknown) {
		server.kill();
		throw error;
	}
}

type PolledEvents = {
	events: NetworkEvent[];
	cursor: number;
};

function isButtonRequest(event: PausedEvent): boolean {
	const {hostname, pathname} = new URL(event.url);
	const endpoint = `${event.method} ${pathname}`;
	return hostname === 'jsonplaceholder.typicode.com' && (endpoint === 'GET /todos/1' || endpoint === 'POST /posts');
}

// one device.network session, calling the api methods the way a client does
class ApiSession {
	private cursor?: number;

	constructor(private readonly rpc: RpcClient, private readonly deviceId: string, private readonly sessionId: string) { }

	call(method: string, params: RpcParams = {}): Promise<JSONRPCResponse> {
		return this.rpc.call(`device.network.${method}`, {deviceId: this.deviceId, sessionId: this.sessionId, ...params});
	}

	// waits up to timeout ms for the requests the playground buttons send, or the results of
	// fetches, and returns the ones not acknowledged yet, without keeping the new cursor. the
	// api pauses every request the app makes, so this lets all others continue.
	async poll(timeout = 20000): Promise<PolledEvents> {
		const deadline = Date.now() + timeout;
		for (;;) {
			const response = await this.call('poll', {cursor: this.cursor, timeout: Math.max(deadline - Date.now(), 0)});
			expect(response.error).toBeUndefined();
			const polled: PolledEvents = response.result;
			const events: NetworkEvent[] = [];
			for (const event of polled.events) {
				if (event.type === 'fetched' || isButtonRequest(event)) {
					events.push(event);
				} else {
					await this.answer(event, 'continue', {});
				}
			}
			if (events.length > 0 || Date.now() >= deadline) {
				return {events, cursor: polled.cursor};
			}
			this.cursor = polled.cursor;
		}
	}

	// returns the next event, which the poll after this one acknowledges
	private async nextEvent(): Promise<NetworkEvent> {
		const {events, cursor} = await this.poll();
		expect(events).toHaveLength(1);
		this.cursor = cursor;
		return events[0];
	}

	async nextRequest(): Promise<PausedEvent> {
		const event = await this.nextEvent();
		if (event.type !== 'paused') {
			throw new Error(`expected a paused request, got ${JSON.stringify(event)}`);
		}
		return event;
	}

	async startFetch(event: PausedEvent, fetchId: string, params: RpcParams = {}): Promise<void> {
		const response = await this.call('fetch', {requestId: event.requestId, fetchId, ...params});
		expect(response.result, JSON.stringify(response.error)).toEqual({status: 'ok'});
	}

	// sends a paused request and returns the response, or the error
	async fetch(event: PausedEvent, fetchId: string, params: RpcParams = {}): Promise<FetchedEvent> {
		await this.startFetch(event, fetchId, params);
		const fetched = await this.nextEvent();
		if (fetched.type !== 'fetched') {
			throw new Error(`expected a response, got ${JSON.stringify(fetched)}`);
		}
		expect(fetched).toMatchObject({requestId: event.requestId, fetchId});
		return fetched;
	}

	async answer(event: PausedEvent, method: 'fulfill' | 'continue' | 'abort', params: RpcParams): Promise<void> {
		const response = await this.call(method, {requestId: event.requestId, ...params});
		expect(response.result, JSON.stringify(response.error)).toEqual({status: 'ok'});
	}
}

// the daemon releases the previous test's listener asynchronously, so a refusal
// ("already running") is retried briefly
async function enableNetwork(rpc: RpcClient, deviceId: string): Promise<ApiSession> {
	const retryUntil = Date.now() + 10000;
	for (;;) {
		const response = await rpc.call('device.network.enable', {deviceId, bundleId: PLAYGROUND_PACKAGE});
		if (response.result) {
			return new ApiSession(rpc, deviceId, response.result.sessionId);
		}
		const reason = String(response.error?.data);
		if (!reason.includes('already running') || Date.now() > retryUntil) {
			throw new Error(`device.network.enable failed: ${reason}`);
		}
		await new Promise(resolve => setTimeout(resolve, 500));
	}
}

// taps the button until its request is paused, and leaves the event for the next poll.
// attaching pauses the app, and a tap right after that is sometimes dropped by ios. the
// playground shows "pending" as soon as it sends a request, so only a tap that left the
// result as it was is repeated. any other result means the request was not intercepted.
async function tapForRequest(deviceId: string, button: string, session: ApiSession, prefixes = RESULT_PREFIXES): Promise<void> {
	const before = readNetworkResult(deviceId, prefixes);
	for (let attempt = 0; attempt < 3; attempt++) {
		tapButton(deviceId, button);
		if ((await session.poll(5000)).events.length > 0) {
			return;
		}
		expect(readNetworkResult(deviceId, prefixes), `${button} was not intercepted`).toBe(before);
	}
	throw new Error(`${button} sent no request after 3 taps`);
}

function base64(text: string): string {
	return Buffer.from(text).toString('base64');
}

function bodyOf(event: FetchedEvent): Buffer {
	expect(event.error).toBeUndefined();
	return Buffer.from(event.body ?? '', 'base64');
}

const MAX_BODY_BYTES = 4 * 1024 * 1024;

type LocalServer = {
	url: string;
	// what the server got, as "METHOD path body"
	requests: string[];
	stop: () => void;
};

// a server on this machine, for what no public endpoint does. /slow never answers.
async function startLocalServer(): Promise<LocalServer> {
	const requests: string[] = [];
	const server = http.createServer((request, response) => {
		let body = '';
		request.on('data', chunk => {
			body += chunk;
		});
		request.on('end', () => {
			const url = request.url ?? '';
			requests.push(`${request.method} ${url} ${body}`.trim());
			if (url === '/slow') {
				return;
			}
			if (url === '/redirect') {
				response.writeHead(302, {location: '/gzip'}).end();
			} else if (url === '/gzip') {
				response.writeHead(200, {'content-encoding': 'gzip'}).end(gzipSync('unzipped'));
			} else if (url === '/largest' || url === '/too-large') {
				// every base64 character of these bytes is a slash, which json may escape
				response.end(Buffer.alloc(url === '/largest' ? MAX_BODY_BYTES : MAX_BODY_BYTES + 1, 0xff));
			} else {
				response.setHeader('set-cookie', ['a=1; Expires=Wed, 21 Oct 2037 07:28:00 GMT', 'b=2']);
				response.end('local');
			}
		});
	});
	await new Promise<void>(resolve => server.listen(0, '127.0.0.1', resolve));
	const {port} = server.address() as AddressInfo;
	return {
		url: `http://127.0.0.1:${port}`,
		requests,
		stop: () => {
			server.close();
			server.closeAllConnections();
		},
	};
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

async function expectResultToContain(deviceId: string, text: string, prefixes = RESULT_PREFIXES): Promise<void> {
	await eventually(() => readNetworkResult(deviceId, prefixes), `app never showed "${text}"`).toContain(text);
}

for (const platform of ['android', 'ios'] as const) {
	const buttons = BUTTONS[platform];

	test.describe(`network (${platform})`, () => {
		let device: Device | null;
		let skipReason = `no ${platform} device`;
		let isSimulator = false;

		test.beforeAll(async ({deviceType, playgroundVariant}) => {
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
			installPlayground(device.id, await downloadPlayground(platform, playgroundVariant));
		});

		// skips the test unless a device of this platform has the playground app
		function deviceOrSkip(): string {
			if (!device) {
				test.skip(true, skipReason);
				throw new Error('unreachable: test.skip throws');
			}
			return device.id;
		}

		// starts the app again and lets ktor send one request before anything attaches, so its
		// client, and on ios its URLSession, is one that existed already. the app is opened first
		// because ios cannot terminate one that is not running
		async function startWithKtor(id: string): Promise<void> {
			await showNetworkScreen(id, 'Ktor POST');
			runMobilecli(['apps', 'terminate', PLAYGROUND_PACKAGE, '--device', id]);
			await showNetworkScreen(id, 'Ktor POST');
			tapButton(id, 'Ktor POST');
			await expectResultToContain(id, `${KTOR_POST} 201`, [KTOR_POST]);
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

		test.describe('json-rpc', () => {
			let rpc: RpcClient;

			test.beforeAll(async () => {
				if (device) {
					rpc = await startRpcClient();
				}
			});

			test.afterAll(() => {
				rpc?.stop();
			});

			// runs the body with an api session on the network screen, always closing it
			async function withSession(button: string, body: (id: string, session: ApiSession) => Promise<void>): Promise<void> {
				const id = deviceOrSkip();
				await showNetworkScreen(id, button);
				const session = await enableNetwork(rpc, id);
				try {
					await body(id, session);
				} finally {
					await session.call('disable');
				}
			}

			test('enable is refused when another app is in front', async () => {
				const id = deviceOrSkip();
				await showNetworkScreen(id, buttons.get);
				const response = await rpc.call('device.network.enable', {deviceId: id, bundleId: 'com.example.other'});
				expect(response.error?.data).toBe(`app com.example.other is not in the foreground, ${PLAYGROUND_PACKAGE} is`);
			});

			test('fulfill answers the first request after enable, once', async () => {
				// with no earlier result on screen, a request that was missed cannot look like a dropped
				// tap. the app is opened first because ios cannot terminate one that is not running
				const deviceId = deviceOrSkip();
				await showNetworkScreen(deviceId, buttons.get);
				runMobilecli(['apps', 'terminate', PLAYGROUND_PACKAGE, '--device', deviceId]);
				await withSession(buttons.get, async (id, session) => {
					await tapForRequest(id, buttons.get, session);
					const event = await session.nextRequest();
					const response = {status: 200, body: base64('{"mocked":true}')};
					await session.answer(event, 'fulfill', response);
					await expectResultToContain(id, 'mocked');
					// a repeat gets the same outcome, another method does not
					await session.answer(event, 'fulfill', response);
					const other = await session.call('abort', {requestId: event.requestId});
					expect(other.error?.data).toBe(`request already has a different answer: ${event.requestId}`);
				});
			});

			test('poll returns an event again until its cursor comes back', async () => {
				await withSession(buttons.get, async (id, session) => {
					await tapForRequest(id, buttons.get, session);
					const lost = await session.poll();
					expect(lost.events).toHaveLength(1);
					const event = await session.nextRequest();
					expect(event).toEqual(lost.events[0]);
					expect((await session.poll(0)).events).toEqual([]);
					await session.answer(event, 'abort', {errorCode: 'failed'});
					await expectResultToContain(id, 'error');
				});
			});

			test('continue replaces the body, and an oversized answer can be corrected', async () => {
				await withSession(buttons.post, async (id, session) => {
					await tapForRequest(id, buttons.post, session);
					const event = await session.nextRequest();
					const oversized = await session.call('fulfill', {
						requestId: event.requestId, body: base64('x'.repeat(MAX_BODY_BYTES + 1)),
					});
					expect(oversized.error?.data).toBe('body is too large: 4194305 bytes, the limit is 4194304');
					await session.answer(event, 'continue', {body: base64('{"title":"overridden","body":"ok","userId":2}')});
					await expectResultToContain(id, 'overridden');
				});
			});

			test('fulfill with an empty body and a 404', async () => {
				await withSession(buttons.get, async (id, session) => {
					await tapForRequest(id, buttons.get, session);
					await session.answer(await session.nextRequest(), 'fulfill', {status: 404, body: ''});
					await expectResultToContain(id, `${buttons.getResult} 404`);
				});
			});

			test('disable releases a paused request and can be repeated', async () => {
				await withSession(buttons.get, async (id, session) => {
					await tapForRequest(id, buttons.get, session);
					await session.nextRequest();
					for (let i = 0; i < 2; i++) {
						expect((await session.call('disable')).result).toEqual({status: 'ok'});
					}
					await expectResultToContain(id, `${buttons.getResult} 200`);
					expect((await session.call('poll')).error?.data).toBe('network session closed');
				});
			});

			test('fetch returns the real response, and the app gets a changed one', async () => {
				await withSession(buttons.get, async (id, session) => {
					await tapForRequest(id, buttons.get, session);
					const event = await session.nextRequest();
					const real = await session.fetch(event, 'a');
					expect(real).toMatchObject({url: event.url, status: 200});
					const todo = JSON.parse(bodyOf(real).toString());
					expect(todo).toMatchObject({id: 1});
					// the app has got nothing yet
					expect(readNetworkResult(id)).toContain('pending');
					// a repeat is not sent, and so gives no second event
					await session.startFetch(event, 'a');
					expect((await session.poll(1000)).events).toEqual([]);
					await session.answer(event, 'fulfill', {
						status: real.status, headers: real.headers, body: base64(JSON.stringify({...todo, title: 'changed'})),
					});
					await expectResultToContain(id, 'changed');
				});
			});

			test('fetch sends overrides, and can be repeated', async () => {
				await withSession(buttons.post, async (id, session) => {
					await tapForRequest(id, buttons.post, session);
					const event = await session.nextRequest();
					const first = await session.fetch(event, 'a');
					expect(first.status).toBe(201);
					expect(bodyOf(first).toString()).toContain('playground');
					const second = await session.fetch(event, 'b', {body: base64('{"title":"overridden","body":"ok","userId":2}')});
					expect(bodyOf(second).toString()).toContain('overridden');
					const reused = await session.call('fetch', {requestId: event.requestId, fetchId: 'b'});
					expect(reused.error?.data).toBe('fetchId was already used for a different fetch: b');
					await session.answer(event, 'continue', {});
					await expectResultToContain(id, `${buttons.postResult} 201`);
				});
			});

			test('a POST can become a GET, in fetch and continue', async () => {
				await withSession(buttons.post, async (id, session) => {
					await tapForRequest(id, buttons.post, session);
					const event = await session.nextRequest();
					const get = {url: new URL('/todos/1', event.url).href, method: 'GET'};
					const fetched = await session.fetch(event, 'a', get);
					expect(fetched.error).toBeUndefined();
					expect(JSON.parse(bodyOf(fetched).toString())).toMatchObject({id: 1});
					await session.answer(event, 'continue', get);
					await expectResultToContain(id, 'delectus aut autem');
				});
			});

			test('a request can be answered after its fetch failed, with the largest body', async () => {
				await withSession(buttons.get, async (id, session) => {
					await tapForRequest(id, buttons.get, session);
					const event = await session.nextRequest();
					const failed = await session.fetch(event, 'a', {url: 'https://127.0.0.1:1/'});
					expect(failed.error).toBeTruthy();
					expect(failed.body).toBeUndefined();
					expect(failed.canceled).toBeUndefined();
					await session.answer(event, 'fulfill', {body: base64('fallback'.padEnd(MAX_BODY_BYTES))});
					await expectResultToContain(id, 'fallback');
				});
			});

			test('disable fails a request that was fetched', async () => {
				await withSession(buttons.get, async (id, session) => {
					await tapForRequest(id, buttons.get, session);
					await session.fetch(await session.nextRequest(), 'a');
					expect((await session.call('disable')).result).toEqual({status: 'ok'});
					await expectResultToContain(id, 'interception ended before the request was answered');
				});
			});

			test('fetch from a local server', async () => {
				const deviceId = deviceOrSkip();
				test.skip(platform !== 'ios' || !isSimulator, 'the android playground allows no http, and a real device cannot reach this server');
				const server = await startLocalServer();
				try {
					await withSession(buttons.post, async (id, session) => {
						await tapForRequest(id, buttons.post, session);
						const event = await session.nextRequest();

						const posted = await session.fetch(event, 'post', {url: `${server.url}/post`, body: base64('hello')});
						expect(bodyOf(posted).toString()).toBe('local');
						expect(posted.headers?.['Set-Cookie']).toBe('a=1; Expires=Wed, 21 Oct 2037 07:28:00 GMT, b=2');
						await session.startFetch(event, 'post', {url: `${server.url}/post`, body: base64('hello')});

						// a client that lost the reply asks again with its old cursor
						const redirect = {url: `${server.url}/redirect`, method: 'GET', body: ''};
						await session.startFetch(event, 'redirect', redirect);
						const lost = await session.poll();
						expect((await session.poll()).events).toEqual(lost.events);
						const [redirected] = lost.events;
						expect(redirected).toMatchObject({fetchId: 'redirect', url: `${server.url}/gzip`, status: 200, body: base64('unzipped')});
						expect(Object.keys(redirected.type === 'fetched' && redirected.headers || {})).not.toContain('Content-Encoding');
						expect(server.requests).toEqual(['POST /post hello', 'GET /redirect', 'GET /gzip']);
					});

					await withSession(buttons.get, async (id, session) => {
						await tapForRequest(id, buttons.get, session);
						const event = await session.nextRequest();
						for (let i = 0; i < 6; i++) {
							const largest = await session.fetch(event, `large-${i}`, {url: `${server.url}/largest`});
							expect(bodyOf(largest)).toHaveLength(MAX_BODY_BYTES);
						}
						const tooLarge = await session.fetch(event, 'too-large', {url: `${server.url}/too-large`});
						expect(tooLarge.error).toBe('response body is too large, the limit is 4194304 bytes');

						await session.startFetch(event, 'slow', {url: `${server.url}/slow`});
						await expect.poll(() => server.requests).toContain('GET /slow');
						const second = await session.call('fetch', {requestId: event.requestId, fetchId: 'other'});
						expect(second.error?.data).toBe(`a fetch is already running for request: ${event.requestId}`);
						await session.answer(event, 'fulfill', {body: base64('during a fetch')});
						await expectResultToContain(id, 'during a fetch');
					});

					await withSession(buttons.get, async (id, session) => {
						await tapForRequest(id, buttons.get, session);
						await session.startFetch(await session.nextRequest(), 'slow', {url: `${server.url}/slow`});
						runMobilecli(['apps', 'terminate', PLAYGROUND_PACKAGE, '--device', deviceId]);
						let response = await session.call('poll');
						for (let i = 0; i < 5 && !response.error; i++) {
							response = await session.call('poll', {cursor: response.result.cursor});
						}
						expect(response.error?.data).toContain('network session failed: ');
					});
				} finally {
					server.stop();
				}
			});

			test('a session refuses the cli listener, and the other way around', async () => {
				await withSession(buttons.get, async id => {
					expect(secondListenerOutput(id)).toContain('already running');
				});
				const id = deviceOrSkip();
				await withListener(id, [TODOS], async listener => {
					await pauseByTapping(id, buttons.get, listener);
					const response = await rpc.call('device.network.enable', {deviceId: id, bundleId: PLAYGROUND_PACKAGE});
					expect(response.error?.data).toContain('already running');
				});
			});

			test('ktor requests that are paused together get their own answers', async ({playgroundVariant}) => {
				const id = deviceOrSkip();
				test.skip(playgroundVariant === 'okhttp4', 'ktor needs okhttp 5');
				await startWithKtor(id);
				await withSession('Ktor GET', async (_, session) => {
					await tapForRequest(id, 'Ktor GET', session, [KTOR_GET]);
					const get = await session.nextRequest();
					await tapForRequest(id, 'Ktor POST', session, [KTOR_POST]);
					const post = await session.nextRequest();
					expect([get.method, post.method]).toEqual(['GET', 'POST']);
					expect(Buffer.from(post.body ?? '', 'base64').toString()).toContain('playground');

					await session.answer(post, 'fulfill', {status: 201, body: base64('for the post')});
					await expectResultToContain(id, `${KTOR_POST} 201 for the post`, [KTOR_POST]);
					expect(readNetworkResult(id, [KTOR_GET])).toBe(`${KTOR_GET} pending`);
					await session.answer(get, 'fulfill', {status: 404, body: base64('for the get')});
					await expectResultToContain(id, `${KTOR_GET} 404 for the get`, [KTOR_GET]);
				});
			});

			test('poll reports that the app was closed', async () => {
				await withSession(buttons.get, async (id, session) => {
					runMobilecli(['apps', 'terminate', PLAYGROUND_PACKAGE, '--device', id]);
					// events from before the app was closed may still come first
					let response = await session.call('poll');
					for (let i = 0; i < 5 && !response.error; i++) {
						response = await session.call('poll', {cursor: response.result.cursor});
					}
					expect(response.error?.data).toContain('network session failed: ');
				});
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

			// ktor knows its requests by taskIdentifier on ios, and the paused ones were counted
			// from 1 again. the GET gets 2 or 3, because the app sent a request before, so with four
			// POSTs paused one of them had the same identifier
			test('a paused ktor request is not mixed up with one that is not paused', async ({playgroundVariant}) => {
				const id = deviceOrSkip();
				test.skip(playgroundVariant === 'okhttp4', 'ktor needs okhttp 5');
				await startWithKtor(id);
				await withListener(id, ['POST **/posts'], async listener => {
					while (listener.events.length < 4) {
						await pauseByTapping(id, 'Ktor POST', listener);
					}
					tapButton(id, 'Ktor GET');
					await expectResultToContain(id, `${KTOR_GET} 200 { "userId": 1`, [KTOR_GET]);
					expect(readNetworkResult(id, [KTOR_POST])).toBe(`${KTOR_POST} pending`);
					// a tap is repeated when its request takes long to show up, so there can be more than four
					for (const [index, event] of listener.events.entries()) {
						expect(event.method).toBe('POST');
						fulfill(id, event, `answer ${index}`);
						await expectResultToContain(id, `${KTOR_POST} 200 answer ${index}`, [KTOR_POST]);
					}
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
