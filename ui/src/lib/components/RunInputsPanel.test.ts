import { afterEach, describe, expect, it } from 'vitest';
import { cleanup, fireEvent, render, screen, within } from '@testing-library/svelte';
import RunInputsPanel, { inputText, isLong } from './RunInputsPanel.svelte';

// IMM-3549: the run's inputs as a collapsed "Inputs (N)" toggle whose panel floats over the graph.
afterEach(cleanup);

const declared = [
	{ name: 'epic', label: 'Epic', type: 'text' },
	{ name: 'merge', label: 'Merge', type: 'yes_no' },
	{ name: 'passes', label: 'Max passes', type: 'number' },
	{ name: 'notes', label: 'Notes', type: 'text' }
];
const long = 'Keep the migration for the run history table in its own PR, and ask before merging anything.';
const inputs = { epic: 'IMM-3512', merge: 'true', passes: '20', notes: long, extra: '' };

describe('RunInputsPanel', () => {
	it('starts collapsed, as a toggle that counts the inputs', () => {
		render(RunInputsPanel, { inputs, declared });
		const toggle = screen.getByRole('button', { name: /^Inputs/ });
		expect(toggle.textContent?.replace(/\s+/g, ' ').trim()).toBe('Inputs (5)');
		expect(toggle.getAttribute('aria-expanded')).toBe('false');
		expect(screen.getByTestId('run-inputs-panel').hidden).toBe(true);
	});

	it('opens and closes on the toggle, and closes on Escape', async () => {
		render(RunInputsPanel, { inputs, declared });
		const toggle = screen.getByRole('button', { name: /^Inputs/ });
		await fireEvent.click(toggle);
		expect(toggle.getAttribute('aria-expanded')).toBe('true');
		const panel = screen.getByRole('region', { name: 'Inputs of the run' });
		expect(panel.hidden).toBe(false);
		await fireEvent.click(toggle);
		expect(panel.hidden).toBe(true);
		await fireEvent.click(toggle);
		await fireEvent.keyDown(panel, { key: 'Escape' });
		expect(panel.hidden).toBe(true);
	});

	it('lists label: value rows in the declared order, a yes/no as Yes, an undeclared value by its name', async () => {
		render(RunInputsPanel, { inputs, declared });
		await fireEvent.click(screen.getByRole('button', { name: /^Inputs/ }));
		const panel = screen.getByTestId('run-inputs-panel');
		expect([...panel.querySelectorAll('dt')].map((d) => d.textContent)).toEqual(['Epic', 'Merge', 'Max passes', 'Notes', 'extra']);
		expect(screen.getAllByTestId('run-input-value').map((v) => v.textContent)).toEqual(['IMM-3512', 'Yes', '20', long, '(empty)']);
	});

	it('cuts a long value to one line with "more", which shows it whole', async () => {
		render(RunInputsPanel, { inputs, declared });
		await fireEvent.click(screen.getByRole('button', { name: /^Inputs/ }));
		const panel = screen.getByTestId('run-inputs-panel');
		// Only the long value has a "more".
		const more = within(panel).getAllByRole('button', { name: /^More of/ });
		expect(more.map((b) => b.getAttribute('aria-label'))).toEqual(['More of Notes']);
		const value = screen.getAllByTestId('run-input-value')[3];
		expect(value.classList.contains('whole')).toBe(false);
		await fireEvent.click(more[0]);
		expect(value.classList.contains('whole')).toBe(true);
		expect(within(panel).getByRole('button', { name: 'Less of Notes' }).getAttribute('aria-expanded')).toBe('true');
	});

	it('words values and long ones as the panel does', () => {
		expect(inputText('false', { name: 'x', type: 'yes_no' })).toBe('No');
		expect(inputText('', { name: 'x' })).toBe('(empty)');
		expect(inputText('3', { name: 'x', type: 'number' })).toBe('3');
		expect(isLong('a\nb')).toBe(true);
		expect(isLong('short')).toBe(false);
	});
});
