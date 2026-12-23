<script lang="ts">
	import type { Snippet } from 'svelte';
	import StepKindIcon from './StepKindIcon.svelte';
	import ValueList from './ValueList.svelte';
	import { canForEach, cardKindOf, fieldsOf, UNTITLED, type OutputFieldDraft, type StepNode } from './flow';
	import { TITLE_LINE } from './graphModel';
	import type { Unnamed } from './history';

	/** IMM-3584: one answer port of a card: its key, its name, whether it is the Failed answer, and its x on the card from the layout, and `hi` when its name sits on the upper of two lines (a staggered fan-out, IMM-3583). */
	export type CardPort = { key: string; label: string; fail: boolean; x: number; hi?: boolean; taken?: boolean };

	/**
	 * IMM-3584: the minimal workflow card (IMM-3552, option 1). A kind glyph and the title on one line, one dot per answer
	 * on the bottom edge with its name just above, and a collapsed `OUTPUTS n` line (the IMM-3558 values list) that opens
	 * in place. 20px tall, 32px with named answers; the layout sizes it closed and re-runs on `onresize` when it opens.
	 */
	let {
		step,
		ports,
		color,
		selected = false,
		readonly = false,
		outputsOpen = false,
		ontoggleoutputs,
		onselect,
		onportdown,
		onresize,
		onfields,
		onforeach,
		trail
	}: {
		step: StepNode;
		ports: CardPort[];
		/** The section colour, the left border. */
		color?: string;
		selected?: boolean;
		readonly?: boolean;
		outputsOpen?: boolean;
		ontoggleoutputs?: (open: boolean) => void;
		onselect?: () => void;
		/** The seam for connecting (IMM-3588): a press on a port. */
		onportdown?: (key: string, e: PointerEvent) => void;
		/** The card's height in px when it changes, so the layout re-runs when OUTPUTS opens. */
		onresize?: (height: number) => void;
		/** Edits to the values, when the list is editable. */
		onfields?: (fields: OutputFieldDraft[], unnamed?: Unnamed) => void;
		/** IMM-3601: a for-each over one of its list values (the old card's "For each" on a list field); none hides it. */
		onforeach?: (fieldId: string) => void;
		/** After the title: the state icon and open button (IMM-3553, IMM-3557). */
		trail?: Snippet;
	} = $props();

	const kind = $derived(cardKindOf(step));
	const iconKind = $derived(kind === 'approval' || kind === 'workflow' ? kind : 'prompt');
	const title = $derived(step.title || UNTITLED);
	const fields = $derived(fieldsOf(step));
	const labelled = $derived(ports.some((p) => p.label !== ''));
	const stagger = $derived(ports.some((p) => p.hi));
	const KIND_NAME = { prompt: 'Agent step', workflow: 'Workflow step', approval: 'Approval' } as const;
	let root: HTMLElement | undefined = $state();
	let height = $state(0);

	$effect(() => {
		if (height > 0) onresize?.(height);
	});

	/** Enter or Space on the card itself (not on a control inside it) selects it. */
	function key(e: KeyboardEvent) {
		if (e.target !== e.currentTarget || (e.key !== 'Enter' && e.key !== ' ')) return;
		e.preventDefault();
		onselect?.();
	}
</script>

<div
	bind:this={root}
	bind:offsetHeight={height}
	class="card"
	class:selected
	class:labelled
	class:stagger
	style:--section={color}
	style:padding-inline="{TITLE_LINE.pad}px"
	role="button"
	tabindex="0"
	aria-label="{title}, {KIND_NAME[iconKind]}"
	aria-pressed={selected}
	data-testid="minimal-card"
	data-step={step.id}
	onclick={(e) => {
		if (e.target === e.currentTarget || !(e.target as HTMLElement).closest('button, a, input, textarea, [data-route]')) onselect?.();
	}}
	onkeydown={key}
>
	<p class="head" style:gap="{TITLE_LINE.gap}px"><StepKindIcon kind={iconKind} size={TITLE_LINE.icon} /><span class="title" title={title}>{title}</span>{#if trail}{@render trail()}{/if}</p>
	{#if fields.length > 0}
		<div class="outputs" data-testid="minimal-outputs">
			<ValueList {fields} owner={title} {readonly} open={outputsOpen} ontoggle={ontoggleoutputs} onchange={(f, unnamed) => onfields?.(f, unnamed)} addable={!readonly} onforeach={readonly ? undefined : onforeach} foreachable={(id) => canForEach(step, id)} />
		</div>
	{/if}
	{#each ports as p (p.key)}
		<span class="port" class:fail={p.fail} class:hi={p.hi} style:left="{p.x}px" data-route={p.key} data-testid="port-{p.key}" data-fail={p.fail || undefined} data-taken={p.taken || undefined}>
			{#if p.label !== ''}<span class="name" data-testid="port-label">{p.label}</span>{/if}
			<span
				class="dot"
				role="presentation"
				onpointerdown={(e) => {
					if (!readonly && onportdown) {
						e.stopPropagation();
						onportdown(p.key, e);
					}
				}}
			></span>
		</span>
	{/each}
	{#if ports.length === 0}
		<span class="port" style="left: 50%" data-route="" data-testid="port-end"><span class="dot"></span></span>
	{/if}
</div>

<style>
	.card {
		position: relative;
		box-sizing: border-box;
		min-height: 20px;
		padding: 3px;
		border: 1px solid var(--graph-card-border);
		border-left: 2.5px solid var(--section, var(--graph-card-border));
		border-radius: 6px;
		background: var(--page);
		box-shadow: var(--graph-shadow);
		color: var(--ink);
		cursor: pointer;
	}

	.card.labelled {
		min-height: 32px;
		padding-bottom: 10px;
	}

	.card.stagger {
		padding-bottom: 24px;
	}

	.card.selected,
	.card:focus-visible {
		outline: 2px solid var(--focus-ring);
		outline-offset: 1px;
	}

	.head {
		display: flex;
		align-items: center;
		gap: 3px;
		margin: 0;
		font-size: 11px;
		line-height: 14px;
		font-weight: 600;
	}

	.title {
		flex: 1;
		min-width: 0;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	.outputs {
		margin-top: 2px;
	}

	.outputs :global(.cap) {
		min-height: 16px;
	}

	.port {
		position: absolute;
		bottom: -3px;
		display: flex;
		flex-direction: column;
		align-items: center;
		transform: translateX(-50%);
		pointer-events: none;
	}

	.name {
		margin-bottom: 1px;
		font-size: 9px;
		line-height: 11px;
		font-weight: 500;
		white-space: nowrap;
		color: var(--ink-dim);
	}

	.port.hi .name {
		margin-bottom: 13px;
	}

	.dot {
		width: 7px;
		height: 7px;
		box-sizing: border-box;
		border-radius: 50%;
		border: 1.5px solid var(--graph-edge);
		background: var(--page);
		pointer-events: auto;
	}

	/* IMM-3553: the port a run's step left by: a filled dot. */
	.port[data-taken] .dot {
		border-color: var(--ink);
		background: var(--ink);
	}

	.port.fail .dot {
		border-color: var(--red);
	}

	.port.fail .name {
		color: var(--red);
	}
</style>
