import { describe, expect, it, vi } from 'vitest';
import { FileActionError } from '$lib/filesManage';
import { collectDrop, walkEntries, isLargeDrop, runFolderDrop, failureText, LARGE_DROP_FILES, LARGE_DROP_BYTES, type Entry, type Plan } from './folderDrop';

const file = (name: string, size = 1) => new File([new Uint8Array(size)], name);
const fe = (name: string, size = 1): Entry => ({ isFile: true, isDirectory: false, name, file: (ok) => ok(file(name, size)) });
const de = (name: string, kids: Entry[], batch = 2): Entry => ({
	isFile: false,
	isDirectory: true,
	name,
	createReader: () => {
		let i = 0;
		return {
			readEntries: (ok) => {
				const b = kids.slice(i, i + batch);
				i += batch;
				ok(b);
			}
		};
	}
});

describe('walkEntries', () => {
	it('reads every batch until an empty one and maps paths', async () => {
		const tree = de('top', [fe('a'), fe('b'), fe('c'), de('sub', [fe('d'), fe('e'), fe('f')]), de('empty', [])]);
		const plan = await walkEntries({ entries: [tree], loose: [file('x')], hasDir: true });
		expect(plan.files.map((f) => f.path)).toEqual(['top/a', 'top/b', 'top/c', 'top/sub/d', 'top/sub/e', 'top/sub/f', 'x']);
		expect(plan.dirs).toEqual(['top', 'top/sub', 'top/empty']);
	});
	it('notes unreadable entries and goes on', async () => {
		const bad: Entry = { isFile: true, isDirectory: false, name: 'link', file: (_ok, err) => err(new Error('x')) };
		const plan = await walkEntries({ entries: [de('t', [bad, fe('ok')])], loose: [], hasDir: true });
		expect(plan.files.map((f) => f.path)).toEqual(['t/ok']);
		expect(plan.skipped[0]).toContain('t/link');
	});
});

describe('collectDrop', () => {
	it('takes entries synchronously from the items', () => {
		const dir = de('d', []);
		const dt = { items: [{ kind: 'file', webkitGetAsEntry: () => dir, getAsFile: () => null }, { kind: 'file', webkitGetAsEntry: () => null, getAsFile: () => file('l') }, { kind: 'string' }] } as unknown as DataTransfer;
		const c = collectDrop(dt);
		expect(c.hasDir).toBe(true);
		expect(c.entries).toEqual([dir]);
		expect(c.loose.map((f) => f.name)).toEqual(['l']);
	});
});

const planOf = (dirs: string[], paths: string[]): Plan => ({ dirs, files: paths.map((p) => ({ path: p, file: file('f') })), skipped: [], bytes: paths.length });

describe('runFolderDrop', () => {
	it('creates folders parent first, under base, then uploads with progress', async () => {
		const calls: string[] = [];
		const prog: number[] = [];
		const r = await runFolderDrop(planOf(['t', 't/s'], ['t/a', 't/s/b']), {
			base: 'root',
			makeFolder: async (p) => void calls.push('mk ' + p),
			upload: async (p) => void calls.push('up ' + p),
			onProgress: (p) => prog.push(p.done)
		});
		expect(calls).toEqual(['mk root/t', 'mk root/t/s', 'up root/t/a', 'up root/t/s/b']);
		expect(prog.at(-1)).toBe(2);
		expect(r).toMatchObject({ done: 2, total: 2, failures: [] });
	});
	it('lists per-file failures and continues; a failed folder skips its files', async () => {
		const upload = vi.fn(async (p: string) => {
			if (p === 't/a') throw new FileActionError(500, 'op', undefined, null);
			if (p === 't/dup') throw new FileActionError(409, 'op', undefined, null);
		});
		const r = await runFolderDrop(planOf(['t', 'u'], ['t/a', 't/dup', 't/c', 'u/z']), {
			base: '',
			makeFolder: async (p) => {
				if (p === 'u') throw new FileActionError(403, 'op', undefined, null);
			},
			upload
		});
		expect(r.done).toBe(1);
		expect(r.failures.map((f) => f.path).sort()).toEqual(['t/a', 't/dup', 'u', 'u/z']);
		expect(upload).toHaveBeenCalledTimes(3);
		expect(failureText(r.failures)).toContain('4 not uploaded');
	});
	it('refuses bad names and oversize files without uploading them', async () => {
		const big = new File([new Uint8Array(1)], 'big');
		Object.defineProperty(big, 'size', { value: 26 * 1024 * 1024 });
		const upload = vi.fn(async () => {});
		const plan: Plan = { dirs: [], files: [{ path: 'big', file: big }, { path: 'a\\b', file: file('b') }], skipped: [], bytes: 0 };
		const r = await runFolderDrop(plan, { base: '', makeFolder: async () => {}, upload });
		expect(upload).not.toHaveBeenCalled();
		expect(r.failures).toHaveLength(2);
	});
});

describe('isLargeDrop', () => {
	it('asks over 500 files or 1 GB', () => {
		const p = (n: number, bytes: number): Plan => ({ dirs: [], files: Array.from({ length: n }, () => ({ path: 'a', file: file('a') })), skipped: [], bytes });
		expect(isLargeDrop(p(LARGE_DROP_FILES, 0))).toBe(false);
		expect(isLargeDrop(p(LARGE_DROP_FILES + 1, 0))).toBe(true);
		expect(isLargeDrop(p(1, LARGE_DROP_BYTES + 1))).toBe(true);
	});
});
