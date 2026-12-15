/**
 * The form model of the Volumes install-level config (IMM-3386): reading a stored config into editable state,
 * checking sizes the way the server does, building the exact JSON the existing save route takes, and placing the
 * server's refusal text on the control it is about.
 */

export type ClassRow = { name: string; on: boolean; smallest: string; largest: string; accessMode: string };

export type VolumesForm = {
	repos: { class: string; size: string };
	sessions: { class: string; size: string; accessMode: string };
	maxSize: string;
	enabled: boolean;
	/** Every class the cluster offers or the config names, ticked or not. */
	classes: ClassRow[];
	maxVolumes: string;
	orgCap: string;
	/** Whether the stored config had an `enabled` key, so turning it off writes `enabled: false` back. */
	hadEnabled: boolean;
};

export const DEFAULT_MAX_SIZE = '1Ti';
export const DEFAULT_ORG_CAP = '200Gi';
export const DEFAULT_MAX_VOLUMES = 10;

const str = (v: unknown) => (typeof v === 'string' ? v : '');
const obj = (v: unknown): Record<string, unknown> => (v && typeof v === 'object' && !Array.isArray(v) ? (v as Record<string, unknown>) : {});

/** Reads a stored config (the seeded row has only `builtin`) into form state; cluster class names not in the config are added unticked. */
export function formFromConfig(config: Record<string, unknown> | null | undefined, clusterClasses: string[] = []): VolumesForm {
	const c = obj(config);
	const b = obj(c.builtin);
	const repos = obj(b.repos);
	const sessions = obj(b.sessions);
	const rows: ClassRow[] = (Array.isArray(c.classes) ? c.classes : []).map((raw) => {
		const r = obj(raw);
		return { name: str(r.name), on: true, smallest: str(r.smallest), largest: str(r.largest), accessMode: str(r.access_mode) };
	});
	for (const n of clusterClasses) if (!rows.some((r) => r.name === n)) rows.push({ name: n, on: false, smallest: '', largest: '', accessMode: '' });
	return {
		repos: { class: str(repos.class), size: str(repos.size) },
		sessions: { class: str(sessions.class), size: str(sessions.size), accessMode: str(sessions.access_mode) },
		maxSize: str(b.max_size),
		enabled: c.enabled === true,
		classes: rows,
		maxVolumes: typeof c.max_volumes === 'number' ? String(c.max_volumes) : '',
		orgCap: str(c.org_cap),
		hadEnabled: 'enabled' in c
	};
}

/** Adds cluster classes that a later list load found, keeping what the Admin already typed. */
export function withClusterClasses(f: VolumesForm, names: string[]): VolumesForm {
	const rows = [...f.classes];
	for (const n of names) if (!rows.some((r) => r.name === n)) rows.push({ name: n, on: false, smallest: '', largest: '', accessMode: '' });
	return { ...f, classes: rows };
}

const UNITS: Record<string, number> = {
	'': 1,
	k: 1e3, M: 1e6, G: 1e9, T: 1e12, P: 1e15,
	Ki: 2 ** 10, Mi: 2 ** 20, Gi: 2 ** 30, Ti: 2 ** 40, Pi: 2 ** 50
};

/** Bytes of a Kubernetes quantity such as 50Gi, or a message saying what is wrong with it. */
export function parseSize(text: string): { bytes: number } | { error: string } {
	const m = /^(\d+(?:\.\d+)?)(Ki|Mi|Gi|Ti|Pi|k|M|G|T|P)?$/.exec(text.trim());
	if (!m) return { error: `"${text.trim()}" is not a size. Use a number and a unit, such as 50Gi.` };
	const bytes = Number(m[1]) * UNITS[m[2] ?? ''];
	if (!(bytes > 0)) return { error: 'The size must be more than zero.' };
	if (!Number.isInteger(bytes)) return { error: 'The size must be a whole number of bytes.' };
	return { bytes };
}

/** Control keys errors are placed on: `repos.size`, `sessions.class`, `max_size`, `org_cap`, `max_volumes`, `classes`, `class:<name>`. */
export type Errors = Record<string, string>;

/** Client checks that mirror the server's size rules, so an obvious mistake is shown before the save. */
export function validateForm(f: VolumesForm): Errors {
	const out: Errors = {};
	const max = parseSize(f.maxSize.trim() || DEFAULT_MAX_SIZE);
	if (f.maxSize.trim() && 'error' in max) out['max_size'] = max.error;
	const ceiling = 'bytes' in max ? max.bytes : Infinity;
	const builtinSize = (key: 'repos' | 'sessions') => {
		const v = f[key].size.trim();
		if (!v) return;
		const p = parseSize(v);
		if ('error' in p) out[`${key}.size`] = p.error;
		else if (p.bytes > ceiling) out[`${key}.size`] = `${v} is above the largest built-in size, ${f.maxSize.trim() || DEFAULT_MAX_SIZE}.`;
	};
	builtinSize('repos');
	builtinSize('sessions');
	if (f.enabled) {
		if (f.orgCap.trim()) {
			const p = parseSize(f.orgCap);
			if ('error' in p) out['org_cap'] = p.error;
		}
		if (f.maxVolumes.trim() && !/^[1-9]\d*$/.test(f.maxVolumes.trim())) out['max_volumes'] = 'Use a whole number of 1 or more.';
		for (const r of f.classes.filter((x) => x.on)) {
			const s = r.smallest.trim() ? parseSize(r.smallest) : null;
			const l = r.largest.trim() ? parseSize(r.largest) : null;
			if (s && 'error' in s) out[`class:${r.name}`] = `Smallest: ${s.error}`;
			else if (l && 'error' in l) out[`class:${r.name}`] = `Largest: ${l.error}`;
			else if (s && l && 'bytes' in s && 'bytes' in l && s.bytes > l.bytes) out[`class:${r.name}`] = `The smallest (${r.smallest.trim()}) is above the largest (${r.largest.trim()}).`;
		}
	}
	return out;
}

/**
 * The config to save, in the shape the route already takes. Empty values are left out. The stored `enabled`, `classes` and
 * `org_cap` are kept while project volumes are off, so switching them off and on again loses nothing. A ticked class with
 * no largest gets the built-in maximum, because the server needs one.
 */
export function buildConfig(f: VolumesForm): Record<string, unknown> {
	const out: Record<string, unknown> = {};
	const builtin: Record<string, unknown> = {};
	const put = (o: Record<string, unknown>, k: string, v: string) => {
		if (v.trim()) o[k] = v.trim();
	};
	const repos: Record<string, unknown> = {};
	put(repos, 'class', f.repos.class);
	put(repos, 'size', f.repos.size);
	if (Object.keys(repos).length) builtin.repos = repos;
	const sessions: Record<string, unknown> = {};
	put(sessions, 'class', f.sessions.class);
	put(sessions, 'access_mode', f.sessions.accessMode);
	put(sessions, 'size', f.sessions.size);
	if (Object.keys(sessions).length) builtin.sessions = sessions;
	put(builtin, 'max_size', f.maxSize);
	if (Object.keys(builtin).length) out.builtin = builtin;

	if (f.enabled || f.hadEnabled) out.enabled = f.enabled;
	const ticked = f.classes.filter((r) => r.on);
	if (ticked.length) {
		out.classes = ticked.map((r) => {
			const row: Record<string, unknown> = { name: r.name };
			put(row, 'access_mode', r.accessMode);
			row.largest = r.largest.trim() || f.maxSize.trim() || DEFAULT_MAX_SIZE;
			put(row, 'smallest', r.smallest);
			return row;
		});
	}
	if (f.enabled || f.orgCap.trim()) out.org_cap = f.orgCap.trim() || DEFAULT_ORG_CAP;
	if (f.maxVolumes.trim()) out.max_volumes = Number(f.maxVolumes.trim());
	return out;
}

const BUILTIN_KEY = /builtin\.(sessions|repos)\.(class|size|access_mode)/;

/**
 * Places the server's refusal on controls. Understands the validator's own sentences (`builtin.sessions.size "2Ti" is above
 * builtin.max_size 1Ti`, `class "x" smallest 5Gi is above its largest 1Gi`, `org_cap "x" is not a size`) and the schema's
 * `/pointer: keyword` form. Whatever it cannot place is returned as `rest`, shown once as a general message.
 */
export function placeServerError(text: string | null | undefined): { errors: Errors; rest: string } {
	const errors: Errors = {};
	if (!text) return { errors, rest: '' };
	const rest: string[] = [];
	for (const part of text.split(/;\s+/).map((s) => s.trim()).filter(Boolean)) {
		const add = (key: string) => (errors[key] = errors[key] ? `${errors[key]} ${part}` : part);
		let m: RegExpExecArray | null;
		if ((m = BUILTIN_KEY.exec(part))) add(`${m[1]}.${m[2]}`);
		else if (/builtin\.max_size|max_size/.test(part)) add('max_size');
		else if (/org_cap|organization.s volumes would total/.test(part)) add('org_cap');
		else if (/max_volumes/.test(part)) add('max_volumes');
		else if ((m = /^\/builtin\/(sessions|repos)\/(class|size|access_mode)\b/.exec(part))) add(`${m[1]}.${m[2]}`);
		else if (/^\/builtin\/max_size\b/.test(part)) add('max_size');
		else if (/^\/org_cap\b/.test(part)) add('org_cap');
		else if (/^\/max_volumes\b/.test(part)) add('max_volumes');
		else if ((m = /class\s+"([^"]+)"/.exec(part))) add(`class:${m[1]}`);
		else if (/^\/classes\b|a class has no name|class .*listed twice/.test(part)) add('classes');
		else rest.push(part);
	}
	return { errors, rest: rest.join('; ') };
}
