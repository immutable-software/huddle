<script lang="ts">
	import type { ForEachCalls } from './calls';
	import { bodyOf, type ForEach } from './flow';
	import { bodyAnswers, stopChoices } from './stopAnswer';

	/**
	 * IMM-3525: the for-each card's "Stops on" picker. Its choices are the final answers an item can end on: the
	 * outcomes of the steps directly in the body, or in the call form the called workflow's answers (loaded through
	 * `calls.answers`). A stop answer saved before that is not among them stays a choice, so nothing is lost.
	 */
	let {
		forEach,
		calls,
		readonly = false,
		onchange
	}: {
		/** The for-each as drawn: a call form loaded as its one-step body is folded (callFormView). */
		forEach: ForEach;
		calls?: ForEachCalls;
		readonly?: boolean;
		onchange: (stopAnswer: string) => void;
	} = $props();

	const callee = $derived(bodyOf(forEach).length === 0 ? forEach.workflowId : null);
	let loaded = $state<string[]>([]);

	$effect(() => {
		const id = callee;
		loaded = [];
		if (!id || !calls?.answers) return;
		let live = true;
		calls.answers(id).then(
			(a) => live && (loaded = a),
			() => {}
		);
		return () => (live = false);
	});

	const current = $derived(forEach.stopAnswer?.trim() ?? '');
	const choices = $derived(stopChoices(callee ? loaded : bodyAnswers(forEach), current));
</script>

{#if choices.length > 0 || current}
	<select
		class="fe-stop"
		aria-label="Stops on"
		title="When an item ends on this answer, no more items start and the for-each carries on"
		value={current}
		disabled={readonly}
		onchange={(e) => onchange(e.currentTarget.value)}
		data-testid="foreach-stop"
	>
		<option value="">Runs every item</option>
		{#each choices as a (a.toLowerCase())}<option value={a}>Stops on {a}</option>{/each}
	</select>
{/if}
