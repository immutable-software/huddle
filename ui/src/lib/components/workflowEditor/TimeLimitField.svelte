<script lang="ts">
	import { untrack } from 'svelte';
	import { MAX_TIME_LIMIT, timeLimitLabel, timeLimitProblem } from './flow';

	/**
	 * IMM-3530: a step's time limit, typed in minutes (blank is none) and saved in seconds when it is left or on Enter.
	 * A value the server would refuse (under 1 minute, over 24 hours) is said here and not saved. On a prompt step's
	 * Settings, a Workflow step's card and a for-each's header.
	 */
	let {
		id,
		value,
		name,
		readonly = false,
		compact = false,
		onchange
	}: {
		id: string;
		/** Seconds, or undefined for none. */
		value: number | undefined;
		/** The step's name, for the field's accessible label. */
		name: string;
		readonly?: boolean;
		/** In a for-each's header: the label is shorter and the note is a tooltip. */
		compact?: boolean;
		onchange: (next: number | undefined) => void;
	} = $props();

	const minutes = (s: number | undefined) => (s === undefined ? '' : String(Math.round((s / 60) * 100) / 100));
	let draft = $state('');
	$effect(() => {
		const next = value;
		untrack(() => (draft = minutes(next)));
	});
	const typed = $derived(draft.trim());
	const seconds = $derived(typed === '' ? undefined : Math.round(Number(typed) * 60));
	const problem = $derived(seconds === undefined ? '' : Number.isFinite(seconds) ? timeLimitProblem(seconds) : 'a time limit is a number of minutes');
	const note = `Minutes, 1 to ${MAX_TIME_LIMIT / 60} (24 hours); blank is no limit. Past it the step fails and what it runs is stopped.`;

	function commit() {
		if (problem || seconds === value) return;
		onchange(seconds);
	}

	function key(e: KeyboardEvent) {
		if (e.key === 'Enter') {
			e.preventDefault();
			commit();
		}
	}
</script>

<span class="time-limit" class:compact data-testid="time-limit">
	<label for={id}>{compact ? 'Limit' : 'Time limit'}</label>
	<input
		{id}
		type="text"
		inputmode="decimal"
		placeholder="none"
		autocomplete="off"
		bind:value={draft}
		disabled={readonly}
		aria-label="Time limit of {name}, in minutes"
		aria-describedby={compact ? undefined : `${id}-note`}
		aria-invalid={problem ? true : undefined}
		title={compact ? (value !== undefined ? `${timeLimitLabel(value)}. ${note}` : note) : undefined}
		onchange={(e) => {
			e.stopPropagation();
			commit();
		}}
		onkeydown={key} />
	<span class="unit">min</span>
	{#if !compact}<span class="note" id="{id}-note">{note}</span>{/if}
	{#if problem}<span class="error" role="alert" data-testid="time-limit-error">Not saved: {problem}</span>{/if}
</span>

<style>
	.time-limit {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 0.25rem 0.4rem;
		font-size: inherit;
	}

	label {
		font-weight: 500;
	}

	input {
		width: 4.5rem;
		font: inherit;
	}

	.compact input {
		width: 3.5rem;
	}

	.unit,
	.note {
		color: var(--ink-dim);
	}

	.note {
		flex-basis: 100%;
	}

	.error {
		flex-basis: 100%;
		color: var(--red);
	}
</style>
