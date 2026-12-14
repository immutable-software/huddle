/**
 * Glyphs of the file browser's row actions (IMM-2564): the inner markup of a 24x24 inline SVG drawn with a 2px round
 * stroke, as menuIcons.ts does. The button carries the name (aria-label and title), the glyph only draws it.
 */
export const FILE_ICONS = {
	download: '<path d="M12 4v11"/><path d="M7 11l5 5 5-5"/><path d="M5 20h14"/>',
	rename: '<path d="M4 20h4L19 9a2.8 2.8 0 0 0-4-4L4 16z"/><path d="M13.5 6.5l4 4"/>',
	/** The toolbar's glyphs (IMM-3351). `plus` is the side menu's + (NewMenu). `drive` reads as storage, not as a folder. */
	plus: '<path d="M12 5v14M5 12h14"/>',
	upload: '<path d="M12 16V5"/><path d="M7 9l5-5 5 5"/><path d="M5 20h14"/>',
	drive: '<rect x="3" y="14" width="18" height="6" rx="1.5"/><path d="M3 14l3-8h12l3 8"/><path d="M7 17h.01M11 17h.01"/>',
	info: '<circle cx="12" cy="12" r="9"/><path d="M12 11v6"/><path d="M12 7.5h.01"/>',
	folderPlus: '<path d="M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v9a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z"/><path d="M12 11v5M9.5 13.5h5"/>',
	filePlus: '<path d="M6 3h8l4 4v14H6z"/><path d="M14 3v4h4"/><path d="M12 11v6M9 14h6"/>',
	delete: '<path d="M4 7h16"/><path d="M9 7V4h6v3"/><path d="M6 7l1 13h10l1-13"/><path d="M10 11v6M14 11v6"/>'
} as const;
