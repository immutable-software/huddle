import { afterEach, describe, expect, it } from 'vitest';
import { cleanup, render, screen } from '@testing-library/svelte';
import { createRawSnippet } from 'svelte';
import DisclosureForm from './DisclosureForm.svelte';

afterEach(cleanup);

const children = createRawSnippet(() => ({ render: () => '<p>form</p>' }));

describe('DisclosureForm glyph (IMM-3393)', () => {
	it('shows the glyph left of the label and keeps the label as the name', () => {
		render(DisclosureForm, { id: 'x', label: 'Add thing...', glyph: 'add', open: false, onopen: () => {}, onclose: () => {}, children });
		const b = screen.getByRole('button', { name: 'Add thing...' });
		expect(b.textContent?.trim()).toBe('+Add thing...');
	});

	it('shows the add glyph (+) when none is given, as every disclosure button does since IMM-3392', () => {
		render(DisclosureForm, { id: 'x', label: 'Add thing...', open: false, onopen: () => {}, onclose: () => {}, children });
		const button = screen.getByRole('button', { name: 'Add thing...' });
		expect(button.querySelector('.glyph')?.textContent).toBe('+');
		expect(button.textContent?.trim()).toBe('+Add thing...');
	});
});
