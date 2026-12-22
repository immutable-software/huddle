<script lang="ts">
	import { getContext, onMount, tick } from 'svelte';
	import { addField as withField, addOutcome as withOutcome, newField, newOutcome, tidyOutcomes, UNTITLED, type Outcome, type OutputFieldDraft, type RepeatRoute, type Then, type ThenChoice } from './flow';
	import { conditionProblem } from './fieldRules';
	import { autosize } from './autosize';
	import { routeKey } from './branches';
	import OutputNode from './OutputNode.svelte';
	import ValueList from './ValueList.svelte';
	import { NAMING, type Naming, type Unnamed } from './history';

	/**
	 * A step's outputs as outcomes (IMM-3196): one section joined to the step card's bottom edge, as wide as the card,
	 * so it reads as part of the step. The agent picks exactly one outcome per run, so each named outcome is a row that
	 * reads as an exit ("→ Approved"), with its own fields beneath it. A step with no named outcome has one implicit
	 * outcome, drawn as just its fields with no header.
	 *
	 * Outcome and field names are edited in place like the step's title: click or tap to edit, Enter or leaving the
	 * field saves, Escape cancels, and a new one left unnamed is dropped. IMM-3558: an output's fields are a ValueList,
	 * rows of type then name flowing into columns, under a caption (OUTPUTS) that opens and closes them, closed on
	 * every load (see there for the add row, the type menu, descriptions and drilling into an object). + Add Output (or + Add field) sits in the list's
	 * next free slot, and a ghost shown with the step's other hover controls adds an outcome at the bottom (+ Output, IMM-3250). Adding a
	 * second outcome names the implicit one Done; removing back to a lone Done makes it implicit again.
	 *
	 * IMM-3230: an approval gate uses it twice. `mode` answers draws its answers: named outcomes with no fields (a gate's
	 * fields are shared; the server refuses one naming an answer), + Answer to add one, and no remove on the last one,
	 * since a gate always has one. `mode` fields draws its shared fields as an implicit outcome, with no + Outcome, and
	 * `reserved` refuses a name with a reason shown under it (a gate's comment).
	 *
	 * IMM-3237: with `thens`, each named outcome (or answer) may lead somewhere of its own: Next, End, or a row entry of
	 * the step's scope to go to or loop back to. IMM-3250: the outputs sit side by side in a row along the card's
	 * bottom edge, centred as a group; each is a column of its label, its fields, then a circular node (OutputNode) on
	 * the bottom edge, where its connector starts and whose menu picks its target; `stepId` keys its
	 * route, so FlowGraph draws its branch from the node. The word is Output in the editor (Answer for a gate's), though
	 * the model still calls them outcomes. With `own`, the step's own (Any) route is a node too: the implicit output's,
	 * unlabelled, or beside named outputs a subtle "Other" node (IMM-3273): the built-in catch-all for when the agent picks
	 * none of the named outputs, always there when the step can route its own output, going to Next unless set, and
	 * not removable.
	 *
	 * IMM-3234: with `variables`, each field's toolbar has Make variable, a toggle that promotes the field to a workflow
	 * variable later steps read as `{{name}}`. A promoted field shows its `{{name}}` beside its type. The toggle is
	 * disabled on a yielding step, saying why; a name the server would refuse (an input's, another step's variable,
	 * a reserved one) is refused in place, in its words.
	 *
	 * IMM-3245: the types are Text, Number, Yes/no and Object, each optionally a list (IMM-3274). IMM-3558: ValueList
	 * draws and edits the fields, objects' fields and descriptions; here, a field's name is checked against every
	 * output's fields, and a change of one output's fields is made to the outcomes.
	 *
	 * IMM-3244: on a prompt step (`mode` outcomes) a named output's condition, the text telling the agent when to pick it,
	 * shows as a small "if ..." line under its label. A press on it edits it in place, as a description is (emptied, it is
	 * cleared); "if" in the label's menu adds one. Over the server's 1000 characters or with a NUL it is kept, shown red with
	 * the server's words, and saving pauses until it is fixed. A gate's or Workflow step's answers keep theirs, unshown: the
	 * engine reads a condition only on a prompt step.
	 */
	let {
		stepTitle,
		outcomes,
		onchange,
		onforeach,
		readonly = false,
		mode = 'outcomes',
		reserved,
		keepOne = true,
		thens,
		onthen,
		stepId,
		own = false,
		ownThen,
		ownThens,
		repeatRoute,
		variables,
		compact = false
	}: {
		stepTitle: string;
		outcomes: Outcome[];
		/** IMM-3201: `unnamed` marks an add not yet named, or its undoing, so the page keeps the add and its name as one undo entry. */
		onchange: (outcomes: Outcome[], unnamed?: Unnamed) => void;
		/** Fan out over a list field: a for-each after the step (IMM-3184). */
		onforeach?: (fieldId: string) => void;
		/** For reading only (IMM-3189): names as text, no toolbars, no ghosts. */
		readonly?: boolean;
		/** IMM-3230: a prompt step's outcomes, or a gate's answers or shared fields (see above). */
		mode?: 'outcomes' | 'answers' | 'fields';
		/** IMM-3230: why a field may not take a name, shown under it, or ''. */
		reserved?: (label: string, id: string) => string;
		/** IMM-3227: in answers mode, whether the last answer stays (a gate's); a Workflow step may have none. */
		keepOne?: boolean;
		/** IMM-3237: where a named outcome may lead (flow.ts thenChoices); no select when unset or empty. */
		thens?: ThenChoice[];
		/** IMM-3237: a named outcome's target picked; IMM-3250: null the step's own (Any) route. */
		onthen?: (outcomeId: string | null, then: Then) => void;
		/** IMM-3238: the step's id, which keys each outcome's route (branches.ts routeKey). */
		stepId?: string;
		/** IMM-3250: whether the step's own (Any) route is drawn as a node here (not a gate's). */
		own?: boolean;
		/** IMM-3250: the step's own target; unset is Next. */
		ownThen?: Then;
		/** IMM-3250: where the own route may lead (flow.ts thenChoices, empty where it may not), unset when unknown. */
		ownThens?: ThenChoice[];
		/** IMM-3250: on a Repeat's last step, its first step (id and words) and the until answer: the Repeat routes the nodes. */
		repeatRoute?: RepeatRoute;
		/**
		 * IMM-3234: the promote toggle: each field's name, why it may not be a variable ('' when it may), why none of
		 * the step's may ('' unless it yields), and whether a field has been saved. No toggle when unset.
		 */
		variables?: { name: (fieldId: string) => string; problem: (fieldId: string) => string; blocked: string; saved?: (fieldId: string) => boolean };
		/**
		 * IMM-3549: the run view's compact card: a named output is its label and node only, and the fields of the step's
		 * own output are chips on one line (name and type mark); conditions, descriptions and sub-fields are in the details.
		 */
		compact?: boolean;
	} = $props();

	/** IMM-3230: what an outcome is called here. */
	const OTHER_HINT = 'Other: when the agent picks none of the named outputs';
	const noun = $derived(mode === 'answers' ? 'answer' : 'output');
	/** IMM-3244: whether named outputs show and edit their conditions (a prompt step's only). */
	const conditions = $derived(mode === 'outcomes');
	const Noun = $derived(mode === 'answers' ? 'Answer' : 'Output');
	/** IMM-3250: output nodes, none for a gate's shared fields. */
	const nodes = $derived(mode !== 'fields');
	const named = $derived(outcomes.some((o) => o.label !== null));
	/** IMM-3273: "Other" is built in: shown whenever the step has a named output and may route its own (no choices means it may not). */
	const showOther = $derived(own && named && (ownThens === undefined || ownThens.length > 0));
	const title = $derived(stepTitle || UNTITLED);
	/** IMM-3250: a named output's choices: its own when the step may route them, else (unknown) none said. */
	const choicesOf = (o: Outcome) => (o.label === null ? (own ? ownThens : undefined) : thens);
	const thenOf = (o: Outcome) => (o.label === null ? ownThen : o.then);
	const nodeName = (o: Outcome) => (o.label === null ? `Output of ${title}` : `Output ${outcomeName(o)}`);
	/** IMM-3250: on a Repeat's last step, the until answer leaves and every other output goes back to the first step. */
	const repeatOf = (o: Outcome | null) => (!repeatRoute ? undefined : o !== null && o.label !== null && o.id === repeatRoute.until ? ('leave' as const) : { back: repeatRoute.first, name: repeatRoute.name });
	const routeOf = (o: Outcome) => (stepId === undefined ? undefined : routeKey(stepId, o.label === null ? null : o.id));
	/** IMM-3250: the columns in the row: each output, and "other" when shown. Past 3, the card may grow wider (see the CSS). */
	const cols = $derived(outcomes.length + (nodes && showOther ? 1 : 0));

	/** IMM-3250: how far under the card the lines from the next-step nodes meet, on their way down the centre to the next step. */
	const MERGE = 6;
	let mergeEl: SVGSVGElement | undefined = $state();
	/** IMM-3250: the merge lines (an SVG path in the merge's own box, which starts at the section's bottom edge), or ''. */
	let merge = $state('');

	/**
	 * IMM-3250: from each node that goes on to the next step, a line down to MERGE under the card, then across to the
	 * card's centre, where the line into the next step starts. Measured, since the columns are as wide as their contents.
	 */
	function measureMerge() {
		if (!root || !mergeEl) {
			merge = '';
			return;
		}
		const at = mergeEl.getBoundingClientRect();
		const box = root.getBoundingClientRect();
		const cx = (box.left + box.right) / 2 - at.left;
		const all = [...root.querySelectorAll<HTMLElement>('[data-testid="output-node"]')].map((el) => {
			const r = el.getBoundingClientRect();
			return { x: (r.left + r.right) / 2 - at.left, y: r.bottom - at.top, next: el.dataset.thenKind === 'next' };
		});
		// A row that wrapped (more outputs than fit) leaves some nodes above others: only the bottom line's are drawn, so
		// no line crosses the labels below them.
		const foot = Math.max(...all.map((p) => p.y));
		const pts = all.filter((p) => p.next && p.y >= foot - 2);
		if (pts.length === 0) {
			merge = '';
			return;
		}
		const lo = Math.min(cx, ...pts.map((p) => p.x));
		const hi = Math.max(cx, ...pts.map((p) => p.x));
		merge = pts.map((p) => `M${p.x} ${p.y}V${MERGE}`).join('') + (hi - lo > 0.5 ? `M${lo} ${MERGE}H${hi}` : '');
	}

	$effect(() => {
		void outcomes;
		void ownThen;
		void showOther;
		void thens;
		void repeatRoute;
		void readonly;
		let live = true;
		tick().then(() => live && measureMerge());
		return () => {
			live = false;
		};
	});

	onMount(() => {
		if (typeof ResizeObserver === 'undefined' || !root) return;
		const ro = new ResizeObserver(() => measureMerge());
		ro.observe(root);
		return () => ro.disconnect();
	});

	/** IMM-3230: a gate keeps at least one answer, so its last has no remove. */
	const removable = $derived(mode !== 'answers' || !keepOne || outcomes.filter((o) => o.label !== null).length > 1);
	/** IMM-3230: the reason the field name being edited is refused, shown under it. */
	let refused = $state('');

	/** An output's name or (IMM-3244) its condition, by id; a field's is ValueList's own. */
	type Editing = { kind: 'outcome' | 'condition'; id: string };
	let editing: Editing | null = $state(null);
	/**
	 * The field or outcome last pressed: its toolbar stays open until a press lands outside the outputs (IMM-3187). A
	 * touch screen has no hover, and a tapped button may not take focus (iOS), so hover and focus alone would hide the
	 * toolbar mid-tap.
	 */
	let selected: string | null = $state(null);
	let root: HTMLElement | undefined = $state();
	let draft = $state('');
	/**
	 * Why the name being edited was refused (IMM-3196): another field or outcome of the step already has it. Not shown:
	 * the input turns red, and this is its accessible description, announced politely.
	 */
	let clash = $state('');
	const uid = $props.id();
	let input: HTMLInputElement | HTMLTextAreaElement | undefined = $state();
	/** IMM-3558: each output's fields, by output id. */
	const lists: Record<string, ReturnType<typeof ValueList> | undefined> = {};

	/**
	 * Pressing a toolbar button or a ghost keeps focus where it is (IMM-3187). Otherwise the press blurs the name being
	 * edited, which saves it and re-renders, the layout shifts, and the click lands beside the button it was meant for.
	 */
	const keepFocus = (e: PointerEvent) => e.preventDefault();

	function outside(e: PointerEvent) {
		if (root && e.target instanceof Node && !root.contains(e.target)) selected = null;
	}

	const outcomeName = (o: Outcome) => o.label || `Unnamed ${noun}`;
	const isEditing = (kind: Editing['kind'], id: string) => editing?.kind === kind && editing.id === id;

	/** IMM-3201: the page's registry of the name in progress, and whether a change of this component's own is being sent. */
	const naming = getContext<Naming | undefined>(NAMING);
	let sending = false;
	/** IMM-3201: the outcomes just sent, until the page has them back (the next microtask), so a change right after builds on them. */
	let sent: Outcome[] | null = null;
	const cur = () => sent ?? outcomes;

	/**
	 * Every change to the outcomes goes through here, so a lone Done with fields is implicit whatever the edit (IMM-3196), unless it is a saved answer (IMM-3197).
	 * IMM-3201: returns the outcomes sent, so a change made right after one (a name finished first) builds on it.
	 */
	function change(next: Outcome[], unnamed?: Unnamed): Outcome[] {
		const tidy = tidyOutcomes(next);
		sent = tidy;
		queueMicrotask(() => {
			if (sent === tidy) sent = null;
		});
		sending = true;
		try {
			if (unnamed) onchange(tidy, unnamed);
			else onchange(tidy);
		} finally {
			sending = false;
		}
		return tidy;
	}
	const withoutOutcome = (id: string, from = cur()) => from.filter((o) => o.id !== id);
	/** IMM-3201: an output added and not yet named: changes to it are part of its add. */
	const blank = (id: string, from = cur()) => from.find((o) => o.id === id)?.label === '';
	/** IMM-3558: the outcomes with one output's fields changed (ValueList's change). */
	const fieldsChange = (outcomeId: string, fields: OutputFieldDraft[], unnamed?: Unnamed) => change(cur().map((o) => (o.id === outcomeId ? { ...o, fields } : o)), unnamed);

	/**
	 * IMM-3201: while an added field or outcome is named, the page may ask for its name to be finished before another
	 * edit (a drag, a step deleted, a menu action), so the add and its name are one undo entry before that edit. A change
	 * this component sends itself is not another edit: it finishes its own name first where it must.
	 */
	$effect(() => {
		if (!naming || readonly || editing === null || !blank(editing.id)) return;
		return naming.hold(() => {
			if (!sending) commit(true);
		});
	});

	async function edit(kind: Editing['kind'], id: string, label: string) {
		if (readonly) return;
		// IMM-3201: a name being edited elsewhere in the outputs is finished first, not left behind half done.
		if (!isEditing(kind, id)) commit(true);
		draft = label;
		clash = '';
		editing = { kind, id };
		await tick();
		input?.focus();
		// IMM-3244: a condition is added to, so the caret goes to its end; a name is replaced, so it is selected.
		if (kind === 'condition') input?.setSelectionRange(input.value.length, input.value.length);
		else input?.select();
	}

	/** Add a field to an outcome (null: the last) and start naming it. IMM-3558: the output's ValueList adds and names it. */
	export async function addField(outcomeId: string | null = null) {
		// IMM-3201: a name being edited is committed first, so it is its own undo entry, not part of this add.
		const base = commit(true);
		const target = outcomeId ?? base.at(-1)?.id;
		const list = target === undefined ? undefined : lists[target];
		if (list) return list.addField();
		change(withField(base, outcomeId, newField()), 'add');
	}

	/** Add an outcome (the implicit one becomes Done) and start naming it. */
	export async function addOutcome() {
		const base = commit(true);
		const o = newOutcome();
		change(withOutcome(base, o), 'add');
		await tick();
		await edit('outcome', o.id, '');
	}

	const same = (a: string | null, b: string) => a !== null && a.trim().toLowerCase() === b.toLowerCase();

	/**
	 * Names are unique within a step, case-insensitively (IMM-3196, as the server requires, IMM-3195): a field's among
	 * all its fields across outcomes, an outcome's among its outcomes. A clash is refused in place: the input turns red
	 * and Enter keeps editing; leaving the input cancels, as Escape does, so nothing is left half-edited.
	 */
	const fieldTaken = (label: string, id: string) => (cur().some((o) => o.fields.some((f) => f.id !== id && same(f.label, label))) ? 'Another field of this step is called that' : '');
	const outcomeTaken = (label: string, id: string) => (label !== '' && cur().some((o) => o.id !== id && same(o.label, label)) ? `Another ${noun} of this step is called that` : '');

	/**
	 * Saves the name being edited (`leaving`: cancels it when refused), and finishes a field's name in progress
	 * (IMM-3558: in its ValueList). IMM-3201: returns the outcomes after it.
	 */
	function commit(leaving = false): Outcome[] {
		for (const list of Object.values(lists)) list?.finish();
		return commitOwn(leaving);
	}

	/** Saves the output name or condition being edited, without a field's. */
	function commitOwn(leaving = false): Outcome[] {
		if (editing === null) return cur();
		const { kind, id } = editing;
		// IMM-3244: an output's condition, trimmed as the server stores it; emptied, it is cleared. One the server would
		// refuse is kept, so nothing typed is lost, and saving pauses on it.
		if (kind === 'condition') {
			editing = null;
			const condition = draft.trim();
			const o = cur().find((x) => x.id === id);
			if (!o || condition === (o.condition ?? '')) return cur();
			return change(cur().map((x) => (x.id === id ? { ...x, condition } : x)));
		}
		const label = draft.trim();
		clash = outcomeTaken(label, id);
		if (clash) return leaving ? cancel() : cur();
		editing = null;
		const o = cur().find((x) => x.id === id);
		if (!o) return cur();
		if (label === '') return o.label === '' ? change(withoutOutcome(id), 'drop') : cur();
		return label !== o.label ? change(cur().map((x) => (x.id === id ? { ...x, label } : x))) : cur();
	}

	/** Drops the edit (and the outcome, if it never got a name). IMM-3201: returns the outcomes after it. */
	function cancel(): Outcome[] {
		if (editing === null) return cur();
		const { kind, id } = editing;
		editing = null;
		clash = '';
		if (kind === 'outcome' && cur().find((o) => o.id === id)?.label === '') return change(withoutOutcome(id), 'drop');
		return cur();
	}

	/**
	 * IMM-3201: removes an outcome. The one being named is cancelled first; a name in progress on another is finished
	 * first, as its own edit, and the removal builds on what that left.
	 */
	function remove(id: string) {
		// IMM-3230: a gate's last answer stays.
		if (!removable) return;
		const base = isEditing('outcome', id) ? cancel() : commit(true);
		if (!base.some((o) => o.id === id)) return;
		change(withoutOutcome(id, base), blank(id, base) ? 'drop' : undefined);
	}

	function key(e: KeyboardEvent) {
		if (e.key === 'Enter') {
			e.preventDefault();
			commit();
		} else if (e.key === 'Escape') {
			e.preventDefault();
			cancel();
		}
	}

	/** IMM-3275: in a condition Enter saves, as leaving does (Ctrl or Cmd with it too); Shift+Enter adds a line. */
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

	/** IMM-3245: the server's words as a sentence. */
	const sentence = (words: string) => `${words[0].toUpperCase()}${words.slice(1)}.`;

	// A step that just got a new outcome (IMM-3196): start naming it. A lone new field is named by its ValueList (autoname).
	onMount(() => {
		const unnamed = outcomes.find((o) => o.label === '');
		if (unnamed) edit('outcome', unnamed.id, '');
	});
	/** IMM-3558: whether a ValueList starts naming its lone unnamed field when it mounts (the step's first output). */
	const autoname = $derived(!outcomes.some((o) => o.label === '') && outcomes.flatMap((o) => o.fields).length === 1);
</script>

<svelte:window onpointerdown={outside} />

<section class="outcomes" class:answers={mode === 'answers'} class:compact aria-label="{mode === 'answers' ? 'Answers' : mode === 'fields' ? 'Values to fill in' : 'Outputs'} of {stepTitle}" data-testid={mode === 'outcomes' ? 'outcomes' : `gate-${mode}`} bind:this={root}>
	<!-- IMM-3250: the outputs side by side along the card's bottom edge, each its label, its fields, then its node. -->
	<div class="cols" class:wide={cols > 3}>
		{#each outcomes as o (o.id)}
			<div class="outcome" class:named={o.label !== null} role="group" aria-label={o.label === null ? `Fields of ${stepTitle}` : `${Noun} ${outcomeName(o)}`} data-testid="outcome">
				{#if o.label !== null}
					<!-- svelte-ignore a11y_no_static_element_interactions -->
					<div class="head" class:selected={selected === o.id} onpointerdown={() => (selected = o.id)}>
						{#if readonly}
							<span class="label text" class:unset={!o.label}>{outcomeName(o)}</span>
						{:else if isEditing('outcome', o.id)}
							<input bind:this={input} bind:value={draft} class="label input" size={Math.max(8, draft.length + 1)} aria-label="{Noun} name" aria-invalid={clash !== ''} aria-describedby="{uid}-clash" placeholder={Noun} oninput={() => (clash = '')} onkeydown={key} onblur={() => commit(true)} />
							<span id="{uid}-clash" class="visually-hidden" aria-live="polite">{clash}</span>
						{:else}
							<button type="button" class="label editable" class:unset={!o.label} aria-label="Edit {noun}: {outcomeName(o)}" onclick={() => edit('outcome', o.id, o.label ?? '')}>{outcomeName(o)}</button>
						{/if}
						{#if !readonly && (removable || (conditions && !o.condition && !isEditing('condition', o.id)))}
							<span class="head-tools">
								{#if conditions && !o.condition && !isEditing('condition', o.id)}
									<!-- IMM-3244: add when the agent should pick this output, edited in place under the label. -->
									<button type="button" class="tool" onpointerdown={keepFocus} aria-label="Add when to pick {outcomeName(o)}" title="When the agent should pick this output" onclick={() => edit('condition', o.id, '')}>if…</button>
								{/if}
								{#if removable}
									<button type="button" class="tool remove" onpointerdown={keepFocus} aria-label="Remove {noun} {outcomeName(o)}" onclick={() => remove(o.id)}>
										<svg viewBox="0 0 16 16" width="12" height="12" aria-hidden="true"><path d="M4 4l8 8M12 4l-8 8" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" fill="none" /></svg>
									</button>
								{/if}
							</span>
						{/if}
					</div>
					{#if conditions && !compact && (o.condition || isEditing('condition', o.id))}
						<!-- IMM-3244: the output's condition, a small "if ..." line under its label. -->
						{#if isEditing('condition', o.id)}
							{@const bad = conditionProblem(draft)}
							<textarea bind:this={input} bind:value={draft} class="condition input" rows="1" aria-label="When to pick {outcomeName(o)}" aria-invalid={bad !== ''} aria-describedby="{uid}-condition" placeholder="When should the agent pick this?" use:autosize onkeydown={descriptionKey} onblur={() => commit(true)}></textarea>
							<p id="{uid}-condition" class="refused condition-problem" role="alert">{bad ? sentence(bad) : ''}</p>
						{:else if o.condition}
							{@const bad = conditionProblem(o.condition)}
							{#if readonly}
								<p class="condition text" title={o.condition} data-testid="condition"><span class="if">if</span> {o.condition}</p>
							{:else}
								<button type="button" class="condition editable" class:invalid={bad !== ''} aria-label="Edit when to pick {outcomeName(o)}: {o.condition}" title={o.condition} data-testid="condition" onclick={() => edit('condition', o.id, o.condition ?? '')}><span class="if">if</span> {o.condition}</button>
							{/if}
							{#if bad}<p class="refused condition-problem" role="alert">{sentence(bad)}</p>{/if}
						{/if}
					{/if}
				{/if}
				{#if !(compact && o.label !== null) && (mode !== 'answers' || o.fields.length > 0)}
					<!-- IMM-3558: the output's fields, compact rows in columns. -->
					<ValueList
						bind:this={lists[o.id]}
						fields={o.fields}
						owner={o.label === null ? stepTitle : `output ${outcomeName(o)}`}
						{readonly}
						taken={fieldTaken}
						{reserved}
						{variables}
						onforeach={o.label === null ? onforeach : undefined}
						{autoname}
						addable={mode !== 'answers'}
						sending={() => sending}
						finishOwner={() => commitOwn(true)}
						chips={compact}
						caption={mode === 'fields' ? 'The person fills in' : o.label === null ? 'Outputs' : 'Fields'}
						noun={mode === 'outcomes' && o.label === null ? 'Output' : 'field'}
						onchange={(fields, unnamed) => fieldsChange(o.id, fields, unnamed)}
					/>
				{/if}
				{#if nodes && (o.label !== null || own)}
					<!-- IMM-3250: the output's node, under its label and fields: where its connector starts, and its target menu. -->
					<div class="node-row" data-testid="output-port">
						<OutputNode name={nodeName(o)} value={thenOf(o)} choices={choicesOf(o)} {readonly} route={routeOf(o)} repeat={repeatOf(o)} onthen={onthen ? (t) => onthen(o.label === null ? null : o.id, t) : undefined} />
					</div>
				{/if}
			</div>
		{/each}
		{#if nodes && showOther}
			<!-- IMM-3250: the step's own (Any) route beside named outputs: any other answer, a missing one, or none. One more
			     column at the end of the row. -->
			<div class="outcome other" role="group" aria-label="Other output of {title}" title={OTHER_HINT} data-testid="other-output">
				<p class="other-label">Other</p>
				<div class="node-row" data-testid="output-port">
					<OutputNode name="Other output of {title}" description={OTHER_HINT} value={ownThen} choices={ownThens} {readonly} subtle route={stepId === undefined ? undefined : routeKey(stepId, null)} repeat={repeatOf(null)} onthen={onthen ? (t) => onthen(null, t) : undefined} />
				</div>
			</div>
		{/if}
	</div>
	{#if nodes}
		<!-- IMM-3250: the lines from each node that goes on to the next step, merging under the card's centre. -->
		<svg class="merge" aria-hidden="true" data-testid="output-merge" bind:this={mergeEl}>{#if merge}<path d={merge} />{/if}</svg>
	{/if}
	{#if !readonly && mode !== 'fields'}
		<div class="ghost-outcome-wrap">
			<button type="button" class="ghost ghost-outcome" onpointerdown={keepFocus} aria-label="Add an {noun} to {stepTitle}" onclick={addOutcome}>+ {Noun}</button>
		</div>
	{/if}
</section>

<style>
	/* The output colour (--wf-output) is set by the graph; amber by default. The section is joined to the card's bottom
	   edge (the card's bottom border is its top), with the output colour down its left edge as the card has the step's. */
	.outcomes {
		position: relative;
		box-sizing: border-box;
		margin-top: -1px;
		border: 1px solid var(--divider);
		border-left: 3px solid var(--wf-output, var(--tone-amber));
		border-radius: 0 0 var(--radius-xs) var(--radius-xs);
		background: var(--surface-raised);
		color: var(--ink);
		font-size: var(--text-s);
		box-shadow: 0 1px 2px var(--shadow);
	}

	/* IMM-3250: the outputs side by side, spread across the card and centred as a group. IMM-3549: always on one line,
	   never wrapping: a card with many outputs grows as wide as they need, past the graph's usual maximum and the page,
	   and the graph scrolls sideways. */
	.cols {
		display: flex;
		flex-wrap: nowrap;
		justify-content: center;
		align-items: stretch;
		column-gap: 0.1875rem;
	}

	:global(.step:has(.outcomes > .cols.wide)),
	:global(.step:has(.outcomes.compact)) {
		max-width: none;
	}

	/* IMM-3250: one output's column: its label, its fields and its node, stacked and centred. The node is pushed to the
	   column's foot, so every node in the row sits on the same line along the bottom edge. */
	.outcome {
		display: flex;
		flex: 1 1 0;
		flex-direction: column;
		align-items: center;
		box-sizing: border-box;
		min-width: 7rem;
		max-width: 100%;
		padding: 0.1875rem 0.1875rem 0;
	}

	/* On a phone the columns are narrower, so more fit the screen before the graph scrolls. */
	@media (max-width: 40rem) {
		.outcome {
			min-width: 3.5rem;
		}
	}

	/* IMM-3549: a column never narrows below its label, so the row grows instead of wrapping a name. */
	.outcome {
		flex-shrink: 0;
	}

	.head .label {
		white-space: nowrap;
	}

	/* IMM-3549: the compact card's outputs: smaller columns, and the own output's fields as chips on one line. */
	.compact .outcome {
		min-width: 0;
		padding: 0.1875rem 0.375rem 0;
	}

	/* IMM-3230: a gate's answers have no + field under them, so each keeps its own bottom space. */
	.answers .outcome {
		padding-bottom: 0.1875rem;
	}

	/* IMM-3230: why a field name is refused (a gate's comment), under the name being edited. */
	.refused {
		color: var(--red);
		font-size: var(--text-s);
	}

	/* IMM-3250: a named output's label, centred over its fields and its node, in the output colour. */
	.head {
		position: relative;
		display: flex;
		align-items: center;
		justify-content: center;
		gap: 0.1875rem;
		max-width: 100%;
		color: var(--wf-output, var(--tone-amber));
		font-weight: var(--font-semibold);
	}

	/* IMM-3250: the remove X follows the label in the flow (its place kept while hidden), so it never covers a long one. */
	.head-tools {
		flex-shrink: 0;
		opacity: 0;
		pointer-events: none;
		transition: opacity 120ms ease;
	}

	.head.selected .head-tools,
	.head:hover .head-tools,
	.head:focus-within .head-tools {
		opacity: 1;
		pointer-events: auto;
	}

	/* IMM-3244: an output's condition, one quiet line under its label (the whole text in its title), or its box. */
	.condition {
		display: block;
		box-sizing: border-box;
		max-width: 100%;
		color: var(--ink-dim);
		font-size: 0.85em;
		font-weight: normal;
		text-align: center;
	}

	.condition:not(.input) {
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	.condition.text {
		margin: 0;
	}

	.condition.input {
		width: 100%;
		resize: none;
		color: var(--ink);
		text-align: left;
	}

	.condition.invalid {
		color: var(--red);
	}

	.condition .if {
		color: var(--wf-output, var(--tone-amber));
		font-style: italic;
	}

	.condition-problem {
		flex-basis: auto;
		max-width: 100%;
		margin: 0;
		text-align: center;
	}

	.condition-problem:empty {
		display: none;
	}

	.editable,
	.input {
		box-sizing: border-box;
		min-width: 0;
		margin: 0;
		padding: 0.1rem 0.1875rem;
		border: 1px solid transparent;
		border-radius: var(--radius-xs);
		background: transparent;
		color: inherit;
		font: inherit;
		overflow-wrap: anywhere;
	}

	.editable {
		cursor: text;
		text-align: left;
	}

	/* A read-only name (IMM-3189). */
	.text {
		padding: 0.1rem 0.1875rem;
		overflow-wrap: anywhere;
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
		field-sizing: content;
		min-width: 4rem;
		border-color: var(--wf-output, var(--tone-amber));
		background: var(--page);
		color: var(--ink);
	}

	/* A name refused as taken (IMM-3196): red, with the reason only for a screen reader. */
	.input[aria-invalid='true'] {
		border-color: var(--red);
		color: var(--red);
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
		font-weight: normal;
		cursor: pointer;
	}

	.tool:hover,
	.tool:focus-visible {
		background: var(--hover);
	}


	/* IMM-3245: an output's tools are full touch targets on a touch screen. IMM-3244: and its name and condition, pressed to edit them. */
	@media (pointer: coarse) {
		.tool,
		.label.editable,
		.condition.editable {
			min-width: var(--touch, 44px);
			min-height: var(--touch, 44px);
		}
	}

	.tool.remove:hover,
	.tool.remove:focus-visible {
		color: var(--red);
	}

	/* The ghost shows with the step's other hover controls (or once it is tapped): + Output hangs from the section's
	   bottom edge. IMM-3558: + field is ValueList's. */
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

	/* IMM-3250: + Output hangs from the section's bottom edge on the right, clear of the centred node. */
	.ghost-outcome-wrap {
		position: absolute;
		top: 100%;
		right: 0.5rem;
		z-index: 1;
		display: flex;
		gap: 0.1875rem;
	}

	/* IMM-3250: the node, centred at the foot of its column on the section's bottom edge, where its connector starts.
	   Where no lanes are drawn, its target as text sits above it, so the node stays centred. */
	.node-row {
		display: flex;
		justify-content: center;
		margin-top: auto;
		padding: 0.125rem 0 0.0625rem;
	}

	.node-row :global(.port) {
		flex-direction: column-reverse;
	}

	.node-row :global(.target) {
		white-space: normal;
		text-align: center;
	}

	/* IMM-3250: the merge lines, drawn from the section's bottom edge down into the gap before the next step. */
	.merge {
		position: absolute;
		top: 100%;
		left: 0;
		width: 100%;
		height: 1px;
		overflow: visible;
		pointer-events: none;
	}

	.merge path {
		fill: none;
		stroke: var(--line, var(--border));
		stroke-width: 2;
		stroke-linejoin: round;
	}

	/* IMM-3250: the step's own route beside named outputs, labelled quietly. */
	.other-label {
		margin: 0;
		color: var(--ink-dim);
		font-size: 0.85em;
		font-style: italic;
		text-align: center;
	}

	/* Like a tab hanging from the section's bottom edge. */
	.ghost-outcome {
		padding: 0.125rem var(--space-s) 0.2rem;
		border: 1px dashed color-mix(in srgb, var(--wf-output, var(--tone-amber)) 60%, transparent);
		border-top: 0;
		border-radius: 0 0 var(--radius-xs) var(--radius-xs);
		background: var(--page);
	}

	:global(.step:hover) .ghost,
	:global(.step:focus-within) .ghost,
	:global(.step.active) .ghost {
		opacity: 1;
		pointer-events: auto;
	}

	.ghost-outcome:hover,
	.ghost-outcome:focus-visible {
		border-style: solid;
		background: color-mix(in srgb, var(--wf-output, var(--tone-amber)) 10%, var(--page));
	}
</style>
