import {test, expect} from './fixtures';
import * as path from 'path';
import * as fs from 'fs';
import * as os from 'os';
import * as crypto from 'crypto';

// the fs commands of one device, as each spec already drives them. every
// command throws when mobilecli reports an error.
export type FsCommands = {
	push(localPath: string, remotePath: string): void;
	pull(remotePath: string, localPath: string): void;
	mkdir(remotePath: string, parents: boolean): void;
	rm(remotePath: string, recursive: boolean): void;
	ls(remotePath: string): {name: string}[];
};

export type FsEdgeCaseTarget = {
	// null skips the tests, as the specs do when no device is attached
	deviceId(): string | null;
	// an existing, writable directory on the device; the tests work in a fresh
	// directory under it and remove it afterwards
	writableDir(): string;
	commands(): FsCommands;
};

// edge cases every platform must agree on: content is replaced, not merged; big
// files survive; and a failed command fails loudly without leaving anything behind
export function describeFsEdgeCases(target: FsEdgeCaseTarget): void {
	test.describe('fs edge cases', () => {
		let device: FsCommands;
		let remoteDir: string;
		let localDir: string;

		test.beforeAll(() => {
			if (!target.deviceId()) {
				return;
			}
			device = target.commands();
			remoteDir = `${target.writableDir()}/mobilecli-fs-edge-${Date.now()}`;
			localDir = fs.mkdtempSync(path.join(os.tmpdir(), 'mobilecli-fs-edge-'));
			device.mkdir(remoteDir, true);
		});

		test.afterAll(() => {
			if (!target.deviceId()) {
				return;
			}
			try {
				device.rm(remoteDir, true);
			} finally {
				fs.rmSync(localDir, {recursive: true, force: true});
			}
		});

		function skipWithoutDevice(): void {
			test.skip(!target.deviceId(), 'no device found');
		}

		function localFileWith(name: string, content: Buffer | string): string {
			const file = path.join(localDir, name);
			fs.writeFileSync(file, content);
			return file;
		}

		function pullToLocal(remotePath: string, name: string): Buffer {
			const file = path.join(localDir, name);
			device.pull(remotePath, file);
			return fs.readFileSync(file);
		}

		function namesIn(remotePath: string): string[] {
			return device.ls(remotePath).map(entry => entry.name);
		}

		function expectNoLocalFile(name: string): void {
			expect(fs.existsSync(path.join(localDir, name))).toBe(false);
		}

		test('overwriting a file with shorter content leaves only the new content', () => {
			skipWithoutDevice();
			const remoteFile = `${remoteDir}/overwritten.txt`;

			device.push(localFileWith('long.txt', 'a much longer first version of the file'), remoteFile);
			device.push(localFileWith('short.txt', 'short'), remoteFile);

			expect(pullToLocal(remoteFile, 'overwritten-pulled.txt').toString()).toBe('short');
		});

		test('a 5 MiB file survives a push and a pull byte for byte', () => {
			skipWithoutDevice();
			const content = crypto.randomBytes(5 * 1024 * 1024);
			const remoteFile = `${remoteDir}/big.bin`;

			device.push(localFileWith('big.bin', content), remoteFile);

			expect(pullToLocal(remoteFile, 'big-pulled.bin').equals(content)).toBe(true);
		});

		test('pulling a directory fails and writes nothing locally', () => {
			skipWithoutDevice();
			device.mkdir(`${remoteDir}/a-directory`, false);

			expect(() => device.pull(`${remoteDir}/a-directory`, path.join(localDir, 'pulled-directory'))).toThrow();
			expectNoLocalFile('pulled-directory');
		});

		test('pulling a missing file fails and writes nothing locally', () => {
			skipWithoutDevice();

			expect(() => device.pull(`${remoteDir}/missing.txt`, path.join(localDir, 'pulled-missing.txt'))).toThrow();
			expectNoLocalFile('pulled-missing.txt');
		});

		test('mkdir without parents fails when the parent is missing', () => {
			skipWithoutDevice();

			expect(() => device.mkdir(`${remoteDir}/no-parent/child`, false)).toThrow();
			expect(namesIn(remoteDir)).not.toContain('no-parent');
		});

		test('rm without recursive refuses a directory that is not empty, and keeps it', () => {
			skipWithoutDevice();
			const nonEmptyDir = `${remoteDir}/not-empty`;
			device.mkdir(nonEmptyDir, false);
			device.push(localFileWith('inside.txt', 'inside'), `${nonEmptyDir}/inside.txt`);

			expect(() => device.rm(nonEmptyDir, false)).toThrow();
			expect(namesIn(nonEmptyDir)).toContain('inside.txt');
		});

		test('rm of a missing path fails', () => {
			skipWithoutDevice();

			expect(() => device.rm(`${remoteDir}/missing.txt`, false)).toThrow();
		});

		test('rm of a file removes only that file', () => {
			skipWithoutDevice();
			device.push(localFileWith('keep.txt', 'keep'), `${remoteDir}/keep.txt`);
			device.push(localFileWith('drop.txt', 'drop'), `${remoteDir}/drop.txt`);

			device.rm(`${remoteDir}/drop.txt`, false);

			const names = namesIn(remoteDir);
			expect(names).toContain('keep.txt');
			expect(names).not.toContain('drop.txt');
		});
	});
}
