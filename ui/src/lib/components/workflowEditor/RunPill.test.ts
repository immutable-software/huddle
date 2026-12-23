import { afterEach, describe, expect, it } from 'vitest';
import { cleanup, render, screen } from '@testing-library/svelte';
import type { StepRunState } from '$lib/workflowRunState';
import RunPill, { RUN_WORD } from './RunPill.svelte';
import source from './RunPill.svelte?raw';

// IMM-3549: each run state has its own glyph, word and edge, so colour is never the only cue.
afterEach(cleanup);

const STATES: StepRunState[] = ['running', 'waiting', 'finished', 'failed', 'skipped', 'pending', 'cancelled'];

describe('RunPill', () => {
	it('gives every state its own glyph and word', () => {
		const glyphs = new Set<string>();
		for (const st of STATES) {
			render(RunPill, { state: st });
			const pill = screen.getByTestId('run-pill');
			expect(pill.textContent?.trim()).toBe(RUN_WORD[st]);
			const glyph = screen.getByTestId(`run-glyph-${st}`);
			glyphs.add(glyph.innerHTML);
			cleanup();
		}
		expect(glyphs.size).toBe(STATES.length);
		expect(new Set(Object.values(RUN_WORD)).size).toBe(STATES.length);
		expect(RUN_WORD.running).toBe('Running');
		expect(RUN_WORD.waiting).toBe('Needs answer');
	});

	it('turns the running glyph, and says the detail and the rounds', () => {
		render(RunPill, { state: 'running', detail: '3m 10s', rounds: 2 });
		expect(screen.getByTestId('run-glyph-running').classList.contains('spin')).toBe(true);
		expect(screen.getByTestId('run-pill-detail').textContent).toBe('3m 10s');
		expect(screen.getByTestId('run-rounds').textContent).toBe('×2');
		cleanup();
		render(RunPill, { state: 'finished' });
		expect(screen.getByTestId('run-glyph-finished').classList.contains('spin')).toBe(false);
	});

	it('gives each state its own edge, and keeps it still under reduced motion', () => {
		expect(source).toMatch(/:global\(\.run-card\[data-run-state='failed'\]\) \{[^}]*background: color-mix/);
		expect(source).toMatch(/:global\(\.run-card\[data-run-state='waiting'\]\) \{[^}]*border: 2px solid var\(--run-tone\);/);
		expect(source).toMatch(/:global\(\.run-card\[data-run-state='skipped'\]\) \{[^}]*border-style: dashed;/);
		expect(source).toMatch(/:global\(\.run-card\[data-run-state='running'\]::before\),\s*:global\(\.run-frame\[data-run-state='running'\]::before\) \{[^}]*conic-gradient/);
		// From StepCard.test.ts (IMM-3549, moved IMM-3610): the sweep stops and the waiting pulse stops without motion.
		expect(source).toMatch(/:global\(\.run-card\[data-run-state='running'\]::before\)[\s\S]*?animation: run-card-sweep/);
		expect(source).toMatch(/@media \(prefers-reduced-motion: reduce\) \{\s*:global\(\.run-card\[data-run-state='running'\]::before\),\s*:global\(\.run-frame\[data-run-state='running'\]::before\) \{\s*animation: none;\s*background: var\(--tone-blue\);\s*\}\s*:global\(\.run-card\[data-run-state='waiting'\]\) \{\s*animation: none;/);
		expect(source).toMatch(/@media \(prefers-reduced-motion: reduce\) \{\s*\.spin \{\s*animation: none;/);
	});
});
