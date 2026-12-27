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
		.map(line => line.trim().split('\t'))
		.filter(([serial, state]) => serial.startsWith('emulator-') && state === 'device')
		.map(([serial]) => serial);
	const avds = serials.map(serial => ({serial, avd: avdNameOf(serial)}));
	const match = avds.find(({avd}) => avd === device.id);
	if (!match) {
		const running = avds.map(({serial, avd}) => `${serial} is ${avd || 'an unnamed avd'}`).join(', ');
		throw new Error(`no running emulator is the avd ${device.id} (${running || 'no emulator is running'})`);
	}
	return match.serial;
}

// the avd name, read as mobilecli reads it (readAVDName in internal/devices/android.go):
// newer images give it in ro.boot.qemu.avd_name, Android 11 (api 30) only in
// ro.kernel.qemu.avd_name. 'adb emu avd name' is not used: adb 37 sends the command
// to the emulator console but prints none of its reply.
function avdNameOf(serial: string): string {
	for (const property of ['ro.boot.qemu.avd_name', 'ro.kernel.qemu.avd_name']) {
		const name = adb(['-s', serial], ['shell', 'getprop', property]).trim();
		if (name) {
			return name;
		}
	}
	return '';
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
