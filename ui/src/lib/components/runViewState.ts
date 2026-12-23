/**
 * IMM-3557: what a run's graph had open when the page went into one of its child runs (its picked for-each items and its
 * open step), so going back up shows the run as it was left. Kept for the page's life only: a reload starts afresh.
 */
export interface RunViewState {
	picks: Record<string, number>;
	/** IMM-3556: the Executed only toggle. */
	executedOnly?: boolean;
	/** The open step's id and the run its executions are of. */
	step?: { id: string; run?: string };
}

const saved = new Map<string, RunViewState>();

export const loadRunView = (runID: string | undefined): RunViewState | undefined => (runID ? saved.get(runID) : undefined);

export function saveRunView(runID: string | undefined, state: RunViewState): void {
	if (!runID) return;
	if (Object.keys(state.picks).length === 0 && !state.step && !state.executedOnly) saved.delete(runID);
	else saved.set(runID, state);
}

export const clearRunViews = (): void => saved.clear();
