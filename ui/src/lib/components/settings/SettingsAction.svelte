<script lang="ts">
	import { settingsGlyphs, type SettingsGlyph } from './settingsGlyphs';

	/**
	 * A settings page's action button (IMM-3390): the shared `.button` look, its glyph left of the label, and the label
	 * as the accessible name (or `aria-label` when the label alone would be ambiguous, as on a row's action).
	 */
	let {
		glyph,
		label,
		variant = 'plain',
		type = 'button',
		disabled = false,
		ariaLabel,
		href,
		pressed,
		el = $bindable(),
		onclick
	}: {
		glyph: SettingsGlyph;
		label: string;
		variant?: 'plain' | 'primary' | 'danger';
		type?: 'button' | 'submit';
		disabled?: boolean;
		ariaLabel?: string;
		/** A link that looks like the button (a navigation, not an action). */
		href?: string;
		/** A toggle's state (`aria-pressed`). */
		pressed?: boolean;
		/** The rendered element, to return focus to it. */
		el?: HTMLElement;
		onclick?: (e: MouseEvent) => void;
	} = $props();
</script>

{#if href}
	<a bind:this={el} class="button" class:primary={variant === 'primary'} {href} aria-label={ariaLabel}
		><span class="glyph" aria-hidden="true">{settingsGlyphs[glyph]}</span>{label}</a
	>
{:else}
<button
	bind:this={el}
	{type}
	class="button"
	class:primary={variant === 'primary'}
	class:danger={variant === 'danger'}
	{disabled}
	aria-label={ariaLabel}
	aria-pressed={pressed}
	{onclick}
><span class="glyph" aria-hidden="true">{settingsGlyphs[glyph]}</span>{label}</button>
{/if}

<style>
	.glyph {
		display: inline-block;
		min-width: 0.8em;
		text-align: center;
		line-height: 1;
	}
</style>
