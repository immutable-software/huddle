# Integration webhooks

The shared inbound route of the Integration framework (IMM-2997, ADR 0004
section 4). This page records how the route behaves and what Cloudflare does to
it.

## The route

`POST /api/v1/integrations/{kind}/events`, registered `Public` (GitHub and
Slack sign with their own scheme and hold no Huddle token). The handler is
`server.IntegrationEventsAPI`; everything the Guard would have done, it does in
this order:

1. Refuse a body over 1 MiB with 413 (`http.MaxBytesReader`, plus a check of a
   declared `Content-Length`). The body is read as raw bytes and not parsed.
2. `EventReceiver.Verify` checks the signature with no organization looked up.
   GitHub's webhook secret is install-level, so the receiver holds it and the
   core passes an empty `Config`. A bad or missing signature is 401.
3. A verified event is routed by the installation id (GitHub), team id
   (Slack) or workspace id (Linear) it carries. A Slack team or Linear
   workspace belongs to at most one organization (the partial unique indexes
   of migrations 000086 and 000139). A GitHub delivery routes to every
   organization that holds the installation with GitHub enabled
   (`organization_github_installations`, migration 000141, IMM-3416), so one
   delivery may route to several organizations. A GitHub `installation` event
   (deleted, suspend, unsuspend) routes to every holder, enabled or not, so a
   turned-off organization keeps no dead or wrongly flagged binding. An id
   nobody bound, or a disabled integration, is the same 401 with the same body as a bad
   signature, so the route does not say which installations exist.
4. The delivery is claimed, handled and completed once for each organization
   it routes to, in `integration_event_seen (kind, organization_id,
   delivery_key, claimed_at, done_at)`. The organization is in the key because
   one GitHub installation can serve several organizations, and Slack Connect
   can send one event id to several workspaces of the same app. One
   organization failing does not stop the others; the route then answers 500,
   and the provider's redelivery skips the organizations already done.
   - A new key is claimed and handled; on success `done_at` is set.
   - A key that exists and is `done` is a replay: 200, no work.
   - A key that exists, is not done and was claimed less than
     `IntegrationEventClaimStale` (2 minutes) ago is in flight: 200, no work.
   - A key that exists, is not done and was claimed longer ago is a handler
     that died (a pod killed mid-handle); the redelivery re-claims it
     (`UPDATE ... WHERE done_at IS NULL AND claimed_at < now() - window`, rows
     affected decides) and handles it.
   - If `Handle` returns an error the claim is deleted and the route answers
     500, so the provider's redelivery runs at once.

   **Delivery is therefore at-least-once, and `EventReceiver.Handle` must be
   idempotent.** Rows older than 7 days are deleted hourly
   (`IntegrationEventsAPI.Sweep`). Seven days deliberately deviates from the
   ADR's 24 hours: it covers GitHub's redelivery window, so a late manual
   redelivery is still recognised as a replay.

Open point for the Slack story: Slack's signing secret is per organization, so
it needs candidate rows found before verification. `EventReceiver.Verify`
takes one `Config` and this story passes an empty one, so that story must add
the smallest hook it needs (for example an optional method returning the team
id from the unparsed envelope). Nothing here blocks it.

## Cloudflare measurement (2026-12-04)

Question (ADR 0004 section 4.2, `docs/cutover.md`): does Cloudflare's bot check
challenge GitHub or Slack deliveries to the public host?

The route is not deployed before this merge, so the measurement uses an
equivalent request to the dev host, whose edge settings the framework route
will share. The origin has no such route yet (a 404 or 401 from origin would
also be fine); what matters is whether the request reaches the origin at all.

```sh
H=https://huddle-dev.immutablesoftware.dev/api/v1/integrations/github/events
for ua in "GitHub-Hookshot/abc123" "Slackbot 1.0 (+https://api.slack.com/robots)" "curl-baseline/1"; do
  curl -sS -o /dev/null -D - -X POST -H "User-Agent: $ua" -H 'Content-Type: application/json' \
    -H 'X-GitHub-Event: ping' -H 'X-GitHub-Delivery: 00000000-0000-0000-0000-000000000000' \
    -H 'X-Hub-Signature-256: sha256=00' -d '{"zen":"test"}' "$H"
done
curl -sS -o /dev/null -D - https://huddle-dev.immutablesoftware.dev/api/v1/health
```

Run from the build host at 2026-12-04 04:01 UTC (a residential egress address,
not a GitHub or Slack one).

| request | status | `cf-mitigated` | `server` | body |
|---|---|---|---|---|
| POST, `GitHub-Hookshot/abc123` | 403 | `challenge` | `cloudflare` | "Just a moment..." HTML |
| POST, Slackbot user agent | 403 | `challenge` | `cloudflare` | "Just a moment..." HTML |
| POST, `curl-baseline/1` | 403 | `challenge` | `cloudflare` | "Just a moment..." HTML |
| GET `/api/v1/health` | 403 | `challenge` | `cloudflare` | (headers only) |

**Result: from this IP, for these three user agents, the edge challenges
every request, including webhook-like ones.** Each response carries `cf-mitigated: challenge` and a `cf-ray`, so it
came from Cloudflare and never reached the origin. A webhook delivery
cannot solve a managed challenge, so as things stand **GitHub and Slack
deliveries to the public host would be refused at the edge**.

What this does and does not show:

- The user agent made no difference among the three tried. It also
  challenged `/api/v1/health`, so it is not specific to POST or to this path.
- The source address is not GitHub's or Slack's. Cloudflare treats some
  providers' published address ranges and "verified bots" differently, so a
  real GitHub redelivery may behave differently. That is unmeasured here; the
  ADR's "measure with a GitHub redelivery" is still open and is the decisive
  test once the route is deployed.
- No Cloudflare setting was changed. If the redelivery is challenged too, the
  owner's options are a WAF skip rule for `POST /api/v1/integrations/*/events`
  scoped to the provider's address ranges or to the signature header's
  presence, or Slack Socket Mode (ADR 4.3), which needs no public route; GitHub
  has no equivalent.

## GitHub (IMM-2982)

`integrations/github/webhook.go` implements `EventReceiver` for the `github`
kind on the shared route above.

- **Signature.** `Verify` checks `X-Hub-Signature-256` (`sha256=<64 hex>`)
  as HMAC-SHA256 of the raw body under the global `webhook_secret`, compared in
  constant time, before anything is parsed. A missing, malformed or wrong
  signature, or an App with no global config, is 401. Only after it passes is the
  body read, and only for `installation.id`. GitHub sends no timestamp, so there
  is no staleness check: replay protection is the delivery id.
- **Idempotence.** `X-GitHub-Delivery` is the replay key the route claims
  (see "The route"). `Handle` is also idempotent in itself.
- **Ping.** A verified `ping` names no installation. `Event.NoRoute` makes the
  route answer 200 without routing or claiming it.
- **Routing.** By `installation.id` against the org's server-set
  `installation_id`. An unbound installation gets the same 401 as a forged
  signature (ADR 0004 section 4.1, so the route is no probe), not a 200; it is
  logged without the payload.
- **`pull_request`, `check_suite`, `check_run`.** Reduced to a `RepoEvent`
  (repository lowercased, PR number, head branch and sha, state, conclusion,
  check name; no title, body or author) and handed, per linked project, to an
  `EventSink`. A check naming several pull requests gives one event each.
  Unlinked repositories are dropped.
- **Seams not built yet.** `RepositoryLinks.ProjectsForRepository` is stubbed to
  return none, so every such event is dropped today. **IMM-2983 plugs in** by
  implementing it over `project_integration_links` (store repository ids
  lowercased) and calling `GitHub.WithRepositoryLinks` next to
  `WithInstallations` in `cmd/huddle-go/wiring.go`. The `EventSink` stub
  discards; **IMM-2954** (PR state, see below) implements `RecordRepoEvent`, idempotent on
  `(Delivery, ProjectID)`, and installs it with `WithEventSink`.
- **`installation` events.** They reach every organization holding the
  installation, including one with GitHub turned off (IMM-3416). `deleted` removes that organization's row of
  `organization_github_installations`, and with it the repository links made
  through it (`project_integration_links.github_installation`, `ON DELETE
  CASCADE`); the GitHub integration and the organization's other
  installations stay. `suspend` and `unsuspend` set and clear the row's
  `suspended` flag. Each is one transaction with an `organization_audit_events`
  row (actor `github-webhook`, kind `integration`), and matches the
  installation id as well as the org, so a late event about an installation
  the org no longer holds does nothing. `server.GitHubInstallations`.

- **Check fan-out cap.** One check payload yields at most 50 events (its first
  50 `pull_requests`); a longer list is truncated and logged without payload.
- **Oversized payloads.** A body over 1 MiB gets 413 and is dropped by design;
  GitHub does not retry it usefully.
- **No ordering guard on suspend.** `suspend` and `unsuspend` simply set or
  clear the flag, so out-of-order deliveries can leave the wrong value. Accepted
  for now; a later story can compare a `suspended_at` timestamp.
- **`installation` `created`.** It arrives before the install callback has bound
  the installation id, so it routes nowhere and gets 401 by design.

## Linear (IMM-3372)

`integrations/linear/webhook.go` implements `EventReceiver` for the `linear`
kind on the shared route: `POST /api/v1/integrations/linear/events`.

- **Headers (confirmed against linear.app/developers/webhooks).**
  `Linear-Signature` is the hex HMAC-SHA256 of the raw body under the webhook's
  signing secret; `Linear-Delivery` is a UUID, the replay key the route claims;
  `Linear-Event` is the entity type (`Issue`, `Comment`, ...). The body carries
  `action` (`create`, `update`, `remove`), `type`, `data`, `url`,
  `organizationId` (the workspace id) and `webhookTimestamp` (Unix
  milliseconds).
- **Verification order.** `Verify` first checks the signature over the raw body
  with the global `webhook_secret`, in constant time; a missing, malformed or
  wrong one, or an unset secret, is 401, before the body is parsed or anything
  is looked up. Then it parses only `webhookTimestamp` and `organizationId`,
  and refuses a timestamp more than 60 seconds from now (Linear's own
  guidance). Every refusal is the same error and the same 401 body.
- **One secret for every workspace.** The deployment owns one Linear OAuth app
  and one webhook, so one signing secret is checked for all workspaces. It is
  set at the global level (Admin, Integrations, Linear, "Webhook signing
  secret") and must equal the secret Linear shows for the webhook.
- **Routing.** By `organizationId` against the server-set `workspace_id` of an
  enabled `linear` integration (unique index of migration 000139). A workspace
  no organization holds gets the same 401 as a forged signature.
- **Events.** `Issue` `create` and `update` upsert the row of `linear_issues`
  (identifier, team id, state id, state name and type, URL, `updatedAt`); an
  older `updatedAt` than the stored one changes nothing. `remove` deletes the
  row by Linear's issue id. No title, description or comment is stored. The URL
  is rebuilt as `https://linear.app/<workspace key>/issue/<IDENT>` and a payload
  URL on another host is refused. A payload missing a field a row needs is
  acknowledged and dropped. Every other type, and any other action, is a 200
  with no work.
- **Logging.** No log line carries the secret, the signature or any body text.
- **Not verified.** Linear's page does not document the `Issue` `data` fields
  or the `remove` payload. The code reads `data.id`, `identifier` (or
  `team.key` plus `number`), `teamId`, `stateId`, `state.{id,name,type}`,
  `updatedAt` and `url`, which matches Linear's usual payload but is
  unconfirmed against a live delivery. A moved issue (new identifier) leaves
  its old row until it ages out (30 days).

### Operator steps (the owner)

1. **Cloudflare Access bypass.** Add a bypass rule (and the WAF skip rule above)
   for exactly `POST /api/v1/integrations/linear/events` on the public host, so
   Linear's deliveries reach the origin. The route is signed, so it needs no
   Access session.
2. **Register the webhook in the Linear OAuth app** (Linear, Settings, API,
   the OAuth application, Webhooks): URL
   `https://<public host>/api/v1/integrations/linear/events`, resource type
   `Issue`, then copy the signing secret into the global Linear config's
   `webhook_secret` in Huddle.

## Pull request state (IMM-2954)

`server.GitHubPullRequests` is the `EventSink`, installed with `WithEventSink` in
`cmd/huddle-go/wiring.go`. Storage is migration 000097.

- `github_pull_requests`: per project, repository (numeric id) and pull request
  number: head branch and sha, state (`open`, `closed`, `merged`), draft, checks
  summary (`none`, `pending`, `success`, `failure`), `merged_at` (IMM-3361, migration
  000137: GitHub's merge time, set when a `pull_request` event says merged and
  carries the time, cleared by any later event that does not, such as a reopen;
  nullable, not backfilled) and GitHub's own `updated_at`.
  A `pull_request` event older than the stored `updated_at` is ignored; an equal
  one applies (the later delivery wins).
- `github_check_outcomes`: one row per check of a commit (a `check_run` by name,
  or the `check_suite`), keyed by head sha. The pull request's summary is
  recomputed from the rows of its current head sha: any failure is `failure`,
  else any unfinished check is `pending`, else `success`. A check for an old
  head, or one that arrives before its pull request, is kept and counts only
  while its sha is the head.
- `github_event_deliveries`: `(delivery, project, pr number)`, claimed in the
  same transaction as the write, so a redelivery changes nothing. Rows older than
  a week are deleted as new ones arrive.
- `session_pull_requests`: the pull request an agent reported. A finished tool
  call whose output holds `https://github.com/<owner>/<name>/pull/<n>` stores the
  last such URL for the session, only if the project links that repository
  (checked in the write), and fenced on the run's generation like the branch. It
  is display only.
- The session read, the project listing and the Activity listing return
  `pull_request` (number, url, repository, state, draft, checks, `merged_at` (RFC 3339, only
  while merged), reported). The
  reported pull request wins; otherwise the open (then latest) pull request whose
  head branch is the session's branch in one of the project's linked
  repositories. Everything is scoped to the session's project and to repositories
  it still links.
- The UI shows a chip under the session row, outside the row's link.

Not built: **no backfill.** A pull request opened before its repository was
linked, or before the App was installed, has no row until GitHub sends it an
event; there is no polling and no call to GitHub. A repository with several
linked projects gives each its own row. If an agent works in a repository that
is not linked, nothing is shown.

### Owner step still outstanding

The measurement above found Cloudflare challenging every POST to the dev host.
A Cloudflare WAF skip rule for `POST /api/v1/integrations/*/events` (bot and
managed challenge, that path only) is an owner action and **has not been done**,
so no real GitHub delivery can arrive until it is. A GitHub redelivery after
that is the decisive test.
