import { ApiError, createApiClient, type ApiClient } from './index';
import type { components, paths } from './openapi';

/**
 * The installation's shared MCP sign-in apps (IMM-3671, UI IMM-3678): the global Admin's routes under
 * /api/v1/admin/mcp-oauth-clients. The client secret is write-only: a request may carry one, no answer returns
 * one, and `client_secret_set` says whether one is stored. Nothing here keeps a secret after the call.
 */
export type SharedClient = components['schemas']['MCPSharedClient'];
export type CreateSharedClientInput = components['schemas']['CreateMCPSharedClientInputBody'];
export type PatchSharedClientInput = components['schemas']['PatchMCPSharedClientInputBody'];

export const MCP_OAUTH_CLIENTS_PATH = '/api/v1/admin/mcp-oauth-clients' satisfies keyof paths;
export const MCP_OAUTH_CLIENT_PATH = '/api/v1/admin/mcp-oauth-clients/{clientID}' satisfies keyof paths;

type Problem = ConstructorParameters<typeof ApiError>[2];
const problemOf = (error: unknown): Problem => (error && typeof error === 'object' ? (error as Problem) : undefined);

/** The apps by name: GET /admin/mcp-oauth-clients. */
export async function listSharedClients(client: ApiClient = createApiClient()): Promise<SharedClient[]> {
	const { data, error, response } = await client.GET(MCP_OAUTH_CLIENTS_PATH);
	if (!response.ok || !data) throw new ApiError(response.status, `GET ${MCP_OAUTH_CLIENTS_PATH}`, problemOf(error));
	return data.clients ?? [];
}

/** Register an app: POST. 422 names the rule broken, 409 a name or url already used, 503 no credentials key. */
export async function createSharedClient(client: ApiClient = createApiClient(), input: CreateSharedClientInput): Promise<SharedClient> {
	const { data, error, response } = await client.POST(MCP_OAUTH_CLIENTS_PATH, { body: input });
	if (!response.ok || !data?.client) throw new ApiError(response.status, `POST ${MCP_OAUTH_CLIENTS_PATH}`, problemOf(error));
	return data.client;
}

/** Change an app: PATCH. Absent fields stay, an absent secret keeps the stored one. `signed_out` counts the users signed out. */
export async function patchSharedClient(
	client: ApiClient = createApiClient(),
	clientID: string,
	input: PatchSharedClientInput
): Promise<{ client: SharedClient; signed_out: number }> {
	const { data, error, response } = await client.PATCH(MCP_OAUTH_CLIENT_PATH, { params: { path: { clientID } }, body: input });
	if (!response.ok || !data?.client) throw new ApiError(response.status, `PATCH ${MCP_OAUTH_CLIENTS_PATH}/${clientID}`, problemOf(error));
	return { client: data.client, signed_out: data.signed_out };
}

/** Remove an app: DELETE. Every connection made through it is signed out; `signed_out` counts them. */
export async function deleteSharedClient(client: ApiClient = createApiClient(), clientID: string): Promise<number> {
	const { data, error, response } = await client.DELETE(MCP_OAUTH_CLIENT_PATH, { params: { path: { clientID } } });
	if (!response.ok) throw new ApiError(response.status, `DELETE ${MCP_OAUTH_CLIENTS_PATH}/${clientID}`, problemOf(error));
	return data?.signed_out ?? 0;
}
