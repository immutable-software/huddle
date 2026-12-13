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

/** The icons of the quick actions, as stroked 24x24 paths. */
export const ROW_ICONS = {
	open: 'M14 4h6v6M20 4l-9 9M18 14v5a1 1 0 0 1-1 1H5a1 1 0 0 1-1-1V7a1 1 0 0 1 1-1h5',
	rename: 'M4 20h4L19 9l-4-4L4 16v4zM13 7l4 4',
	stop: 'M7 7h10v10H7z',
	delete: 'M5 7h14M10 7V4h4v3M7 7l1 13h8l1-13M10 11v6M14 11v6',
	pin: 'M9 4h6l-1 6 3 3H7l3-3-1-6zM12 13v7'
} as const;
