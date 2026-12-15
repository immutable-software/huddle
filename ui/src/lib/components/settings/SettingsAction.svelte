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
		pressed,
		onclick
	}: {
		glyph: SettingsGlyph;
		label: string;
		variant?: 'plain' | 'primary' | 'danger';
		type?: 'button' | 'submit';
		disabled?: boolean;
		ariaLabel?: string;
		/** A toggle: its `aria-pressed`. */
		pressed?: boolean;
		onclick?: (e: MouseEvent) => void;
	} = $props();
</script>

<button
	{type}
	class="button"
	class:primary={variant === 'primary'}
	class:danger={variant === 'danger'}
	{disabled}
	aria-label={ariaLabel}
	aria-pressed={pressed}
	{onclick}
><span class="glyph" aria-hidden="true">{settingsGlyphs[glyph]}</span>{label}</button>

<style>
	.glyph {
		display: inline-block;
		min-width: 0.8em;
		text-align: center;
		line-height: 1;
	}
</style>
