import {test as base} from '@playwright/test';
import type {PlaygroundVariant} from './playground';

// mirrors the values `mobilecli devices --type` accepts
export type DeviceTypeOptions = {
	deviceType: 'emulator' | 'simulator' | 'real';
	// the playground build the network tests install, undefined for the normal one
	playgroundVariant: PlaygroundVariant | undefined;
};

// lets one spec serve both the emulator and a physical handset: the playwright
// project supplies the value, so the tests never hardcode which one they target.
// worker-scoped so it is readable from test.beforeAll, not just from a test body.
export const test = base.extend<{}, DeviceTypeOptions>({
	deviceType: ['emulator', {option: true, scope: 'worker'}],
	playgroundVariant: [undefined, {option: true, scope: 'worker'}],
});

export {expect} from '@playwright/test';
