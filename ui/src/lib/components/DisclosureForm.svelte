<script lang="ts">
	import { settingsGlyphs } from './settings/settingsGlyphs';
	import { tick, type Snippet } from 'svelte';
	import { settingsGlyphs, type SettingsGlyph } from './settings/settingsGlyphs';

	/**
	 * A form that stays hidden behind a button until it is wanted (IMM-3333).
	 * The button reads "<Verb> ..."; pressing it reveals the form where this
	 * component sits (put it above the list), moves focus to the form's first
	 * field and sets aria-expanded. When the parent closes it (Cancel, or a
	 * successful submit) focus goes back to the button.
	 *
	 * The parent owns `open`: `onopen` and `onclose` are the button's two
	 * jobs, and `children` is given `close` for the form's Cancel button.
	 */
	let {
		label,
		open,
		onopen,
		onclose,
		disabled = false,
		id,
		glyph,
		children
	}: {
		/** The button's text, with its trailing ellipsis, for example "Create token...". */
		label: string;
		open: boolean;
		onopen: () => void;
		onclose: () => void;
		disabled?: boolean;
		/** A prefix for the button and region ids; unique on the page. */
		id: string;
		/** The glyph left of the label (settingsGlyphs.ts); `add` (+) when not given. */
		glyph?: SettingsGlyph;
		children: Snippet<[() => void]>;
	} = $props();

	let button: HTMLButtonElement | undefined = $state();
	let region: HTMLDivElement | undefined = $state();
	let wasOpen = false;
	// Focus owed to the button: a close during a submit leaves it disabled for a moment, so it waits for it to be enabled.
	let owesButtonFocus = false;

	$effect(() => {
		const now = open;
		if (now === wasOpen) return;
		wasOpen = now;
		if (!now) owesButtonFocus = true;
		void tick().then(() => {
			if (now) {
				const field = region?.querySelector<HTMLElement>(
					'input:not([type="hidden"]):not([disabled]), select:not([disabled]), textarea:not([disabled])'
				);
				(field ?? region?.querySelector<HTMLElement>('button:not([disabled])'))?.focus();
			}
		});
	});

	$effect(() => {
		if (open || disabled || !owesButtonFocus) return;
		owesButtonFocus = false;
		void tick().then(() => button?.focus());
	});
</script>

<div class="disclosure">
	<div class="disclosure-bar">
		<button
			bind:this={button}
			type="button"
			class="button primary"
			id="{id}-toggle"
			aria-expanded={open}
			aria-controls="{id}-region"
			{disabled}
			onclick={() => (open ? onclose() : onopen())}
		>
			<span class="glyph" aria-hidden="true">{settingsGlyphs[glyph ?? 'add']}</span>{label}
		</button>
	</div>
	<div bind:this={region} id="{id}-region" class="disclosure-region" hidden={!open}>
		{#if open}{@render children(onclose)}{/if}
	</div>
</div>

<style>
	.disclosure {
		display: grid;
		gap: var(--space-s, 0.5rem);
		min-width: 0;
	}

	.glyph {
		display: inline-block;
		min-width: 0.8em;
		text-align: center;
		line-height: 1;
	}

	.disclosure-bar {
		display: flex;
	}

	.disclosure-region {
		min-width: 0;
	}

	.disclosure-region[hidden] {
		display: none;
	}
</style>
