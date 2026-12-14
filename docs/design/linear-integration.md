# Design: Linear integration, the stage of a session's linked issue

IMM-3362, part of epic IMM-3356 (session header, IMM-3358). Status: proposed, nothing built. Builds on ADR 0004 (`docs/adr/0004-organization-integrations.md`), `docs/integrations.md` and `docs/integrations-webhooks.md`.

**Goal.** The header's issue pip is coloured by the issue's stage. Owner's rule for Linear: blocked orange, in progress yellow, in review green, todo grey. Today `linked_issue` is `{key}` only, parsed from the branch (`linkedIssueFromBranch`, `server/sessionrowdata.go`, IMM-3303), with no `url` and no state.

## 1. Kind, level and credential

A new kind `linear` in `integrations/linear/`, levels `global` and `org`, capabilities `EventReceiver` and `Linker`. No `ToolProvider` (section 6).

| Option | Cost | Security | UX |
|---|---|---|---|
| A. Personal API key typed into the org config (`AuthKeys`) | Small: no OAuth flow | Acts as one person with all their rights (write included); breaks when they leave; each org's webhook has its own secret, so the route must find candidate rows before it can verify (the open Slack point in `docs/integrations-webhooks.md`) | Admin pastes a key and creates a webhook by hand |
| B. One Linear OAuth app owned by the deployment, `actor=app`, scope `read` (`AuthOrgOAuth`) | Medium: global config (client id, client secret, webhook signing secret), an install flow with signed single-use state as GitHub's | Read only, an app identity, survives people leaving; one install-level webhook secret, so the signature is checked before any lookup, exactly as GitHub | Admin clicks Connect Linear and approves |

**Recommend B.** The Linear workspace id and URL key are server-set (`readOnly`) and bound only by the OAuth callback, never typed (ADR 0004 section 5.1). A partial unique index makes one Linear workspace belong to one Huddle organization (409 otherwise). Tokens are sealed in the org row's secrets box like every kind. Linear issues refresh tokens to every authorization-code grant, `actor=app` included (checked 2026-12-14, IMM-3368); they are stored and rotated, see `docs/integrations.md`.

**Which projects.** A project uses it only by linking teams (section 2). An org that installs Linear and links nothing sees no change.

## 2. Keys to workspace and team

A Linear team has a `key` (`IMM`), and an issue identifier is `<team key>-<number>`. The `Linker` offers the workspace's teams as candidates (`resource_kind` `team`, id the team id, label `IMM Huddle`); a Project Manager links them as with repositories.

| Option | Cost | Security | UX |
|---|---|---|---|
| A. Resolve a key against the teams the project links | Small | A project can only read state of teams it was given | Unlinked team shows the plain key |
| B. Resolve against every team in the workspace | Smaller | Any member of any project in the org learns states of every team | Works with no setup |

**Recommend A.** A key whose prefix matches no linked team (another tracker's `JIRA-12`, an unknown or renamed team) keeps today's behaviour: `{key}` only, grey pip, no URL. The team key is re-read on each webhook and fetch so a renamed team follows.

## 3. Stage mapping

Linear state types: `triage`, `backlog`, `unstarted`, `started`, `completed`, `canceled`. "Blocked" and "In Review" are custom `started` states, so the type alone cannot tell them apart.

Default, first match wins:

| Rule | Stage | Colour token |
|---|---|---|
| org override for the state name | as configured | |
| type `started`, name contains "block" | `blocked` | `--tone-orange` |
| type `started`, name contains "review" | `in_review` | `--tone-green` |
| type `started` | `in_progress` | `--tone-amber` (the theme's yellow) |
| type `triage`, `backlog`, `unstarted` | `todo` | `--tone-gray` |
| type `completed` | `done` | `--tone-gray` (see Q2) |
| type `canceled` | `canceled` | `--tone-gray` (see Q2) |

Names compare case-insensitively. The override is a public org-level property `stage_overrides`, an object from state name to stage, checked by the kind's `Validate` (known stages only, at most 50 entries). Edited in the existing `SchemaForm` JSON box; a dedicated editor is not needed for v1. Colours come from `ui/src/app.css` tones, which already hold `light-dark()` values for both modes and every palette; no new colour.

Alternatives: map by state id (exact, but ids are opaque and differ per team) or type only (cannot show Blocked or In Review). **Recommend names plus override.**

## 4. Freshness

| Option | Cost | Rate limits | Latency |
|---|---|---|---|
| A. Linear `Issue` webhooks on the shared route `POST /api/v1/integrations/linear/events` | Medium | None spent | Seconds |
| B. Poll with a cache (fetch on read when older than N minutes) | Small | Linear limits API calls per hour per token (about 5,000, **unverified**); one batched query per team per page of rows | Minutes |
| C. Both: webhooks keep it current, a fetch on a miss fills the gaps | Medium plus small | A miss costs one batched query | Seconds; a miss resolves on the next read |

**Recommend C.** Webhooks alone repeat the PR gap (no backfill, `docs/integrations-webhooks.md`), and the Cloudflare WAF skip rule for `POST /api/v1/integrations/*/events` is still an outstanding owner step, so until it is done nothing arrives. The fetch closes both.

- Store `linear_issues` per org: issue id, identifier, team id, state id, name and type, Linear's `updatedAt`, `fetched_at`. An older `updatedAt` is ignored (as `github_pull_requests`).
- A session read never calls Linear. It reads the table; a key with no row, or a row older than 10 minutes with no webhook seen, queues a background fetch (deduplicated, one in flight per org and team). The read answers without `state` meanwhile.
- Backfill is that fetch: the first read of each linked session after install fills it. No bulk import.

## 5. API shape and privacy

```json
"linked_issue": {
  "key": "IMM-3362",
  "url": "https://linear.app/<workspace url key>/issue/IMM-3362",
  "state": { "stage": "in_progress", "name": "In Progress" }
}
```

- `url` is built by the server from the stored URL key, never taken from a payload. Present once the team is resolved.
- `state` is absent while unknown; the pip shows the key in grey, as today.
- Same `SessionIssue` on the session read, the project listing and the Activity listing (`server/sessions.go`, `server/activity.go`), filled in one query per page as `fillPullRequests` does.
- **No title in v1.** A title is content from a system whose membership differs from the project's. The state name is workflow metadata the org admin set, and the pip needs only the stage. Rows are already limited to sessions the caller can read, so `state` reaches only project members. Title is Q3.

## 6. Security

- **Secrets.** Client secret and webhook secret at the global level, the org's tokens in the org row, each sealed under its level's domain. Never returned, logged or put in `session.md`.
- **Webhook.** `Verify` checks `Linear-Signature` (HMAC-SHA256 of the raw body under the global secret) in constant time before parsing, then rejects a `webhookTimestamp` more than 60 seconds off. Replay key is `Linear-Delivery`, claimed in `integration_event_seen`. Routing by the payload's `organizationId` against the server-set workspace id; an unbound workspace gets the same 401 as a bad signature. `Handle` is idempotent and keeps only the state fields: no title, description or comments are stored.
- **Prompt injection.** No agent tool, no `session.md` line, and nothing from Linear enters a prompt or tool result. Issue text cannot reach an agent through this integration. The state name is rendered as escaped text.
- **SSRF.** Fixed hosts `api.linear.app` and `linear.app` (OAuth), no configurable base URL, through `Host.HTTP`'s public-address dialer.
- **Permissions.** Existing `OrganizationIntegrations` and `ProjectIntegrations`; no new Casbin resource.

## 7. Phased plan

| # | Issue | Pts | Files |
|---|---|---|---|
| 1 | `linear` kind: global and org schemas, registration, `Validate` for overrides | 2 | `integrations/linear/linear.go`, `cmd/huddle-go/wiring.go`, `docs/integrations.md` |
| 2 | OAuth install: signed state, callback binding workspace id and URL key, unique index, sealed tokens, refresh | 5 | `integrations/linear/install.go`, `oauth.go`, `server/organizationintegrations.go`, `db/migrations/000139_*.sql` |
| 3 | `Linker`: teams as candidates, `Allowed` | 2 | `integrations/linear/links.go`, `client.go` |
| 4 | Stage mapping with table tests | 1 | `integrations/linear/stage.go` |
| 5 | Issue store and fetch on miss: batched GraphQL per team, background queue | 5 | `server/linearissues.go`, `db/queries/linear_issues.sql`, `db/migrations/000139_*.sql`, `integrations/linear/client.go` |
| 6 | Session read, listing and Activity: `url` and `state` | 3 | `server/sessionrowdata.go`, `server/sessions.go`, `server/activity.go`, `ui/src/lib/api/openapi.d.ts` |
| 7 | Webhook receiver: verify, route, `Issue` events | 3 | `integrations/linear/webhook.go`, `cmd/huddle-go/wiring.go`, `docs/integrations-webhooks.md` |
| 8 | Pip colour by stage, row chip and header chip | 2 | `ui/src/lib/components/RowChips.svelte`, the IMM-3358 header component, tests |

Order: 1, 4, 2, 3, 5, 6, 8 give a working pip by fetch alone; 7 adds seconds-fresh state once the Cloudflare rule exists. Total 23 points.

## 8. Open questions for the owner

1. **Credential.** OAuth app (read, `actor=app`) or a personal API key? *Recommend the OAuth app.*
2. **Done and canceled.** Owner's rule names four stages. *Recommend grey for both, with a check glyph for done and a struck glyph for canceled, and hide the pip 5 minutes after done, matching the merged PR pip.*
3. **Title.** Return the issue title (for a tooltip)? *Recommend not in v1; if wanted, only on the session read, never in listings.*
4. **Scope of keys.** Only teams the project links, or the whole workspace? *Recommend linked teams only.*
5. **Cloudflare.** The WAF skip rule for the integrations events route is still open. *Recommend doing it before issue 7; issues 1-6 and 8 do not need it.*
6. **A stored link.** The key still comes from the branch only. Should an agent's own report (as `session_pull_requests`) set it? *Recommend a follow-up issue, not this design.*
