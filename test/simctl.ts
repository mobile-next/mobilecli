import {execSync} from 'child_process';
import * as os from 'os';
import * as path from 'path';
import {DatabaseSync} from 'node:sqlite';

export const AGENT_BUNDLE_ID = 'com.mobilenext.devicekit-iosUITests.xctrunner';

// The tests install the agent only when the simulator has none. `agent install`
// replaces an agent that is not the version the binary expects, and a binary
// that is not a release expects the agent of the last release: it would replace
// the agent that CI built from the same commit and put on the simulator, and the
// tests would run against old agent code.
export function isAgentInstalled(simulatorId: string): boolean {
	try {
		execSync(`xcrun simctl get_app_container "${simulatorId}" "${AGENT_BUNDLE_ID}"`, {stdio: 'ignore'});
		return true;
	} catch {
		return false;
	}
}

export function printAllLogsFromSimulator(simulatorId: string): void {
	try {
		execSync(`xcrun simctl spawn "${simulatorId}" log show -last 5m >/tmp/${simulatorId}.txt`, {
			// log show chatters on stderr; keep it out of the test report unless the command fails
			stdio: ['ignore', 'ignore', 'pipe'],
		});
	} catch (error) {
		console.warn(`Warning: Failed to print logs from simulator ${simulatorId}: ${error}`);
	}
}

export function shutdownSimulator(simulatorId: string): void {
	try {
		execSync(`xcrun simctl shutdown "${simulatorId}"`, {encoding: 'utf8'});
	} catch (error) {
		// Simulator might already be shutdown, which is fine
		console.warn(`Warning: Failed to shutdown simulator ${simulatorId}: ${error}`);
	}
}

export function terminateSimulatorApp(simulatorId: string, bundleId: string): void {
	execSync(`xcrun simctl terminate "${simulatorId}" "${bundleId}"`, {encoding: 'utf8'});
}

// undefined when the app is not running. reads `launchctl list` rather than asking
// mobilecli, which would start the agent
export function simulatorAppPid(simulatorId: string, bundleId: string): number | undefined {
	const processes = execSync(`xcrun simctl spawn "${simulatorId}" launchctl list`, {encoding: 'utf8'}).split('\n');
	const pid = processes.find(line => line.includes(`UIKitApplication:${bundleId}[`))?.split('\t')[0];
	return pid && pid !== '-' ? Number(pid) : undefined;
}

export function grantPrivacyPermission(simulatorId: string, service: string, bundleId: string): void {
	execSync(`xcrun simctl privacy "${simulatorId}" grant ${service} "${bundleId}"`, {encoding: 'utf8'});
}

// the simulator keeps privacy decisions in its own TCC database, one row per (service, app)
export function privacyServicesDecidedFor(simulatorId: string, bundleId: string): string[] {
	const tccDatabase = path.join(os.homedir(), 'Library/Developer/CoreSimulator/Devices', simulatorId, 'data/Library/TCC/TCC.db');
	const db = new DatabaseSync(tccDatabase, {readOnly: true});
	try {
		const rows = db.prepare('SELECT service FROM access WHERE client = ?').all(bundleId) as Array<{service: string}>;
		return rows.map(row => row.service);
	} finally {
		db.close();
	}
}
