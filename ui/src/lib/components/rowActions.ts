/**
 * One per-session action of a list row (IMM-3128). The hover toolbar (RowActions) and the context menu (RowMenu) both
 * render the same array, so a new action (Pin and Unpin, IMM-3300) is one more entry here and shows in both.
 */
export type RowAction = {
	id: string;
	/** The words of the menu item and the name of the toolbar button. */
	label: string;
	/** The SVG path (24x24, stroked) of the toolbar button; the menu shows the label only. */
	icon?: string;
	/** Destructive: styled in the danger tone. */
	danger?: boolean;
	/** Also a quick action on the hover toolbar. Default: the menu only. */
	toolbar?: boolean;
	/** Runs the action. */
	run: () => void | Promise<void>;
};

/** How a row's More button opens the row's menu (RowMenu provides it, RowActions calls it; IMM-3338). */
export const ROW_MENU_KEY = Symbol('row-menu');
export type RowMenuOpener = { toggle: (trigger: HTMLElement) => void; readonly open: boolean };

/** The icons of the quick actions, as stroked 24x24 paths. */
export const ROW_ICONS = {
	open: 'M14 4h6v6M20 4l-9 9M18 14v5a1 1 0 0 1-1 1H5a1 1 0 0 1-1-1V7a1 1 0 0 1 1-1h5',
	rename: 'M4 20h4L19 9l-4-4L4 16v4zM13 7l4 4',
	stop: 'M7 7h10v10H7z',
	hide: 'M3 3l18 18M10.6 6.1A9.8 9.8 0 0 1 12 6c5 0 8.5 4 9.5 6a14 14 0 0 1-2.6 3.4M6.5 7.6A13.6 13.6 0 0 0 2.5 12c1 2 4.5 6 9.5 6a9.6 9.6 0 0 0 3.4-.6M9.9 9.9a3 3 0 0 0 4.2 4.2',
	archive: 'M4 5h16v4H4zM5 9v10h14V9M10 13h4',
	more: 'M5 12h.01M12 12h.01M19 12h.01',
	pin: 'M9 4h6l-1 6 3 3H7l3-3-1-6zM12 13v7',
	release: 'M12 15V4M8 8l4-4 4 4M5 20h14'
} as const;
