<script lang="ts">
	import { getContext, onMount, tick } from 'svelte';
	import { newField, newSubField, OUTPUT_TYPES, SUB_FIELD_TYPES, isListField, typeWords, type OutputFieldDraft, type OutputType, type SubFieldDraft } from './flow';
	import { MAX_FIELD_DESCRIPTION, MAX_FIELD_LABEL, MAX_OUTPUT_FIELDS, OBJECT_EMPTY, OBJECT_FULL } from './fieldRules';
	import { autosize } from './autosize';
	import { clearOf, panelOffset } from './panelPosition';
	import { scrollParent } from './autoscroll';
	import { NAMING, type Naming, type Unnamed } from './history';
	

	/**
	 * IMM-3558: a list of values (a step's output fields) as compact rows, reusable wherever a step's values are shown.
	 *
	 * At rest each value is one line, its name then its type in words (`Text`, `List of Number`, `Object (12)`), with no
	 * description and no type control. Pressing the name edits it with its description under it (Enter or leaving saves
	 * both, Shift+Enter adds a line to the description, Escape cancels both). Pressing the type word opens a small menu of
	 * the types and the List toggle. An object's fields expand under it as the same rows, indented. Read-only, the
	 * description is the name's tooltip.
	 *
	 * The rows flow down into columns of at most ROWS rows each (CSS grid, about 140px a column), so a long list makes
	 * the card wider rather than taller; a row never splits across columns.
	 *
	 * Hovering, focusing or tapping a value shows its toolbar (For each on a list, Make variable, remove): see the
	 * IMM-3187 and IMM-3270 notes below. `chips` is the run view's compact card (IMM-3549): every value a chip on one line.
	 */
	let {
		fields,
		onchange,
		owner,
		readonly = false,
		taken,
		reserved,
		variables,
		onforeach,
		autoname = false,
		addable = true,
		sending,
		finishOwner,
		chips = false
	}: {
		fields: OutputFieldDraft[];
		/** IMM-3201: `unnamed` marks an add not yet named, or its undoing, so the page keeps the add and its name as one undo entry. */
		onchange: (fields: OutputFieldDraft[], unnamed?: Unnamed) => void;
		/** What the values belong to, as + field's label says it: "Review", "output Approved". */
		owner: string;
		readonly?: boolean;
		/** Why a value may not take a name another value of the step has (IMM-3196), or ''. */
		taken?: (label: string, id: string) => string;
		/** IMM-3230: why a value may not take a name (a gate's comment), shown under it, or ''. */
		reserved?: (label: string, id: string) => string;
		/** IMM-3234: the promote toggle (see Outcomes). No toggle when unset. */
		variables?: { name: (fieldId: string) => string; problem: (fieldId: string) => string; blocked: string; saved?: (fieldId: string) => boolean };
		/** Fan out over a list value: a for-each after the step (IMM-3184). */
		onforeach?: (fieldId: string) => void;
		/** Start naming a lone unnamed value when shown (a step that just got its first one). */
		autoname?: boolean;
		/** Whether + field shows (with the step's other hover controls). */
		addable?: boolean;
		/** IMM-3201: whether the owner is sending a change of its own, so a held name is not finished in the middle of it. */
		sending?: () => boolean;
		/**
		 * IMM-3201: finishes a name the owner is editing (an output's), so an edit here lands after it as its own undo
		 * entry. A press here keeps focus, so that name is not blurred and saved by itself.
		 */
		finishOwner?: () => void;
		/** IMM-3549: the run view's compact card, every value a chip on one line. */
		chips?: boolean;
	} = $props();

	/** IMM-3558: the most rows a column has before the values flow into the next. */
	const ROWS = 6;

	type Editing = { kind: 'field' | 'sub'; id: string };
	let editing: Editing | null = $state(null);
	let draft = $state('');
	let descDraft = $state('');
	/** Why the name being edited is refused (taken or reserved): the input turns red, and this is its accessible description. */
	let clash = $state('');
	/** IMM-3230: a reserved name's reason, shown under it. */
	let refused = $state('');
	/** IMM-3234: a promotion just refused, with the server's words, shown under its value until the next edit. */
	let varRefused: { id: string; text: string } | null = $state(null);
	/** IMM-3245: the objects whose fields are shown, by value id. */
	let open: string[] = $state([]);
	/** IMM-3245: an object whose 21st field was refused, with the server's words shown under its fields. */
	let subRefused: string | null = $state(null);
	/** IMM-3558: the value or object field whose type menu is open, by id. */
	let menuFor: string | null = $state(null);
	/** IMM-3187: the value last pressed: its toolbar stays open until a press lands outside the list. */
	let selected: string | null = $state(null);
	let nameInput: HTMLInputElement | undefined = $state();
	let root: HTMLElement | undefined = $state();
	const uid = $props.id();

	/**
	 * IMM-3201: the values just sent, until the owner has them back (the next microtask), so a change made right after
	 * another (a name finished first) builds on it.
	 */
	let sent: OutputFieldDraft[] | null = null;
	let busy = false;
	const cur = () => sent ?? fields;

	function change(next: OutputFieldDraft[], unnamed?: Unnamed): OutputFieldDraft[] {
		sent = next;
		queueMicrotask(() => {
			if (sent === next) sent = null;
		});
		busy = true;
		try {
			if (unnamed) onchange(next, unnamed);
			else onchange(next);
		} finally {
			busy = false;
		}
		return next;
	}

	const nameOf = (f: { label: string }) => f.label || 'Unnamed field';
	/** What an object's fields belong to: each item of a list of objects, or the object itself. */
	const itemOf = (f: OutputFieldDraft) => (f.list ? `each ${nameOf(f)} item` : nameOf(f));
	const isEditing = (kind: Editing['kind'], id: string) => editing?.kind === kind && editing.id === id;
	const isOpen = (id: string) => open.includes(id);
	const countWords = (n: number) => (n === 0 ? 'no fields' : n === 1 ? '1 field' : `${n} fields`);
	const sentence = (words: string) => `${words[0].toUpperCase()}${words.slice(1)}.`;
	const same = (a: string, b: string) => a.trim().toLowerCase() === b.toLowerCase();

	const findField = (id: string, from = cur()) => from.find((f) => f.id === id);
	const findSub = (id: string, from = cur()): { field: OutputFieldDraft; sub: SubFieldDraft } | undefined => {
		for (const f of from) {
			const sub = f.fields?.find((x) => x.id === id);
			if (sub) return { field: f, sub };
		}
		return undefined;
	};
	const updateField = (id: string, fn: (f: OutputFieldDraft) => OutputFieldDraft, from = cur()) => from.map((f) => (f.id === id ? fn(f) : f));
	const mapSubs = (fieldId: string, fn: (subs: SubFieldDraft[]) => SubFieldDraft[], from = cur()) => updateField(fieldId, (f) => ({ ...f, fields: fn(f.fields ?? []) }), from);
	const updateSub = (id: string, patch: Partial<SubFieldDraft>, from = cur()) => {
		const at = findSub(id, from);
		return at ? mapSubs(at.field.id, (ss) => ss.map((x) => (x.id === id ? { ...x, ...patch } : x)), from) : from;
	};
	const withoutSub = (id: string, from = cur()) => {
		const at = findSub(id, from);
		return at ? mapSubs(at.field.id, (ss) => ss.filter((x) => x.id !== id), from) : from;
	};
	/** IMM-3201: a value added and not yet named: changes to it are part of its add. */
	const blank = (id: string, from = cur()) => findField(id, from)?.label === '' || findSub(id, from)?.sub.label === '';

	/** IMM-3201: while a value just added is named, the page may ask for its name to be finished before another edit. */
	const naming = getContext<Naming | undefined>(NAMING);
	$effect(() => {
		if (!naming || readonly || editing === null || !blank(editing.id, fields)) return;
		return naming.hold(() => {
			if (!busy && !sending?.()) commit(true);
		});
	});

	/** Pressing a toolbar button or a menu item keeps focus where it is, so a name being edited is not blurred and saved mid-press (IMM-3187). */
	const keepFocus = (e: PointerEvent) => e.preventDefault();

	async function edit(kind: Editing['kind'], id: string) {
		if (readonly) return;
		finishOwner?.();
		varRefused = null;
		menuFor = null;
		// IMM-3201: a name being edited elsewhere is finished first, not left behind half done.
		if (editing && !isEditing(kind, id)) commit(true);
		const item = kind === 'field' ? findField(id) : findSub(id)?.sub;
		draft = item?.label ?? '';
		descDraft = item?.description ?? '';
		clash = '';
		refused = '';
		editing = { kind, id };
		await tick();
		nameInput?.focus();
		nameInput?.select();
	}

	/** Finishes the name being edited, if any (a press elsewhere in the step that keeps focus). */
	export function finish() {
		commit(true);
	}

	/** Adds a value and starts naming it. */
	export async function addField() {
		// IMM-3201: a name being edited is committed first, so it is its own undo entry, not part of this add.
		finishOwner?.();
		const base = commit(true);
		const f = newField();
		change([...base, f], 'add');
		await tick();
		await edit('field', f.id);
	}

	/** IMM-3244: cut by code points, as the server counts, so an emoji is never split; trailing space dropped. */
	const cut = (text: string) => Array.from(text.replace(/\s+$/, '')).slice(0, MAX_FIELD_DESCRIPTION).join('');

	/** Saves the name and description being edited (`leaving`: cancels when refused). Returns the values after it. */
	function commit(leaving = false): OutputFieldDraft[] {
		if (editing === null) return cur();
		const { kind, id } = editing;
		const label = draft.trim();
		const description = cut(descDraft);
		if (kind === 'sub') {
			const at = findSub(id);
			clash = at && label !== '' && at.field.fields!.some((x) => x.id !== id && same(x.label, label)) ? `Another field of ${nameOf(at.field)} is called that` : '';
			if (clash) return leaving ? cancel() : cur();
			editing = null;
			if (!at) return cur();
			if (label === '' && at.sub.label === '') return change(withoutSub(id), 'drop');
			const patch: Partial<SubFieldDraft> = {};
			if (label !== '' && label !== at.sub.label) patch.label = label;
			if (description !== (at.sub.description ?? '')) patch.description = description;
			return Object.keys(patch).length ? change(updateSub(id, patch)) : cur();
		}
		clash = label === '' ? '' : (taken?.(label, id) ?? '');
		refused = !clash && label !== '' && reserved ? reserved(label, id) : '';
		if (refused) clash = refused;
		if (clash) return leaving ? cancel() : cur();
		editing = null;
		const f = findField(id);
		if (!f) return cur();
		// A value that never got a name is dropped; a named one keeps its name when emptied.
		if (label === '' && f.label === '') return change(cur().filter((x) => x.id !== id), 'drop');
		const patch: Partial<OutputFieldDraft> = {};
		if (label !== '' && label !== f.label) patch.label = label;
		if (description !== (f.description ?? '')) patch.description = description;
		return Object.keys(patch).length ? change(updateField(id, (x) => ({ ...x, ...patch }))) : cur();
	}

	/** Drops the edit (and the value, if it never got a name). */
	function cancel(): OutputFieldDraft[] {
		if (editing === null) return cur();
		const { kind, id } = editing;
		editing = null;
		clash = '';
		refused = '';
		if (kind === 'field' && findField(id)?.label === '') return change(cur().filter((x) => x.id !== id), 'drop');
		if (kind === 'sub' && findSub(id)?.sub.label === '') return change(withoutSub(id), 'drop');
		return cur();
	}

	/** Leaving the name or its description saves both, unless focus moves between the two. */
	function leave(e: FocusEvent) {
		const to = e.relatedTarget;
		if (to instanceof Node && (e.currentTarget as HTMLElement).closest('.edit')?.contains(to)) return;
		commit(true);
	}

	function nameKey(e: KeyboardEvent) {
		if (e.key === 'Enter') {
			e.preventDefault();
			commit();
		} else if (e.key === 'Escape') {
			e.preventDefault();
			e.stopPropagation();
			cancel();
		}
	}

	/** IMM-3275: in a description Enter saves, as leaving does; Shift+Enter adds a line. */
	function descriptionKey(e: KeyboardEvent) {
		if (e.key === 'Enter' && !e.shiftKey && !e.isComposing) {
			e.preventDefault();
			commit();
		} else if (e.key === 'Escape') {
			e.preventDefault();
			e.stopPropagation();
			cancel();
		}
	}

	/** Removes a value; the one being named is cancelled first, a name in progress on another finished first. */
	function remove(id: string) {
		finishOwner?.();
		const base = isEditing('field', id) ? cancel() : commit(true);
		if (!findField(id, base)) return;
		change(
			base.filter((x) => x.id !== id),
			blank(id, base) ? 'drop' : undefined
		);
	}

	/** IMM-3245: shows or hides an object's fields; a name in progress is finished first. */
	function toggleOpen(id: string) {
		finishOwner?.();
		if (editing) commit(true);
		subRefused = null;
		open = isOpen(id) ? open.filter((x) => x !== id) : [...open, id];
	}

	/** IMM-3245: adds a field to an object and starts naming it; past the server's 20 it is refused, saying why. */
	export async function addSub(fieldId: string) {
		finishOwner?.();
		const base = commit(true);
		const f = findField(fieldId, base);
		if (!f) return;
		if ((f.fields ?? []).length >= MAX_OUTPUT_FIELDS) {
			subRefused = fieldId;
			return;
		}
		subRefused = null;
		if (!isOpen(fieldId)) open = [...open, fieldId];
		const s = newSubField();
		change(
			mapSubs(fieldId, (ss) => [...ss, s], base),
			'add'
		);
		await tick();
		await edit('sub', s.id);
	}

	function removeSub(id: string) {
		finishOwner?.();
		subRefused = null;
		const base = isEditing('sub', id) ? cancel() : commit(true);
		if (!findSub(id, base)) return;
		change(withoutSub(id, base), blank(id, base) ? 'drop' : undefined);
	}

	/** The values as they stand before a type change: another value's name in progress is finished first (IMM-3201). */
	const before = (id: string) => {
		finishOwner?.();
		return editing && editing.id !== id ? commit(true) : cur();
	};

	/** IMM-3245, IMM-3274: a value's type, and whether it is a list; changing the one being named is part of its add. */
	function retype(id: string, type: OutputType) {
		const base = before(id);
		const f = findField(id, base);
		if (!f || f.type === type) return;
		// A value made an object shows its fields, so the first one can be added at once.
		if (type === 'object' && !isOpen(id)) open = [...open, id];
		change(
			updateField(id, (x) => ({ ...x, type }), base),
			blank(id, base) ? 'add' : undefined
		);
	}

	function relist(id: string) {
		const base = before(id);
		if (!findField(id, base)) return;
		change(
			updateField(id, (x) => (x.list ? (({ list: _list, ...rest }) => rest)(x) : { ...x, list: true }), base),
			blank(id, base) ? 'add' : undefined
		);
	}

	function retypeSub(id: string, type: OutputType) {
		const base = before(id);
		const at = findSub(id, base);
		if (!at || at.sub.type === type || type === 'object') return;
		change(updateSub(id, { type }, base), blank(id, base) ? 'add' : undefined);
	}

	function relistSub(id: string) {
		const base = before(id);
		const at = findSub(id, base);
		if (!at) return;
		change(updateSub(id, { list: !at.sub.list }, base), blank(id, base) ? 'add' : undefined);
	}

	/** IMM-3234: promotes a value to a variable, or stops; a promotion the server would refuse is refused here, saying why. */
	function toggleVariable(id: string) {
		const base = before(id);
		const f = findField(id, base);
		if (!f || !variables) return;
		if (!f.variable) {
			if (variables.blocked) return;
			const why = variables.problem(id);
			if (why) {
				varRefused = { id, text: why };
				return;
			}
		}
		varRefused = null;
		change(updateField(id, (x) => (x.variable ? withoutVariable(x) : { ...x, variable: true }), base));
	}

	/** IMM-3234: a value no longer a variable; one never saved drops its pinned name too, so it follows its label again. */
	const withoutVariable = (f: OutputFieldDraft): OutputFieldDraft => {
		const { variable: _variable, ...rest } = f;
		if (variables?.saved?.(f.id)) return rest;
		const { name: _name, ...unpinned } = rest;
		return unpinned;
	};

	/** IMM-3558: the type menu of a value or an object's field: opened by its type word, closed by a pick, Escape or a press outside. */
	async function openMenu(id: string) {
		if (readonly) return;
		menuFor = menuFor === id ? null : id;
		// A name being edited keeps focus (the menu's items keep it too), so retyping a value being named is part of its add.
		if (menuFor === null || editing) return;
		await tick();
		const items = menuItems();
		(items.find((b) => b.getAttribute('aria-checked') === 'true') ?? items[0])?.focus();
	}

	const menuItems = () => [...(root?.querySelectorAll<HTMLElement>('.type-menu [role^="menuitem"]') ?? [])];

	function closeMenu(refocus: boolean) {
		const id = menuFor;
		menuFor = null;
		// The type word takes focus back, unless a name is being edited, which keeps it.
		if (refocus && id && !editing) tick().then(() => root?.querySelector<HTMLElement>(`[data-type-of="${id}"]`)?.focus());
	}

	function menuKey(e: KeyboardEvent) {
		const items = menuItems();
		const at = items.indexOf(document.activeElement as HTMLElement);
		const move = (to: number) => {
			e.preventDefault();
			items[(to + items.length) % items.length]?.focus();
		};
		if (e.key === 'ArrowDown') move(at + 1);
		else if (e.key === 'ArrowUp') move(at - 1);
		else if (e.key === 'Home') move(0);
		else if (e.key === 'End') move(items.length - 1);
		else if (e.key === 'Escape') {
			e.preventDefault();
			e.stopPropagation();
			closeMenu(true);
		} else if (e.key === 'Tab') closeMenu(false);
	}

	function pick(kind: 'field' | 'sub', id: string, type: OutputType | 'list') {
		if (kind === 'field') {
			if (type === 'list') relist(id);
			else retype(id, type);
		} else if (type === 'list') relistSub(id);
		else retypeSub(id, type);
		closeMenu(true);
	}

	function outside(e: PointerEvent) {
		if (!(e.target instanceof Node)) return;
		if (root && !root.contains(e.target)) selected = null;
		if (menuFor && !(e.target as Element).closest?.('.type-menu, .type')) menuFor = null;
	}

	/**
	 * IMM-3270: a value's toolbar is centred on its step and kept inside it, inside the graph's scroll box and clear of
	 * the editor's floating right-hand panel. Placed when a value is entered, focused or pressed, and again for the
	 * selected one when the step changes width or the window is resized.
	 */
	function place(row: HTMLElement) {
		const tools = row.querySelector<HTMLElement>(':scope > .tools');
		const box = row.closest<HTMLElement>('.step') ?? row.closest<HTMLElement>('.values');
		if (!tools || !box) return;
		tools.style.left = '0px';
		const b = box.getBoundingClientRect();
		const r = row.getBoundingClientRect();
		const scroller = scrollParent(row);
		const page = scroller === document.scrollingElement || scroller === document.documentElement || scroller === document.body;
		const s = page ? null : scroller.getBoundingClientRect();
		const view = s ? { left: Math.max(0, s.left), right: Math.min(document.documentElement.clientWidth || window.innerWidth, s.right) } : { left: 0, right: document.documentElement.clientWidth || window.innerWidth };
		const o = document.querySelector<HTMLElement>('[data-testid="editor-panel"]')?.getBoundingClientRect();
		const top = r.bottom;
		const fits = clearOf(view, o ? { left: o.left, right: o.right, top: o.top, bottom: o.bottom } : null, { top, bottom: top + tools.offsetHeight });
		// IMM-3558: in a list of several columns the panel is under its own value's column, still inside the step.
		const width = Math.max(tools.offsetWidth, r.width);
		const left = Math.max(b.left, Math.min(r.left, b.right - width));
		const bounds = row.closest('.values')?.classList.contains('multi') ? { left, right: Math.min(b.right, left + width) } : { left: b.left, right: b.right };
		tools.style.left = `${panelOffset(r.left, tools.offsetWidth, bounds, fits)}px`;
	}

	const placeTools = (e: Event) => place(e.currentTarget as HTMLElement);
	const placeSelected = () => {
		if (selected && root) {
			const row = root.querySelector<HTMLElement>('.field.selected');
			if (row) place(row);
		}
	};

	$effect(() => {
		void selected;
		void fields;
		void draft;
		let live = true;
		tick().then(() => live && placeSelected());
		return () => {
			live = false;
		};
	});

	$effect(() => {
		if (typeof ResizeObserver === 'undefined' || !root) return;
		const step = root.closest<HTMLElement>('.step');
		if (!step) return;
		const ro = new ResizeObserver(placeSelected);
		ro.observe(step);
		return () => ro.disconnect();
	});

	onMount(() => {
		if (autoname && fields.length === 1 && fields[0].label === '') edit('field', fields[0].id);
	});

	/** IMM-3558: how many rows the list has (values, and the open objects' fields), so the columns are capped at ROWS. */
	const count = $derived(fields.reduce((n, f) => n + 1 + (f.type === 'object' && isOpen(f.id) ? Math.max(1, (f.fields ?? []).length) + (readonly ? 0 : 1) : 0), 0));
	const rows = $derived(Math.max(1, Math.min(count, ROWS)));
</script>

<svelte:window onpointerdown={outside} onresize={placeSelected} />

{#snippet typeMenu(kind: 'field' | 'sub', item: { id: string; label: string; type: OutputType; list?: boolean })}
	<!-- svelte-ignore a11y_interactive_supports_focus -->
	<div class="type-menu" role="menu" aria-label="Type of {nameOf(item)}" tabindex="-1" onkeydown={menuKey}>
		{#each kind === 'field' ? OUTPUT_TYPES : SUB_FIELD_TYPES as t (t.value)}
			<button type="button" class="item" role="menuitemradio" aria-checked={item.type === t.value} tabindex="-1" onpointerdown={keepFocus} onclick={() => pick(kind, item.id, t.value)}>{t.label}</button>
		{/each}
		<!-- IMM-3274: any type is a list or not. -->
		<button type="button" class="item list" role="menuitemcheckbox" aria-checked={item.list === true} tabindex="-1" onpointerdown={keepFocus} onclick={() => pick(kind, item.id, 'list')}>List</button>
	</div>
{/snippet}

{#snippet typeWord(kind: 'field' | 'sub', item: { id: string; label: string; type: OutputType; list?: boolean; fields?: SubFieldDraft[] })}
	{@const words = typeWords(item.type, item.list, item.fields?.length)}
	{#if readonly || chips}
		<span class="type text" class:unset={item.type === 'object' && !item.fields?.length}>{words}</span>
	{:else}
		<button type="button" class="type" class:unset={item.type === 'object' && !item.fields?.length} data-type-of={item.id} aria-haspopup="menu" aria-expanded={menuFor === item.id} aria-label="Type of {nameOf(item)}: {words}" onpointerdown={keepFocus} onclick={() => openMenu(item.id)}>{words}</button>
		{#if menuFor === item.id}{@render typeMenu(kind, item)}{/if}
	{/if}
{/snippet}

{#snippet nameEdit(kind: 'field' | 'sub', item: { label: string }, ofWhat: string)}
	<span class="edit">
		<input
			bind:this={nameInput}
			bind:value={draft}
			class="name input"
			maxlength={kind === 'sub' ? MAX_FIELD_LABEL : undefined}
			aria-label={kind === 'sub' ? `Name of a field of ${ofWhat}` : 'Field name'}
			aria-invalid={clash !== ''}
			aria-describedby="{uid}-clash"
			placeholder="Name"
			oninput={() => (clash = '')}
			onkeydown={nameKey}
			onblur={leave}
		/>
		<span id="{uid}-clash" class="visually-hidden" aria-live="polite">{clash}</span>
		{#if refused}<span class="refused" role="alert">{refused}</span>{/if}
		<!-- IMM-3558: what the agent reads about the value, shown only while it is edited. -->
		<textarea bind:value={descDraft} class="description input" rows="1" maxlength={MAX_FIELD_DESCRIPTION} aria-label="Description of {nameOf(item)}" placeholder="What the agent should put here" use:autosize onkeydown={descriptionKey} onblur={leave}></textarea>
	</span>
{/snippet}

{#snippet removeGlyph()}
	<svg viewBox="0 0 16 16" width="12" height="12" aria-hidden="true"><path d="M4 4l8 8M12 4l-8 8" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" fill="none" /></svg>
{/snippet}

<div class="values-wrap" bind:this={root}>
	{#if fields.length > 0}
		<ul class="values" class:chips class:multi={!chips && count > ROWS} style:--rows={rows} aria-label="Fields" data-testid="value-list">
			{#each fields as f (f.id)}
				{@const subs = f.fields ?? []}
				{@const editingThis = isEditing('field', f.id)}
				<li class="field" class:selected={selected === f.id} class:editing={editingThis} class:menu-open={menuFor === f.id} data-testid="output-field" data-type={f.type} data-list={f.list === true} onpointerenter={placeTools} onfocusin={placeTools} onpointerdown={(e) => { selected = f.id; placeTools(e); }}>
					<span class="line">
						{#if f.type === 'object' && !chips}
							<!-- IMM-3245: an object's fields, shown in place under it. -->
							<button type="button" class="toggle" class:unset={subs.length === 0} onpointerdown={keepFocus} aria-expanded={isOpen(f.id)} aria-controls="{uid}-subs-{f.id}" aria-label="Fields of {itemOf(f)}: {countWords(subs.length)}" onclick={() => toggleOpen(f.id)}>
								<svg viewBox="0 0 16 16" width="10" height="10" aria-hidden="true"><path d="M6 4l4 4-4 4" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" fill="none" /></svg>
							</button>
						{/if}
						{#if readonly || chips}
							<span class="name text" class:unset={!f.label} title={f.description || nameOf(f)}>{nameOf(f)}</span>
						{:else if editingThis}
							{@render nameEdit('field', f, itemOf(f))}
						{:else}
							<button type="button" class="name editable" class:unset={!f.label} aria-label="Edit field: {nameOf(f)}, {typeWords(f.type, f.list, f.fields?.length)}" title={f.description || nameOf(f)} onclick={() => edit('field', f.id)}>{nameOf(f)}</button>
						{/if}
						{@render typeWord('field', f)}
						{#if f.variable && variables && !chips}
							<!-- IMM-3234: a promoted value reads as the variable later steps use. IMM-3244: a yes/no one renders true or false. -->
							{@const vname = variables.name(f.id)}
							<span class="var-mark" data-testid="variable-mark" title="Variable: later steps read it as {`{{${vname}}}`}{f.type === 'yes_no' ? ', which renders true or false' : ''}">{`{{${vname}}}`}</span>
						{/if}
					</span>
					{#if varRefused?.id === f.id}<span class="refused" role="alert">{varRefused.text}</span>{/if}
					{#if !readonly && !chips}
						<div class="tools" role="toolbar" aria-label="Field {nameOf(f)}">
							<!-- IMM-3191: a named output's list is missing when another output is chosen, so no for-each over it (the owner passes none). -->
							{#if isListField(f) && onforeach}
								<button type="button" class="tool foreach" onpointerdown={keepFocus} aria-label="For each item of {nameOf(f)}" title="Run a workflow once for each item of this list" onclick={() => onforeach(f.id)}>⟳ For each</button>
							{/if}
							{#if variables}
								<!-- IMM-3234: promote to a workflow variable; disabled on a yielding step, saying why. -->
								{@const off = !f.variable && variables.blocked !== ''}
								<button
									type="button"
									class="tool variable"
									onpointerdown={keepFocus}
									aria-pressed={f.variable === true}
									aria-disabled={off || undefined}
									aria-label="Make {nameOf(f)} a variable"
									title={off ? variables.blocked : f.variable ? 'A variable: later steps read it by its name. Press to stop.' : 'Make a variable: later steps read it as {{name}}'}
									onclick={() => !off && toggleVariable(f.id)}>Make variable</button>
							{/if}
							<button type="button" class="tool remove" onpointerdown={keepFocus} aria-label="Remove field {nameOf(f)}" onclick={() => remove(f.id)}>{@render removeGlyph()}</button>
						</div>
					{/if}
				</li>
				{#if f.type === 'object' && isOpen(f.id) && !chips}
					<!-- IMM-3558: an object's fields, the same rows indented under it, flowing into the columns with the rest. -->
					<li class="subs" id="{uid}-subs-{f.id}" role="group" aria-label="Fields of {itemOf(f)}" data-testid="sub-fields">
						<ul class="sub-list">
							{#if subs.length === 0}<li class="sub subs-empty">{sentence(OBJECT_EMPTY)}</li>{/if}
							{#each subs as x (x.id)}
								<li class="sub" class:editing={isEditing('sub', x.id)} class:menu-open={menuFor === x.id} data-testid="sub-field" data-type={x.type} data-list={x.list === true}>
									<span class="line">
										{#if readonly}
											<span class="name text" class:unset={!x.label} title={x.description || nameOf(x)}>{nameOf(x)}</span>
										{:else if isEditing('sub', x.id)}
											{@render nameEdit('sub', x, itemOf(f))}
										{:else}
											<button type="button" class="name editable" class:unset={!x.label} aria-label="Edit field of {itemOf(f)}: {nameOf(x)}" title={x.description || nameOf(x)} onclick={() => edit('sub', x.id)}>{nameOf(x)}</button>
										{/if}
										{@render typeWord('sub', x)}
										{#if !readonly}
											<button type="button" class="sub-tool remove" onpointerdown={keepFocus} aria-label="Remove {nameOf(x)} from {itemOf(f)}" onclick={() => removeSub(x.id)}>{@render removeGlyph()}</button>
										{/if}
									</span>
								</li>
							{/each}
							{#if !readonly}
								{@const full = subs.length >= MAX_OUTPUT_FIELDS}
								<li class="sub">
									<button type="button" class="sub-add" onpointerdown={keepFocus} aria-disabled={full || undefined} aria-label="Add a field to {itemOf(f)}" title={full ? sentence(OBJECT_FULL) : undefined} onclick={() => addSub(f.id)}>+ field</button>
									{#if subRefused === f.id}<span class="refused" role="alert">{sentence(OBJECT_FULL)}</span>{/if}
								</li>
							{/if}
						</ul>
					</li>
				{/if}
			{/each}
		</ul>
	{/if}
	{#if !readonly && addable && !chips}
		<button type="button" class="ghost ghost-field" onpointerdown={keepFocus} aria-label="Add a field to {owner}" onclick={addField}>+ field</button>
	{/if}
</div>

<style>
	.values-wrap {
		display: flex;
		flex-direction: column;
		align-items: center;
		min-width: 0;
		max-width: 100%;
	}

	/* IMM-3558: the rows flow down, then into the next column, at most --rows to a column (set from ROWS), so a long
	   list makes the card wider, not taller. Every row is a grid item, an open object's fields too, so no row splits. */
	.values {
		display: grid;
		grid-auto-flow: column;
		grid-template-rows: repeat(var(--rows, 1), auto);
		grid-auto-columns: minmax(8.75rem, max-content);
		align-items: start;
		column-gap: 0.75rem;
		row-gap: 0;
		box-sizing: border-box;
		width: max-content;
		max-width: none;
		margin: 0;
		padding: 0;
		list-style: none;
		text-align: left;
	}

	/* IMM-3558: a card whose values take more than one column grows as wide as they need. */
	:global(.step:has(.values.multi)) {
		max-width: none;
	}

	.field,
	.sub {
		position: relative;
		display: flex;
		flex-direction: column;
		min-width: 0;
		break-inside: avoid;
	}

	/* An open object's fields: their own rows in the grid, indented under the object. */
	.subs,
	.sub-list {
		display: contents;
	}

	.sub {
		padding-left: 1.125rem;
		border-left: 1px solid color-mix(in srgb, var(--wf-output, var(--tone-amber)) 35%, transparent);
		margin-left: 0.3125rem;
	}

	.subs-empty {
		color: var(--ink-dim);
		font-size: 0.85em;
	}

	/* One line: the name, then its type in words. */
	.line {
		display: flex;
		align-items: baseline;
		gap: 0.375rem;
		min-width: 0;
		white-space: nowrap;
	}

	.name:not(.input) {
		min-width: 0;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	.type {
		flex-shrink: 0;
		margin: 0;
		padding: 0 0.1875rem;
		border: 1px solid transparent;
		border-radius: var(--radius-xs);
		background: transparent;
		color: var(--ink-dim);
		font: inherit;
		white-space: nowrap;
	}

	button.type {
		cursor: pointer;
	}

	button.type:hover,
	button.type:focus-visible,
	button.type[aria-expanded='true'] {
		border-color: color-mix(in srgb, var(--wf-output, var(--tone-amber)) 60%, transparent);
		color: var(--ink);
		outline: none;
	}

	.type.unset,
	.toggle.unset {
		color: var(--red);
	}

	/* IMM-3245: an object's disclosure triangle, before its name; turned down when open. */
	.toggle {
		display: grid;
		flex-shrink: 0;
		place-items: center;
		align-self: center;
		width: 0.875rem;
		height: 0.875rem;
		margin: 0 -0.25rem 0 0;
		padding: 0;
		border: 0;
		border-radius: var(--radius-xs);
		background: transparent;
		color: var(--ink-dim);
		cursor: pointer;
	}

	.toggle svg {
		transition: transform 120ms ease;
	}

	.toggle[aria-expanded='true'] svg {
		transform: rotate(90deg);
	}

	.toggle:hover,
	.toggle:focus-visible {
		background: var(--hover);
		color: var(--ink);
		outline: none;
	}

	.editable,
	.input {
		box-sizing: border-box;
		min-width: 0;
		margin: 0;
		padding: 0 0.1875rem;
		border: 1px solid transparent;
		border-radius: var(--radius-xs);
		background: transparent;
		color: inherit;
		font: inherit;
	}

	.editable {
		cursor: text;
		text-align: left;
	}

	.text {
		padding: 0 0.1875rem;
		border: 1px solid transparent;
	}

	.editable.unset,
	.text.unset {
		color: var(--ink-dim);
	}

	.editable:hover,
	.editable:focus-visible {
		border-color: color-mix(in srgb, var(--wf-output, var(--tone-amber)) 60%, transparent);
		outline: none;
	}

	.input {
		border-color: var(--wf-output, var(--tone-amber));
		background: var(--page);
		color: var(--ink);
	}

	/* A name refused as taken (IMM-3196): red, with the reason only for a screen reader. */
	.input[aria-invalid='true'] {
		border-color: var(--red);
		color: var(--red);
	}

	/* IMM-3558: while a value is edited, its name and, under it, its description, across its column. */
	.edit {
		display: grid;
		gap: 0.125rem;
		flex: 1 1 auto;
		min-width: 9rem;
		white-space: normal;
	}

	.name.input {
		width: 100%;
	}

	.description {
		display: block;
		width: 100%;
		resize: none;
		color: var(--ink);
		font-size: 0.85em;
		white-space: pre-wrap;
	}

	.refused {
		color: var(--red);
		font-size: var(--text-s);
		white-space: normal;
	}

	.var-mark {
		color: var(--wf-variable);
		font-family: var(--font-mono);
		font-size: 0.85em;
		white-space: nowrap;
	}

	/* IMM-3558: the type menu, the editor's small popover menu (as an output node's), under the type word. */
	.type-menu {
		position: absolute;
		top: calc(100% + 0.125rem);
		left: 0;
		z-index: 5;
		display: grid;
		min-width: 7rem;
		padding: 0.1875rem;
		border: 1px solid var(--divider);
		border-radius: var(--radius-xs);
		background: var(--surface-raised);
		box-shadow: 0 2px 8px var(--shadow);
	}

	.menu-open {
		z-index: 4;
	}

	.item {
		padding: 0.1875rem 0.375rem;
		border: 0;
		border-radius: var(--radius-xs);
		background: transparent;
		color: var(--ink);
		font: inherit;
		font-size: var(--text-s);
		text-align: left;
		white-space: nowrap;
		cursor: pointer;
	}

	.item:hover,
	.item:focus-visible {
		background: var(--hover);
		outline: none;
	}

	.item[aria-checked='true'] {
		font-weight: var(--font-semibold);
	}

	.item[aria-checked='true']::before {
		content: '✓ ';
	}

	.item.list {
		margin-top: 0.125rem;
		border-top: 1px solid var(--divider);
		border-radius: 0 0 var(--radius-xs) var(--radius-xs);
	}

	/* A value's toolbar floats below it, shown on hover, focus or a tap. IMM-3270: placeTools sets its left. */
	.tools {
		position: absolute;
		top: calc(100% + 0.125rem);
		left: 0;
		z-index: 3;
		display: flex;
		gap: 0.125rem;
		padding: 0.125rem;
		border: 1px solid var(--divider);
		border-radius: var(--radius-xs);
		background: var(--surface-raised);
		box-shadow: 0 2px 8px var(--shadow);
		opacity: 0;
		pointer-events: none;
		transition: opacity 120ms ease;
		white-space: nowrap;
	}

	/* A bridge over the gap between the value and its toolbar, so moving down to it keeps the value hovered. */
	.tools::after {
		content: '';
		position: absolute;
		bottom: 100%;
		left: 0;
		right: 0;
		height: 0.25rem;
	}

	.field.selected .tools,
	.field:hover .tools,
	.field:focus-within .tools {
		opacity: 1;
		pointer-events: auto;
	}

	/* No toolbar over the type menu or the description being edited. */
	.field.menu-open .tools,
	.field.editing .tools {
		opacity: 0;
		pointer-events: none;
	}

	.tool {
		display: grid;
		place-items: center;
		min-width: 1.5rem;
		height: 1.5rem;
		padding: 0 var(--space-xxs);
		border: 0;
		border-radius: var(--radius-xs);
		background: transparent;
		color: var(--ink);
		font: inherit;
		font-size: 0.85em;
		cursor: pointer;
	}

	.tool:hover,
	.tool:focus-visible {
		background: var(--hover);
	}

	.tool[aria-pressed='true'] {
		background: color-mix(in srgb, var(--wf-output, var(--tone-amber)) 18%, transparent);
		color: var(--wf-output, var(--tone-amber));
		font-weight: var(--font-semibold);
	}

	.tool.variable[aria-pressed='true'] {
		background: color-mix(in srgb, var(--wf-variable) 9%, transparent);
		color: var(--wf-variable);
	}

	.tool.variable[aria-disabled='true'] {
		color: var(--ink-dim);
		cursor: not-allowed;
	}

	.tool.foreach {
		color: var(--wf-foreach, var(--tone-teal));
		font-weight: var(--font-semibold);
	}

	.tool.remove:hover,
	.tool.remove:focus-visible,
	.sub-tool.remove:hover,
	.sub-tool.remove:focus-visible {
		color: var(--red);
	}

	/* An object field's remove, shown on hover or focus of its row. */
	.sub-tool {
		display: grid;
		flex-shrink: 0;
		place-items: center;
		align-self: center;
		width: 1rem;
		height: 1rem;
		padding: 0;
		border: 0;
		border-radius: var(--radius-xs);
		background: transparent;
		color: var(--ink-dim);
		cursor: pointer;
		opacity: 0;
	}

	.sub:hover .sub-tool,
	.sub:focus-within .sub-tool {
		opacity: 1;
	}

	.sub-tool:hover,
	.sub-tool:focus-visible {
		background: var(--hover);
	}

	.sub-add {
		justify-self: start;
		align-self: flex-start;
		padding: 0 0.1875rem;
		border: 1px dashed color-mix(in srgb, var(--wf-output, var(--tone-amber)) 60%, transparent);
		border-radius: var(--radius-xs);
		background: transparent;
		color: var(--wf-output, var(--tone-amber));
		font: inherit;
		font-size: 0.85em;
		font-weight: var(--font-semibold);
		cursor: pointer;
	}

	.sub-add[aria-disabled='true'] {
		color: var(--ink-dim);
		cursor: not-allowed;
	}

	/* The ghost shows with the step's other hover controls (or once it is tapped), keeping its line while hidden. */
	.ghost {
		color: var(--wf-output, var(--tone-amber));
		font: inherit;
		font-size: 0.85em;
		font-weight: var(--font-semibold);
		white-space: nowrap;
		cursor: pointer;
		opacity: 0;
		pointer-events: none;
		transition: opacity 120ms ease;
	}

	.ghost-field {
		display: block;
		margin: 0 auto 0.125rem;
		padding: 0.05rem 0.1875rem;
		border: 1px dashed transparent;
		border-radius: var(--radius-xs);
		background: transparent;
	}

	:global(.step:hover) .ghost,
	:global(.step:focus-within) .ghost,
	:global(.step.active) .ghost {
		opacity: 1;
		pointer-events: auto;
	}

	.ghost-field:hover,
	.ghost-field:focus-visible {
		border-color: color-mix(in srgb, var(--wf-output, var(--tone-amber)) 60%, transparent);
		outline: none;
	}

	/* IMM-3549: the run view's compact card: every value a chip on one line. */
	.values.chips {
		display: flex;
		flex-wrap: nowrap;
		gap: 0.25rem;
	}

	.chips .field {
		padding: 0.0625rem 0.4375rem;
		border-radius: 0.375rem;
		background: var(--surface);
		white-space: nowrap;
	}

	.chips .name {
		overflow: visible;
	}

	/* Every control is a full touch target on a touch screen; the toolbar wraps, centred under its value. */
	@media (pointer: coarse) {
		.name.editable,
		.type,
		.toggle,
		.sub-tool,
		.sub-add,
		.item,
		.tool {
			min-width: var(--touch, 44px);
			min-height: var(--touch, 44px);
		}

		.sub-tool {
			opacity: 1;
		}

		.tools {
			flex-wrap: wrap;
			justify-content: center;
			width: max-content;
			max-width: min(20rem, calc(100vw - 2rem));
			white-space: normal;
		}
	}
</style>
