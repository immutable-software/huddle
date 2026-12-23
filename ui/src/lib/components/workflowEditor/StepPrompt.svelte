<script lang="ts">
	import { getContext, tick } from 'svelte';
	import { autosize } from './autosize';
	import PromptChips from './PromptChips.svelte';
	import { promptView } from './promptView';
	import { MAX_INPUTS } from './inputs';
	import { PROMPT_HELP, replaceToken, type PromptHelp } from './prompts';
	import { suggestionsOf } from '$lib/workflowValues';
	import { applySuggestion, filterSuggestions, findOpenPlaceholder, type OpenPlaceholder, type PromptSuggestion } from '$lib/promptPlaceholders';

	/**
	 * IMM-3589: a step's prompt and the help the page gives it (the PROMPT_HELP context), shared by StepCard and
	 * EditorStepPanel. Not being edited, each `{{placeholder}}` is a chip (an input, a step's value, a variable, or red),
	 * with a one-tap fix for a name that is not valid and a note for one no input declares. Typing `{{` while editing
	 * opens a list of what the prompt may use: an ARIA combobox on the textarea, focus stays in the text.
	 *
	 * On the card (`always` off) the prompt is chips until pressed, then a field; Escape drops the edit, leaving the
	 * field or Ctrl/Cmd+Enter saves it. In the panel (`always`) the field is there for a prompt without placeholders;
	 * with placeholders it reads as chips, in full, until pressed (the same swap as the card, never both at once). It is
	 * saved on leaving it, and grows with its text up to a cap, then scrolls.
	 */
	let {
		step,
		gate = false,
		readonly = false,
		always = false,
		editing = $bindable(false),
		label,
		id,
		onchange
	}: {
		step: { id: string; prompt: string };
		gate?: boolean;
		readonly?: boolean;
		always?: boolean;
		/** On the card: whether the field is open. */
		editing?: boolean;
		/** The field's accessible name. */
		label: string;
		/** The field's id (for a visible label). */
		id?: string;
		/** The prompt, trimmed of trailing space, when it changed. */
		onchange: (prompt: string) => void;
	} = $props();

	const promptWord = $derived(gate ? 'message' : 'prompt');
	const help = getContext<PromptHelp | undefined>(PROMPT_HELP);
	const view = $derived(promptView(step.prompt, step.id, help));
	const empty = $derived(step.prompt.trim() === '');
	const hasChips = $derived(view.parts.some((p) => 'raw' in p));
	/** In the panel a prompt with placeholders reads as chips until pressed, then becomes the field, as on the card. */
	const reading = $derived(always && hasChips && !editing);
	const open = $derived((always && !reading) || editing);

	/** The card sizes the field with autosize; the panel's grows by CSS (field-sizing) up to a cap, then scrolls. */
	function fit(el: HTMLTextAreaElement, panel: boolean) {
		return panel ? {} : autosize(el);
	}

	let draft = $state('');
	let input: HTMLTextAreaElement | undefined = $state();
	$effect(() => {
		if (always) draft = step.prompt;
	});

	export async function edit() {
		if (readonly) return;
		draft = step.prompt;
		editing = true;
		await tick();
		input?.focus();
		input?.setSelectionRange(input.value.length, input.value.length);
	}
	function commit() {
		if (!open) return;
		editing = false;
		const next = draft.replace(/\s+$/, '');
		if (next !== step.prompt) onchange(next);
	}
	function cancel() {
		editing = false;
	}

	/** The one-tap fix: the token becomes the name everywhere in the prompt, which is then committed. */
	function fix(token: string, name: string) {
		onchange(replaceToken(step.prompt, token, name));
	}
	/** Pressing a fix keeps focus where it is, so saving a field being edited does not shift the layout under the press. */
	const keepFocus = (e: PointerEvent) => e.preventDefault();

	// IMM-3200: the `{{` list, as PromptField (IMM-3180).
	const suggestions = $derived<PromptSuggestion[]>(open ? suggestionsOf(view.values) : []);
	let span = $state<OpenPlaceholder | null>(null);
	let active = $state(0);
	/** Escape closes the list until the next edit or caret move. */
	let dismissed = $state(false);
	const matches = $derived(span ? filterSuggestions(suggestions, span.filter) : []);
	const listOpen = $derived(open && !dismissed && span !== null && matches.length > 0);
	const listID = $derived(`prompt-${step.id}-suggestions`);
	const optionID = (i: number) => `prompt-${step.id}-option-${i}`;

	function track(reset: boolean) {
		if (!input) return;
		const before = span;
		span = input.selectionStart === input.selectionEnd ? findOpenPlaceholder(input.value, input.selectionStart) : null;
		if (reset || span?.start !== before?.start) {
			dismissed = false;
			active = 0;
		}
	}
	$effect(() => {
		if (active >= matches.length) active = Math.max(0, matches.length - 1);
	});

	async function pick(s: PromptSuggestion) {
		if (!input || !span) return;
		const next = applySuggestion(input.value, span, s.name);
		input.focus();
		// setRangeText plus an input event keeps the field's own edit flow; a `}}` after the caret is reused.
		input.setRangeText(`{{${s.name}}}`, span.start, span.end, 'end');
		span = null;
		input.dispatchEvent(new Event('input', { bubbles: true }));
		await tick();
		input.setSelectionRange(next.caret, next.caret);
	}

	function key(e: KeyboardEvent) {
		if (e.isComposing || e.keyCode === 229) return;
		// With the `{{` list open, the keys move in it, pick from it, or close it (only it).
		if (listOpen && !(e.key === 'Enter' && (e.metaKey || e.ctrlKey))) {
			let used = true;
			if (e.key === 'ArrowDown') active = (active + 1) % matches.length;
			else if (e.key === 'ArrowUp') active = (active - 1 + matches.length) % matches.length;
			else if (e.key === 'Enter' || e.key === 'Tab') void pick(matches[active]);
			else if (e.key === 'Escape') {
				dismissed = true;
				e.stopPropagation();
			} else used = false;
			if (used) {
				e.preventDefault();
				return;
			}
		}
		// Enter adds a line; Ctrl or Cmd with Enter saves, as does leaving the field.
		if (e.key === 'Enter' && (e.metaKey || e.ctrlKey)) {
			e.preventDefault();
			commit();
		} else if (e.key === 'Escape' && !always) {
			e.preventDefault();
			cancel();
		}
	}
	function blur() {
		span = null;
		commit();
	}
</script>

{#if open}
	<div class="prompt-wrap" class:always>
		<textarea
			bind:this={input}
			bind:value={draft}
			{id}
			class="prompt field"
			rows={1}
			{readonly}
			aria-label={label}
			placeholder={gate ? 'What should the person check before answering?' : 'What should this step do?'}
			role="combobox"
			aria-autocomplete="list"
			aria-haspopup="listbox"
			aria-expanded={listOpen}
			aria-controls={listID}
			aria-activedescendant={listOpen ? optionID(active) : undefined}
			use:fit={always}
			oninput={() => track(true)}
			onclick={() => track(true)}
			onkeyup={(e) => {
				if (e.key !== 'Escape') track(false);
			}}
			onkeydown={key}
			onblur={blur}
		></textarea>
		<ul id={listID} class="suggestions" role="listbox" aria-label="Values" hidden={!listOpen}>
			{#if listOpen}
				{#each matches as s, i (s.name)}
					<!-- Pointer down keeps focus in the text, so a tap picks without leaving (and saving) the field. -->
					<li id={optionID(i)} role="option" aria-selected={i === active} class:active={i === active} onpointerdown={(e) => e.preventDefault()} onmousedown={(e) => e.preventDefault()} onclick={() => pick(s)} onkeydown={null}>
						<span class="label">{s.label}</span> <code>{`{{${s.name}}}`}</code>
					</li>
				{/each}
			{/if}
		</ul>
		<p class="sr-only" role="status">{listOpen ? `${matches.length} ${matches.length === 1 ? 'value' : 'values'} available` : ''}</p>
	</div>
{:else}
	<button type="button" class="prompt editable" class:placeholder={empty} aria-label={empty ? `Add a ${promptWord}` : `Edit ${promptWord}`} aria-describedby={empty ? undefined : `prompt-${step.id}-text`} onclick={() => edit()}><span class="clamp" class:full={always} id="prompt-{step.id}-text" data-testid={always ? 'prompt-chips' : 'prompt-text'}>{#if empty}Add a {promptWord}…{:else}<PromptChips {view} />{/if}</span></button>
{/if}
{#if !editing && !readonly}
	{#each view.fixes as [token, name] (token)}
		<p class="prompt-note"><code class="chip bad">{`{{${token}}}`}</code> is not an input name. <button type="button" class="fix" onpointerdown={keepFocus} onclick={() => fix(token, name)}>Use {`{{${name}}}`}</button></p>
	{/each}
	{#if view.undeclared.length > 0}
		<p class="prompt-note">
			No input is called {view.undeclared.map((n) => `{{${n}}}`).join(', ')}{(help?.inputCount() ?? 0) >= MAX_INPUTS ? `: a workflow takes at most ${MAX_INPUTS} inputs.` : `; edit the ${promptWord} to add it.`}
		</p>
	{/if}
{/if}

<style>
	/* The prompt takes the width the title and outputs give the step; it never widens it. */
	.prompt {
		contain: inline-size;
		font-size: var(--text-s);
		line-height: 1.4;
		white-space: pre-wrap;
		overflow-wrap: anywhere;
	}
	textarea.prompt {
		resize: none;
		field-sizing: content;
		min-height: calc(1.4em + 0.5rem + 2px);
	}
	/* Read mode shows the prompt's first three lines, then an ellipsis; editing shows it all. */
	.clamp {
		display: -webkit-box;
		-webkit-box-orient: vertical;
		-webkit-line-clamp: 3;
		line-clamp: 3;
		overflow: hidden;
	}
	.prompt.placeholder {
		color: var(--ink-dim);
	}
	/* Read mode: plain text that shows an outline on hover, so it reads as editable. */
	.editable {
		display: block;
		width: 100%;
		margin: 0;
		padding: 0.1875rem var(--space-xxs);
		border: 1px solid transparent;
		border-radius: var(--radius-xs);
		background: transparent;
		color: inherit;
		font: inherit;
		text-align: left;
		cursor: text;
	}
	.editable:hover,
	.editable:focus-visible {
		border-color: color-mix(in srgb, var(--wf-step, var(--tone-blue)) 55%, transparent);
		background: color-mix(in srgb, var(--wf-step, var(--tone-blue)) 5%, transparent);
		outline: none;
	}
	.field {
		display: block;
		box-sizing: border-box;
		width: 100%;
		margin: 0;
		padding: 0.1875rem var(--space-xxs);
		border: 1px solid var(--wf-step, var(--tone-blue));
		border-radius: var(--radius-xs);
		background: var(--page);
		color: inherit;
		font: inherit;
	}
	/* In the panel the field is always there, so it is quiet until it has focus (the panel's own fields). */
	.always .field {
		padding: 0.25rem 0.375rem;
		border-color: var(--divider);
		background: var(--surface);
		resize: none;
		field-sizing: content;
		min-height: calc(2 * 1.4em + 0.5rem + 2px);
		max-height: calc(16 * 1.4em + 0.5rem + 2px);
		overflow-y: auto;
	}
	.always .field:focus-visible {
		border-color: var(--wf-step, var(--tone-blue));
	}
	.clamp.full {
		display: block;
		-webkit-line-clamp: unset;
		line-clamp: unset;
		overflow: visible;
	}
	.chip.bad {
		padding: 0 0.1875rem;
		border-radius: var(--radius-xs);
		font-family: var(--font-mono);
		font-size: 0.95em;
		background: color-mix(in srgb, var(--red) 9%, transparent);
		color: var(--red);
	}
	.prompt-note {
		margin: 0;
		padding: 0 var(--space-xxs);
		font-size: var(--text-s);
		color: var(--ink-dim);
		overflow-wrap: anywhere;
	}
	.fix {
		min-height: 2rem;
		padding: 0.125rem 0.375rem;
		border: 1px solid var(--divider);
		border-radius: var(--radius-xs);
		background: var(--page);
		color: var(--ink);
		font: inherit;
		font-family: var(--font-mono);
		cursor: pointer;
	}
	.fix:hover,
	.fix:focus-visible {
		background: var(--hover);
	}
	/* IMM-3200: the `{{` list hangs under the prompt field, as PromptField's. */
	.prompt-wrap {
		position: relative;
	}
	.suggestions {
		position: absolute;
		top: 100%;
		left: 0;
		z-index: 3;
		box-sizing: border-box;
		min-width: 100%;
		max-width: 24rem;
		max-height: 14rem;
		overflow-y: auto;
		margin: 0.125rem 0 0;
		padding: 0.1875rem;
		list-style: none;
		border: 1px solid var(--divider);
		border-radius: var(--radius-xs);
		background: var(--page);
		box-shadow: 0 4px 12px var(--shadow);
		font-size: var(--text-s);
	}
	.suggestions[hidden] {
		display: none;
	}
	.suggestions li {
		min-height: 2.25rem;
		padding: var(--space-xxs) 0.375rem;
		box-sizing: border-box;
		border-radius: var(--radius-xs);
		overflow-wrap: anywhere;
		cursor: pointer;
	}
	.suggestions li.active {
		background: var(--hover);
		outline: 2px solid var(--wf-step, var(--tone-blue));
		outline-offset: -2px;
	}
	.suggestions .label {
		font-weight: var(--font-semibold);
	}
	.suggestions code {
		color: var(--ink-dim);
	}
	.sr-only {
		position: absolute;
		width: 1px;
		height: 1px;
		overflow: hidden;
		clip-path: inset(50%);
		white-space: nowrap;
	}
</style>
