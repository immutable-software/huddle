import { describe, it, expect, vi } from 'vitest';
import { render, screen, fireEvent } from '@testing-library/svelte';
import SettingsAction from './SettingsAction.svelte';

describe('SettingsAction (IMM-3392 additions)', () => {
	it('is a link that looks like the button when it has an href', () => {
		render(SettingsAction, { glyph: 'open', label: 'History', href: '/x', ariaLabel: 'History of Flow' });
		const link = screen.getByRole('link', { name: 'History of Flow' });
		expect(link.getAttribute('href')).toBe('/x');
		expect(link.classList.contains('button')).toBe(true);
		expect(link.textContent).toContain('→');
	});

	it('reports a toggle through aria-pressed', async () => {
		const onclick = vi.fn();
		render(SettingsAction, { glyph: 'show', label: 'Show', pressed: true, onclick });
		const b = screen.getByRole('button', { name: 'Show' });
		expect(b.getAttribute('aria-pressed')).toBe('true');
		await fireEvent.click(b);
		expect(onclick).toHaveBeenCalled();
	});
});
