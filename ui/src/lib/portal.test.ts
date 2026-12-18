import { describe, expect, it } from 'vitest';
import { portal } from './portal';

describe('portal', () => {
	it('moves the node to body and removes it on destroy', () => {
		const host = document.createElement('div');
		const node = document.createElement('div');
		host.appendChild(node);
		document.body.appendChild(host);
		const a = portal(node);
		expect(node.parentElement).toBe(document.body);
		a.destroy();
		expect(node.isConnected).toBe(false);
		host.remove();
	});
});
