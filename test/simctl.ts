import {execSync} from 'child_process';
import * as os from 'os';
import * as path from 'path';
import {DatabaseSync} from 'node:sqlite';

// `agent install` replaces an agent that is not the version the binary expects.
// A binary that is not a release expects the agent of the last release, so it
// would replace the agent built from the same commit, and the tests would run
// against old agent code. CI installs this commit's agent on the simulator and
// sets MOBILECLI_E2E_KEEP_AGENT, so that the tests leave it there.
export function keepsPreinstalledAgent(): boolean {
	return process.env.MOBILECLI_E2E_KEEP_AGENT === '1';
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
