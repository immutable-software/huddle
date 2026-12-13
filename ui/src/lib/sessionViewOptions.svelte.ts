import { orgSelection } from './orgSelection.svelte';

/**
 * The pane's view options (IMM-2943): which details a row shows on its second line (the branch, IMM-2953, as a chip at its end). The choice is the viewer's own,
 * remembered per user in this browser, as the sort is (sessionSortState.svelte.ts): a different user never sees it.
 * Sort is not here: it is in the URL (sessionFilters.ts) and remembered through `sessionSort`.
 */
export const ROW_FIELDS = ['organization', 'project', 'model', 'branch'] as const;
export type RowField = (typeof ROW_FIELDS)[number];
export const ROW_FIELD_LABELS: Record<RowField, string> = { organization: 'Organization', project: 'Project', model: 'Model', branch: 'Branch' };

/** Every detail is shown until the viewer turns one off. */
export const DEFAULT_ROW_FIELDS: readonly RowField[] = ROW_FIELDS;

export const FIELDS_KEY_PREFIX = 'huddle.sessions.fields.';

const isField = (v: unknown): v is RowField => (ROW_FIELDS as readonly unknown[]).includes(v);

/** The remembered fields of a viewer, or null: none stored, unreadable, or the store is blocked. An empty list is a valid choice. */
export function storedRowFields(userID: string | null): RowField[] | null {
	if (!userID) return null;
	try {
		const raw = localStorage.getItem(FIELDS_KEY_PREFIX + userID);
		if (raw === null) return null;
		const v: unknown = JSON.parse(raw);
		return Array.isArray(v) ? ROW_FIELDS.filter((f) => v.includes(f) && isField(f)) : null;
	} catch {
		return null;
	}
}

function storeRowFields(userID: string, fields: readonly RowField[]): void {
	try {
		localStorage.setItem(FIELDS_KEY_PREFIX + userID, JSON.stringify(fields));
	} catch {
		/* blocked store: the choice lasts until the page is left */
	}
}

/** Group by date (IMM-3130) is remembered per viewer under its own key, as the fields are. */
export const GROUP_DATE_KEY_PREFIX = 'huddle.sessions.groupDate.';

/** The remembered "Group by date" of a viewer, or null: none stored, unreadable, or the store is blocked. */
export function storedGroupByDate(userID: string | null): boolean | null {
	if (!userID) return null;
	try {
		const v = localStorage.getItem(GROUP_DATE_KEY_PREFIX + userID);
		return v === 'true' ? true : v === 'false' ? false : null;
	} catch {
		return null;
	}
}

function storeGroupByDate(userID: string, on: boolean): void {
	try {
		localStorage.setItem(GROUP_DATE_KEY_PREFIX + userID, String(on));
	} catch {
		/* blocked store: the choice lasts until the page is left */
	}
}

class SessionViewOptions {
	#byUser = $state<Record<string, RowField[]>>({});
	#pending = $state<RowField[] | null>(null);
	#dateByUser = $state<Record<string, boolean>>({});
	#datePending = $state<boolean | null>(null);

	/** Whether the list groups its rows under date headings (IMM-3130): off until the viewer turns it on. */
	groupByDate(): boolean {
		const id = orgSelection.userID;
		if (id === null) return this.#datePending ?? false;
		return this.#dateByUser[id] ?? storedGroupByDate(id) ?? this.#datePending ?? false;
	}

	/** Turn "Group by date" on or off, and remember it under the current viewer (kept only, until one is known). */
	toggleGroupByDate(): void {
		const next = !this.groupByDate();
		const id = orgSelection.userID;
		if (id === null) {
			this.#datePending = next;
			return;
		}
		this.#dateByUser[id] = next;
		this.#datePending = null;
		storeGroupByDate(id, next);
	}

	/** The details a row shows now, in the row's order: this session's choice, else the remembered one, else all. */
	fields(): readonly RowField[] {
		const id = orgSelection.userID;
		if (id === null) return this.#pending ?? DEFAULT_ROW_FIELDS;
		return this.#byUser[id] ?? storedRowFields(id) ?? this.#pending ?? DEFAULT_ROW_FIELDS;
	}

	has(field: RowField): boolean {
		return this.fields().includes(field);
	}

	/** Turn one detail on or off, and remember it under the current viewer (kept only, until one is known). */
	toggle(field: RowField): void {
		const next = ROW_FIELDS.filter((f) => (f === field ? !this.has(f) : this.has(f)));
		const id = orgSelection.userID;
		if (id === null) {
			this.#pending = next;
			return;
		}
		this.#byUser[id] = next;
		this.#pending = null;
		storeRowFields(id, next);
	}

	/** Forget the kept choices (a fresh test). */
	reset(): void {
		this.#byUser = {};
		this.#pending = null;
		this.#dateByUser = {};
		this.#datePending = null;
	}
}

export const sessionViewOptions = new SessionViewOptions();
