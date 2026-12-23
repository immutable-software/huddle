// IMM-3561: fixture graphs for the workflow editor's load/save round-trip (roundTrip.test.ts). Test helper only.
// A graph is the server's steps and links; step ids are their names, answer ids `<step>:<label>`.
import type { WorkflowStep } from '$lib/api/workflowSteps';
import type { WorkflowStepLink } from '$lib/api/workflowLinks';

export interface Graph {
	steps: WorkflowStep[];
	links: WorkflowStepLink[];
}

/** A step: id (also its name), position, answer labels, and anything else a server step carries. */
export function S(id: string, position: number, answers: string[] = [], extra: Partial<WorkflowStep> = {}): WorkflowStep {
	return {
		id,
		name: id,
		prompt: `do ${id}`,
		position,
		kind: 'prompt',
		max_runs: 3,
		answers: answers.map((label) => ({ id: `${id}:${label}`, label, condition: '' })),
		output_fields: [],
		...extra
	} as WorkflowStep;
}

let n = 0;
/** A link from a step's Any (or its named answer) to a step, or End when `to` is null. */
export function L(from: string, to: string | null, answer?: string): WorkflowStepLink {
	return { id: `l${++n}`, from_step_id: from, to_step_id: to, answer_id: answer ? `${from}:${answer}` : null } as WorkflowStepLink;
}

const grouped = (g: string) => ({ group_id: g });
const join = (id: string, position: number) => S(id, position, [], { kind: 'join', prompt: '' });
const list = (answer?: string) => ({ name: 'items', label: 'Items', type: 'text', list: true, description: '', ...(answer ? { answer_id: answer } : {}) });
const GA = 'bbbbbbbb-0000-4000-8000-00000000000a';

const graph = (steps: WorkflowStep[], links: WorkflowStepLink[]): Graph => ({ steps, links });

/** The epic flow v1 links (/workspace/designs/epic-flow/epic-flow.v1.json); answers with no next step have no link. */
function epicV1(): Graph {
	const body = (id: string, position: number, answers: string[], extra: Partial<WorkflowStep> = {}) => S(id, position, answers, { parent_step_id: 'passes', ...extra });
	const steps = [
		// Positions run depth first, a for-each's body right after it. A for-each can only count over a field every run has (not one of an answer), so the list comes from a step of its own.
		S('plan', 0, [], { output_fields: [list() as never] }),
		S('prepare', 1, ['Ready', 'Already done', 'Failed']),
		S('passes', 2, [], { kind: 'for_each', prompt: '', list_path: 'steps.plan.output.items', concurrency: 1 }),
		S('summarize', 12, ['Epic done', 'Blocked on owner', 'Passes used up']),
		body('observe', 3, ['Split', 'Implement', 'Review', 'Fix', 'Merge', 'Ask to merge', 'Done', 'Blocked', 'Failed']),
		body('split_or_refine', 4, ['Split', 'Refined', 'Blocked', 'Deferred', 'Failed']),
		body('implement', 5, ['PR open', 'Blocked', 'Deferred', 'Failed']),
		body('review', 6, ['Clean', 'Findings', 'Deferred', 'Failed']),
		body('address_findings', 7, ['Pushed', 'Blocked', 'Deferred', 'Failed']),
		body('re_review', 8, ['Clean', 'Findings', 'Deferred', 'Failed']),
		body('address_findings_again', 9, ['Pushed', 'Blocked', 'Deferred', 'Failed']),
		body('approve_merge', 10, ['Approve', 'Request changes'], { kind: 'approval', prompt: 'Merge?' }),
		body('merge', 11, ['Merged', 'Not ready', 'Failed'])
	];
	const links = [
		L('plan', 'prepare'),
		L('prepare', 'passes', 'Ready'),
		L('prepare', 'summarize', 'Already done'),
		L('passes', 'summarize'),
		L('observe', 'split_or_refine', 'Split'),
		L('observe', 'implement', 'Implement'),
		L('observe', 'review', 'Review'),
		L('observe', 'address_findings', 'Fix'),
		L('observe', 'merge', 'Merge'),
		L('observe', 'approve_merge', 'Ask to merge'),
		L('implement', 'review', 'PR open'),
		L('review', 'address_findings', 'Findings'),
		L('address_findings', 're_review', 'Pushed'),
		L('re_review', 'address_findings_again', 'Findings'),
		L('approve_merge', 'merge', 'Approve'),
		L('approve_merge', 'address_findings', 'Request changes')
	];
	return graph(steps, links);
}

export const GRAPHS: Record<string, Graph> = {
	diamondRejoin: graph([S('a', 0, ['X', 'Y']), S('b', 1), S('c', 2), S('d', 3)], [L('a', 'b', 'X'), L('a', 'c', 'Y'), L('b', 'd'), L('c', 'd')]),
	rejoinSkip: graph([S('a', 0, ['X', 'Y']), S('b', 1), S('c', 2), S('d', 3)], [L('a', 'b', 'X'), L('a', 'd', 'Y'), L('b', 'c'), L('c', 'd')]),
	backlinkAnswer: graph([S('a', 0), S('b', 1, ['Ok', 'Again']), S('c', 2)], [L('a', 'b'), L('b', 'c', 'Ok'), L('b', 'a', 'Again')]),
	twoBacklinksOneTarget: graph([S('a', 0), S('b', 1, ['R']), S('c', 2, ['R'])], [L('a', 'b'), L('b', 'c'), L('b', 'a', 'R'), L('c', 'a', 'R')]),
	epicV1Graph: epicV1(),
	anyFanOut: graph([S('a', 0), S('b', 1), S('c', 2)], [L('a', 'b'), L('a', 'c')]),
	answerFanOut: graph([S('a', 0, ['X', 'Y']), S('b', 1), S('c', 2), S('d', 3)], [L('a', 'b', 'X'), L('a', 'c', 'X'), L('a', 'd', 'Y')]),
	answerIntoSeqMiddle: graph([S('a', 0, [], grouped(GA)), S('b', 1, [], grouped(GA)), S('c', 2, ['Back'])], [L('a', 'b'), L('b', 'c'), L('c', 'b', 'Back')]),
	answerIntoRepeatMiddle: graph([S('a', 0), S('b', 1, ['Stop']), S('c', 2, ['Back'])], [L('a', 'b'), L('b', 'a'), L('b', 'c', 'Stop'), L('c', 'b', 'Back')]),
	answerFromParallelMember: graph(
		[S('s', 0), S('p1', 1, ['Bad'], grouped(GA)), S('p2', 2, [], grouped(GA)), join('j', 3), S('e', 4)],
		[L('s', 'p1'), L('s', 'p2'), L('p1', 'j'), L('p2', 'j'), L('j', 'e'), L('p1', 'e', 'Bad')]
	),
	answerFromRepeatMember: graph([S('a', 0, ['Skip']), S('b', 1, ['Stop']), S('c', 2)], [L('a', 'b'), L('b', 'a'), L('b', 'c', 'Stop'), L('a', 'c', 'Skip')]),
	backFromSeqLast: graph([S('a', 0), S('b', 1, [], grouped(GA)), S('c', 2, [], grouped(GA))], [L('a', 'b'), L('b', 'c'), L('c', 'a')]),
	// The list comes from a step of its own (src): a step with answers cannot hold a list field the for-each reads.
	anyIntoSeqMiddle: graph([S('a', 0), S('b', 1, [], grouped(GA)), S('c', 2, [], grouped(GA)), S('d', 3)], [L('a', 'b'), L('a', 'c'), L('b', 'c'), L('c', 'd')]),
	parallelJoinSkip: graph(
		[S('s', 0), S('p1', 1, [], grouped(GA)), S('p2', 2, [], grouped(GA)), join('j', 3), S('e', 4), S('f', 5)],
		[L('s', 'p1'), L('s', 'p2'), L('p1', 'j'), L('p2', 'j'), L('j', 'f')]
	),
	forEachSkip: graph(
		[S('src', 0, [], { output_fields: [list() as never] }), S('a', 1, ['X']), S('f', 2, [], { kind: 'for_each', prompt: '', list_path: 'steps.src.output.items', concurrency: 1 }), S('b', 3), S('c', 4)],
		[L('src', 'a'), L('a', 'f'), L('a', 'b', 'X'), L('f', 'c'), L('b', 'c')]
	)
};
