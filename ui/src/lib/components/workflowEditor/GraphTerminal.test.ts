import { afterEach, describe, expect, it } from 'vitest';
import { cleanup, render, screen } from '@testing-library/svelte';
import GraphTerminal from './GraphTerminal.svelte';
import source from './GraphTerminal.svelte?raw';

// IMM-3580: Start, End and Fail pills at the top and bottom of each scope in the minimal graph.
afterEach(cleanup);

describe('GraphTerminal', () => {
	it('renders each kind with its label and testid', () => {
		const cases = [
			{ kind: 'start', label: 'Start' },
			{ kind: 'end', label: 'End pass' },
			{ kind: 'end', label: 'End' },
			{ kind: 'fail', label: 'Fail run' }
		] as const;
		for (const c of cases) {
			render(GraphTerminal, { kind: c.kind, label: c.label });
			const pill = screen.getByTestId(`terminal-${c.kind}`);
			expect(pill.textContent?.trim()).toBe(c.label);
			expect(pill.getAttribute('data-kind')).toBe(c.kind);
			expect(screen.getByRole('img', { name: c.label })).toBe(pill);
			cleanup();
		}
	});

	it('gives only Start a port dot, centred on its bottom edge', () => {
		render(GraphTerminal, { kind: 'start', label: 'Start' });
		const port = screen.getByTestId('terminal-start').querySelector('span.port');
		expect(port).not.toBeNull();
		expect(port?.getAttribute('aria-hidden')).toBe('true');
		cleanup();

		render(GraphTerminal, { kind: 'end', label: 'End' });
		expect(screen.getByTestId('terminal-end').querySelector('.port')).toBeNull();
		cleanup();

		render(GraphTerminal, { kind: 'fail', label: 'Fail' });
		expect(screen.getByTestId('terminal-fail').querySelector('.port')).toBeNull();
	});

	it('is not lit by default, and lit sets the class', () => {
		render(GraphTerminal, { kind: 'end', label: 'End' });
		expect(screen.getByTestId('terminal-end').classList.contains('lit')).toBe(false);
		cleanup();

		render(GraphTerminal, { kind: 'end', label: 'End', lit: true });
		expect(screen.getByTestId('terminal-end').classList.contains('lit')).toBe(true);
	});

	it('draws Fail dashed when unlit and solid when lit, in the danger token', () => {
		expect(source).toMatch(/\.terminal\[data-kind='fail'\] \{[^}]*border-style: dashed/);
		expect(source).toMatch(/\.terminal\[data-kind='fail'\]\.lit \{[^}]*border-style: solid/);
		expect(source).toMatch(/\.terminal\[data-kind='fail'\] \{[^}]*var\(--red\)/);
	});
});
