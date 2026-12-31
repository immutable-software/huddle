/**
 * The glyph left of each settings action's label (IMM-3390, docs/design-guidelines.md "Settings pages"). One glyph
 * per kind of action, so the same action reads the same on every page, and on a phone the glyph alone still says it.
 */
export const settingsGlyphs = {
	add: '+',
	save: '✓',
	cancel: '✕',
	edit: '✎',
	remove: '−',
	resend: '↻',
	send: '✉',
	copy: '⧉',
	import: '⤓',
	back: '←',
	json: '{}',
	open: '→',
	download: '↓',
	replace: '⇄',
	connect: '⊕',
	disconnect: '⊖',
	paste: '⎘',
	run: '▶',
	stop: '■',
	show: '◉',
	secret: '✱',
	trash: '🗑'
} as const;

export type SettingsGlyph = keyof typeof settingsGlyphs;
