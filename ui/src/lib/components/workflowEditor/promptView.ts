import { classify, parsePrompt, slugName, type PlaceholderKind, type PromptHelp, type PromptPart } from './prompts';
import type { ValueOption } from '$lib/workflowValues';

/**
 * IMM-3589: what a step's prompt shows of itself, shared by StepCard and EditorStepPanel (PromptEditor, PromptChips):
 * the prompt as text and chips, each chip's tooltip and spoken reason, the invalid tokens with the name each can become,
 * and the valid names no input declares. Pure: the page's PROMPT_HELP gives it what the step can see (none: nothing).
 */
export type ViewPart = { text: string } | { raw: string; token: string; start: number; end: number; kind: PlaceholderKind };

export interface PromptView {
	values: ValueOption[];
	parts: ViewPart[];
	chipTitle(kind: PlaceholderKind, token: string): string;
	chipReason(kind: PlaceholderKind, token: string): string;
	/** Each invalid token once, with the name it can become. */
	fixes: (readonly [string, string])[];
	/** Valid names no input declares (IMM-3200); a name is created when the prompt that writes it is committed. */
	undeclared: string[];
}

export const CHIP: Record<PlaceholderKind, string> = { input: 'input', step: 'value', variable: 'variable', new: 'bad', unknown: 'bad', invalid: 'bad' };

/** IMM-3226: what a for-each's item token is: the item, a field of it, or its place in the list. */
const itemTitle = (token: string) => (token === 'item_index' ? 'The place of the item in the for-each’s list, from 0' : token === 'item' ? 'The for-each’s item this run is for' : token.startsWith('item.') ? `${token.slice(5)} of the for-each’s item` : null);

export function promptView(prompt: string, stepId: string, help: PromptHelp | undefined): PromptView {
	const values = help ? help.values(stepId) : [];
	// IMM-3234: every variable's name, so one this step can't read is flagged rather than taken for a new input.
	const allVariables = help?.variableNames?.() ?? new Set<string>();
	const scope = { inputs: values.filter((v) => v.source === 'input').map((v) => v.path), values, variables: allVariables };
	const parts: ViewPart[] = parsePrompt(prompt).map((p: PromptPart) => {
		if (!('raw' in p)) return p;
		const kind: PlaceholderKind = classify(p.token, scope);
		return { ...p, kind: kind === 'new' ? ('unknown' as const) : kind };
	});
	/** IMM-3234: a variable chip's tooltip: which step's output it is. */
	const variableTitle = (token: string) => `Variable ${token}: ${values.find((v) => v.source === 'variable' && v.path === token)?.label ?? 'an earlier step’s output'}`;
	const chipTitle = (kind: PlaceholderKind, token: string) =>
		kind === 'input'
			? `Input ${token}`
			: kind === 'variable'
				? variableTitle(token)
				: kind === 'step'
					? (itemTitle(token) ?? `A value of an earlier step`)
					: kind === 'invalid'
						? 'Not an input name'
						: token.startsWith('steps.')
							? 'No earlier step has this value'
							: allVariables.has(token)
								? `Variable ${token} is set by a step that does not run before this one`
								: `No input is called ${token}`;
	/** IMM-3200: a red chip's reason as text, not only in `title`, for a screen reader. IMM-3234: and a variable chip's. */
	const chipReason = (kind: PlaceholderKind, token: string) =>
		kind === 'variable' ? '(variable)' : kind === 'invalid' ? '(not an input name)' : kind === 'unknown' ? (token.startsWith('steps.') ? '(not an earlier step’s value)' : allVariables.has(token) ? '(a variable this step can’t read)' : '(not an input)') : '';
	const fixes = [...new Map(parts.flatMap((p) => ('raw' in p && p.kind === 'invalid' && slugName(p.token) !== '' ? [[p.token, slugName(p.token)] as const] : []))).entries()];
	const undeclared = [...new Set(parts.flatMap((p) => ('raw' in p && p.kind === 'unknown' && !p.token.startsWith('steps.') && !allVariables.has(p.token) ? [p.token] : [])))];
	return { values, parts, chipTitle, chipReason, fixes, undeclared };
}
