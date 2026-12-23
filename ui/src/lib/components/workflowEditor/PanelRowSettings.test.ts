import { describe, it, expect, vi, afterEach } from 'vitest';
import { cleanup, fireEvent, render, screen } from '@testing-library/svelte';
import { renderOpen } from '$lib/testing/openValues';
import EditorStepPanel from './EditorStepPanel.svelte';
import MinimalStepCard from './MinimalStepCard.svelte';
import type { Flow, StepNode } from './flow';

// IMM-3601: the step panel carries what the old card's menu and row labels offered, so the minimal graph loses nothing.

const s = (id: string, extra: Partial<StepNode> = {}): StepNode => ({ id, title: id, prompt: '', outcomes: [], ...extra });
const done = { id: 'o-done', label: 'Done', fields: [] };
const again = { id: 'o-again', label: 'Try again', fields: [] };

function setup(flow: Flow, stepId: string, extra: Record<string, unknown> = {}) {
	const step = flow.rows.flatMap((r) => r.steps).find((x) => x.id === stepId)!;
	const props = {
		step,
		flow,
		onchange: vi.fn(),
		ondelete: vi.fn(),
		onclose: vi.fn(),
		onrepeat: vi.fn(),
		onrowchange: vi.fn(),
		ongiveoutcomes: vi.fn(),
		onrepeatrounds: vi.fn(),
		onrowyield: vi.fn(),
		onrowthen: vi.fn(),
		...extra
	};
	renderOpen(EditorStepPanel, { props });
	return props;
}

describe('EditorStepPanel row settings and actions (IMM-3601)', () => {
	afterEach(cleanup);

	it('offers Repeat on a step alone in its row, and Remove all outputs on one with outputs', async () => {
		const p = setup({ rows: [{ id: 'r1', steps: [s('Plan', { outcomes: [done] })] }] }, 'Plan');
		await fireEvent.click(screen.getByRole('button', { name: 'Repeat Plan' }));
		expect(p.onrepeat).toHaveBeenCalledOnce();
		await fireEvent.click(screen.getByRole('button', { name: 'Remove all outputs of Plan' }));
		expect(p.onchange).toHaveBeenCalledWith({ outcomes: [] });
	});

	it('offers no Repeat in a group and no Remove all outputs without outputs, and no group or Repeat settings alone', () => {
		setup({ rows: [{ id: 'r1', steps: [s('Plan')] }] }, 'Plan', { onrepeat: undefined });
		expect(screen.queryByRole('button', { name: 'Repeat Plan' })).toBeNull();
		expect(screen.queryByRole('button', { name: 'Remove all outputs of Plan' })).toBeNull();
		expect(screen.queryByRole('group', { name: 'How this group runs' })).toBeNull();
		expect(screen.queryByRole('group', { name: 'Repeat settings' })).toBeNull();
	});

	it("sets a parallel group's mode, its fan-in rule and its own route", async () => {
		const flow: Flow = { rows: [{ id: 'g', steps: [s('A'), s('B')] }, { id: 'r2', steps: [s('C')] }] };
		const p = setup(flow, 'A');
		expect(screen.queryByRole('button', { name: 'Repeat A' })).toBeNull();
		expect(screen.getByRole('button', { name: 'Parallel' }).getAttribute('aria-pressed')).toBe('true');
		await fireEvent.change(screen.getByRole('combobox', { name: 'Continue when' }), { target: { value: 'first' } });
		expect(p.onrowchange).toHaveBeenCalledWith('g', { waitFor: 'first' });
		expect(screen.getByRole('combobox', { name: 'Continue when' }).getAttribute('aria-describedby')).toBe('panel-wait-for-hint-g');
		await fireEvent.click(screen.getByRole('button', { name: 'Sequential' }));
		expect(p.onrowchange).toHaveBeenCalledWith('g', { mode: 'sequential', waitFor: undefined, joinYield: undefined });
		expect(screen.getByRole('button', { name: /^Output of the parallel group/ })).toBeTruthy();
		// The join yields only in a for-each's body.
		expect(screen.queryByRole('button', { name: /^Yield the join/ })).toBeNull();
	});

	it("lets a body's parallel join yield", async () => {
		const flow: Flow = { rows: [{ id: 'g', steps: [s('A'), s('B')] }] };
		const p = setup(flow, 'B', { inBody: true });
		await fireEvent.click(screen.getByRole('button', { name: 'Yield the join of A, B' }));
		expect(p.onrowyield).toHaveBeenCalledWith('g', true);
	});

	it('hides the fan-in rule on a sequential group', () => {
		setup({ rows: [{ id: 'g', steps: [s('A'), s('B')], mode: 'sequential' }] }, 'A');
		expect(screen.getByRole('button', { name: 'Sequential' }).getAttribute('aria-pressed')).toBe('true');
		expect(screen.queryByRole('combobox', { name: 'Continue when' })).toBeNull();
	});

	it("sets a Repeat's until answer and round limit, and stops repeating", async () => {
		const flow: Flow = { rows: [{ id: 'rp', steps: [s('Fix'), s('Check', { outcomes: [done, again] })], repeat: { untilOutcomeId: 'o-done' } }] };
		const p = setup(flow, 'Fix');
		await fireEvent.change(screen.getByRole('combobox', { name: 'Repeat until' }), { target: { value: 'o-again' } });
		expect(p.onrowchange).toHaveBeenCalledWith('rp', { repeat: { untilOutcomeId: 'o-again' } });
		const rounds = screen.getByRole('spinbutton', { name: 'Repeat at most, times (1 to 20)' }) as HTMLInputElement;
		expect(rounds.value).toBe('3');
		await fireEvent.change(rounds, { target: { value: '5' } });
		expect(p.onrepeatrounds).toHaveBeenCalledWith('rp', 5);
		await fireEvent.change(rounds, { target: { value: '99' } });
		expect(p.onrepeatrounds).toHaveBeenCalledTimes(1);
		expect(rounds.value).toBe('3');
		await fireEvent.click(screen.getByRole('button', { name: 'Stop repeating these 2 steps' }));
		expect(p.onrowchange).toHaveBeenCalledWith('rp', { repeat: undefined, mode: 'sequential' });
	});

	it("gives a Repeat's last step outputs when it has none", async () => {
		const p = setup({ rows: [{ id: 'rp', steps: [s('Check')], repeat: { untilOutcomeId: null } }] }, 'Check');
		expect(screen.queryByRole('combobox', { name: 'Repeat until' })).toBeNull();
		await fireEvent.click(screen.getByRole('button', { name: 'Give Check the outputs Done and Try again' }));
		expect(p.ongiveoutcomes).toHaveBeenCalledWith('rp');
	});

	it('shows the row settings read-only, with no edits, when readonly', () => {
		setup({ rows: [{ id: 'rp', steps: [s('Check', { outcomes: [done] })], repeat: { untilOutcomeId: 'o-done' } }] }, 'Check', { readonly: true });
		expect((screen.getByRole('combobox', { name: 'Repeat until' }) as HTMLSelectElement).disabled).toBe(true);
		expect(screen.queryByRole('spinbutton')).toBeNull();
		expect(screen.getByText('At most 3 times')).toBeTruthy();
		expect(screen.queryByRole('button', { name: 'Stop repeating Check' })).toBeNull();
		expect(screen.queryByRole('button', { name: 'Remove all outputs of Check' })).toBeNull();
	});
});

describe('MinimalStepCard For each (IMM-3601)', () => {
	afterEach(cleanup);

	const list = { id: 'f-list', label: 'Issues', type: 'text' as const, list: true, description: '' };
	const named = { id: 'f-named', label: 'Notes', type: 'text' as const, list: true, description: '' };
	const step = s('Plan', { outcomes: [{ id: 'o-own', label: null, fields: [list] }, { id: 'o-ok', label: 'Ok', fields: [named] }] });

	it("runs a for-each over a list of the step's own output, not of a named answer", async () => {
		const onforeach = vi.fn();
		render(MinimalStepCard, { step, ports: [], outputsOpen: true, onforeach });
		await fireEvent.click(screen.getByRole('button', { name: 'For each item of Issues' }));
		expect(onforeach).toHaveBeenCalledWith('f-list');
		expect(screen.queryByRole('button', { name: 'For each item of Notes' })).toBeNull();
	});

	it('offers no For each when read-only', () => {
		render(MinimalStepCard, { step, ports: [], outputsOpen: true, readonly: true, onforeach: vi.fn() });
		expect(screen.queryByRole('button', { name: 'For each item of Issues' })).toBeNull();
	});
});
