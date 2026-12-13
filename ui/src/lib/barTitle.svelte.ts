import { untrack, type Snippet } from 'svelte';

/**
 * The phone bar's title registry (IMM-3065). On a phone the shell's bar holds the menu button; a page that has a title
 * of its own (the open session's name) registers it here with `<BarTitle>` and the shell draws it in the bar, to the
 * right of the button, so the button and the title share one row instead of the button standing alone above the page.
 * The newest registration wins; the one under it returns when it goes away. Wider than a phone nothing is drawn.
 */
type Entry = { id: number; content: Snippet<[]>; back: boolean };

class BarTitle {
	private entries = $state<Entry[]>([]);
	private next = 1;

	get current(): Snippet<[]> | null {
		return this.entries.length ? this.entries[this.entries.length - 1].content : null;
	}

	/** The newest registration asked for a back control in place of the menu button (IMM-3313). */
	get back(): boolean {
		return this.entries.length ? this.entries[this.entries.length - 1].back : false;
	}

	register(content: Snippet<[]>, back = false): () => void {
		const id = this.next++;
		untrack(() => (this.entries = [...this.entries, { id, content, back }]));
		return () => {
			this.entries = this.entries.filter((e) => e.id !== id);
		};
	}

	clear(): void {
		this.entries = [];
	}
}

export const barTitle = new BarTitle();
