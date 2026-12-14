import { FileActionError, MAX_UPLOAD_BYTES, nameProblem, actionErrorText } from '$lib/filesManage';

/**
 * Dropping folders on the file browser (IMM-3364). Three steps: collect the
 * dropped entries synchronously (the DataTransfer is cleared after the event),
 * walk the directories, then create folders parent first and upload the files.
 * Kept apart from the component so the walk and the run can be tested alone.
 */

/** A drop over either threshold asks for a confirmation before it starts. */
export const LARGE_DROP_FILES = 500;
export const LARGE_DROP_BYTES = 1024 * 1024 * 1024;

export type Entry = {
	isFile: boolean;
	isDirectory: boolean;
	name: string;
	file?: (ok: (f: File) => void, err: (e: unknown) => void) => void;
	createReader?: () => { readEntries: (ok: (batch: Entry[]) => void, err: (e: unknown) => void) => void };
};

export type Collected = { entries: Entry[]; loose: File[]; hasDir: boolean };

/** Reads a drop's items. Call it synchronously in the drop handler, before any await. */
export function collectDrop(dt: DataTransfer | null | undefined): Collected {
	const out: Collected = { entries: [], loose: [], hasDir: false };
	for (const item of Array.from(dt?.items ?? [])) {
		if (item.kind !== 'file') continue;
		const entry = (item as DataTransferItem & { webkitGetAsEntry?: () => Entry | null }).webkitGetAsEntry?.() ?? null;
		if (entry) {
			out.entries.push(entry);
			if (entry.isDirectory) out.hasDir = true;
		} else {
			const f = item.getAsFile();
			if (f) out.loose.push(f);
		}
	}
	return out;
}

export type Plan = {
	/** Folder paths relative to the target, parents before children. */
	dirs: string[];
	files: { path: string; file: File }[];
	/** Notes for what was skipped: symlinks, unreadable entries. */
	skipped: string[];
	bytes: number;
};

const readAll = (reader: NonNullable<ReturnType<NonNullable<Entry['createReader']>>>) =>
	new Promise<Entry[]>((resolve, reject) => {
		const all: Entry[] = [];
		const next = () =>
			reader.readEntries((batch) => {
				if (batch.length === 0) resolve(all);
				else {
					all.push(...batch);
					next();
				}
			}, reject);
		next();
	});

const fileOf = (e: Entry) =>
	new Promise<File>((resolve, reject) => {
		if (!e.file) reject(new Error('not readable'));
		else e.file(resolve, reject);
	});

/** Walks the collected entries (readEntries repeatedly until an empty batch) into a plan. */
export async function walkEntries(c: Collected, signal?: AbortSignal): Promise<Plan> {
	const plan: Plan = { dirs: [], files: [], skipped: [], bytes: 0 };
	const addFile = (path: string, file: File) => {
		plan.files.push({ path, file });
		plan.bytes += file.size;
	};
	const visit = async (e: Entry, prefix: string) => {
		if (signal?.aborted) return;
		const path = prefix + e.name;
		try {
			if (e.isDirectory && e.createReader) {
				plan.dirs.push(path);
				for (const child of await readAll(e.createReader())) await visit(child, path + '/');
			} else if (e.isFile) addFile(path, await fileOf(e));
			else plan.skipped.push(`${path} (not a file or folder)`);
		} catch {
			plan.skipped.push(`${path} (unreadable or a link)`);
		}
	};
	for (const e of c.entries) await visit(e, '');
	for (const f of c.loose) addFile(f.name, f);
	return plan;
}

export const isLargeDrop = (p: Plan) => p.files.length > LARGE_DROP_FILES || p.bytes > LARGE_DROP_BYTES;

export const largeDropText = (p: Plan) =>
	`This drop holds ${p.files.length} file${p.files.length === 1 ? '' : 's'} (${(p.bytes / 1024 / 1024).toFixed(p.bytes < 10 * 1024 * 1024 ? 1 : 0)} MB). Upload it all? (Asked over ${LARGE_DROP_FILES} files or 1 GB.)`;

export type Progress = { done: number; total: number; current: string };
export type Failure = { path: string; reason: string };
export type RunResult = { done: number; total: number; failures: Failure[]; aborted: boolean };

export type RunDeps = {
	/** The folder dropped onto: '' is the top. */
	base: string;
	makeFolder: (path: string) => Promise<void>;
	upload: (path: string, file: File) => Promise<void>;
	onProgress?: (p: Progress) => void;
	signal?: AbortSignal;
};

const join = (base: string, rel: string) => (base === '' ? rel : `${base}/${rel}`);
const badName = (rel: string) => rel.split('/').map(nameProblem).find((p) => p !== '') ?? '';

/** Creates the folders (parents first), then uploads the files. A failure is listed and the rest go on. */
export async function runFolderDrop(plan: Plan, d: RunDeps): Promise<RunResult> {
	const failures: Failure[] = [];
	const failedDirs: string[] = [];
	const total = plan.files.length;
	let done = 0;
	let processed = 0;
	const note = (current: string) => d.onProgress?.({ done: processed, total, current });
	const underFailed = (p: string) => failedDirs.some((f) => p === f || p.startsWith(f + '/'));
	note('');
	for (const dir of plan.dirs) {
		if (d.signal?.aborted) break;
		const bad = badName(dir);
		if (bad !== '' || underFailed(dir)) {
			failedDirs.push(dir);
			if (bad !== '') failures.push({ path: dir, reason: bad });
			continue;
		}
		try {
			await d.makeFolder(join(d.base, dir));
		} catch (e) {
			failedDirs.push(dir);
			failures.push({ path: dir, reason: reasonOf(e, `create the folder ${dir}`) });
		}
	}
	for (const { path, file } of plan.files) {
		if (d.signal?.aborted) break;
		note(path);
		const bad = badName(path);
		if (bad !== '') failures.push({ path, reason: bad });
		else if (underFailed(path)) failures.push({ path, reason: 'its folder could not be created' });
		else if (file.size > MAX_UPLOAD_BYTES) failures.push({ path, reason: 'over the 25 MB limit' });
		else {
			try {
				await d.upload(join(d.base, path), file);
				done++;
			} catch (e) {
				if (d.signal?.aborted) break;
				failures.push({ path, reason: e instanceof FileActionError && e.status === 409 ? 'already exists, left as it is' : reasonOf(e, `upload ${path}`) });
			}
		}
		processed++;
		note(path);
	}
	return { done, total, failures, aborted: !!d.signal?.aborted };
}

const reasonOf = (e: unknown, what: string) => actionErrorText(e, what);

/** The text for the failures: the first few, then a count. */
export function failureText(fails: Failure[], max = 5): string {
	if (fails.length === 0) return '';
	const shown = fails.slice(0, max).map((f) => `${f.path}: ${f.reason}`);
	return `${fails.length} not uploaded. ${shown.join(' ')}${fails.length > max ? ` and ${fails.length - max} more.` : ''}`;
}
