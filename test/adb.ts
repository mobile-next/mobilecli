import {execFileSync} from 'child_process';
import * as path from 'path';
import * as fs from 'fs';
import type {Device} from './types';

// mobilecli names an emulator by its avd, adb by its serial, so the tests that
// reach the device through adb need the serial of the device under test
export function adbSerialOf(device: Device): string {
	if (device.type === 'real') {
		return device.id;
	}
	const serials = adb([], ['devices']).split('\n')
		.filter(line => line.startsWith('emulator-'))
		.map(line => line.split('\t')[0]);
	const serial = serials.find(candidate => adb(['-s', candidate], ['emu', 'avd', 'name']).split('\n')[0].trim() === device.id);
	if (!serial) {
		throw new Error(`no running emulator is the avd ${device.id} (emulators: ${serials.join(', ')})`);
	}
	return serial;
}

function adbPath(): string {
	const sdk = process.env.ANDROID_HOME ?? process.env.ANDROID_SDK_ROOT;
	const bundled = sdk ? path.join(sdk, 'platform-tools', 'adb') : '';
	return bundled && fs.existsSync(bundled) ? bundled : 'adb';
}

export function adb(selector: string[], args: string[]): string {
	return execFileSync(adbPath(), [...selector, ...args], {encoding: 'utf8', stdio: ['pipe', 'pipe', 'pipe']});
}

// a command the device shell runs, reporting its exit status instead of throwing
export function adbShell(serial: string, command: string): {ok: boolean; output: string} {
	try {
		return {ok: true, output: adb(['-s', serial], ['shell', command])};
	} catch (error: any) {
		return {ok: false, output: `${error.stdout ?? ''}${error.stderr ?? ''}`};
	}
}

// a sleeping device has no display to record and no app in the foreground, so
// screenrecord and the foreground tests fail on it. waking an awake device is a no-op
export function wakeDeviceAndDismissKeyguard(serial: string): void {
	adb(['-s', serial], ['shell', 'input', 'keyevent', 'KEYCODE_WAKEUP']);
	adb(['-s', serial], ['shell', 'wm', 'dismiss-keyguard']);
}

export function isDeviceAwake(serial: string): boolean {
	return adbShell(serial, 'dumpsys power').output.includes('mWakefulness=Awake');
}

// runs body with every network packet of the emulator held back, so that a page
// takes seconds to load
export function withSlowNetwork(serial: string, body: () => void): void {
	adb(['-s', serial], ['emu', 'network', 'delay', '1000']);
	try {
		body();
	} finally {
		adb(['-s', serial], ['emu', 'network', 'delay', 'none']);
	}
}
