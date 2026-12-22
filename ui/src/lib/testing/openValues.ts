import { flushSync } from 'svelte';
import { render } from '@testing-library/svelte';

/**
 * IMM-3558: a step's values start closed, on every load. Opens every closed list in `root` (presses its caption), so a
 * test can read and edit the rows.
 */
export function openValues(root: ParentNode = document.body) {
	for (const toggle of root.querySelectorAll<HTMLElement>('[data-testid="values-toggle"][aria-expanded="false"]')) {
		toggle.click();
		flushSync();
	}
}

/** IMM-3558: render, then open every list of values (see openValues). */
export const renderOpen = ((...args: Parameters<typeof render>) => {
	const view = render(...args);
	openValues();
	return view;
}) as typeof render;
