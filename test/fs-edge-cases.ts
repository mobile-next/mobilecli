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
	commands(): FsCommands | null;
	// an existing, writable directory on the device; the tests work in a fresh
	// directory under it and remove it afterwards
	writableDir(): string;
};

// edge cases every platform must agree on: content is replaced, not merged; big
// files survive; and a failed command fails loudly without leaving anything behind
export function describeFsEdgeCases(target: FsEdgeCaseTarget): void {
	test.describe('fs edge cases', () => {
		let device: FsCommands | null = null;
		let remoteDir: string | null = null;
		let localDir: string | null = null;

		test.beforeAll(() => {
			localDir = fs.mkdtempSync(path.join(os.tmpdir(), 'mobilecli-fs-edge-'));
			device = target.commands();
			if (!device) {
				return;
			}
			remoteDir = `${target.writableDir()}/mobilecli-fs-edge-${Date.now()}`;
			device.mkdir(remoteDir, true);
		});

		// a setup that failed partway leaves nothing to remove on the device, and
		// must not hide its own error behind a cleanup error
		test.afterAll(() => {
			try {
				if (device && remoteDir) {
					device.rm(remoteDir, true);
				}
			} finally {
				if (localDir) {
					fs.rmSync(localDir, {recursive: true, force: true});
				}
			}
		});

		function skipWithoutDevice(): void {
			test.skip(!device, 'no device found');
		}

		// every test calls skipWithoutDevice() first, so past it the device is set up
		function onDevice(): FsCommands {
			if (!device || !remoteDir) {
				throw new Error('fs edge cases ran without a device');
			}
			return device;
		}

		function remoteRoot(): string {
			if (!remoteDir) {
				throw new Error('fs edge cases ran without a remote directory');
			}
			return remoteDir;
		}

		function remotePath(name: string): string {
			return `${remoteRoot()}/${name}`;
		}

		function localPath(name: string): string {
			if (!localDir) {
				throw new Error('fs edge cases ran without a local directory');
			}
			return path.join(localDir, name);
		}

		function localFileWith(name: string, content: Buffer | string): string {
			const file = localPath(name);
			fs.writeFileSync(file, content);
			return file;
		}

		function pullToLocal(remotePath: string, name: string): Buffer {
			const file = localPath(name);
			onDevice().pull(remotePath, file);
			return fs.readFileSync(file);
		}

		function namesIn(remotePath: string): string[] {
			return onDevice().ls(remotePath).map(entry => entry.name);
		}

		function expectNoLocalFile(name: string): void {
			expect(fs.existsSync(localPath(name))).toBe(false);
		}

		test('overwriting a file with shorter content leaves only the new content', () => {
			skipWithoutDevice();
			const remoteFile = remotePath('overwritten.txt');

			onDevice().push(localFileWith('long.txt', 'a much longer first version of the file'), remoteFile);
			onDevice().push(localFileWith('short.txt', 'short'), remoteFile);

			expect(pullToLocal(remoteFile, 'overwritten-pulled.txt').toString()).toBe('short');
		});

		test('a 5 MiB file survives a push and a pull byte for byte', () => {
			skipWithoutDevice();
			const content = crypto.randomBytes(5 * 1024 * 1024);
			const remoteFile = remotePath('big.bin');

			onDevice().push(localFileWith('big.bin', content), remoteFile);

			expect(pullToLocal(remoteFile, 'big-pulled.bin').equals(content)).toBe(true);
		});

		test('pulling a directory fails and writes nothing locally', () => {
			skipWithoutDevice();
			onDevice().mkdir(remotePath('a-directory'), false);

			expect(() => onDevice().pull(remotePath('a-directory'), localPath('pulled-directory'))).toThrow();
			expectNoLocalFile('pulled-directory');
		});

		test('pulling a missing file fails and writes nothing locally', () => {
			skipWithoutDevice();

			expect(() => onDevice().pull(remotePath('missing.txt'), localPath('pulled-missing.txt'))).toThrow();
			expectNoLocalFile('pulled-missing.txt');
		});

		test('mkdir without parents fails when the parent is missing', () => {
			skipWithoutDevice();

			expect(() => onDevice().mkdir(remotePath('no-parent/child'), false)).toThrow();
			expect(namesIn(remoteRoot())).not.toContain('no-parent');
		});

		test('rm without recursive keeps a directory and its contents', () => {
			skipWithoutDevice();
			const nonEmptyDir = remotePath('not-empty');
			onDevice().mkdir(nonEmptyDir, false);
			onDevice().push(localFileWith('inside.txt', 'inside'), `${nonEmptyDir}/inside.txt`);

			expect(() => onDevice().rm(nonEmptyDir, false)).toThrow();
			expect(namesIn(nonEmptyDir)).toContain('inside.txt');
		});

		test('rm of a missing path fails', () => {
			skipWithoutDevice();

			expect(() => onDevice().rm(remotePath('missing.txt'), false)).toThrow();
		});

		test('rm of a file removes only that file', () => {
			skipWithoutDevice();
			onDevice().push(localFileWith('keep.txt', 'keep'), remotePath('keep.txt'));
			onDevice().push(localFileWith('drop.txt', 'drop'), remotePath('drop.txt'));

			onDevice().rm(remotePath('drop.txt'), false);

			const names = namesIn(remoteRoot());
			expect(names).toContain('keep.txt');
			expect(names).not.toContain('drop.txt');
		});
	});
}
