import { describe, it, expect, vi, afterEach } from 'vitest';
import { cleanup, fireEvent, render, screen } from '@testing-library/svelte';
import MinimalStepCard from './MinimalStepCard.svelte';
import source from './MinimalStepCard.svelte?raw';
import type { StepNode } from './flow';
import { TITLE_LINE } from './graphModel';

const field = { id: 'f1', label: 'Plan', type: 'text' as const, list: false, description: '' };
const step: StepNode = {
	id: 's1',
	title: 'Review',
	prompt: '',
	outcomes: [
		{ label: 'Approved', fields: [field] },
		{ label: 'Failed', fields: [] }
	]
} as unknown as StepNode;
const ports = [
	{ key: 'a', label: 'Approved', fail: false, x: 10 },
	{ key: 'f', label: 'Failed', fail: true, x: 50 }
];

describe('MinimalStepCard (IMM-3584)', () => {
	afterEach(cleanup);

	it('renders the kind icon, the title and the ports with labels and testids', () => {
		render(MinimalStepCard, { step, ports });
		expect(screen.getByTestId('kind-icon-prompt')).toBeTruthy();
		expect(screen.getByRole('button', { name: 'Review, Agent step' })).toBeTruthy();
		expect(screen.getByTestId('port-a').getAttribute('data-route')).toBe('a');
		expect(screen.getAllByTestId('port-label').map((n) => n.textContent)).toEqual(['Approved', 'Failed']);
	});

	it('marks the Failed port', () => {
		render(MinimalStepCard, { step, ports });
		expect(screen.getByTestId('port-f').getAttribute('data-fail')).toBe('true');
		expect(screen.getByTestId('port-a').getAttribute('data-fail')).toBeNull();
	});

	it('gives a step with no answers one unlabelled dot', () => {
		render(MinimalStepCard, { step: { ...step, outcomes: [] }, ports: [] });
		expect(screen.getAllByTestId(/^port-/)).toHaveLength(1);
		expect(screen.queryByTestId('port-label')).toBeNull();
	});

	it('selects on click and on Enter, not on a port press', async () => {
		const onselect = vi.fn();
		const onportdown = vi.fn();
		render(MinimalStepCard, { step, ports, onselect, onportdown });
		const card = screen.getByTestId('minimal-card');
		await fireEvent.click(card);
		await fireEvent.keyDown(card, { key: 'Enter' });
		expect(onselect).toHaveBeenCalledTimes(2);
		await fireEvent.pointerDown(screen.getByTestId('port-a').querySelector('.dot')!);
		expect(onportdown).toHaveBeenCalledWith('a', expect.anything());
	});

	it('shows the OUTPUTS count closed and reports the toggle', async () => {
		const ontoggleoutputs = vi.fn();
		render(MinimalStepCard, { step, ports, ontoggleoutputs });
		const toggle = screen.getByTestId('values-toggle');
		expect(toggle.getAttribute('aria-expanded')).toBe('false');
		expect(toggle.textContent).toMatch(/outputs\s*1/i);
		await fireEvent.click(toggle);
		expect(ontoggleoutputs).toHaveBeenCalledWith(true);
	});

	it('opens the values list when outputsOpen is set', () => {
		render(MinimalStepCard, { step, ports, outputsOpen: true });
		expect(screen.getByTestId('values-toggle').getAttribute('aria-expanded')).toBe('true');
		expect(screen.getByTestId('value-list')).toBeTruthy();
	});

	it('has no outputs line when the step has no values', () => {
		render(MinimalStepCard, { step: { ...step, outcomes: [] }, ports: [] });
		expect(screen.queryByTestId('minimal-outputs')).toBeNull();
	});

	it('draws the kind icon and the title gap from the shared title-line constants (IMM-3596)', () => {
		render(MinimalStepCard, { step: { ...step, title: 'Fix' }, ports });
		const icon = screen.getByTestId('kind-icon-prompt').querySelector('svg')!;
		expect(icon.getAttribute('width')).toBe(String(TITLE_LINE.icon));
		expect(screen.getByTestId('minimal-card').querySelector('.head')!.getAttribute('style')).toContain(`gap: ${TITLE_LINE.gap}px`);
		expect(screen.getByTestId('minimal-card').getAttribute('style')).toContain(`padding-inline: ${TITLE_LINE.pad}px`);
	});

	it('uses theme tokens only', () => {
		expect(source.split('<style>')[1]).not.toMatch(/#[0-9a-f]{3,8}\b|rgb\(/i);
	});
});
