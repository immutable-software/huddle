<script lang="ts">
	import { onMount, tick, untrack, type Snippet } from 'svelte';
	import GraphTerminal from './GraphTerminal.svelte';
	import MinimalStepCard from './MinimalStepCard.svelte';
	import CollapseToggle from './CollapseToggle.svelte';
	import SectionLabel from './SectionLabel.svelte';
	import { CollapseState } from './collapse.svelte';
	import type { Unnamed } from './history';
	import { rowKey, sectionKey, stepKey } from './search';
	import StepKindIcon from './StepKindIcon.svelte';
	import { allRows, bodyOf, canAddForEach, fieldsOf, moveProblem, steps as flowSteps, thenValue, UNTITLED, type DropTarget, type Flow, type OutputFieldDraft, type Row, type Scope, type StepNode, type Then } from './flow';
	import { connectKey, connectThen, goesTo, NO_TARGET_HINT, type ConnectResult, type ConnectTarget } from './connect';
	import { parseRoute } from './branches';
	import { edgeSpeed, scrollParent, visibleSpan } from './autoscroll';
	import { graphModel } from './graphModel';
	import { fitLayout, type LayoutBox } from './graphLayout';
	import { bandBoxes, dropMark, dropSnapshot, LABEL_H, nudgeTarget, rowSpans, type DropMark } from './graphDrop';
	import { targetAt, type Snapshot } from './dropZones';
	import { INITIAL_KEY, MAX_SECTIONS, sectionItems, shownBands, type SectionDraft, type SectionOps } from './sections';

	/**
	 * IMM-3585: draws a whole flow as the minimal graph (IMM-3552): positioned cards, terminals, for-each frames and one
	 * SVG layer of lines. graphModel gives the nodes and edges, fitLayout the positions for the pane's width (a
	 * ResizeObserver, rAF-throttled, re-lays out without a remount), and a card that opens OUTPUTS reports its height so
	 * the layout re-runs. Not wired into a page yet. The seams are the run view's (IMM-3553, IMM-3556).
	 *
	 * IMM-3590: editing. A card (or a for-each's header) is dragged to a new place: a bar shows where it lands, beside a
	 * card (joining its group) or between rows, and the drop is the row list's own move (`onmove`, `onmoverow`; dropZones,
	 * moveStep, moveRow). Shift drags the card's whole row (a group or a Repeat). Alt+Up / Alt+Down move the focused card
	 * one place (Shift: its row) and the card's context menu (right click, or the menu key) offers the same, plus the
	 * section items. Sections are bands behind the rows with their label (SectionLabel), edited through `sectionOps`.
	 *
	 * IMM-3603: the rest of the editing chrome (the row list's). An Add a step button ends each scope (`onadd`; the top level's is under
	 * the graph with + Section, a for-each's in its header). `search` marks matching cards, frame headers and section
	 * labels, rings the current one and scrolls it into view, and dims the other cards. Collapse all / Expand all closes
	 * or opens every card's OUTPUTS and folds or unfolds every for-each frame to its header, the folded frames
	 * remembered under `collapseKey` (CollapseState). The Delete key on the selected card calls `ondelete`.
	 *
	 * IMM-3588: connecting. Dragging from an answer port (a for-each's exit port too) draws a line to the pointer, outlines
	 * every card, for-each frame and End the answer may go to (dashed, green under the pointer, red where refused, with
	 * the reason beside it), and the release over one sets the route through `onthen`, by connect.ts as the row list's
	 * connect does. Shift adds the target to the answer's own. Escape or a release elsewhere cancels. Mouse and pen only:
	 * on touch the step panel's routing picker does it.
	 */
	let {
		flow,
		sections = [],
		selected = null,
		selectedRow = null,
		onselect,
		onselectrow,
		readonly = false,
		onportdown,
		onthen,
		onfields,
		onforeach,
		onmove,
		onmoverow,
		sectionOps,
		sectionFocus = null,
		only,
		answerOf,
		cardTrail,
		cardClass,
		lineClass,
		termLit,
		portTaken,
		frameHead,
		frameClass,
		trailWidth,
		lineLabel,
		onadd,
		ondelete,
		search,
		collapseKey
	}: {
		flow: Flow;
		/** The workflow's sections: the cards' left border colours. */
		sections?: SectionDraft[];
		selected?: string | null;
		/** IMM-3602: the for-each (its row id) whose panel is open: its frame is outlined. */
		selectedRow?: string | null;
		/** A step's id; null when the empty space is pressed. */
		onselect?: (stepId: string | null) => void;
		/** IMM-3602: a for-each's frame header pressed (click, Enter): its row id, for the settings panel. */
		onselectrow?: (rowId: string) => void;
		readonly?: boolean;
		/** A press on an answer port (connecting, IMM-3588). */
		onportdown?: (stepId: string, portKey: string, e: PointerEvent) => void;
		/** IMM-3588: an answer (null: the step's own Any, Other or only port) routed by dragging from its port. `stepId` is a for-each's row id for its exit port. */
		onthen?: (stepId: string, outcomeId: string | null, then: Then) => void;
		onfields?: (stepId: string, fields: OutputFieldDraft[], unnamed?: Unnamed) => void;
		/** IMM-3601: a for-each over a step's list value, from the card's values list; only where one may be made (canAddForEach). */
		onforeach?: (stepId: string, fieldId: string) => void;
		/** A step dropped on a target: the page's move (one undo entry), as the row list's. */
		onmove?: (stepId: string, target: DropTarget) => void;
		/** A whole row (a group, a Repeat, a for-each) dropped on a row target. */
		onmoverow?: (rowId: string, target: DropTarget) => void;
		/** The section edits (rename, recolour, add, move, delete); none, or `readonly`, and the bands are for reading. */
		sectionOps?: SectionOps;
		/** A section just added: its name opens for editing. */
		sectionFocus?: string | null;
		/** Executed only: the step ids to keep (graphModel `only`). */
		only?: Set<string>;
		/** One port per step: the answer it gave (graphModel `answerOf`). */
		answerOf?: (stepId: string) => string | null | undefined;
		/** After a card's title: the state icon and open button. */
		cardTrail?: Snippet<[StepNode]>;
		cardClass?: (stepId: string) => string | undefined;
		lineClass?: (lineKey: string) => string | undefined;
		termLit?: (id: string) => boolean;
		/** IMM-3553: whether a port (GraphPort.key) is the one the run left by: its dot is filled. */
		portTaken?: (portKey: string) => boolean;
		/** IMM-3553: after a for-each's name in its header: the run view's pass strip. The argument is the for-each's row id. */
		frameHead?: Snippet<[string]>;
		/** IMM-3553: a class on a for-each's frame, by its row id. */
		frameClass?: (rowId: string) => string | undefined;
		/** IMM-3553: extra width in px a card needs after its title, for what `cardTrail` draws there. */
		trailWidth?: (stepId: string) => number;
		/** IMM-3600: a short note on a back line (a Repeat's "round 2 of 3"), by its key; none draws nothing. */
		lineLabel?: (lineKey: string) => string | undefined;
		/** IMM-3603: add a step at the end of a scope (null the top level, else a for-each body by its row id). */
		onadd?: (scope: Scope) => void;
		/** IMM-3603: the Delete key on the selected card. */
		ondelete?: (stepId: string) => void;
		/** IMM-3603: the search's matches (search.ts keys) and the current one; unset marks nothing. */
		search?: { hits: ReadonlySet<string>; current: string | null };
		/** IMM-3603: the workflow's id, which its folded for-each frames are remembered under in this browser. */
		collapseKey?: string;
	} = $props();

	/** IMM-3603: the row ids of the for-each frames folded to their header. */
	const collapse = new CollapseState(untrack(() => collapseKey));
	$effect.pre(() => collapse.use(collapseKey));
	const foldedIds = $derived(allRows(flow.rows).filter((r) => r.forEach).map((r) => r.id));
	const folded = $derived(new Set(foldedIds.filter((id) => collapse.has(id))));

	/** Where a back line's note sits: beside the middle of its longest upward run, on the outer side. */
	const noteAt = (pts: { x: number; y: number }[]) => {
		let best: { x: number; y: number; len: number } | undefined;
		for (let i = 1; i < pts.length; i++) {
			const len = Math.abs(pts[i].y - pts[i - 1].y);
			if (pts[i].x === pts[i - 1].x && len > (best?.len ?? 0)) best = { x: pts[i].x, y: (pts[i].y + pts[i - 1].y) / 2, len };
		}
		return best;
	};

	const PAD = 8;
	let pane: HTMLElement | undefined = $state();
	/** The pane's inner width; unmeasured (0) lays out side by side. */
	let paneWidth = $state(0);
	let heights = $state<Record<string, number>>({});
	let open = $state<Record<string, boolean>>({});

	const options = $derived({ only, answerOf, sections, trail: trailWidth, folded });
	/** The model with every card closed, for the heights a card should fall back to. */
	const base = $derived(graphModel(flow, options));
	const model = $derived(graphModel(flow, { ...options, heights }));
	const layout = $derived(fitLayout(model, paneWidth > 0 ? Math.max(0, paneWidth - PAD * 2) : Infinity));

	const steps = $derived.by(() => {
		const out = new Map<string, StepNode>();
		const walk = (rows: Row[]) => {
			for (const row of rows) {
				for (const s of row.steps) out.set(s.id, s);
				if (row.forEach) walk(bodyOf(row.forEach));
			}
		};
		walk(flow.rows);
		return out;
	});
	const baseH = $derived.by(() => {
		const out = new Map<string, number>();
		const walk = (s: typeof base) => {
			for (const n of s.nodes) {
				out.set(n.id, n.h);
				if (n.inner) walk(n.inner);
			}
		};
		walk(base);
		return out;
	});

	/** Every step that has a values list (the cards with an OUTPUTS line), at every depth. */
	const outputIds = $derived(allRows(flow.rows).flatMap((r) => (r.forEach ? [] : r.steps.filter((x) => fieldsOf(x).length > 0).map((x) => x.id))));
	const anyOpen = $derived(outputIds.some((id) => open[id]));
	const anyFolded = $derived(foldedIds.some((id) => collapse.has(id)));
	const hasChrome = $derived(outputIds.length > 0 || foldedIds.length > 0);
	function collapseAll(on: boolean) {
		collapse.set(foldedIds, on);
		open = Object.fromEntries(outputIds.map((id) => [id, !on]));
	}

	/** IMM-3256: how the search marks a card or label: the current match, another match, dimmed (a card only), or not at all. */
	function searchMark(key: string, card: boolean): 'current' | 'match' | 'dim' | undefined {
		if (!search) return undefined;
		if (search.current === key) return 'current';
		if (search.hits.has(key)) return 'match';
		return card ? 'dim' : undefined;
	}

	const searchCurrent = $derived(search?.current ?? null);
	$effect(() => {
		const key = searchCurrent;
		if (!key) return;
		// A match inside a folded frame unfolds it.
		const id = key.startsWith('step:') ? key.slice(5) : undefined;
		if (id) {
			const hide = untrack(() => foldedIds.filter((f) => collapse.has(f) && allRows(bodyOf(allRows(flow.rows).find((r) => r.id === f)!.forEach!)).some((r) => r.steps.some((x) => x.id === id))));
			if (hide.length > 0) collapse.set(hide, false);
		}
		const el = pane;
		if (!el) return;
		tick().then(() => {
			const target = el.querySelector<HTMLElement>(`[data-search-key="${CSS.escape(key)}"]`);
			const still = typeof window.matchMedia === 'function' && window.matchMedia('(prefers-reduced-motion: reduce)').matches;
			target?.scrollIntoView?.({ block: 'center', inline: 'center', behavior: still ? 'auto' : 'smooth' });
		});
	});

	onMount(() => {
		if (!pane) return;
		paneWidth = pane.clientWidth;
		let raf = 0;
		let next = paneWidth;
		const ro = new ResizeObserver((entries) => {
			next = entries[entries.length - 1].contentRect.width;
			if (raf) return;
			raf = requestAnimationFrame(() => {
				raf = 0;
				paneWidth = next;
			});
		});
		ro.observe(pane);
		return () => {
			ro.disconnect();
			if (raf) cancelAnimationFrame(raf);
		};
	});

	/** A card's measured height: kept only when it differs from the closed one (an opened OUTPUTS list). */
	function resized(box: LayoutBox, natural: number) {
		const h = Math.round(natural - (box.ports.some((p) => p.hi) ? 14 : 0));
		const base = baseH.get(box.id);
		if (base === undefined || Math.abs(h - base) <= 1) {
			if (box.id in heights) {
				const { [box.id]: _drop, ...rest } = heights;
				heights = rest;
			}
		} else if (heights[box.id] !== h) heights = { ...heights, [box.id]: h };
	}

	const cards = $derived(layout.boxes.filter((b) => b.kind === 'step'));
	const terminals = $derived(layout.boxes.filter((b) => b.kind === 'start' || b.kind === 'end' || b.kind === 'fail'));
	const loops = $derived(layout.boxes.filter((b) => b.kind === 'foreach'));

	// IMM-3590: sections, the drag, and the menu.
	const editable = $derived(!readonly && !!(onmove || onmoverow));
	const sectionsEditable = $derived(!readonly && !!sectionOps);
	const bands = $derived(shownBands(flow, sections));
	const spans = $derived(rowSpans(flow, layout));
	const bandsDrawn = $derived(bandBoxes(spans, bands, layout.height));
	/** The row each step is in, for Shift-drag and the section items. */
	const rowOf = $derived.by(() => {
		const out = new Map<string, Row>();
		for (const s of spans) for (const st of s.row.steps) out.set(st.id, s.row);
		return out;
	});

	let plane: HTMLElement | undefined = $state();
	type Drag = { kind: 'step' | 'row'; id: string; title: string; x: number; y: number; target: DropTarget | null; problem: string | null; zones: Snapshot };
	let drag = $state<Drag | null>(null);
	let press: { kind: 'step' | 'row'; id: string; x: number; y: number; pointer?: number } | null = null;
	let swallow = false;
	const DRAG_AFTER = 4;
	const mark = $derived<DropMark | null>(drag?.target ? dropMark(flow, layout, drag.target, drag) : null);

	// IMM-3588: connecting by dragging from a port.
	type Connecting = { pointer: number | undefined; stepId: string; outcomeId: string | null; key: string; add: boolean; results: Map<string, ConnectResult>; over: { key: string; result: ConnectResult } | null; from: { x: number; y: number }; to: { x: number; y: number }; px: number; py: number };
	let connecting = $state<Connecting | null>(null);
	let cPress: { stepId: string; outcomeId: string | null; key: string; x: number; y: number; pointer: number | undefined } | null = null;
	let announce = $state('');
	const CONNECT_AFTER = 6;
	const connectable = $derived(!readonly && !!onthen);

	const addingOf = (stepId: string, outcomeId: string | null, add: boolean) => (add ? { outcomeId } : undefined);
	/** What every step, for-each and End of the flow would set for this answer. */
	function connectResults(stepId: string, outcomeId: string | null, add: boolean): Map<string, ConnectResult> {
		const out = new Map<string, ConnectResult>();
		const put = (t: ConnectTarget) => out.set(connectKey(t), connectThen(flow, stepId, t, addingOf(stepId, outcomeId, add)));
		put({ end: null });
		for (const st of flowSteps(flow)) put({ step: st.id });
		for (const r of allRows(flow.rows)) if (r.forEach) (put({ row: r.id }), put({ end: r.id }));
		return out;
	}

	/** The port's dot, in plane coordinates (where the line starts). */
	function portAt(key: string): { x: number; y: number } {
		for (const b of layout.boxes) {
			const p = b.ports.find((q) => q.key === key);
			if (p) return { x: p.x, y: b.y + b.h };
		}
		return { x: 0, y: 0 };
	}

	function portDown(stepId: string, key: string, e: PointerEvent) {
		onportdown?.(stepId, key, e);
		if (!connectable || drag || connecting || e.button > 0 || e.pointerType === 'touch') return;
		cPress = { stepId, outcomeId: parseRoute(key).outcomeId, key, x: e.clientX, y: e.clientY, pointer: e.pointerId };
	}

	/** The target under the pointer: a card, a for-each frame, or a scope's End (Fail is not a choice: it is `null` target with its own reason). */
	function targetOf(el: EventTarget | null): ConnectTarget | 'fail' | null {
		if (!(el instanceof Element) || !pane?.contains(el)) return null;
		const term = el.closest<HTMLElement>('[data-term]');
		if (term) return term.dataset.termKind === 'fail' ? 'fail' : { end: term.dataset.term!.slice(0, -'#end'.length) || null };
		const id = el.closest<HTMLElement>('[data-step]')?.dataset.step;
		return id ? (steps.has(id) ? { step: id } : { row: id }) : null;
	}

	const under = (e: PointerEvent): EventTarget | null => (typeof document.elementFromPoint === 'function' ? document.elementFromPoint(e.clientX, e.clientY) : null) ?? e.target;

	function overTarget(t: ConnectTarget | 'fail' | null) {
		const c = connecting;
		if (!c) return;
		const key = t === 'fail' ? 'fail' : t ? connectKey(t) : null;
		if (key === (c.over?.key ?? null)) return;
		c.over = key === null ? null : { key, result: t === 'fail' || !t ? { problem: NO_TARGET_HINT } : (c.results.get(key) ?? connectThen(flow, c.stepId, t, addingOf(c.stepId, c.outcomeId, c.add))) };
	}

	/** A target's state while connecting: one the answer may take (`ok`), under the pointer (`over`), or refused there (`no`). */
	function connectState(key: string): 'ok' | 'over' | 'no' | undefined {
		if (!connecting) return undefined;
		if (connecting.over?.key === key) return 'then' in connecting.over.result ? 'over' : 'no';
		const r = connecting.results.get(key);
		return r && 'then' in r ? 'ok' : undefined;
	}
	/** The End a terminal box is: its scope (null the top level), as connectKey names it. */
	const endKey = (id: string) => connectKey({ end: id.slice(0, -'#end'.length) || null });

	function stopConnect() {
		if (scrollFrame) cancelAnimationFrame(scrollFrame);
		scrollFrame = 0;
		cPress = null;
		connecting = null;
	}
	// A connect ends when the flow changes (an undo, say): the targets it worked out may be stale.
	$effect(() => {
		void flow;
		untrack(() => {
			if (connecting || cPress) stopConnect();
		});
	});

	function connectMove(e: PointerEvent): boolean {
		const mine = cPress ?? connecting;
		if (!mine) return false;
		const own = mine.pointer;
		// Another pointer's move is not ours; a move with the button up means the release was lost outside the window.
		if (own !== undefined && e.pointerId !== undefined && own !== e.pointerId) return true;
		if (e.buttons !== undefined && (e.buttons & 1) === 0) {
			stopConnect();
			return true;
		}
		if (cPress && !connecting) {
			if (Math.hypot(e.clientX - cPress.x, e.clientY - cPress.y) < CONNECT_AFTER) return true;
			const { stepId, outcomeId, key, pointer } = cPress;
			cPress = null;
			const from = portAt(key);
			connecting = { pointer, stepId, outcomeId, key, add: e.shiftKey, results: connectResults(stepId, outcomeId, e.shiftKey), over: null, from, to: from, px: e.clientX, py: e.clientY };
		}
		const c = connecting;
		if (!c || !plane) return false;
		e.preventDefault();
		if (e.shiftKey !== c.add) {
			c.add = e.shiftKey;
			c.results = connectResults(c.stepId, c.outcomeId, c.add);
			c.over = null;
		}
		const base = plane.getBoundingClientRect();
		c.to = { x: e.clientX - base.left, y: e.clientY - base.top };
		c.px = e.clientX;
		c.py = e.clientY;
		overTarget(targetOf(under(e)));
		if (!scrollFrame && scrollSpeed() !== 0) scrollFrame = requestAnimationFrame(scrollStep);
		return true;
	}

	/** Edge auto-scroll (autoscroll.ts): the pointer near the top or bottom of the scrolling box scrolls it a frame at a time. */
	let scrollFrame = 0;
	const scrollSpeed = () => {
		if (!connecting || !pane) return 0;
		const { top, bottom } = visibleSpan(scrollParent(pane));
		return edgeSpeed(connecting.py, top, bottom);
	};
	function scrollStep() {
		scrollFrame = 0;
		const speed = scrollSpeed();
		const c = connecting;
		if (speed === 0 || !c || !pane || !plane) return;
		scrollParent(pane).scrollTop += speed;
		const base = plane.getBoundingClientRect();
		c.to = { x: c.px - base.left, y: c.py - base.top };
		if (typeof document.elementFromPoint === 'function') overTarget(targetOf(document.elementFromPoint(c.px, c.py)));
		scrollFrame = requestAnimationFrame(scrollStep);
	}

	/** The answer's route now, to leave a release on where it goes already alone. */
	function routeNow(stepId: string, outcomeId: string | null): Then | undefined {
		const st = steps.get(stepId);
		if (st) return outcomeId === null ? st.then : st.outcomes.find((o) => o.id === outcomeId)?.then;
		return allRows(flow.rows).find((r) => r.id === stepId)?.then;
	}

	function connectEnd(commit: boolean, e?: PointerEvent): boolean {
		const own = (cPress ?? connecting)?.pointer;
		if (own !== undefined && e?.pointerId !== undefined && e.pointerId !== own) return true;
		if (cPress && !connecting) {
			cPress = null;
			return true;
		}
		const c = connecting;
		if (!c) return false;
		const t = commit && e ? targetOf(under(e)) : null;
		stopConnect();
		swallow = true;
		setTimeout(() => (swallow = false), 0);
		if (!t || t === 'fail') return true;
		const r = connectThen(flow, c.stepId, t, addingOf(c.stepId, c.outcomeId, e?.shiftKey === true));
		if ('problem' in r || thenValue(r.then) === thenValue(routeNow(c.stepId, c.outcomeId))) return true;
		onthen?.(c.stepId, c.outcomeId, r.then);
		const words = goesTo(flow, c.stepId, r.then);
		const label = layout.boxes.flatMap((b) => b.ports).find((p) => p.key === c.key)?.label;
		const name = [steps.get(c.stepId)?.title || UNTITLED, label].filter(Boolean).join(', ');
		announce = '';
		tick().then(() => (announce = `${name} now ${words}`));
		return true;
	}

	function titleOf(kind: 'step' | 'row', id: string): string {
		if (kind === 'step') return steps.get(id)?.title || UNTITLED;
		const row = spans.find((s) => s.row.id === id)?.row;
		return row?.forEach ? row.forEach.name : `Group of ${row?.steps.length ?? 0} steps`;
	}

	function down(e: PointerEvent, kind: 'step' | 'row', id: string) {
		if (!editable || drag || e.button > 0 || e.pointerType === 'touch') return;
		if ((e.target as HTMLElement).closest('input, textarea, button, a, [data-route], [data-testid="minimal-outputs"]')) return;
		const row = kind === 'step' ? rowOf.get(id) : undefined;
		// Shift takes the card's whole row (a group or a Repeat), when it holds more than the card.
		if (kind === 'step' && e.shiftKey && row && row.steps.length > 1) press = { kind: 'row', id: row.id, x: e.clientX, y: e.clientY, pointer: e.pointerId };
		else press = { kind, id, x: e.clientX, y: e.clientY, pointer: e.pointerId };
	}

	function begin(e: PointerEvent) {
		if (!press || !plane) return;
		const { kind, id } = press;
		press = null;
		drag = { kind, id, title: titleOf(kind, id), x: e.clientX, y: e.clientY, target: null, problem: null, zones: dropSnapshot(flow, layout, bands, { kind, id }) };
	}

	function move(e: PointerEvent) {
		if (connectMove(e)) return;
		if (press && press.pointer !== undefined && e.pointerId !== undefined && e.pointerId !== press.pointer) return;
		if ((press || drag) && e.buttons !== undefined && (e.buttons & 1) === 0) {
			// A release lost outside the window.
			press = null;
			if (drag) finish(false);
			return;
		}
		if (press && !drag) {
			if (Math.hypot(e.clientX - press.x, e.clientY - press.y) < DRAG_AFTER) return;
			begin(e);
		}
		if (!drag || !plane) return;
		e.preventDefault();
		drag.x = e.clientX;
		drag.y = e.clientY;
		const base = plane.getBoundingClientRect();
		const next = targetAt(drag.zones, e.clientX - base.left, e.clientY - base.top, drag.kind === 'row');
		const problem = next ? moveProblem(flow, drag.kind === 'row' ? { rowId: drag.id } : { stepId: drag.id }, next) : null;
		const target = problem ? null : next;
		if (JSON.stringify(target) !== JSON.stringify(drag.target)) drag.target = target;
		if (problem !== drag.problem) drag.problem = problem;
	}

	function finish(commit: boolean) {
		press = null;
		const d = drag;
		drag = null;
		if (!d) return;
		swallow = true;
		setTimeout(() => (swallow = false), 0);
		if (commit && d.target) (d.kind === 'row' ? onmoverow?.(d.id, d.target) : onmove?.(d.id, d.target));
	}

	/** Moves a step (or its row) one place. Quiet when it is at the end or the flow refuses. */
	function nudge(kind: 'step' | 'row', id: string, dir: 'up' | 'down') {
		const target = nudgeTarget(flow, id, kind, dir);
		if (!target || moveProblem(flow, kind === 'row' ? { rowId: id } : { stepId: id }, target)) return;
		if (kind === 'row') onmoverow?.(id, target);
		else onmove?.(id, target);
	}

	function keydown(e: KeyboardEvent) {
		if (e.key === 'Delete' && !readonly && ondelete && selected && steps.has(selected) && !(e.target as HTMLElement).closest('input, textarea, select, [contenteditable]')) {
			e.preventDefault();
			ondelete(selected);
			return;
		}
		if (e.key === 'Escape' && menu) {
			e.preventDefault();
			menu = null;
			return;
		}
		if (!editable || !e.altKey || (e.key !== 'ArrowUp' && e.key !== 'ArrowDown')) return;
		const el = e.target as HTMLElement;
		const id = el.dataset.step ?? el.dataset.grip;
		if (!id) return;
		e.preventDefault();
		const row = el.dataset.grip ? undefined : rowOf.get(id);
		const whole = el.dataset.grip !== undefined || (e.shiftKey && row !== undefined && row.steps.length > 1);
		if (whole) nudge('row', el.dataset.grip ?? row!.id, e.key === 'ArrowUp' ? 'up' : 'down');
		else nudge('step', id, e.key === 'ArrowUp' ? 'up' : 'down');
	}

	/** The card's context menu: move up or down, and (top-level steps) the section items. */
	let menu = $state<{ x: number; y: number; items: { label: string; run: () => void }[] } | null>(null);
	let menuEl: HTMLElement | undefined = $state();

	async function openMenu(e: MouseEvent, id: string) {
		if (readonly || !plane) return;
		const items: { label: string; run: () => void }[] = [];
		const up = nudgeTarget(flow, id, 'step', 'up');
		const down = nudgeTarget(flow, id, 'step', 'down');
		if (editable && up && !moveProblem(flow, { stepId: id }, up)) items.push({ label: 'Move up', run: () => nudge('step', id, 'up') });
		if (editable && down && !moveProblem(flow, { stepId: id }, down)) items.push({ label: 'Move down', run: () => nudge('step', id, 'down') });
		const row = rowOf.get(id);
		const top = row && flow.rows.some((r) => r.id === row.id);
		if (sectionsEditable && top) items.push(...sectionItems(flow, sections, bands, sectionOps!, row.id));
		if (items.length === 0) return;
		e.preventDefault();
		const base = plane.getBoundingClientRect();
		menu = { x: e.clientX - base.left, y: e.clientY - base.top, items };
		await tick();
		menuEl?.querySelector<HTMLElement>('button')?.focus();
	}

	function menuKey(e: KeyboardEvent) {
		const buttons = [...(menuEl?.querySelectorAll<HTMLElement>('button') ?? [])];
		const i = buttons.indexOf(document.activeElement as HTMLElement);
		if (e.key === 'ArrowDown') buttons[(i + 1) % buttons.length]?.focus();
		else if (e.key === 'ArrowUp') buttons[(i - 1 + buttons.length) % buttons.length]?.focus();
		else return;
		e.preventDefault();
	}
</script>

<svelte:window
	onpointermove={move}
	onpointerup={(e) => (connectEnd(true, e) ? undefined : drag ? finish(true) : (press = null))}
	onpointercancel={(e) => (connectEnd(false, e) ? undefined : drag ? finish(false) : (press = null))}
	onblur={() => (connecting || cPress ? stopConnect() : drag ? finish(false) : (press = null))}
	onkeydown={(e) => {
		if (e.key === 'Escape' && (connecting || cPress)) {
			e.preventDefault();
			stopConnect();
			return;
		}
		if (e.key === 'Escape' && drag) {
			e.preventDefault();
			finish(false);
		}
	}}
/>

<!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
<div
	bind:this={pane}
	class="pane"
	data-testid="minimal-graph"
	data-split={layout.split.length > 0 || undefined}
	onclickcapture={(e) => {
		// The click that ends a drag must not also select what it was over.
		if (swallow) {
			e.stopPropagation();
			e.preventDefault();
		}
	}}
	onclick={(e) => {
		menu = null;
		if (!(e.target as HTMLElement).closest('[data-step], [data-route], [data-band-label]')) onselect?.(null);
	}}
	onkeydown={keydown}
>
	{#if hasChrome}
		<div class="collapse-bar">
			<div class="collapse-buttons" role="group" aria-label="Collapse steps">
				<button type="button" class="chrome" data-testid="collapse-all" disabled={!anyOpen && foldedIds.every((id) => collapse.has(id))} title="Collapse all: close every OUTPUTS list and fold every for-each" onclick={() => collapseAll(true)}>
					<svg viewBox="0 0 16 16" width="12" height="12" aria-hidden="true"><path d="M4 3.5l4 3.5 4-3.5M4 12.5L8 9l4 3.5" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round" /></svg>
					Collapse all
				</button>
				<button type="button" class="chrome" data-testid="expand-all" disabled={!anyFolded && outputIds.every((id) => open[id])} title="Expand all: open every OUTPUTS list and unfold every for-each" onclick={() => collapseAll(false)}>
					<svg viewBox="0 0 16 16" width="12" height="12" aria-hidden="true"><path d="M4 7l4-3.5L12 7M4 9l4 3.5L12 9" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round" /></svg>
					Expand all
				</button>
			</div>
		</div>
	{/if}
	<div class="stage" style:height="{layout.height}px">
	{#each bandsDrawn as b (b.band.section.key)}
		<div class="band" data-testid="section-band" data-color={b.band.section.color} style:--tone="var(--tone-{b.band.section.color})" style:top="{b.top}px" style:height="{Math.max(0, b.bottom - b.top)}px"></div>
	{/each}
	{#each bandsDrawn as b (b.band.section.key)}
		<div class="band-label" data-band-label={b.band.section.key} data-search={searchMark(sectionKey(b.band.section.key), false)} data-search-key={search ? sectionKey(b.band.section.key) : undefined} style:top="{b.top + 1}px" style:height="{LABEL_H}px">
			<SectionLabel
				section={b.band.section}
				editable={sectionsEditable}
				autofocus={sectionFocus === b.band.section.key}
				removable={b.band.section.key !== INITIAL_KEY}
				onrename={(name) => sectionOps?.rename(b.band.section.key, name)}
				onrecolor={(color) => sectionOps?.recolor(b.band.section.key, color)}
				onremove={() => sectionOps?.remove(b.band.section.key)}
			/>
		</div>
	{/each}
	<div class="plane" bind:this={plane} style:width="{layout.width}px" style:height="{layout.height}px" class:dragging={drag !== null}>
		{#each layout.frames as f (f.id)}
			{@const box = loops.find((b) => b.id === f.id)}
			{#if box}
				<div class="frame {frameClass?.(f.id) ?? ''}" data-connect={connectState(f.id)} class:selected={selectedRow === f.id} data-step={f.id} data-testid="foreach-frame" data-search={searchMark(rowKey(f.id), false)} data-search-key={search ? rowKey(f.id) : undefined} style:left="{f.x}px" style:top="{f.y}px" style:width="{f.w}px" style:height="{f.h}px" style:--section={box.node.color}>
					<!-- svelte-ignore a11y_no_noninteractive_tabindex, a11y_no_noninteractive_element_interactions, a11y_click_events_have_key_events -->
					<p
						class="fhead"
						class:grip={editable}
						class:pick={!!onselectrow}
						style:height="{f.header}px"
						tabindex={editable || onselectrow ? 0 : undefined}
						data-grip={editable ? f.id : undefined}
						data-fhead={f.id}
						aria-label={editable ? `${box.node.title}, for-each. Alt plus arrow up or down moves it` : undefined}
						onpointerdown={(e) => down(e, 'row', f.id)}
						onclick={() => onselectrow?.(f.id)}
						onkeydown={(e) => {
							if (e.key === 'Enter' && !e.altKey && onselectrow) {
								e.preventDefault();
								onselectrow(f.id);
							}
						}}
					>
						<StepKindIcon kind="prompt" size={12} /><span class="ftitle">{box.node.title}</span>
						{#if box.node.sub}<span class="fsub">{box.node.sub}</span>{/if}
						{#if frameHead}{@render frameHead(f.id)}{/if}
						<!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
						<span class="fend" onclick={(e) => e.stopPropagation()}>
							{#if !readonly && onadd && !box.node.folded}
								<button type="button" class="fadd" aria-label="Add a step to {box.node.title}" title="Add a step" onpointerdown={(e) => e.stopPropagation()} onclick={(e) => {
									// IMM-3587: the add is not also a press on the header (which selects the for-each).
									e.stopPropagation();
									onadd(f.id);
								}}>
									<svg viewBox="0 0 16 16" width="12" height="12" aria-hidden="true"><path d="M8 3v10M3 8h10" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" /></svg>
								</button>
							{/if}
							<CollapseToggle expanded={!box.node.folded} name={box.node.title} what="the for-each" onclick={() => collapse.set([f.id], !collapse.has(f.id))} />
						</span>
					</p>
					{#each box.ports as p (p.key)}<span class="dot" style:left="{p.x - f.x}px" data-route={p.key} data-testid="port-{p.key}" onpointerdown={(e) => {
						if (connectable) {
							e.stopPropagation();
							portDown(f.id, p.key, e);
						}
					}}></span>{/each}
				</div>
			{/if}
		{/each}
		<svg class="lines" width={layout.width} height={layout.height} aria-hidden="true">
			{#each layout.lines as ln (ln.key + '>' + ln.to)}
				<g class="line {lineClass?.(ln.key) ?? ''}" class:loop={ln.loop} class:fail={ln.fail} data-testid="line" data-line={ln.key} data-to={ln.to}>
					<path d={ln.d} fill="none" />
					<path class="head" d={ln.head} />
				</g>
			{/each}
		</svg>
		{#each layout.lines as ln (ln.key + '>' + ln.to)}
			{@const note = ln.loop ? lineLabel?.(ln.key) : undefined}
			{@const at = note ? noteAt(ln.pts) : undefined}
			{#if note && at}<span class="note {lineClass?.(ln.key) ?? ''}" data-testid="line-note" data-line={ln.key} style:left="{at.x}px" style:top="{at.y}px">{note}</span>{/if}
		{/each}
		{#each terminals as b (b.id)}
			<div class="slot" style:left="{b.x}px" style:top="{b.y}px" style:width="{b.w}px" data-term={b.id} data-term-kind={b.kind} data-connect={b.kind === 'end' ? connectState(endKey(b.id)) : b.kind === 'fail' ? connectState('fail') : undefined}>
				<GraphTerminal kind={b.kind as 'start' | 'end' | 'fail'} label={b.node.title} lit={termLit?.(b.id) ?? false} />
			</div>
		{/each}
		{#each cards as b (b.id)}
			{@const step = steps.get(b.id)}
			{#if step}
				<div
					class="slot {cardClass?.(b.id) ?? ''}"
					data-connect={connectState(b.id)}
					class:lifted={drag?.kind === 'step' && drag.id === b.id}
					data-search={searchMark(stepKey(b.id), true)}
					data-search-key={search ? stepKey(b.id) : undefined}
					style:left="{b.x}px"
					style:top="{b.y}px"
					style:width="{b.w}px"
					role="presentation"
					onpointerdown={(e) => down(e, 'step', b.id)}
					oncontextmenu={(e) => openMenu(e, b.id)}
				>
					<MinimalStepCard
						{step}
						{readonly}
						color={b.node.color}
						selected={selected === b.id}
						ports={b.ports.map((p) => ({ key: p.key, label: p.label, fail: p.fail, x: p.x - b.x, hi: p.hi, taken: portTaken?.(p.key) }))}
						outputsOpen={open[b.id] ?? false}
						ontoggleoutputs={(v) => (open = { ...open, [b.id]: v })}
						onselect={() => onselect?.(b.id)}
						onportdown={onportdown || connectable ? (key, e) => portDown(b.id, key, e) : undefined}
						onresize={(h) => resized(b, h)}
						onfields={(f, u) => onfields?.(b.id, f, u)}
						onforeach={onforeach && !readonly && canAddForEach(flow, b.id) ? (fieldId) => onforeach(b.id, fieldId) : undefined}
						trail={cardTrail ? trail : undefined}
					/>
				</div>
				{#snippet trail()}{@render cardTrail?.(step)}{/snippet}
			{/if}
		{/each}
		{#if connecting}
			<svg class="connect-line" width={layout.width} height={layout.height} aria-hidden="true" data-testid="connect-line" data-state={connecting.over ? ('then' in connecting.over.result ? 'ok' : 'no') : undefined}>
				<path d="M{connecting.from.x} {connecting.from.y}L{connecting.to.x} {connecting.to.y}" />
				<circle cx={connecting.to.x} cy={connecting.to.y} r="4" />
			</svg>
		{/if}
		{#if mark}
			<div class="mark" data-testid="drop-mark" data-section={mark.section} style:left="{mark.x}px" style:top="{mark.y}px" style:width="{mark.w}px" style:height="{mark.h}px" aria-hidden="true"></div>
		{/if}
		{#if menu}
			<div class="menu" role="menu" tabindex="-1" aria-label="Step actions" bind:this={menuEl} style:left="{menu.x}px" style:top="{menu.y}px" onkeydown={menuKey}>
				{#each menu.items as item (item.label)}
					<button type="button" role="menuitem" onclick={() => { const run = item.run; menu = null; run(); }}>{item.label}</button>
				{/each}
			</div>
		{/if}
	</div>
	</div>
	{#if !readonly && (onadd || (sectionOps && sections.length < MAX_SECTIONS))}
		<div class="adds">
			{#if onadd}
				<button type="button" class="chrome" aria-label="Add a step" title="Add a step" onclick={() => onadd(null)}>
					<svg viewBox="0 0 16 16" width="12" height="12" aria-hidden="true"><path d="M8 3v10M3 8h10" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" /></svg>
				</button>
			{/if}
			{#if sectionOps && sections.length < MAX_SECTIONS}
				<button type="button" class="chrome" aria-label="Add a section with a new step" title="Add a section" onclick={() => sectionOps.addAtEnd()}>+ Section</button>
			{/if}
		</div>
	{/if}
</div>

<p class="visually-hidden" aria-live="polite" data-testid="connect-announce">{announce}</p>
{#if connecting?.over && 'problem' in connecting.over.result}
	<p class="hint" role="status" data-testid="connect-hint" style:left="{connecting.px + 12}px" style:top="{connecting.py + 20}px">{connecting.over.result.problem}</p>
{/if}

{#if drag}
	<div class="ghost" aria-hidden="true" style:left="{drag.x + 10}px" style:top="{drag.y + 10}px">{drag.title}</div>
	{#if drag.problem}
		<p class="hint" role="status" data-testid="drop-hint" style:left="{drag.x + 12}px" style:top="{drag.y + 28}px">{drag.problem}</p>
	{/if}
{/if}

<style>
	.pane {
		overflow: auto;
		/* IMM-3587: a page may start the graph lower (the editor, below its floating toolbar on a phone). */
		padding: var(--flow-pad-top, 8px) 8px 8px;
		box-sizing: border-box;
		width: 100%;
		min-height: 100%;
	}

	/* IMM-3590: the stage is as wide as the pane (or the graph), so the section bands run edge to edge behind the plane. */
	.stage {
		position: relative;
		box-sizing: border-box;
		margin: 0 -8px;
		padding: 0 8px;
		width: max-content;
		min-width: calc(100% + 16px);
	}

	.plane {
		position: relative;
		z-index: 1;
		margin: 0 auto;
	}

	.plane.dragging {
		cursor: grabbing;
		user-select: none;
	}

	.band {
		position: absolute;
		inset-inline: 0;
		box-sizing: border-box;
		border-top: 1.5px solid color-mix(in srgb, var(--tone) 50%, transparent);
		background: color-mix(in srgb, var(--tone) 9%, transparent);
	}

	.band-label {
		position: absolute;
		left: 8px;
		z-index: 2;
		display: flex;
		align-items: center;
		min-width: 0;
		font-size: 11px;
	}

	.collapse-bar {
		position: sticky;
		left: 0;
		z-index: 3;
		display: flex;
		/* IMM-3587: a page with its own controls over the graph's top-right corner puts these at the start. */
		justify-content: var(--graph-chrome-align, flex-end);
		padding: 0 0 4px;
	}

	.collapse-buttons,
	.adds,
	.fend {
		display: flex;
		align-items: center;
		gap: 4px;
	}

	.adds {
		position: sticky;
		left: 0;
		padding-top: 6px;
	}

	.fend {
		margin-left: auto;
	}

	.chrome,
	.fadd {
		display: inline-flex;
		align-items: center;
		gap: 4px;
		min-height: 20px;
		padding: 0 6px;
		border: 1px solid var(--divider, var(--border));
		border-radius: 4px;
		background: var(--surface-raised, var(--surface));
		color: var(--ink-dim);
		font: inherit;
		font-size: 11px;
		cursor: pointer;
	}

	.fadd {
		min-height: 16px;
		padding: 0 3px;
	}

	.chrome:hover:not(:disabled),
	.fadd:hover {
		color: var(--ink);
	}

	.chrome:disabled {
		opacity: 0.5;
		cursor: default;
	}

	/* IMM-3603: the search. A match gets a soft accent outline, the current one a strong ring, any other card fades. */
	.slot[data-search='match'] :global(.card),
	.frame[data-search='match'],
	.band-label[data-search='match'] :global(.label) {
		outline: 2px solid color-mix(in srgb, var(--accent) 40%, transparent);
		outline-offset: 2px;
	}

	.slot[data-search='current'] :global(.card),
	.frame[data-search='current'],
	.band-label[data-search='current'] :global(.label) {
		outline: 3px solid var(--accent);
		outline-offset: 2px;
	}

	.slot[data-search='dim'] {
		opacity: 0.5;
	}

	.slot.lifted {
		opacity: 0.4;
	}

	.fhead.grip {
		cursor: grab;
	}

	.mark {
		position: absolute;
		z-index: 3;
		border-radius: 1px;
		background: var(--accent);
		pointer-events: none;
	}

	.menu {
		position: absolute;
		z-index: 4;
		display: flex;
		flex-direction: column;
		min-width: 120px;
		padding: 2px;
		border: 1px solid var(--border);
		border-radius: 4px;
		background: var(--surface);
		box-shadow: 0 2px 8px color-mix(in srgb, var(--ink) 20%, transparent);
	}

	.menu button {
		padding: 3px 8px;
		border: 0;
		border-radius: 3px;
		background: none;
		color: var(--ink);
		font-size: 11px;
		text-align: left;
		cursor: pointer;
	}

	.menu button:hover,
	.menu button:focus-visible {
		background: var(--surface-2, var(--border));
	}

	.ghost,
	.hint {
		position: fixed;
		z-index: 50;
		max-width: 240px;
		padding: 2px 6px;
		border: 1px solid var(--border);
		border-radius: 4px;
		background: var(--surface);
		font-size: 11px;
		pointer-events: none;
	}

	.hint {
		margin: 0;
		color: var(--ink-dim);
	}

	/* IMM-3588: the live line, dashed blue, solid green over a target the answer may take, red over one it may not. */
	.connect-line {
		position: absolute;
		inset: 0;
		z-index: 3;
		overflow: visible;
		pointer-events: none;
	}

	.connect-line path {
		fill: none;
		stroke: var(--tone-blue);
		stroke-width: 2;
		stroke-dasharray: 5 4;
	}

	.connect-line circle {
		fill: var(--tone-blue);
	}

	.connect-line[data-state='ok'] path {
		stroke: var(--tone-green);
		stroke-dasharray: none;
	}

	.connect-line[data-state='ok'] circle {
		fill: var(--tone-green);
	}

	.connect-line[data-state='no'] path {
		stroke: var(--red);
	}

	.connect-line[data-state='no'] circle {
		fill: var(--red);
	}

	/* Every target the answer may take is outlined, the one under the pointer firmly; a refused one under it is red. */
	.slot[data-connect],
	.frame[data-connect] {
		outline: 2px dashed color-mix(in srgb, var(--tone-blue) 60%, transparent);
		outline-offset: 2px;
		border-radius: 4px;
	}

	.slot[data-connect='over'],
	.frame[data-connect='over'] {
		outline: 3px solid var(--tone-green);
	}

	.slot[data-connect='no'],
	.frame[data-connect='no'] {
		outline: 2px solid var(--red);
		cursor: not-allowed;
	}

	.visually-hidden {
		position: absolute;
		width: 1px;
		height: 1px;
		margin: -1px;
		overflow: hidden;
		clip-path: inset(50%);
		white-space: nowrap;
	}

	.slot,
	.frame {
		position: absolute;
		box-sizing: border-box;
	}

	/* IMM-3553: a card in a run: not started is faded, running has a blue ring, waiting amber, failed a red tint. */
	.slot.run-pending,
	.slot.run-skipped {
		opacity: 0.5;
	}

	.slot.run-running :global(.card) {
		border-color: var(--tone-blue);
		box-shadow: 0 0 0 2px color-mix(in srgb, var(--tone-blue) 35%, transparent);
	}

	.slot.run-waiting :global(.card) {
		border-color: var(--tone-amber);
		box-shadow: 0 0 0 2px color-mix(in srgb, var(--tone-amber) 35%, transparent);
	}

	.slot.run-failed :global(.card) {
		border-color: var(--red);
		background: color-mix(in srgb, var(--red) 8%, var(--page));
	}

	.slot.opened :global(.card) {
		outline: 2px solid var(--focus-ring);
		outline-offset: 1px;
	}

	.frame.run-running {
		border-color: var(--tone-blue);
	}

	.frame.run-waiting {
		border-color: var(--tone-amber);
	}

	.frame.run-failed {
		border-color: var(--red);
	}

	.fhead :global(.item-strip) {
		min-width: 0;
		max-width: 60%;
	}

	.slot[data-term] {
		display: flex;
		justify-content: center;
	}

	.frame.selected {
		outline: 2px solid var(--focus-ring);
		outline-offset: 1px;
	}

	.fhead.pick {
		cursor: pointer;
	}

	.frame {
		border: 1.5px dashed color-mix(in srgb, var(--section, var(--ink-dim)) 45%, var(--graph-card-border));
		border-radius: 8px;
		background: color-mix(in srgb, var(--section, var(--ink-dim)) 5%, transparent);
	}

	.fhead {
		display: flex;
		align-items: center;
		gap: 4px;
		margin: 0;
		padding: 0 8px;
		font-size: 11px;
		font-weight: 600;
		color: var(--ink-dim);
		white-space: nowrap;
	}

	.fsub {
		font-size: 9px;
		color: var(--ink-dim);
	}

	.dot {
		position: absolute;
		bottom: -3px;
		width: 7px;
		height: 7px;
		box-sizing: border-box;
		transform: translateX(-50%);
		border-radius: 50%;
		border: 1.5px solid var(--graph-edge);
		background: var(--page);
	}

	.lines {
		position: absolute;
		inset: 0;
		overflow: visible;
		pointer-events: none;
	}

	.line path {
		stroke: var(--graph-edge);
		stroke-width: 1.25;
	}

	.line .head {
		fill: var(--graph-edge);
		stroke: none;
	}

	/* IMM-3553: the path a run took is solid ink; every other line stays faint and dashed. */
	.line.taken path {
		stroke: var(--ink);
		stroke-width: 1.75;
		stroke-dasharray: none;
		opacity: 1;
	}

	.line.taken .head {
		fill: var(--ink);
	}

	.line.taken.fail path {
		stroke: var(--red);
	}

	.line.taken.fail .head {
		fill: var(--red);
	}

	.line.idle path {
		stroke-dasharray: 3 3;
		opacity: 0.45;
	}

	.line.idle .head {
		opacity: 0.45;
	}

	.note {
		position: absolute;
		z-index: 2;
		transform: translate(-50%, -50%);
		padding: 0 3px;
		border-radius: 3px;
		background: var(--page);
		color: var(--accent, var(--ink-dim));
		font-size: 9px;
		line-height: 12px;
		white-space: nowrap;
		pointer-events: none;
	}

	.note.idle {
		opacity: 0.6;
	}

	.line.loop path {
		stroke: var(--accent);
	}

	.line.loop .head {
		fill: var(--accent);
	}

	.line.fail path {
		stroke: var(--red);
		stroke-dasharray: 3 3;
	}

	.line.fail .head {
		fill: var(--red);
		stroke: none;
	}
</style>
