import {expect} from '@playwright/test';

// A device does not settle on demand: an app takes time to come to the
// foreground, a webview takes time to commit a navigation, and a screen takes
// time to draw. A fixed sleep either guesses too low and fails on a slow
// emulator, or guesses too high and pads every run.
//
// Ten attempts, one second apart, is long enough for the slowest of these and
// returns immediately when the device is ready.
const ATTEMPTS = 10;
const INTERVAL_MS = 1000;

const POLL_OPTIONS = {
	timeout: ATTEMPTS * INTERVAL_MS,
	intervals: new Array(ATTEMPTS).fill(INTERVAL_MS),
};

// What a read that threw resolves to, so the poll keeps going and a timeout
// shows the last error as the received value.
type FailedRead = {readFailed: string};

function readOrFailure<T>(read: () => T): T | FailedRead {
	try {
		return read();
	} catch (error) {
		return {readFailed: String(error)};
	}
}

// Reads the device repeatedly until the assertion chained onto it passes:
//
//   await eventually(() => foregroundPackage(id), 'settings never came up').toBe(SETTINGS_PACKAGE);
//
// The returned value is a normal expect matcher, so any assertion works. A read
// that throws, like a dump taken while an app is still starting, is retried too.
export function eventually<T>(read: () => T, message: string, timeout = POLL_OPTIONS.timeout) {
	return expect.poll(() => readOrFailure(read), {...POLL_OPTIONS, timeout, message});
}

// eventually, for a read that waits on the network (a page load on a real
// device): keeps retrying once a second for up to `seconds`.
export function eventuallyWithin<T>(seconds: number, read: () => T, message: string) {
	return expect.poll(() => readOrFailure(read), {
		timeout: seconds * INTERVAL_MS,
		intervals: new Array(seconds).fill(INTERVAL_MS),
		message,
	});
}
