<script lang="ts">
	import { onMount, type Snippet } from 'svelte';
	import GraphTerminal from './GraphTerminal.svelte';
	import MinimalStepCard from './MinimalStepCard.svelte';
	import StepKindIcon from './StepKindIcon.svelte';
	import { bodyOf, type Flow, type OutputFieldDraft, type Row, type StepNode } from './flow';
	import { graphModel } from './graphModel';
	import { fitLayout, type LayoutBox } from './graphLayout';
	import type { SectionDraft } from './sections';

	/**
	 * IMM-3585: draws a whole flow as the minimal graph (IMM-3552): positioned cards, terminals, for-each frames and one
	 * SVG layer of lines. graphModel gives the nodes and edges, fitLayout the positions for the pane's width (a
	 * ResizeObserver, rAF-throttled, re-lays out without a remount), and a card that opens OUTPUTS reports its height so
	 * the layout re-runs. Not wired into a page yet. The seams are the run view's (IMM-3553, IMM-3556).
	 */
	let {
		flow,
		sections = [],
		selected = null,
		onselect,
		readonly = false,
		onportdown,
		onfields,
		only,
		answerOf,
		cardTrail,
		cardClass,
		lineClass,
		termLit
	}: {
		flow: Flow;
		/** The workflow's sections: the cards' left border colours. */
		sections?: SectionDraft[];
		selected?: string | null;
		/** A step's id; null when the empty space is pressed. */
		onselect?: (stepId: string | null) => void;
		readonly?: boolean;
		/** A press on an answer port (connecting, IMM-3588). */
		onportdown?: (stepId: string, portKey: string, e: PointerEvent) => void;
		onfields?: (stepId: string, fields: OutputFieldDraft[]) => void;
		/** Executed only: the step ids to keep (graphModel `only`). */
		only?: Set<string>;
		/** One port per step: the answer it gave (graphModel `answerOf`). */
		answerOf?: (stepId: string) => string | null;
		/** After a card's title: the state icon and open button. */
		cardTrail?: Snippet<[StepNode]>;
		cardClass?: (stepId: string) => string | undefined;
		lineClass?: (lineKey: string) => string | undefined;
		termLit?: (id: string) => boolean;
	} = $props();

	const PAD = 8;
	let pane: HTMLElement | undefined = $state();
	/** The pane's inner width; unmeasured (0) lays out side by side. */
	let paneWidth = $state(0);
	let heights = $state<Record<string, number>>({});
	let open = $state<Record<string, boolean>>({});

	const options = $derived({ only, answerOf, sections });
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
</script>

<!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
<div
	bind:this={pane}
	class="pane"
	data-testid="minimal-graph"
	data-split={layout.split.length > 0 || undefined}
	onclick={(e) => {
		if (!(e.target as HTMLElement).closest('[data-step], [data-route]')) onselect?.(null);
	}}
>
	<div class="plane" style:width="{layout.width}px" style:height="{layout.height}px">
		{#each layout.frames as f (f.id)}
			{@const box = loops.find((b) => b.id === f.id)}
			{#if box}
				<div class="frame" data-step={f.id} data-testid="foreach-frame" style:left="{f.x}px" style:top="{f.y}px" style:width="{f.w}px" style:height="{f.h}px" style:--section={box.node.color}>
					<p class="fhead" style:height="{f.header}px">
						<StepKindIcon kind="prompt" size={12} /><span class="ftitle">{box.node.title}</span>
						{#if box.node.sub}<span class="fsub">{box.node.sub}</span>{/if}
					</p>
					{#each box.ports as p (p.key)}<span class="dot" style:left="{p.x - f.x}px" data-route={p.key}></span>{/each}
				</div>
			{/if}
		{/each}
		<svg class="lines" width={layout.width} height={layout.height} aria-hidden="true">
			{#each layout.lines as ln (ln.key + '>' + ln.to)}
				<g class="line {lineClass?.(ln.key) ?? ''}" class:loop={ln.loop} class:fail={ln.fail} data-testid="line" data-line={ln.key}>
					<path d={ln.d} fill="none" />
					<path class="head" d={ln.head} />
				</g>
			{/each}
		</svg>
		{#each terminals as b (b.id)}
			<div class="slot" style:left="{b.x}px" style:top="{b.y}px" style:width="{b.w}px" data-term={b.id}>
				<GraphTerminal kind={b.kind as 'start' | 'end' | 'fail'} label={b.node.title} lit={termLit?.(b.id) ?? false} />
			</div>
		{/each}
		{#each cards as b (b.id)}
			{@const step = steps.get(b.id)}
			{#if step}
				<div class="slot {cardClass?.(b.id) ?? ''}" style:left="{b.x}px" style:top="{b.y}px" style:width="{b.w}px">
					<MinimalStepCard
						{step}
						{readonly}
						color={b.node.color}
						selected={selected === b.id}
						ports={b.ports.map((p) => ({ key: p.key, label: p.label, fail: p.fail, x: p.x - b.x, hi: p.hi }))}
						outputsOpen={open[b.id] ?? false}
						ontoggleoutputs={(v) => (open = { ...open, [b.id]: v })}
						onselect={() => onselect?.(b.id)}
						onportdown={onportdown ? (key, e) => onportdown(b.id, key, e) : undefined}
						onresize={(h) => resized(b, h)}
						onfields={(f) => onfields?.(b.id, f)}
						trail={cardTrail ? trail : undefined}
					/>
				</div>
				{#snippet trail()}{@render cardTrail?.(step)}{/snippet}
			{/if}
		{/each}
	</div>
</div>

<style>
	.pane {
		overflow: auto;
		padding: 8px;
		box-sizing: border-box;
		width: 100%;
		min-height: 100%;
	}

	.plane {
		position: relative;
		margin: 0 auto;
	}

	.slot,
	.frame {
		position: absolute;
		box-sizing: border-box;
	}

	.slot[data-term] {
		display: flex;
		justify-content: center;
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
