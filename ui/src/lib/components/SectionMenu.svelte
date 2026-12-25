<script lang="ts">
	import type { SectionMenuItem } from '$lib/sectionMenu';

	/**
	 * A section's side menu (IMM-2941): the section's title over its pages as links, the open one marked
	 * `aria-current="page"`, so the selected entry lives in the URL. It has no Back row (IMM-3618): the Settings bar's
	 * breadcrumbs go up a level and its Close leaves Settings.
	 */
	let { title, label, items }: { title: string; label: string; items: SectionMenuItem[] } = $props();

	const uid = $props.id();
</script>

<nav class="section-menu" aria-label={label} data-testid="section-menu">
	<div class="title" id="{uid}-title">{title}</div>
	<ul aria-labelledby="{uid}-title">
		{#each items as item, n (item.key)}
			{#if item.group && item.group !== items[n - 1]?.group}
				<li class="group" role="presentation">{item.group}</li>
			{/if}
			<li>
				<a href={item.href} aria-current={item.current ? 'page' : undefined}>{item.label}</a>
			</li>
		{/each}
	</ul>
</nav>

<style>
	.section-menu {
		padding: 0.75rem;
		display: grid;
		gap: 0.25rem;
		min-width: 0;
	}

	a:focus-visible {
		outline: 2px solid var(--focus-ring);
		outline-offset: -2px;
	}

	.title {
		margin: var(--space-s) 0 0;
		padding: 0 0.5rem;
		font-size: 1.1rem;
		font-weight: 600;
		overflow-wrap: anywhere;
	}

	ul {
		list-style: none;
		margin: 0;
		padding: 0;
	}

	a {
		display: flex;
		align-items: center;
		min-height: var(--touch, 44px);
		padding: 0.35rem 0.5rem;
		border-radius: var(--radius-xs);
		text-decoration: none;
		color: inherit;
		overflow-wrap: anywhere;
	}

	a:hover {
		background: var(--hover);
	}

	a[aria-current='page'] {
		font-weight: 600;
		background: var(--selected);
		/* The tint alone is about 1.3:1: an inset bar in the text colour marks the entry too. */
		box-shadow: inset 3px 0 0 currentColor;
	}

	@media (forced-colors: active) {
		a[aria-current='page'] {
			outline: 2px solid Highlight;
			outline-offset: -2px;
		}
	}

	.group {
		margin-top: var(--space-m);
		padding: 0 0.5rem;
		font-size: 0.75rem;
		color: var(--ink-dim);
		text-transform: uppercase;
		letter-spacing: 0.05em;
	}
</style>
