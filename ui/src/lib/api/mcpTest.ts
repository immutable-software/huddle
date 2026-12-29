import { ApiError, problemText, type ApiClient } from './index';

/**
 * The Test button of the MCP server forms (IMM-3636): `POST .../mcp-servers/test` (a server being added) and
 * `POST .../mcp-servers/{id}/test` (a stored one, with the edit form's values) at every tier. It lists the server's
 * tools without saving. A failed test is a 200 with `ok: false` and a reason; 422, 429 and 403 are ApiErrors.
 */
export type McpTestBody = {
	url?: string;
	transport?: 'http' | 'sse';
	auth_kind?: 'oauth' | 'none';
	headers?: { name: string; value?: string; secret?: boolean; secret_name?: string }[];
};

export type McpTestResult = {
	ok: boolean;
	/** ok, no_tools, needs_connect, unauthorized, forbidden, not_mcp, tls, timeout, unreachable, address, credential, too_large. */
	reason: string;
	message: string;
	tool_count: number;
	tools: string[];
};

type Problem = ConstructorParameters<typeof ApiError>[2];

/** One call. `template` is the route with its `{...}` parameters; `params` fills them. */
export async function postMcpTest(
	client: ApiClient,
	template: string,
	params: Record<string, string>,
	body: McpTestBody
): Promise<McpTestResult> {
	// eslint-disable-next-line @typescript-eslint/no-explicit-any
	const c = client as any;
	const { data, error, response } = await c.POST(template, { params: { path: params }, body });
	if (!response.ok || !data) throw new ApiError(response.status, `POST ${template}`, (error && typeof error === 'object' ? error : undefined) as Problem);
	return data as McpTestResult;
}

/** The words for a test that could not run at all. */
export function mcpTestErrorText(e: unknown): string {
	if (e instanceof ApiError) {
		if (e.status === 429) return 'Too many tests. Wait a minute and try again.';
		if (e.status === 403) return 'You do not have permission to test this server.';
		if (e.status === 404) return 'That server is gone.';
		const text = problemText(e.problem);
		if (text !== '') return text;
		return `The test could not run (${e.status}).`;
	}
	return 'The test could not run. Please try again.';
}

/**
 * A stored server's status from loading its tools (IMM-3684): `GET .../mcp-servers/{id}/tools` on the personal,
 * organization and install tiers. Same answer as a test; the server caches it briefly, so a list may ask for every row.
 */
export async function getMcpToolsStatus(client: ApiClient, template: string, params: Record<string, string>): Promise<McpTestResult> {
	// eslint-disable-next-line @typescript-eslint/no-explicit-any
	const c = client as any;
	const { data, error, response } = await c.GET(template, { params: { path: params } });
	if (!response.ok || !data) throw new ApiError(response.status, `GET ${template}`, (error && typeof error === 'object' ? error : undefined) as Problem);
	return data as McpTestResult;
}
