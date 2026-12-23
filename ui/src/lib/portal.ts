/**
 * Move a node to the end of document.body (IMM-3491). A fixed-position modal inside an ancestor with
 * backdrop-filter (the glass bars, IMM-3486), a transform or a z-index context is clipped to that ancestor and
 * painted under the stream; under the body it covers the viewport whatever it was declared inside.
 */
export function portal(node: HTMLElement): { destroy(): void } {
	document.body.appendChild(node);
	return { destroy: () => node.remove() };
}

/**
 * Close every open top-layer popover outside `keep` (IMM-3560). A modal opening over the page must have nothing above it,
 * and the top layer paints above any z-index: a menu, the org switcher or the Go to palette left open would draw over the
 * dialog. Each owner hears the popover's `toggle` event (MenuButton closes its state on it).
 */
export function hideOpenPopovers(keep?: Element | null): void {
	for (const el of document.querySelectorAll<HTMLElement>('[popover]')) {
		if (keep?.contains(el) || typeof el.hidePopover !== 'function') continue;
		let open = false;
		try {
			open = el.matches(':popover-open');
		} catch {
			// A DOM that does not know the pseudo-class has no popover open.
		}
		if (open) el.hidePopover();
	}
}
