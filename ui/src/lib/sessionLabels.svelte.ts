import { problemText, ApiError } from '$lib/api';
import { labelsClient, LABEL_BULK_MAX, type Label, type LabelColor, type LabelsClient, type SessionLabel } from '$lib/api/labels';

/**
 * The labels of the sessions pane (IMM-3302, the UI of IMM-3131). The chips come from the rows themselves (the
 * Activity listing carries each session's `labels`). What the rows do not carry is each project's label catalogue
 * (the picker, the filter and the colours), which is read once per project, and again when the dialog opens (`load`).
 *
 * Changes are optimistic: the chips and the pickers show the change at once, and a failed call puts the old state
 * back and says why (`notice`). A label's own edits (rename, recolour, delete) wait for the server, since they are
 * rare and a rollback of a delete would be a lie about other sessions.
 */
export type LabelRow = { id: string; project: { id: string }; labels?: readonly SessionLabel[] };

const key = (ls: readonly SessionLabel[] | undefined): string => (ls ?? []).map((l) => l.id).join(',');

const messageOf = (e: unknown, what: string): string => {
	if (e instanceof ApiError) {
		if (e.status === 403) return `You may not ${what} here.`;
		const text = problemText(e.problem);
		return text || `Could not ${what} (${e.status}).`;
	}
	return `Could not ${what}: the server cannot be reached.`;
};

export class SessionLabels {
	/** Each project's labels, by name ignoring case; a project not read yet is absent. */
	catalog: Record<string, Label[]> = $state({});
	/** A change the server accepted, by session id, with the row's own labels it was made on: it shows until a refresh brings other labels. */
	private committed: Record<string, { labels: readonly SessionLabel[]; base: string }> = $state({});
	/** Changes not yet answered, by session id: they win over everything. */
	private pending: Record<string, readonly SessionLabel[]> = $state({});
	/** A label's edits since the page loaded, by label id (null: deleted): shown on chips of rows read before the edit. */
	private edits: Record<string, SessionLabel | null> = $state({});
	/** The last failure, in words; '' when there is none. */
	notice = $state('');

	private readonly api: LabelsClient;
	private reading = new Set<string>();
	private gen = 0;

	constructor(opts: { api?: LabelsClient } = {}) {
		this.api = opts.api ?? labelsClient();
	}

	/** Every label of every read project, for the filter. */
	all = $derived(Object.entries(this.catalog).flatMap(([projectID, ls]) => ls.map((l) => ({ ...l, project_id: l.project_id || projectID }))));

	labelsOf(row: LabelRow): readonly SessionLabel[] {
		const own = row.labels ?? [];
		const done = this.committed[row.id];
		const shown = this.pending[row.id] ?? (done && done.base === key(own) ? done.labels : own);
		return this.edited(shown);
	}

	private edited(ls: readonly SessionLabel[]): readonly SessionLabel[] {
		if (ls.length === 0 || Object.keys(this.edits).length === 0) return ls;
		return ls.flatMap((l) => {
			const e = this.edits[l.id];
			return e === undefined ? [l] : e === null ? [] : [{ ...l, name: e.name, color: e.color }];
		});
	}

	projectLabels(projectID: string): readonly Label[] {
		return this.catalog[projectID] ?? [];
	}

	/** Reads the label catalogue of each project `rows` are of that has not been read. The rows' chips need no read. */
	async sync(rows: readonly LabelRow[]): Promise<void> {
		const projects = new Set(rows.map((r) => r.project.id));
		await Promise.all([...projects].filter((p) => !(p in this.catalog)).map((p) => this.load(p)));
	}

	/** Reads a project's label catalogue (again, if it was read). One read per project at a time. */
	async load(projectID: string): Promise<void> {
		if (this.reading.has(projectID)) return;
		this.reading.add(projectID);
		const gen = this.gen;
		try {
			const labels = await this.api.list(projectID);
			if (gen !== this.gen) return;
			this.catalog = { ...this.catalog, [projectID]: labels };
		} catch {
			// The filter and the picker stay as they were; a project that cannot be read has no labels to show.
		} finally {
			this.reading.delete(projectID);
		}
	}

	private setPending(id: string, labels: readonly SessionLabel[] | null) {
		const next = { ...this.pending };
		if (labels) next[id] = labels;
		else delete next[id];
		this.pending = next;
	}

	private commit(row: LabelRow, labels: readonly SessionLabel[]) {
		this.committed = { ...this.committed, [row.id]: { labels, base: key(row.labels) } };
		this.setPending(row.id, null);
	}

	/** Puts `label` on one session, or takes it off. Optimistic; false (and `notice`) when the server refused, and the row is as it was. */
	async toggle(row: LabelRow, label: Label, on: boolean): Promise<boolean> {
		const before = this.labelsOf(row);
		const has = before.some((l) => l.id === label.id);
		if (has === on) return true;
		const chip: SessionLabel = { id: label.id, name: label.name, color: label.color };
		const after = on ? [...before, chip].sort((a, b) => a.name.localeCompare(b.name)) : before.filter((l) => l.id !== label.id);
		this.notice = '';
		this.setPending(row.id, after);
		try {
			if (on) await this.api.attach(row.project.id, label.id, row.id);
			else await this.api.detach(row.project.id, label.id, row.id);
			this.commit(row, after);
			return true;
		} catch (e) {
			this.setPending(row.id, null);
						this.notice = messageOf(e, on ? `add the label ${label.name}` : `remove the label ${label.name}`);
			return false;
		}
	}

	/**
	 * Puts `label` on the rows (all of one project), in calls of at most 200. Optimistic and all or none per call: a
	 * failed call rolls its rows back. The number of rows that did not fail is returned.
	 */
	async attachMany(rows: readonly LabelRow[], label: Label): Promise<number> {
		this.notice = '';
		const chip: SessionLabel = { id: label.id, name: label.name, color: label.color };
		const before = new Map(rows.map((r) => [r.id, this.labelsOf(r)] as const));
		const add = (ls: readonly SessionLabel[]) => (ls.some((l) => l.id === label.id) ? ls : [...ls, chip].sort((a, b) => a.name.localeCompare(b.name)));
		for (const r of rows) this.setPending(r.id, add(before.get(r.id)!));
		let done = 0;
		for (let i = 0; i < rows.length; i += LABEL_BULK_MAX) {
			const chunk = rows.slice(i, i + LABEL_BULK_MAX);
			try {
				await this.api.attachMany(chunk[0].project.id, label.id, chunk.map((r) => r.id));
				for (const r of chunk) this.commit(r, add(before.get(r.id)!));
				done += chunk.length;
			} catch (e) {
				for (const r of rows.slice(i)) {
					this.setPending(r.id, null);
				}
				this.notice = messageOf(e, `add the label ${label.name}`);
				break;
			}
		}
		return done;
	}

	/** Makes a label; the label, or null with `notice` set. */
	async create(projectID: string, name: string, color: LabelColor): Promise<Label | null> {
		this.notice = '';
		try {
			const made = await this.api.create(projectID, { name: name.trim(), color });
			this.catalog = { ...this.catalog, [projectID]: this.sorted([...this.projectLabels(projectID), made]) };
			return made;
		} catch (e) {
			this.notice = e instanceof ApiError && e.status === 409 ? `A label called ${name.trim()} exists already.` : messageOf(e, 'create the label');
			return null;
		}
	}

	/** Renames or recolours a label, and the chips that show it. */
	async update(projectID: string, label: Label, change: { name?: string; color?: LabelColor }): Promise<boolean> {
		this.notice = '';
		try {
			const made = await this.api.patch(projectID, label.id, change);
			this.catalog = { ...this.catalog, [projectID]: this.sorted(this.projectLabels(projectID).map((l) => (l.id === label.id ? made : l))) };
			this.edits = { ...this.edits, [label.id]: { id: label.id, name: made.name, color: made.color } };
			return true;
		} catch (e) {
			this.notice = e instanceof ApiError && e.status === 409 ? `A label called ${change.name?.trim()} exists already.` : messageOf(e, 'change the label');
			return false;
		}
	}

	/** Deletes a label, and takes its chips off the rows. */
	async remove(projectID: string, label: Label): Promise<boolean> {
		this.notice = '';
		try {
			await this.api.remove(projectID, label.id);
			this.catalog = { ...this.catalog, [projectID]: this.projectLabels(projectID).filter((l) => l.id !== label.id) };
			this.edits = { ...this.edits, [label.id]: null };
			return true;
		} catch (e) {
			this.notice = messageOf(e, 'delete the label');
			return false;
		}
	}

	private sorted(ls: Label[]): Label[] {
		return ls.sort((a, b) => a.name.localeCompare(b.name, undefined, { sensitivity: 'base' }));
	}

	/** Forgets everything read (a sign-out, or a test). */
	reset(): void {
		this.gen++;
		this.catalog = {};
		this.committed = {};
		this.edits = {};
		this.pending = {};
		this.notice = '';
	}
}
