import { listSessionPage, problemText, ApiError } from '$lib/api';
import { labelsClient, LABEL_BULK_MAX, type Label, type LabelColor, type LabelsClient, type SessionLabel } from '$lib/api/labels';

/**
 * The labels of the sessions pane (IMM-3302, the UI of IMM-3131). The Activity listing the pane reads does not carry
 * labels (only a project's own listing does), so this store reads, for each project the rows are of: the project's
 * labels (the catalog the picker and the filter list) and, when the project has any, which of the listed sessions
 * carry which. A row that carries `labels` and has not been read is trusted as it is.
 *
 * Changes are optimistic: the chips and the pickers show the change at once, and a failed call puts the old state
 * back and says why (`notice`). A label's own edits (rename, recolour, delete) wait for the server, since they are
 * rare and a rollback of a delete would be a lie about other sessions.
 */
export type LabelRow = { id: string; project: { id: string }; labels?: readonly SessionLabel[] };

/** How many pages of a project's sessions are read to learn which carry a label: the newest ones are what the pane shows. */
const MAX_PAGES = 4;
const PAGE = 100;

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
	/** Which labels each read session carries (the project listings'), by session id. */
	private assigned: Record<string, readonly SessionLabel[]> = $state({});
	/** Changes not yet answered, by session id: they win over what was read. */
	private pending: Record<string, readonly SessionLabel[]> = $state({});
	/** The last failure, in words; '' when there is none. */
	notice = $state('');

	private readonly api: LabelsClient;
	private readonly readSessions: typeof listSessionPage;
	private reading = new Set<string>();
	private gen = 0;
	/** The version of the data each project was last read at; `invalidate` makes every project read again. */
	private readAt = new Map<string, number>();
	private version = 0;

	constructor(opts: { api?: LabelsClient; readSessions?: typeof listSessionPage } = {}) {
		this.api = opts.api ?? labelsClient();
		this.readSessions = opts.readSessions ?? listSessionPage;
	}

	/** Every label of every read project, for the filter. */
	all = $derived(Object.entries(this.catalog).flatMap(([projectID, ls]) => ls.map((l) => ({ ...l, project_id: l.project_id || projectID }))));

	labelsOf(row: LabelRow): readonly SessionLabel[] {
		return this.pending[row.id] ?? this.assigned[row.id] ?? row.labels ?? [];
	}

	projectLabels(projectID: string): readonly Label[] {
		return this.catalog[projectID] ?? [];
	}

	/** Reads the labels of the projects `rows` are of, and which of the rows carry them. One read per project at a time. */
	async sync(rows: readonly LabelRow[]): Promise<void> {
		const byProject = new Map<string, Map<string, readonly SessionLabel[] | undefined>>();
		for (const r of rows) {
			if (!byProject.has(r.project.id)) byProject.set(r.project.id, new Map());
			byProject.get(r.project.id)!.set(r.id, r.labels);
		}
		await Promise.all([...byProject].map(([projectID, ids]) => this.syncProject(projectID, ids)));
	}

	private async syncProject(projectID: string, own: Map<string, readonly SessionLabel[] | undefined>): Promise<void> {
		if (this.reading.has(projectID)) return;
		const ids = [...own.keys()];
		// Read once per version; read again only for a session the last read had not seen (a poll that brought a new row).
		const known = this.catalog[projectID];
		if (known && this.readAt.get(projectID) === this.version && (known.length === 0 || ids.every((id) => id in this.assigned))) return;
		this.reading.add(projectID);
		const gen = this.gen;
		const version = this.version;
		try {
			const labels = await this.api.list(projectID);
			if (gen !== this.gen) return;
			this.catalog = { ...this.catalog, [projectID]: labels };
			this.readAt.set(projectID, version);
			if (labels.length === 0) return;
			const found: Record<string, readonly SessionLabel[]> = {};
			let cursor: string | undefined;
			for (let page = 0; page < MAX_PAGES; page++) {
				const got = await this.readSessions(undefined, projectID, { limit: PAGE, ...(cursor ? { cursor } : {}) });
				for (const s of got.sessions) found[s.id] = s.labels ?? [];
				cursor = got.next_cursor;
				if (!cursor || ids.every((id) => id in found)) break;
			}
			if (gen !== this.gen) return;
			const next = { ...this.assigned };
			for (const id of ids) next[id] = found[id] ?? own.get(id) ?? next[id] ?? [];
			this.assigned = next;
		} catch {
			// The chips and the filter stay as they were; a project that cannot be read has no labels to show.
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

	private commit(id: string, labels: readonly SessionLabel[]) {
		this.assigned = { ...this.assigned, [id]: labels };
		this.setPending(id, null);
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
			this.commit(row.id, after);
			return true;
		} catch (e) {
			this.setPending(row.id, null);
			this.assigned = { ...this.assigned, [row.id]: before };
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
				for (const r of chunk) this.commit(r.id, add(before.get(r.id)!));
				done += chunk.length;
			} catch (e) {
				for (const r of rows.slice(i)) {
					this.setPending(r.id, null);
					this.assigned = { ...this.assigned, [r.id]: before.get(r.id)! };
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
			const restyle = (ls: readonly SessionLabel[]) => ls.map((l) => (l.id === label.id ? { ...l, name: made.name, color: made.color } : l));
			this.assigned = Object.fromEntries(Object.entries(this.assigned).map(([id, ls]) => [id, restyle(ls)]));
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
			const drop = (ls: readonly SessionLabel[]) => ls.filter((l) => l.id !== label.id);
			this.assigned = Object.fromEntries(Object.entries(this.assigned).map(([id, ls]) => [id, drop(ls)]));
			return true;
		} catch (e) {
			this.notice = messageOf(e, 'delete the label');
			return false;
		}
	}

	private sorted(ls: Label[]): Label[] {
		return ls.sort((a, b) => a.name.localeCompare(b.name, undefined, { sensitivity: 'base' }));
	}

	/** The next `sync` reads every project again (after a bulk action, or other changes the page was told of). */
	invalidate(): void {
		this.version++;
	}

	/** Forgets everything read (a sign-out, or a test). */
	reset(): void {
		this.gen++;
		this.readAt.clear();
		this.catalog = {};
		this.assigned = {};
		this.pending = {};
		this.notice = '';
	}
}
