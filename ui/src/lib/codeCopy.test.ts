import { afterEach, describe, expect, it, vi } from 'vitest';
import { codeCopy } from './codeCopy';

vi.mock('$lib/clipboard', () => ({ copyText: vi.fn() }));
import { copyText } from '$lib/clipboard';

let node: HTMLElement;
function mount(html: string) {
	node = document.createElement('div');
	node.innerHTML = html;
	document.body.append(node);
	return codeCopy(node);
}
afterEach(() => {
	node?.remove();
	vi.mocked(copyText).mockReset();
});
const flush = () => new Promise((r) => setTimeout(r, 0));

describe('codeCopy (IMM-3575)', () => {
	it('puts one Copy button on a fenced block and copies its exact text without the trailing newline', async () => {
		vi.mocked(copyText).mockResolvedValue('ok');
		mount('<p>a <code>x</code></p><pre><code>line1\n  line2\n</code></pre>');
		const btns = node.querySelectorAll('button');
		expect(btns).toHaveLength(1);
		expect(btns[0].getAttribute('aria-label')).toBe('Copy');
		expect(btns[0].title).toBe('Copy');
		btns[0].click();
		await flush();
		expect(copyText).toHaveBeenCalledWith('line1\n  line2');
		expect(node.querySelector('path[d^="M5 12.5"]')).not.toBeNull();
	});

	it('shows the refused message', async () => {
		vi.mocked(copyText).mockResolvedValue('refused');
		mount('<pre><code>x</code></pre>');
		node.querySelector('button')!.click();
		await flush();
		expect(node.querySelector('.code-copy-msg')?.textContent).toContain('refused clipboard access');
	});

	it('gives inline code no button', () => {
		mount('<p>use <code>npm test</code></p>');
		expect(node.querySelector('button')).toBeNull();
	});

	it('adds a button to a block that arrives later, once', async () => {
		mount('<p>hi</p>');
		node.insertAdjacentHTML('beforeend', '<pre><code>late</code></pre>');
		await flush();
		await flush();
		expect(node.querySelectorAll('button')).toHaveLength(1);
	});
});
