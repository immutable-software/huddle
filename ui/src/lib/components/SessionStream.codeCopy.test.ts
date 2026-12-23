import { afterEach, describe, expect, it } from 'vitest';
import { cleanup, render, waitFor } from '@testing-library/svelte';
import SessionStream from './SessionStream.svelte';
import { sessionStream } from '$lib/agentEvent';
import type { SessionMessage } from '$lib/api';

afterEach(cleanup);

const msg = (text: string): SessionMessage =>
	({ n: 1, message: text, prompt_id: 'p', turn_id: 't', sent_at: '2026-11-18T00:00:00Z', completed_at: '2026-11-18T00:00:30Z', success: true, created_by: 'u-me', queued: false, consumed_at: null, fresh: false }) as unknown as SessionMessage;

describe('copy button on code blocks in the stream (IMM-3575)', () => {
	it('gives a fenced block one Copy button and inline code none', async () => {
		const { container } = render(SessionStream, { entries: sessionStream([msg('run `ls` then\n\n```sh\nnpm test\n```\n')], [], false) });
		await waitFor(() => expect(container.querySelectorAll('.prose pre .code-copy-btn')).toHaveLength(1));
		expect(container.querySelectorAll('.prose :not(pre) > code button')).toHaveLength(0);
	});
});
