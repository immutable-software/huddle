import type { AdminPod } from '$lib/api';
import type { SessionState } from '$lib/sessions';

/**
 * The Admin's agent pods as a tree (IMM-3735): a sub-agent's pod sits under its parent session's, which may hold no pod
 * of its own (then a header row stands for it). A row is a pod or a parent header, with its depth, whether it is the last
 * of its siblings (the tree glyph is └ then, else ├), and what its pip needs of its children.
 */
export type PodTreeRow = {
	key: string;
	/** The pod, or undefined on a header row for a parent with no pod. */
	pod?: AdminPod;
	/** The header row's session. */
	parentId: string;
	parentName: string;
	depth: number;
	last: boolean;
	/** How many of the row's direct sub-agents run now (the pip's badge). */
	subAgents: number;
	/** A sub-agent of the row waits for a person (the row then needs input, as in the side list). */
	kidWaiting: boolean;
};

export function buildPodTree(pods: readonly AdminPod[]): PodTreeRow[] {
	const bySession = new Map(pods.map((p) => [p.sessionId, p]));
	const kids = new Map<string, AdminPod[]>();
	const roots: AdminPod[] = [];
	const headers = new Map<string, { name: string }>();
	for (const p of pods) {
		const parent = p.parentSessionId;
		if (!parent || parent === p.sessionId) {
			roots.push(p);
			continue;
		}
		kids.set(parent, [...(kids.get(parent) ?? []), p]);
		if (!bySession.has(parent)) headers.set(parent, { name: p.parentSessionName });
	}
	const out: PodTreeRow[] = [];
	const seen = new Set<string>();
	const walk = (p: AdminPod, depth: number, last: boolean) => {
		if (seen.has(p.sessionId)) return;
		seen.add(p.sessionId);
		const children = kids.get(p.sessionId) ?? [];
		out.push({
			key: p.name,
			pod: p,
			parentId: p.parentSessionId,
			parentName: '',
			depth,
			last,
			subAgents: children.filter((c) => c.state === 'running').length,
			kidWaiting: children.some((c) => c.state === 'waiting')
		});
		children.forEach((c, i) => walk(c, depth + 1, i === children.length - 1));
	};
	roots.forEach((p) => walk(p, 0, true));
	for (const [id, h] of headers) {
		const children = kids.get(id) ?? [];
		out.push({
			key: `header-${id}`,
			parentId: id,
			parentName: h.name,
			depth: 0,
			last: true,
			subAgents: 0,
			kidWaiting: false
		});
		children.forEach((c, i) => walk(c, 1, i === children.length - 1));
	}
	return out;
}

/**
 * A pod's pip, as the side list reads a session: needs input when the pod waits for a person or one of its sub-agents
 * does, working when a turn runs or the idle parent still has sub-agents running, else Ready (idle with a live pod:
 * every listed pod is live). A pod that is ending or has no session shows the failed pip.
 */
export function podPipState(p: AdminPod, subAgents: number, kidWaiting: boolean): { state: SessionState; pod: 'ready' | '' } {
	if (p.state === 'ending' || p.state === 'unknown') return { state: 'failed', pod: '' };
	if (p.state === 'waiting' || kidWaiting) return { state: 'needs-input', pod: '' };
	if (p.state === 'running' || subAgents > 0) return { state: 'working', pod: '' };
	return { state: 'idle', pod: 'ready' };
}
