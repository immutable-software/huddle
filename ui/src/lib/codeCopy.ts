import { copyText } from '$lib/clipboard';

/**
 * Svelte action (IMM-3575): a small copy button at the top right of every fenced code block (`pre > code`) inside the
 * node. The sanitiser forbids `<button>`, so the buttons are added to the DOM after the markdown is drawn. A
 * MutationObserver adds one to each block that has none, so a block that arrives while a message is streaming, or
 * a re-render that replaces the HTML, gets its button too. Inline `code` spans get nothing.
 */

const CONFIRM_MS = 1500;
const COPY_GLYPH = ['<rect x="9" y="9" width="11" height="11" rx="1.5"/>', '<path d="M5 15V5a1 1 0 0 1 1-1h10"/>'];
const TICK_GLYPH = ['<path d="M5 12.5l4.5 4.5L19 7.5"/>'];

function glyph(paths: string[]): SVGSVGElement {
	const svg = document.createElementNS('http://www.w3.org/2000/svg', 'svg');
	svg.setAttribute('viewBox', '0 0 24 24');
	svg.setAttribute('width', '12');
	svg.setAttribute('height', '12');
	svg.setAttribute('fill', 'none');
	svg.setAttribute('stroke', 'currentColor');
	svg.setAttribute('stroke-width', '2');
	svg.setAttribute('stroke-linecap', 'round');
	svg.setAttribute('stroke-linejoin', 'round');
	svg.setAttribute('aria-hidden', 'true');
	svg.innerHTML = paths.join('');
	return svg;
}

/** The block's raw text: no HTML, no button, trailing newline trimmed. */
export function blockText(pre: HTMLElement): string {
	return (pre.querySelector('code')?.textContent ?? '').replace(/\n+$/, '');
}

function addButton(pre: HTMLElement, timers: Set<ReturnType<typeof setTimeout>>) {
	const wrap = document.createElement('span');
	wrap.className = 'code-copy';
	const btn = document.createElement('button');
	btn.type = 'button';
	btn.className = 'code-copy-btn';
	btn.setAttribute('aria-label', 'Copy');
	btn.title = 'Copy';
	btn.append(glyph(COPY_GLYPH));
	const msg = document.createElement('span');
	msg.className = 'code-copy-msg';
	msg.setAttribute('role', 'status');
	wrap.append(btn, msg);
	let timer: ReturnType<typeof setTimeout> | undefined;
	btn.addEventListener('click', async (e) => {
		e.preventDefault();
		e.stopPropagation();
		const result = await copyText(blockText(pre));
		btn.replaceChildren(glyph(result === 'ok' ? TICK_GLYPH : COPY_GLYPH));
		msg.textContent = result === 'ok' ? '' : result === 'refused' ? 'Could not copy. Your browser refused clipboard access.' : 'Clipboard is not available here.';
		wrap.classList.toggle('failed', result !== 'ok');
		wrap.classList.toggle('done', result === 'ok');
		if (timer) {
			clearTimeout(timer);
			timers.delete(timer);
		}
		timer = setTimeout(() => {
			if (timer) timers.delete(timer);
			btn.replaceChildren(glyph(COPY_GLYPH));
			msg.textContent = '';
			wrap.classList.remove('failed', 'done');
		}, CONFIRM_MS);
		timers.add(timer);
	});
	pre.prepend(wrap);
}

export function codeCopy(node: HTMLElement) {
	const timers = new Set<ReturnType<typeof setTimeout>>();
	const scan = () => {
		for (const pre of node.querySelectorAll<HTMLElement>('pre')) {
			if (pre.querySelector(':scope > code') && !pre.querySelector(':scope > .code-copy')) addButton(pre, timers);
		}
	};
	scan();
	const obs = typeof MutationObserver === 'function' ? new MutationObserver(scan) : undefined;
	obs?.observe(node, { childList: true, subtree: true });
	return {
		destroy() {
			obs?.disconnect();
			for (const t of timers) clearTimeout(t);
		}
	};
}
