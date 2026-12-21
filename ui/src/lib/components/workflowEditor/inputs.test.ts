import { describe, it, expect } from 'vitest';
import type { Flow } from './flow';
import { addRename, defaultProblem, fromServerInputs, parseOptions, typeProblem, withType, labelFromName, mentions, nameProblem, newInput, pendingRenames, placeholders, renameInFlow, renameInText, toServerInputs, usedInputs, type InputDraft } from './inputs';
import { storedRenames } from './serverFlow';

const input = (name: string, extra: Partial<InputDraft> = {}): InputDraft => ({ ...newInput(), name, label: labelFromName(name), ...extra });

const flowOf = (...prompts: string[]): Flow => ({
	rows: prompts.map((prompt, i) => ({ id: `r${i}`, steps: [{ id: `s${i}`, title: `Step ${i}`, prompt, outcomes: [] }] }))
});

describe('workflow inputs in the new editor (IMM-3199)', () => {
	it('renames whole tokens only, keeping spaces inside the braces', () => {
		expect(renameInText('Hi {{old}} and {{ old }} and {{old  }}', 'old', 'new')).toBe('Hi {{new}} and {{ new }} and {{new  }}');
		expect(renameInText('{{old_name}} {{gold}} {{old.x}} {{steps.old.output.a}} {old} {{{old}}}', 'old', 'new')).toBe(
			'{{old_name}} {{gold}} {{old.x}} {{steps.old.output.a}} {old} {{{new}}}'
		);
		expect(renameInText('no change', 'old', 'new')).toBe('no change');
	});

	it('rewrites every step prompt of the flow and leaves other rows as they were', () => {
		const flow = flowOf('Fix {{issue}}', 'Nothing here', 'Again {{ issue }}');
		const next = renameInFlow(flow, 'issue', 'ticket');
		expect(next.rows.map((r) => r.steps[0].prompt)).toEqual(['Fix {{ticket}}', 'Nothing here', 'Again {{ ticket }}']);
		expect(next.rows[1]).toBe(flow.rows[1]);
		expect(renameInFlow(flow, 'other', 'x')).toBe(flow);
	});

	it('knows which inputs a prompt uses', () => {
		const flow = flowOf('Fix {{ issue }} for {{customer_name}}', '{{steps.repo.output.url}}');
		expect([...usedInputs(flow, [input('issue'), input('customer'), input('repo'), input('customer_name')])].sort()).toEqual(['customer_name', 'issue']);
		expect(mentions('{{issue_id}}', 'issue')).toBe(false);
	});

	it('lists the placeholders the prompts write, declared or not', () => {
		const flow = flowOf('Fix {{ issue }} in {{repo}}', '{{steps.plan.output.x}} {{Bad}} {{\u00a0nbsp}}');
		expect([...placeholders(flow)].sort()).toEqual(['issue', 'repo']);
		const list = [input('issue')];
		expect(nameProblem(list, list[0].id, 'repo', placeholders(flow))).toBe('Prompts already use {{repo}}');
		expect(nameProblem(list, list[0].id, 'issue', placeholders(flow))).toBe('');
		expect(nameProblem(list, list[0].id, 'run', placeholders(flow))).toMatch(/reserved/);
		expect(nameProblem(list, list[0].id, 'repo')).toBe('');
	});

	it('takes only the spaces the engine takes inside the braces, not a no-break space', () => {
		expect(mentions('{{\tissue\n}}', 'issue')).toBe(true);
		expect(mentions('{{\u00a0issue}}', 'issue')).toBe(false);
		expect(renameInText('{{\u00a0issue}} {{\fissue\r}}', 'issue', 'ticket')).toBe('{{\u00a0issue}} {{\fticket\r}}');
	});

	it('defaults a label from the name', () => {
		expect(labelFromName('customer_name')).toBe('Customer name');
		expect(labelFromName('a')).toBe('A');
	});

	it('refuses a name the server would, or another input has', () => {
		const list = [input('issue'), input('repo')];
		expect(nameProblem(list, list[0].id, 'issue')).toBe('');
		expect(nameProblem(list, list[0].id, 'repo')).toBe('Another input is called that');
		expect(nameProblem(list, list[0].id, 'Repo')).not.toBe('');
		expect(nameProblem(list, list[0].id, '1st')).not.toBe('');
		expect(nameProblem(list, list[0].id, 'has space')).not.toBe('');
		expect(nameProblem(list, list[0].id, 'a'.repeat(40))).toBe('');
		expect(nameProblem(list, list[0].id, 'a'.repeat(41))).not.toBe('');
	});

	it('sends the named inputs only, labels trimmed or defaulted, and reads the server list back', () => {
		const list = [input('issue', { label: '  The issue ', required: false, description: 'Which one' }), input(''), input('customer_name', { label: '' })];
		expect(toServerInputs(list)).toEqual([
			{ name: 'issue', label: 'The issue', required: false, description: 'Which one' },
			{ name: 'customer_name', label: 'Customer name', required: true, description: '' }
		]);
		const back = fromServerInputs([{ name: 'issue', label: 'Issue', required: true, description: '' }]);
		expect(back).toEqual([{ id: expect.any(String), name: 'issue', label: 'Issue', required: true, description: '', type: 'text', options: [], min: null, max: null, integer: false, default: '' }]);
		expect(fromServerInputs(null)).toEqual([]);
	});

	it('makes new inputs required', () => {
		expect(newInput().required).toBe(true);
	});

	it('chains renames waiting to save, in order', () => {
		expect(addRename([], { from: 'a', to: 'b' })).toEqual([{ from: 'a', to: 'b' }]);
		expect(addRename([{ from: 'a', to: 'b' }], { from: 'b', to: 'c' })).toEqual([
			{ from: 'a', to: 'c' },
			{ from: 'b', to: 'c' }
		]);
		expect(addRename([{ from: 'a', to: 'b' }], { from: 'b', to: 'a' })).toEqual([{ from: 'b', to: 'a' }]);
	});

	it('keeps only journalled renames still to finish against the declared inputs', () => {
		const list = [
			{ from: 'issue', to: 'ticket' },
			{ from: 'repo', to: 'project' },
			{ from: 'old', to: 'gone' }
		];
		expect(pendingRenames(list, ['ticket', 'repo'])).toEqual([{ from: 'issue', to: 'ticket' }]);
	});

	it('journals renames in storage, and none when storage is blocked', () => {
		const held = new Map<string, string>();
		const storage = { getItem: (k: string) => held.get(k) ?? null, setItem: (k: string, v: string) => void held.set(k, v), removeItem: (k: string) => void held.delete(k) };
		const journal = storedRenames('wf', storage);
		journal.write([{ from: 'a', to: 'b' }]);
		expect(storedRenames('wf', storage).read()).toEqual([{ from: 'a', to: 'b' }]);
		journal.write([]);
		expect(held.size).toBe(0);
		held.set('huddle.workflowEditor.renameJournal.wf', '{"not":"a list"}');
		expect(journal.read()).toEqual([]);
		const blocked = () => {
			throw new DOMException('blocked', 'SecurityError');
		};
		const off = { getItem: blocked, setItem: blocked, removeItem: blocked };
		expect(storedRenames('wf', off).read()).toEqual([]);
		expect(() => storedRenames('wf', off).write([{ from: 'a', to: 'b' }])).not.toThrow();
	});
});

describe('inputs in for-each bodies (IMM-3224)', () => {
	const nested = (): Flow => ({
		rows: [
			{ id: 'r0', steps: [{ id: 's0', title: 'Top', prompt: 'Use {{repo}}', outcomes: [] }] },
			{
				id: 'r1',
				steps: [],
				forEach: { stepId: 's0', fieldId: 'f', concurrency: 1, workflowId: null, inputMap: {}, name: 'Each', body: [{ id: 'r2', steps: [{ id: 's2', title: 'Body', prompt: 'In {{branch}} of {{repo}}', outcomes: [] }] }] }
			}
		]
	});

	it('reads prompts in bodies for placeholders and used inputs', () => {
		expect([...placeholders(nested())].sort()).toEqual(['branch', 'repo']);
		expect([...usedInputs(nested(), [input('branch'), input('other')])]).toEqual(['branch']);
	});

	it('renames an input in body prompts, and leaves a flow that does not mention it as it is', () => {
		const f = nested();
		const renamed = renameInFlow(f, 'repo', 'repository');
		expect(renamed.rows[1].forEach!.body![0].steps[0].prompt).toBe('In {{branch}} of {{repository}}');
		expect(renamed.rows[0].steps[0].prompt).toBe('Use {{repository}}');
		expect(renameInFlow(f, 'nothing', 'else')).toBe(f);
		// Only the body mentions it: the top row is the same object.
		const onlyBody = renameInFlow(f, 'branch', 'ref');
		expect(onlyBody.rows[0]).toBe(f.rows[0]);
		expect(onlyBody.rows[1].forEach!.body![0].steps[0].prompt).toBe('In {{ref}} of {{repo}}');
	});
});

describe('typed inputs (IMM-3528)', () => {
	it('sends text as before and the typed fields only for their type', () => {
		expect(toServerInputs([input('a')])).toEqual([{ name: 'a', label: 'A', required: true, description: '' }]);
		const choice = input('sev', { type: 'choice', options: ['blocker', 'nit'], default: 'nit' });
		const number = input('n', { type: 'number', min: 1, max: 5, integer: true, default: '2' });
		expect(toServerInputs([choice, number, input('d', { type: 'yes_no', default: 'true' })])).toEqual([
			{ name: 'sev', label: 'Sev', required: true, description: '', type: 'choice', options: ['blocker', 'nit'], default: 'nit' },
			{ name: 'n', label: 'N', required: true, description: '', type: 'number', min: 1, max: 5, integer: true, default: '2' },
			{ name: 'd', label: 'D', required: true, description: '', type: 'yes_no', default: 'true' }
		]);
		// Fields of another type are not sent.
		expect(toServerInputs([input('x', { options: ['stale'], min: 3 })])[0]).not.toHaveProperty('options');
	});

	it('reads the server’s typed inputs back to what it sent', () => {
		const sent = toServerInputs([input('n', { type: 'number', min: 1, integer: true, default: '2' })]);
		const back = fromServerInputs(sent.map((i) => ({ ...i, required: i.required ?? false, description: i.description ?? '', type: i.type ?? 'text' })));
		expect(back[0]).toMatchObject({ type: 'number', min: 1, max: null, integer: true, default: '2' });
		expect(toServerInputs(back)).toEqual(sent);
		// A workflow saved before types has none.
		expect(fromServerInputs([{ name: 'a', label: 'A', required: true, description: '' }])[0]).toMatchObject({ type: 'text', options: [], default: '' });
	});

	it('finds the problems the server refuses', () => {
		const choice = (o: string[], d = '') => input('c', { type: 'choice', options: o, default: d });
		expect(typeProblem(choice([]))).toContain('1 to 50');
		expect(typeProblem(choice(['a', 'a']))).toContain('twice');
		expect(typeProblem(choice(['a'], 'b'))).toContain('one of the options');
		expect(typeProblem(choice(['a'], 'a'))).toBe('');
		expect(typeProblem(input('n', { type: 'number', min: 3, max: 1 }))).toContain('above the maximum');
		expect(defaultProblem(input('n', { type: 'number', integer: true }), '1.5')).toContain('whole');
		expect(defaultProblem(input('n', { type: 'number' }), 'x')).toContain('number');
		expect(defaultProblem(input('d', { type: 'yes_no' }), 'maybe')).toContain('Yes or No');
		expect(defaultProblem(input('t'), 'anything')).toBe('');
	});

	it('parses options one per line or comma separated, and resets settings on a type change', () => {
		expect(parseOptions('a\n b ,c,, \n')).toEqual(['a', 'b', 'c']);
		const n = withType(input('x', { type: 'choice', options: ['a'], default: 'a' }), 'number');
		expect(n).toMatchObject({ type: 'number', options: [], default: '' });
		expect(withType(input('x', { type: 'number', default: '3' }), 'number').default).toBe('3');
		expect(withType(input('x'), 'choice').options).toEqual(['Option 1']);
	});
});
