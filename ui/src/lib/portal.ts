/**
 * Move a node to the end of document.body (IMM-3491). A fixed-position modal inside an ancestor with
 * backdrop-filter (the glass bars, IMM-3486), a transform or a z-index context is clipped to that ancestor and
 * painted under the stream; under the body it covers the viewport whatever it was declared inside.
 */
export function portal(node: HTMLElement): { destroy(): void } {
	document.body.appendChild(node);
	return { destroy: () => node.remove() };
}
