// visualViewport handling (IMM-3409): on a phone the soft keyboard shrinks the visual viewport but not the layout
// viewport, so the panel is sized to what is visible and the terminal refitted (which sends a resize to the shell).

export interface ViewportLike extends EventTarget {
	height: number;
	offsetTop: number;
}

/** Panel height in px that fits above the keyboard, or null when no keyboard is up (use the stylesheet's height). */
export function fittedHeight(vv: { height: number; offsetTop: number }, top: number, layoutHeight: number, margin = 4): number | null {
	if (vv.height >= layoutHeight - 80) return null;
	const h = Math.floor(vv.height - (top - vv.offsetTop) - margin);
	return Math.max(h, 120);
}

/**
 * Calls `apply` with the fitted height (or null) now and on every visualViewport resize or scroll, then `fit`.
 * Returns a stop function.
 */
export function watchViewport(vv: ViewportLike, measure: () => { top: number; layoutHeight: number }, apply: (h: number | null) => void, fit: () => void): () => void {
	const run = () => {
		const m = measure();
		apply(fittedHeight(vv, m.top, m.layoutHeight));
		fit();
	};
	vv.addEventListener('resize', run);
	vv.addEventListener('scroll', run);
	return () => {
		vv.removeEventListener('resize', run);
		vv.removeEventListener('scroll', run);
	};
}
