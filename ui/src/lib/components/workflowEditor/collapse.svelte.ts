/**
 * IMM-3548: which step cards of a workflow are collapsed to their type and title, in the editor and the run view alike.
 * One set of step ids per workflow, remembered in this browser under `huddle.workflowCollapse.<workflowId>` (a JSON
 * array of the collapsed ids), so the run view opens as the editor was left. A graph without a workflow id still
 * collapses, for the page's life only. A step id that no longer exists is simply never asked for.
 */
export const COLLAPSE = Symbol('workflow-collapse');

/** IMM-3548: the run view's callee names, `(workflowId) => name`, from the run itself (never a live lookup); unset in the editor. */
export const CALLEE_NAME = Symbol('workflow-callee-name');
export type CalleeNameOf = (workflowId: string) => string | undefined;

export const collapseStorageKey = (workflowId: string): string => `huddle.workflowCollapse.${workflowId}`;

function read(workflowId: string): string[] {
	try {
		const raw = typeof localStorage === 'undefined' ? null : localStorage.getItem(collapseStorageKey(workflowId));
		const v: unknown = raw ? JSON.parse(raw) : [];
		return Array.isArray(v) ? v.filter((x): x is string => typeof x === 'string') : [];
	} catch {
		return [];
	}
}

export class CollapseState {
	#key: string | undefined;
	#ids = $state<Set<string>>(new Set());

	constructor(workflowId?: string) {
		this.#key = workflowId;
		if (workflowId) this.#ids = new Set(read(workflowId));
	}

	/** Point at another workflow: its remembered state replaces this one. */
	use(workflowId: string | undefined): void {
		if (workflowId === this.#key) return;
		this.#key = workflowId;
		this.#ids = new Set(workflowId ? read(workflowId) : []);
	}

	has(id: string): boolean {
		return this.#ids.has(id);
	}

	toggle(id: string): void {
		this.set([id], !this.#ids.has(id));
	}

	/** Collapse (true) or expand (false) these steps, stored at once. */
	set(ids: readonly string[], collapsed: boolean): void {
		const next = new Set(this.#ids);
		for (const id of ids) {
			if (collapsed) next.add(id);
			else next.delete(id);
		}
		this.#ids = next;
		if (!this.#key) return;
		try {
			if (next.size === 0) localStorage.removeItem(collapseStorageKey(this.#key));
			else localStorage.setItem(collapseStorageKey(this.#key), JSON.stringify([...next]));
		} catch {
			// Storage full or blocked: the choice holds for this page only.
		}
	}

	/** Every one of these is collapsed (and there is at least one). */
	all(ids: readonly string[]): boolean {
		return ids.length > 0 && ids.every((id) => this.#ids.has(id));
	}
}
