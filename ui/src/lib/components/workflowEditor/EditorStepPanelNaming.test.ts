import { describe, it, expect, vi, afterEach } from 'vitest';
import { cleanup, fireEvent, render, screen } from '@testing-library/svelte';
import { tick } from 'svelte';
import EditorStepPanel from './EditorStepPanel.svelte';
import type { Flow, StepChange, StepNode } from './flow';

// IMM-3611: + Field and + Answer put the new row into naming, and a blank gate field survives its list's toggle.
// Plain render (not renderOpen): the lists start closed, as on the page; the panel is rerendered with each change.

const plan: StepNode = { id: 's1', title: 'Plan', prompt: 'do it', outcomes: [] };
const gate: StepNode = { id: 'g1', title: 'Sign off', prompt: 'Ship?', kind: 'approval', outcomes: [{ id: 'o1', label: 'Approve', fields: [] }], showOutputs: [], gateFields: [] };
const flowOf = (s: StepNode): Flow => ({ rows: [{ id: 'r0', steps: [s] }] });

function mount(start: StepNode) {
	let current = start;
	const onchange = vi.fn();
	const props = () => ({ step: current, flow: flowOf(current), onchange, ondelete: vi.fn(), onclose: vi.fn() });
	const view = render(EditorStepPanel, props());
	onchange.mockImplementation((change: StepChange) => {
		current = { ...current, ...change };
		void view.rerender(props());
	});
	return { onchange, step: () => current };
}
const settle = async () => {
	for (let i = 0; i < 4; i++) await tick();
	await new Promise((r) => setTimeout(r, 0));
};

describe('naming a new field or answer in the step panel (IMM-3611)', () => {
	afterEach(cleanup);

	it('+ Field on a prompt step focuses the new field’s name and keeps it on Enter', async () => {
		const { step } = mount(plan);
		await fireEvent.click(screen.getByRole('button', { name: 'Add a field to Plan' }));
		await settle();
		const name = screen.getByRole('textbox', { name: 'Field name' });
		expect(document.activeElement).toBe(name);
		await fireEvent.input(name, { target: { value: 'Risk' } });
		await fireEvent.keyDown(name, { key: 'Enter' });
		expect(step().outcomes.flatMap((o) => o.fields).map((f) => f.label)).toContain('Risk');
	});

	it('+ Answer focuses the new answer’s name; Escape on an empty name removes it', async () => {
		const { step } = mount(plan);
		await fireEvent.click(screen.getByRole('button', { name: 'Add an answer to Plan' }));
		await settle();
		const name = screen.getByRole('textbox', { name: 'Output name' });
		expect(document.activeElement).toBe(name);
		await fireEvent.keyDown(name, { key: 'Escape' });
		await settle();
		expect(step().outcomes).toEqual([]);
	});

	it('+ Answer keeps a name on Enter', async () => {
		const { step } = mount(plan);
		await fireEvent.click(screen.getByRole('button', { name: 'Add an answer to Plan' }));
		await settle();
		const name = screen.getByRole('textbox', { name: 'Output name' });
		await fireEvent.input(name, { target: { value: 'Pass' } });
		await fireEvent.keyDown(name, { key: 'Enter' });
		expect(step().outcomes.map((o) => o.label)).toEqual(['Pass']);
	});

	it('+ Field on a gate focuses the new shared field’s name', async () => {
		mount(gate);
		await fireEvent.click(screen.getByRole('button', { name: '+ Field' }));
		await settle();
		expect(document.activeElement).toBe(screen.getByRole('textbox', { name: 'Field name' }));
	});

	it('keeps a blank gate field when its list is toggled, until it is named or removed', async () => {
		const { step } = mount(gate);
		await fireEvent.click(screen.getByRole('button', { name: '+ Field' }));
		await settle();
		const toggle = screen.getByTestId('values-toggle');
		await fireEvent.click(toggle);
		await fireEvent.click(toggle);
		await settle();
		expect(step().gateFields).toHaveLength(1);
		const name = screen.getByRole('textbox', { name: 'Field name' });
		await fireEvent.input(name, { target: { value: 'Risk' } });
		await fireEvent.keyDown(name, { key: 'Enter' });
		expect(step().gateFields?.map((f) => f.label)).toContain('Risk');
	});

	it('says a gate’s answers all continue to the next step, unless they route', () => {
		render(EditorStepPanel, { step: gate, flow: flowOf(gate), onchange: vi.fn(), ondelete: vi.fn(), onclose: vi.fn() });
		expect(screen.getByTestId('gate-continues').textContent).toBe('Every answer continues to the next step');
	});
});
