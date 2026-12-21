import type { WorkflowDeclaredInput, WorkflowDeclaredInputIn } from '$lib/api/workflows';
import { steps as flowSteps, type Flow, type Row } from './flow';

/**
 * The workflow's declared inputs as the new editor holds them (IMM-3199): the values a run is started with, which a
 * step's prompt writes as `{{name}}`. Pure code, so the rules are testable without a DOM. The server's rules
 * (server/workflow_inputs.go, docs/workflows.md "Inputs"): a name `[a-z][a-z0-9_]*` of at most 40 characters, unique;
 * a label of 1 to 100 characters once trimmed; a description of at most 500; at most 20 inputs.
 */
export interface InputDraft {
	/** The editor's own id: a rename keeps it. */
	id: string;
	/** '' while a new one is being named; never saved so. */
	name: string;
	label: string;
	required: boolean;
	description: string;
	/** IMM-3528: text unless set; options only for a choice; min, max and integer only for a number. */
	type: InputType;
	options: string[];
	min: number | null;
	max: number | null;
	integer: boolean;
	/** '' is no default. */
	default: string;
}

export type InputType = 'text' | 'choice' | 'number' | 'yes_no';
export const INPUT_TYPES: { value: InputType; label: string }[] = [
	{ value: 'text', label: 'Text' },
	{ value: 'choice', label: 'Choice' },
	{ value: 'number', label: 'Number' },
	{ value: 'yes_no', label: 'Yes/no' }
];
export const MAX_INPUT_OPTIONS = 50;
export const MAX_INPUT_OPTION = 100;

export const MAX_INPUTS = 20;
export const MAX_INPUT_NAME = 40;
export const MAX_INPUT_LABEL = 100;
export const MAX_INPUT_DESCRIPTION = 500;

const NAME = /^[a-z][a-z0-9_]*$/;

let seq = 0;
const nextId = () => `input-${++seq}`;

/** A new input, required by default (owner, 2026-12-11), not yet named. */
export const newInput = (): InputDraft => ({
	id: nextId(),
	name: '',
	label: '',
	required: true,
	description: '',
	...typeless
});

const typeless = { type: 'text' as InputType, options: [] as string[], min: null, max: null, integer: false, default: '' };

/** The server's inputs as drafts, each with an editor id. */
export const fromServerInputs = (list: WorkflowDeclaredInput[] | null | undefined): InputDraft[] =>
	(list ?? []).map((i) => ({
		id: nextId(),
		name: i.name,
		label: i.label,
		required: i.required,
		description: i.description ?? '',
		type: i.type ?? 'text',
		options: [...(i.options ?? [])],
		min: i.min ?? null,
		max: i.max ?? null,
		integer: i.integer ?? false,
		default: i.default ?? ''
	}));

/** The label a name gives when none is set: `customer_name` is "Customer name". */
export function labelFromName(name: string): string {
	const words = name.replace(/_+/g, ' ').trim();
	return (words.charAt(0).toUpperCase() + words.slice(1)).slice(0, MAX_INPUT_LABEL);
}

/**
 * Why a name is refused, or '' when it is fine: the server's name rule, and unique among the other inputs. For a rename,
 * `prompts` are the placeholders the step prompts use (IMM-3199): one no input declares is refused, as renaming onto it
 * would merge the two.
 */
export function nameProblem(inputs: InputDraft[], id: string, name: string, prompts?: Set<string>): string {
	if (name.length > MAX_INPUT_NAME) return `A name is at most ${MAX_INPUT_NAME} characters`;
	if (!NAME.test(name)) return 'A name starts with a lowercase letter, then lowercase letters, digits or underscores';
	if (name === 'run') return 'run is reserved: {{run.id}} and {{run.url}} read the run';
	if (inputs.some((i) => i.id !== id && i.name === name)) return 'Another input is called that';
	if (prompts?.has(name) && !inputs.some((i) => i.name === name)) return `Prompts already use {{${name}}}`;
	return '';
}

/** The list a workflow PATCH sends: the named inputs only, each label trimmed and defaulted from the name. */
export const toServerInputs = (inputs: InputDraft[]): WorkflowDeclaredInputIn[] =>
	inputs
		.filter((i) => i.name !== '')
		.map((i) => ({
			name: i.name,
			label: i.label.trim() || labelFromName(i.name),
			required: i.required,
			description: i.description,
			// Text is left out, as a workflow saved before types has it; the typed fields only for their type.
			...(i.type !== 'text' ? { type: i.type } : {}),
			...(i.type === 'choice' ? { options: [...i.options] } : {}),
			...(i.type === 'number' && i.min !== null ? { min: i.min } : {}),
			...(i.type === 'number' && i.max !== null ? { max: i.max } : {}),
			...(i.type === 'number' && i.integer ? { integer: true } : {}),
			...(i.default !== '' ? { default: i.default } : {})
		}));

/** The text a yes/no default holds: 'true' or 'false', or '' for none. */
const YES_NO = ['true', 'false'];

/** Why a value is not a valid default (or value) for the input's type, or ''. Mirrors server/workflow_inputs.go. */
export function defaultProblem(i: InputDraft, value: string): string {
	const v = value.trim();
	if (v === '') return '';
	switch (i.type) {
		case 'choice':
			return i.options.includes(v) ? '' : 'The default must be one of the options';
		case 'yes_no':
			return YES_NO.includes(v) ? '' : 'The default is Yes or No';
		case 'number': {
			const n = Number(v);
			if (!Number.isFinite(n)) return 'The default must be a number';
			if (i.integer && !Number.isInteger(n)) return 'The default must be a whole number';
			if (i.min !== null && n < i.min) return `The default is below the minimum ${i.min}`;
			if (i.max !== null && n > i.max) return `The default is above the maximum ${i.max}`;
			return '';
		}
	}
	return '';
}

/** Why an input's type settings cannot be saved, or '' when they can: the server's 422s for options, bounds and the default. */
export function typeProblem(i: InputDraft): string {
	if (i.type === 'choice') {
		if (i.options.length < 1 || i.options.length > MAX_INPUT_OPTIONS) return `A choice takes 1 to ${MAX_INPUT_OPTIONS} options`;
		if (i.options.some((o) => o.trim() === '' || [...o].length > MAX_INPUT_OPTION)) return `Each option is 1 to ${MAX_INPUT_OPTION} characters`;
		if (new Set(i.options).size !== i.options.length) return 'An option is listed twice';
	}
	if (i.type === 'number' && i.min !== null && i.max !== null && i.min > i.max) return 'The minimum is above the maximum';
	return defaultProblem(i, i.default);
}

/** Options typed one per line or comma separated: trimmed, blanks dropped, repeats kept so the problem shows. */
export const parseOptions = (text: string): string[] =>
	text
		.split(/[\n,]/)
		.map((o) => o.trim())
		.filter((o) => o !== '');

/** The draft after its type changes: the fields of the old type go, a choice starts with one option, a default that no longer fits goes. */
export function withType(i: InputDraft, type: InputType): InputDraft {
	if (type === i.type) return i;
	const next: InputDraft = { ...i, ...typeless, type, options: type === 'choice' ? ['Option 1'] : [] };
	if (type === 'yes_no' || type === 'number') next.default = defaultProblem(next, i.default) === '' ? i.default : '';
	return next;
}

/** IMM-3199: the spaces the engine allows inside the braces: Go's `\s` (server/workflow_engine.go), not JavaScript's, which also takes NBSP and other Unicode spaces. */
const SPACE = '[\\t\\n\\f\\r ]*';
const token = (name: string) => new RegExp(`\\{\\{(${SPACE})${name}(${SPACE})\\}\\}`, 'g');

/** Whether a prompt mentions `{{name}}` as a whole token, spaces inside the braces allowed. */
export const mentions = (text: string, name: string): boolean => name !== '' && NAME.test(name) && token(name).test(text);

/**
 * A prompt with every `{{from}}` written as `{{to}}`, keeping the spaces inside the braces. Whole tokens only:
 * `{{from_more}}` and `{{steps.from...}}` are left alone. Names follow the name rule, so they need no escaping.
 */
export function renameInText(text: string, from: string, to: string): string {
	if (!NAME.test(from) || !NAME.test(to) || from === to) return text;
	return text.replace(token(from), (_m, before: string, after: string) => `{{${before}${to}${after}}}`);
}

/** The flow with an input renamed in every step's prompt (IMM-3199). Not in other workflows' input maps. */
export function renameInFlow(flow: Flow, from: string, to: string): Flow {
	const rows = renameInRows(flow.rows, from, to);
	return rows === flow.rows ? flow : { ...flow, rows };
}

/** The rows with an input renamed in every prompt, for-each bodies included (IMM-3224); the same rows when none mention it. */
function renameInRows(rows: Row[], from: string, to: string): Row[] {
	let changed = false;
	const out = rows.map((r) => {
		let rowChanged = false;
		const steps = r.steps.map((s) => {
			const prompt = renameInText(s.prompt, from, to);
			if (prompt === s.prompt) return s;
			rowChanged = true;
			return { ...s, prompt };
		});
		const body = r.forEach?.body && renameInRows(r.forEach.body, from, to);
		const bodyChanged = !!body && body !== r.forEach?.body;
		if (!rowChanged && !bodyChanged) return r;
		changed = true;
		return { ...r, steps, ...(bodyChanged ? { forEach: { ...r.forEach!, body } } : {}) };
	});
	return changed ? out : rows;
}

/**
 * IMM-3199: the renames waiting to reach the server with one more: an earlier one onto `r.from` now goes on to `r.to`
 * (one that comes back to its own name is dropped), and `r` is added last, in order.
 */
export function addRename(list: { from: string; to: string }[], r: { from: string; to: string }): { from: string; to: string }[] {
	const on = list.map((x) => (x.to === r.from ? { from: x.from, to: r.to } : x)).filter((x) => x.from !== x.to);
	return [...on, r];
}

/**
 * IMM-3199: the renames from the journal still to finish against the inputs the server declares, in order: `from` no
 * longer declared and `to` declared. Others are stale.
 */
export const pendingRenames = (list: { from: string; to: string }[], declared: string[]) =>
	list.filter((r) => r.from !== r.to && NAME.test(r.from) && NAME.test(r.to) && !declared.includes(r.from) && declared.includes(r.to));

/** IMM-3234: the old name of an input renamed to `name`, by the latest of `renames` onto it, if `ok` takes it. */
const oldName = (renames: { from: string; to: string }[], name: string, ok: (from: string) => boolean): string | null => {
	const r = [...renames].reverse().find((x) => x.to === name);
	return r && r.from !== name && NAME.test(r.from) && ok(r.from) ? r.from : null;
};

/**
 * IMM-3234: the first of the two inputs writes around the step writes (`list` the second): an input taking a name a
 * saved step still promotes (`promoted`) waits, unless the server already declares it. One renamed onto such a name is
 * kept under its old name meanwhile (so the server does not delete it), unless the steps written between promote
 * that name (`planned`) or another input has it; only then is it missing until the second write.
 */
export function firstInputs(
	list: WorkflowDeclaredInputIn[],
	declared: WorkflowDeclaredInputIn[],
	promoted: Set<string>,
	planned: Set<string>,
	renames: { from: string; to: string }[]
): WorkflowDeclaredInputIn[] {
	const out: WorkflowDeclaredInputIn[] = [];
	const taken = new Set(list.map((i) => i.name));
	for (const i of list) {
		if (!promoted.has(i.name) || declared.some((x) => x.name === i.name)) {
			out.push(i);
			continue;
		}
		const from = oldName(renames, i.name, (n) => declared.some((x) => x.name === n) && !planned.has(n) && !taken.has(n));
		if (from === null) continue;
		taken.add(from);
		out.push({ ...i, name: from });
	}
	return out;
}

/**
 * IMM-3234: the inputs a load puts back from the inputs journal (the second write's list), against the steps loaded
 * (`promoted`): each under its name, or one renamed onto a name still promoted under its old name, as firstInputs keeps
 * it; one with neither free is left out. Null when there is no journal or it gives what the server declares.
 */
export function resumeInputs(
	journalled: WorkflowDeclaredInputIn[] | null,
	declared: WorkflowDeclaredInputIn[],
	promoted: Set<string>,
	renames: { from: string; to: string }[]
): WorkflowDeclaredInputIn[] | null {
	if (journalled === null) return null;
	const out: WorkflowDeclaredInputIn[] = [];
	const taken = new Set<string>();
	for (const i of journalled) {
		const name = !promoted.has(i.name) ? i.name : oldName(renames, i.name, (n) => !promoted.has(n));
		if (name === null || taken.has(name) || !NAME.test(name)) continue;
		taken.add(name);
		out.push({ ...i, name });
	}
	return JSON.stringify(out) === JSON.stringify(declared) ? null : out;
}

const PLACEHOLDER = new RegExp(`\\{\\{${SPACE}([a-z][a-z0-9_]*)${SPACE}\\}\\}`, 'g');

/** IMM-3199: every name the step prompts write as `{{name}}`, declared as an input or not. */
export function placeholders(flow: Flow): Set<string> {
	const names = new Set<string>();
	// IMM-3224: body prompts too: a body run gets the workflow's inputs (ADR 0006 3.3).
	for (const s of flowSteps(flow)) for (const m of s.prompt.matchAll(PLACEHOLDER)) names.add(m[1]);
	return names;
}

/** The names some step's prompt mentions: an input not among them is shown as unused. */
export function usedInputs(flow: Flow, inputs: InputDraft[]): Set<string> {
	const prompts = flowSteps(flow).map((s) => s.prompt);
	return new Set(inputs.filter((i) => prompts.some((p) => mentions(p, i.name))).map((i) => i.name));
}
