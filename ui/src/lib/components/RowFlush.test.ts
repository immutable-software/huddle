import { describe, it, expect } from 'vitest';

import sessionRow from './SessionRow.svelte?raw';
import workflowRunRow from './WorkflowRunRow.svelte?raw';
import workflowRunEntry from './WorkflowRunEntry.svelte?raw';
import sessionsList from './SessionsList.svelte?raw';
import rowChips from './RowChips.svelte?raw';
import { readFileSync } from 'node:fs';

// IMM-3338: rows run flush with the side menu panel, and the row text carries no link underline.
const rule = (css: string, selector: string) => {
	const m = new RegExp(`(?:^|\\n)\\s*${selector.replace(/[.[\]()]/g, '\\$&')}\\s*\\{([^}]*)\\}`).exec(css);
	if (!m) throw new Error(`no rule ${selector}`);
	return m[1];
};
const sideways = (decl: string) => /(?:^|\n)\s*(?:padding|margin)(?:-left|-right|-inline[a-z-]*)?:\s+(?!0(?:rem|px)?\s*;)/.test(decl);

describe('flush rows (IMM-3338)', () => {
	it('puts no horizontal padding or margin on the list or its row groups', () => {
		const acc = rule(sessionsList, '.acc');
		expect(acc).toMatch(/padding: 0\.25rem 0 0\.5rem;/);
		const rows = rule(sessionsList, '.rows');
		expect(rows).toMatch(/gap: 0;/);
		expect(rows).toMatch(/margin: 0;/);
		expect(rows).toMatch(/padding: 0;/);
		expect(sideways(rows)).toBe(false);
		expect(rule(sessionsList, 'li')).not.toMatch(/(margin|padding)/);
	});

	it('has no outer margin, inset or radius on the row card, and the accent bar sits at the panel edge', () => {
		const srow = rule(sessionRow, '.srow');
		expect(srow).not.toMatch(/margin|border-radius/);
		expect(rule(sessionRow, '.row')).not.toMatch(/margin|border-radius/);
		// Through the palette's active-row tokens (IMM-3486); their app.css default is the accent bar at the panel edge.
		expect(rule(sessionRow, ".row[aria-current='true']")).toMatch(/box-shadow: var\(--row-active-shadow\)/);
		expect(readFileSync('src/app.css', 'utf8')).toMatch(/--row-active-shadow: inset 3px 0 0 var\(--accent\);/);
		expect(rule(sessionRow, '.row')).toMatch(/padding: 0\.4rem 0\.75rem;/);
	});

	it('lines the group headings up with the row content', () => {
		expect(rule(sessionsList, '.bucket')).toMatch(/margin: 0\.5rem 0\.75rem 0\.25rem;/);
	});

	it('has flush workflow run rows and steps', () => {
		expect(rule(workflowRunRow, '.steps')).toMatch(/margin: 0;/);
		expect(rule(workflowRunRow, '.steps')).not.toMatch(/border-left/);
		expect(rule(workflowRunRow, '.toggle')).toMatch(/padding: 0\.4rem 0\.75rem;/);
		expect(rule(workflowRunEntry, '.steplist li')).toMatch(/padding: 0 0\.75rem 0 1\.75rem;/);
	});

	it('leaves the row text without an underline and keeps a focus-visible outline', () => {
		expect(rule(sessionRow, '.row')).toMatch(/text-decoration: none;/);
		expect(rule(sessionRow, '.row:focus-visible')).toMatch(/outline: 2px solid var\(--accent\)/);
		expect(rule(workflowRunRow, '.open')).toMatch(/text-decoration: none;/);
		expect(rule(workflowRunRow, '.toggle:focus-visible,\n\t.open:focus-visible')).toMatch(/outline: 2px solid/);
		expect(rule(workflowRunEntry, 'a.stepname')).toMatch(/text-decoration: none;/);
		expect(workflowRunEntry).not.toMatch(/stepname:hover \{[^}]*underline/);
		for (const css of [sessionRow, workflowRunRow]) expect(css).not.toMatch(/text-decoration: underline/);
	});

	it('offsets the chips for the narrower toolbar (Pin and More)', () => {
		expect(rule(sessionRow, '.srow')).toMatch(/--actions-w: 4\.5rem;/);
		expect(rowChips).toMatch(/translateX\(calc\(-1 \* var\(--actions-w, 0rem\)\)\)/);
	});

	it('marks only Pin as a toolbar action in the list', () => {
		const toolbar = sessionsList.match(/^\s*toolbar: true,$/gm) ?? [];
		expect(toolbar).toHaveLength(2); // pinAction and the run's pin
		expect(sessionsList).not.toMatch(/ROW_ICONS\.(open|rename|stop|hide)[^\n]*toolbar: true/);
	});
});
