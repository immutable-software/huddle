import type { WorkflowDeclaredInput } from '$lib/api/workflows';

/**
 * IMM-3528: the values a run form holds for a workflow's typed inputs. Pure code, mirroring the server's checks
 * (`checkInputValue` in server/workflow_inputs.go); the server stays the authority and its refusal is shown too.
 * Every value is text, as the API takes it: a yes/no is `true` or `false`, a number as typed.
 */
export type InputLike = Pick<WorkflowDeclaredInput, 'name' | 'required'> &
	Partial<Pick<WorkflowDeclaredInput, 'type' | 'options' | 'min' | 'max' | 'integer' | 'default'>>;

export const inputType = (i: InputLike): 'text' | 'choice' | 'number' | 'yes_no' => i.type ?? 'text';

/** The starting values of a form: each input's default, and `false` for a yes/no without one (an unticked box). */
export function initialValues(inputs: InputLike[]): Record<string, string> {
	const out: Record<string, string> = {};
	for (const i of inputs) {
		const d = i.default ?? '';
		if (d !== '') out[i.name] = d;
		else if (inputType(i) === 'yes_no') out[i.name] = 'false';
	}
	return out;
}

/** Why a value is not valid for its input, or '' when it is fine or blank (blank is a matter of `required`). */
export function valueProblem(i: InputLike, value: string): string {
	const v = value.trim();
	if (v === '') return '';
	switch (inputType(i)) {
		case 'choice':
			return (i.options ?? []).includes(v) ? '' : 'Pick one of the options';
		case 'number': {
			const n = Number(v);
			if (!Number.isFinite(n)) return 'Enter a number';
			if (i.integer && !Number.isInteger(n)) return 'Enter a whole number';
			if (i.min != null && n < i.min) return `At least ${i.min}`;
			if (i.max != null && n > i.max) return `At most ${i.max}`;
			return '';
		}
		default:
			return '';
	}
}

/** Whether the form has a blank required input without a default, or a value that is not valid. */
export function formBlocked(inputs: InputLike[], values: Record<string, string>): boolean {
	return inputs.some((i) => {
		const v = (values[i.name] ?? '').trim();
		return (i.required && v === '' && (i.default ?? '') === '') || valueProblem(i, v) !== '';
	});
}

/** The server's per-input refusals ("input "name": why; ...") by input name, to show beside the field. */
export function serverInputProblems(text: string): Record<string, string> {
	const out: Record<string, string> = {};
	for (const m of text.matchAll(/input "([a-z][a-z0-9_]*)": ([^;]+)/g)) out[m[1]] = m[2].trim();
	return out;
}
