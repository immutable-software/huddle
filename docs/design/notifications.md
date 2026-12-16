# Notifications (IMM-3433)

Design, 2026-12-16. **Status: accepted and built** (owner decisions 2026-12-16, section 11; the model is recorded in `docs/adr/0007-notifications.md`). Built in the epic's issues: the table (IMM-3436) and the retention sweep (IMM-3440) are on `main`; the producers (IMM-3437), routes (IMM-3438, `docs/notifications.md`), UI data (IMM-3441), bell (IMM-3442) and panel (IMM-3443) follow. Where the built feature differs from the text below, `docs/notifications.md` and ADR 0007 are the authority. The text below is the design as it was accepted, and where a fact is not from the code it says "unverified" (as read on `main` at the time of writing).

**Goal.** The owner asked (2026-12-16) for session invitations to be more prominent, and for a notifications feature planned with invitations first. Related: IMM-3321 (Done: the inviter and the invitee are emailed, `server/sessioninvitationmail.go`) and IMM-3432 (in progress: pending invitations on an empty Home).

**Fixed by the owner:** invitations first. **Everything else below is a recommendation.**

**Owner decisions (2026-12-16) on section 11:** every recommendation accepted, except decision 5, which is changed to **all organizations** (the badge counts unread in every organization the person belongs to; the panel lists them all, each row labelled with its organization). Decision 8: one API replica is accepted for now, but the owner **will run multiple replicas** (epic IMM-3447, `docs/design/multiple-replicas.md`; IMM-3449 moves the listing broker to Postgres `LISTEN/NOTIFY`). Decision 9: the ADR is approved (`docs/adr/0007-notifications.md`).

## 1. What exists today

| thing | where | what it does |
|---|---|---|
| invitation state | `session_participants` (`state = 'invited'`), `docs/participants.md` | the only record of an invitation; join, dismiss and cancel change or delete the row |
| the list | `GET /api/v1/session-invitations` (`ListSessionInvitations`, `db/query/participants.sql`) | the caller's open invitations, newest first, at most 100, only in projects the caller still reads sessions in |
| live update | `GET /api/v1/listing/stream` (`server/listingstream.go`, `listingbroker.go`) | one SSE per user; `event: listing` with a category and no content; every list re-reads its own route. In memory, one API replica |
| UI | `SessionsController` (`ui/src/lib/sessionsController.svelte.ts`), `ui/src/lib/invitations.ts` | reads invitations on each stream signal; shows them as the Invitations group of the Sessions accordion, a count badge on the Sessions entry (and on the avatar of the collapsed rail, IMM-3307), the tab title and a 10 second toast (`docs/sessions-dashboard.md`, *Invitations*) |
| email | `docs/email.md`, `server/sessioninvitationmail.go` | the organization's backend (SES or SMTP) sends the invitee and the inviter a message, in the background; nothing is sent, and nothing fails, with no backend |
| mentions | `session_message_mentions` (migration 000028) | recorded "for the notification later"; `docs/participants.md` says "A mention's notification is recorded and not sent" |
| side menu header | `ui/src/lib/components/SessionsPaneHeader.svelte` | search, Go to, Settings link, `AvatarPopout` (below, right-aligned); the footer holds the avatar when a pane has no header (`AppShell`, `headerHasAccount`) |

Gaps this design fills: invitations are findable only by opening the Sessions accordion; the badge counts one kind of thing; nothing is remembered once answered or cancelled (no "you were invited by X yesterday"); a missed toast is gone; nothing else (a mention of a joined person, a workflow gate) has anywhere to land.

## 2. What produces notifications

| kind | trigger | recipient | v1? |
|---|---|---|---|
| `session_invitation` | a participant row becomes `invited` (Participants tab, or a mention that invites) | the invitee | **yes** |
| `session_mention` | a message `mentions` a person who is already joined or already invited (an invite-by-mention is the invitation above, not a second row) | the mentioned person | **yes** (see question 3) |
| `session_waiting` | a session the person started or joined moves to waiting for them (a prompt or question) | each joined participant | no: the "needs you" count and the tab title already carry it live (`docs/sessions-dashboard.md`); a stored row would repeat it |
| `workflow_gate` | a workflow run reaches an Approval gate (`docs/workflows.md`) | the run's starter | no, second |
| `workflow_failed` | a workflow run ends `failed` | the run's starter | no, second |
| `pull_request_merged` | `github_pull_requests` goes to `merged` for a branch a session of theirs is on (`docs/integrations-webhooks.md`) | the session's starter | no, third; needs the PR-to-session link read first |

**Recommend v1 = `session_invitation` and `session_mention`.** The kinds are a string column with a Go constant list, so adding one later is a producer and a row renderer, not a migration.

## 3. Where they show

1. **A bell button** in the side menu header, between Settings and the avatar, with an unread count badge (9+ above nine, drawn only; the accessible name carries the number, as the Sessions badge does). It opens the panel. The existing avatar badge in the collapsed rail (IMM-3307) now shows the notification count too, so the rail stays the single place that carries an alert when the labels are hidden.
2. **A notifications panel.** Desktop: a popover anchored under the bell, 24rem wide, scrolling inside itself. Phone (640px and under): the existing bottom sheet shape (`AppShell` phone bar), not a new route. Rows newest first, grouped by nothing; unread rows carry a dot. An invitation row has **Join** and **Dismiss** buttons that call the same `SessionsController.join` and `decline` the accordion uses; other rows are one link that opens the session and marks the row read.
3. **Kept as they are in v1:** the Invitations group of the Sessions accordion (IMM-2609), the tab title and the toast. They keep reading `GET /api/v1/session-invitations`, so nothing existing changes behaviour. The panel de-duplicates against them by session id. IMM-3432 puts the same invitations on an empty Home; it is unaffected.
4. **Email.** The invitation emails of IMM-3321 stay as the instant channel. A digest is a later issue (section 9, question 6).
5. **Browser push.** Later. `ui/src/service-worker.ts` today only caches; it has no `push` handler. Web Push needs VAPID keys, a `push_subscriptions` table and the API reaching the push services over the internet, which the egress rules must allow.

**Density and Home rule** (`docs/design-guidelines.md`). The panel is a view inside Home, so it has no breadcrumbs, no page heading and no intro text; it has an accessible name ("Notifications") on its dialog and an empty state of one line ("No notifications"). Text is `--text-ui`; rows are `--row-h`; buttons are `--control-h`; every button has a glyph (bell, check for Mark all read, a cross for Dismiss) and the text may hide on a phone with the label kept as the accessible name. Targets are 36px on touch, with a 0.25rem gap. There is **no standalone `/notifications` page in v1**; if one is added it is a standalone page and keeps its breadcrumbs, heading and intro.

**Phone layout.** The bell sits in the header row with Go to, Settings and the avatar; on a 320px screen the row already fits four 36px targets with gaps (unverified at 320px, the build issue's screenshot step checks it). The sheet is full width, its list scrolls, its footer holds Mark all read.

## 4. State: read, dismissed, acted on

Per notification, three independent timestamps:

| column | meaning | set by |
|---|---|---|
| `read_at` | the person saw it: opened the panel row, opened the session from it, or Mark all read | `POST .../read` |
| `dismissed_at` | the person cleared it from the panel; it is gone from the list but kept until retention | `POST .../dismiss` |
| `resolved_at`, `resolution` | the thing it asked for is over: `acted` (they joined or dismissed the invitation), `withdrawn` (the invitation was cancelled or the person removed), `expired` (the session was deleted or access lost) | the same SQL statement that changes the participant row |

Rules:

- **Unread count** = rows with `read_at IS NULL AND dismissed_at IS NULL AND resolved_at IS NULL`. An invitation that was answered or withdrawn leaves the count at once, whether or not it was ever read.
- A resolved row is **kept** and shown greyed in the panel ("You joined", "Withdrawn") until retention, so a person can find what they just did. Dismiss removes it from the list.
- Joining or dismissing an invitation is the **source of truth in `session_participants`**; the notification is derived state written in the same statement (a CTE in `JoinSession`, `DismissInvitation`, the cancel and remove deletes). A notification can never say "open" for an invitation the participant table says is closed, because both change in one statement. A re-invite after a dismiss creates a **new** row (the old one stays resolved).
- Repeat invites of someone already invited create nothing (the participant route already leaves a live row alone; the producer is `INSERT ... ON CONFLICT DO NOTHING` on the dedupe key).

## 5. Storage

One table, migration `000144_notifications.sql` (renumber at land time):

```sql
CREATE TABLE notifications (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id         text NOT NULL CHECK (user_id <> ''),   -- the recipient's OIDC subject, as session_participants
    kind            text NOT NULL CHECK (kind <> ''),
    organization_id uuid NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    project_id      uuid REFERENCES projects(id) ON DELETE CASCADE,
    session_id      uuid REFERENCES sessions(id) ON DELETE CASCADE,
    actor_id        text NOT NULL DEFAULT '',             -- who caused it; '' for the system
    dedupe_key      text NOT NULL,                        -- e.g. 'invite:<session id>:<invited_at unix ms>'
    data            jsonb NOT NULL DEFAULT '{}',          -- kind-specific, small: message excerpt (500 chars), message n
    created_at      timestamptz NOT NULL DEFAULT now(),
    read_at         timestamptz,
    dismissed_at    timestamptz,
    resolved_at     timestamptz,
    resolution      text CHECK (resolution IN ('acted', 'withdrawn', 'expired')),
    UNIQUE (user_id, dedupe_key)
);
CREATE INDEX notifications_user_recent ON notifications (user_id, created_at DESC);
CREATE INDEX notifications_user_unread ON notifications (user_id) WHERE read_at IS NULL AND dismissed_at IS NULL AND resolved_at IS NULL;
```

- **No titles or names stored.** Session title, project name and the actor's name are joined at read time (as `ListSessionInvitations` does), so a rename shows and the table holds nothing to scrub. The only copied text is the mention excerpt in `data`, cut to 500 characters like the invitation's `message`.
- **Cascades.** A deleted session, project or organization takes its rows with it. A person deleted from `users` is not cascaded (`user_id` is a subject string, as in `session_participants`); their rows age out by retention.
- **Retention (recommend):** delete rows 30 days after `dismissed_at` or `resolved_at`, 90 days after `read_at` for an unresolved row, and 180 days after `created_at` whatever else; at most 200 rows per user, the oldest read ones first. **This repo has no retention job today** (`server/listingbroker.go` says so), so v1 adds one: a goroutine on the API's existing one-replica background pattern, once an hour, deleting in batches of 500. Each batch that deletes rows calls the broker's `notify` for the owners, because the rule in `listingbroker.go` is that a job that deletes listed rows must wake the streams.
- **Backfill:** the migration inserts one row per existing `invited` participant row (`invite:<session>:<invited_at ms>`), unread, so the bell is not empty on day one.

## 6. API

All under `/api/v1/me/notifications`, permission **`Authenticated`** (no new Casbin permission, no new role), as `GET /api/v1/me/settings` (`docs/user-settings.md`). A project, organization or install token gets 403: a token is not a person, and a notification is a person's.

| route | answer |
|---|---|
| `GET /me/notifications?state=open\|all&organization=<id>&limit=<1..100, default 50>&before=<RFC 3339>` | `{notifications: [...], unread: n}`. Each row: `id`, `kind`, `created_at`, `read_at`, `dismissed_at`, `resolved_at`, `resolution`, `organization {id, slug, name}`, `project {id, slug, name}`, `session {id, title}`, `actor {user_id}` (resolve names with `GET /api/v1/users`, no email), `excerpt`. `state=open` (default) leaves out dismissed rows. Cursor by `before` (`created_at`, newest first) |
| `GET /me/notifications/count?organization=<id>` | `{unread: n, by_organization: [{organization_id, unread}]}`; cheap, what the badge reads |
| `POST /me/notifications/{id}/read` | 200 with the row; idempotent; 404 for an id that is not the caller's |
| `POST /me/notifications/{id}/dismiss` | 200; idempotent; 404 as above |
| `POST /me/notifications/read-all?organization=<id>` | `{updated: n}`; marks the caller's open unread rows read |

**As decided (owner decision 5, 2026-12-16):** the routes take no `organization` parameter. They span every organization the caller belongs to, and each row names its own organization. The count's `by_organization` is a breakdown for display, not a filter.

There is no create route: producers are server code inside the write that causes them.

**Join and Dismiss of an invitation are not new routes.** The panel calls `POST .../participants/join` and `.../dismiss` (`docs/participants.md`); the SQL there resolves the notification.

## 7. Permissions and organization boundaries

- **A user sees only their own rows.** Every query is `WHERE user_id = <the session's subject>`; no path or body names a user. `TestOnlyMeAndUsersCarryAnEmail` stays true: no email in any answer.
- **Readability at read time.** As `ListSessionInvitations`, the list joins the readable set (all projects, the readable organization ids or the readable project ids). A row for a project the person has left the team of is **hidden, not deleted**, and returns if access returns. The row also never carries more than the routes it points at already show.
- **Organizations.** A row has `organization_id`. The list and the count take `?organization=`; the UI sends the selected organization, the rule the invitations badge already follows (IMM-2599). **Owner decision 5 (2026-12-16): all organizations.** The badge and the count are the unread total across every organization the person belongs to, and the panel lists all of them, each row labelled with its own organization. There is no "N in other organizations" line and no per-organization filter. The `Huddle-Organization` header rule (`docs/organizations.md`) is not needed: the routes are the caller's own.
- **Producers check what the producing route checked.** An invitation row is written only where the participant row is, after `isProjectMember` passed; a mention row after the mention checks in `POST .../messages`. A notification never widens who may be told about a session.
- **Audit.** Participant changes keep their audit rows (`kind` `participant`). Reading, dismissing and expiring a notification are the person's own display state and are not audited.

## 8. Live delivery

Reuse the listing stream; no new stream.

- A producer or a resolver calls `listingChanged(..., user)` after the write, from a `defer`, as every write site does (`TestListingWriteSitesWakeTheStreams` is the register; the new sites are added to it and the test fails if one is forgotten). The wake is `structure`.
- A new `SessionsController`-style `NotificationsController` (`ui/src/lib/notificationsController.svelte.ts`) builds its reads on `createLivePoller` with the same `listingFeed`, so it reads `GET /me/notifications/count` on each signal (cheap) and the full list only while the panel is open. It also reads once on first load and after every reconnect, which `createLivePoller` already does. A hidden tab uses the `whileHidden` poller at the slow cadence so the tab title can include the count.
- The toast stays the arrival cue; new unread rows that arrive while the panel is closed pulse the badge once (no sound, `prefers-reduced-motion` respected).
- **Limit:** the broker is in memory and serves one API replica (`listingbroker.go`). Notifications inherit that: with two replicas a person is woken only by changes the same replica makes. The platform already runs one replica for brokers; moving to two needs the shared signal that comment describes (Postgres `LISTEN/NOTIFY`, as `db/rbac_sync.go` does for policy). Out of scope here.

**Owner decision 8 (2026-12-16): one replica accepted for now, and the owner will run multiple replicas.** Until then the limit above holds. The move is epic IMM-3447 (`docs/design/multiple-replicas.md`), and IMM-3449 moves the listing broker's wake-ups to Postgres `LISTEN/NOTIFY`. Notifications need nothing extra from it: they ride the same listing stream as every other list.

## 9. Alternatives considered

| alternative | why not |
|---|---|
| **Derive invitations only, no table** (a bell that is `GET /session-invitations` plus a count) | cheapest, and fine for invitations alone, but there is nowhere for a mention, a gate or a merge to live, no read or dismissed state, and no history. Every later kind would add a table anyway |
| **Generic event log with per-kind views** | a log of everything is an audit table with a UI; the cost of a stored row per event (every message, every run event) is far above what a person is notified of |
| **A new stream `GET /me/notifications/stream` carrying the rows** | a second SSE connection per tab, a second reconnect and backfill story, and rows pushed through a channel whose events today are contentless on purpose. The listing stream plus a cheap count read keeps content off the stream |
| **Badge on the avatar only** | no room for a list or for Join and Dismiss; the avatar popout is for the account. Kept as the collapsed rail's alert only |
| **Push and email first** | both need the in-app state (read, dismissed) to avoid telling a person twice; build the store first |
| **Per-kind tables** (`invitation_notifications`, ...) | repeats read and dismissed state per table and makes the bell a union of N queries |

## 10. Plan

Sized for one Sonnet or Haiku agent each. Order: 1, then 2 to 4 (2 and 3 independent), then 5, then 6 to 8, then 9 and 10.

| # | issue | size | files |
|---|---|---|---|
| 1 | Table, indexes, backfill of open invitations, sqlc queries (insert, list, count, mark read, dismiss, read-all, resolve, expire) | 2 | `db/migrations/000144_notifications.sql`, `db/query/notifications.sql`, `db/sqlc/notifications.sql.go` (generated), `db/notifications_test.go` |
| 2 | Producers and resolvers in the participant writes: invitation row on invite and mention-invite, `session_mention` row on a mention of a joined or invited person, resolution in the same statement as join, dismiss, cancel, remove | 3 | `db/query/participants.sql`, `db/query/notifications.sql`, `server/sessionparticipants.go`, `server/sessions.go` (the mention path), `server/sessionparticipants_test.go` |
| 3 | The five `/me/notifications` routes, the readable-set filter, token refusal, 404 for another's id, no email in answers | 3 | `server/notifications.go`, `server/router.go`, `cmd/huddle-go/routes.go`, `server/notifications_test.go`, `docs/notifications.md` |
| 4 | Wake the listing stream from the new write sites, extend `TestListingWriteSitesWakeTheStreams` | 1 | `server/listingbroker.go`, `server/listingstream_test.go` |
| 5 | Retention job: batch delete per section 5, wakes the streams, config for the limits | 2 | `server/notificationsretention.go`, `cmd/huddle-go/main.go`, tests |
| 6 | UI data: API client functions and types, `NotificationsController` on `createLivePoller`, store and release like `sessionsStore`, tests | 3 | `ui/src/lib/api/index.ts`, `ui/src/lib/notificationsController.svelte.ts`, `ui/src/lib/notificationsStore.svelte.ts`, `ui/src/lib/notifications.ts`, tests |
| 7 | UI bell button and badge in the header and the collapsed rail's avatar badge, tab title count, accessible name | 2 | `ui/src/lib/components/SessionsPaneHeader.svelte`, `AvatarPopout.svelte`, `ui/src/lib/tabTitle.ts`, `ui/src/lib/menu.ts`, tests |
| 8 | UI panel: desktop popover, phone sheet, invitation row with Join and Dismiss through `SessionsController`, mention row, read, dismiss, Mark all read, empty state, density and Home rule, de-dupe against the accordion | 5 | `ui/src/lib/components/NotificationsPanel.svelte`, `NotificationRow.svelte`, `ui/src/lib/components/AppShell.svelte`, `ui/src/routes/+page.svelte`, tests |
| 9 | Docs: `docs/notifications.md` for the built feature, `docs/participants.md` gaps line, `docs/sessions-dashboard.md`, `llms.txt`; ADR 0007 if the owner wants the "stored, per-user, listing-stream" rule recorded | 1 | `docs/notifications.md`, `docs/participants.md`, `docs/sessions-dashboard.md`, `llms.txt`, `docs/adr/0007-notifications.md` |

**Later, not in v1** (file when the owner picks them): `session_waiting`, `workflow_gate` and `workflow_failed` producers (3 each, one per kind plus a row renderer); `pull_request_merged` (3, after the PR-to-session link read); per-kind preferences in `user_settings` (2); email digest through the organization backend (5); browser push, service worker handler and VAPID subscriptions (5 for the server, 3 for the worker).

## 11. Open questions for the owner

1. **Bell or avatar badge?** Recommend **a bell** between Settings and the avatar, with the avatar badge kept for the collapsed rail only. The avatar popout is the account menu and has no room for a list.
2. **Stored rows or derived?** Recommend **stored rows** (section 5). Derived is cheaper for invitations alone but has no home for later kinds, no history and no read state.
3. **Is a mention of an already joined person in v1?** Recommend **yes**, one row per session until read (a second mention while the first is unread updates it, not adds one). It is the only recorded-and-not-sent thing in `docs/participants.md`.
4. **Keep the accordion's Invitations group, the toast and the tab title?** Recommend **keep all three in v1**, de-duplicated against the panel by session id. Revisit once the bell is in use; removing the accordion group is a small follow-up.
5. **Does the badge count all organizations or the selected one?** Recommended the selected organization. **Owner decision (2026-12-16): all organizations.** The badge counts unread in every organization the person belongs to; the panel lists all of them, each row labelled with its organization. No "N in other organizations" line is needed.
6. **Email digest and browser push?** Recommend **defer both**. The invitation emails already exist; a digest needs per-kind preferences first, and push needs VAPID keys, a subscription table and egress. File them after v1 is used.
7. **Retention numbers.** Recommend 30 days after dismissed or resolved, 90 days after read, 180 days hard cap, 200 rows per user (section 5).
8. **One API replica.** Recommended: accept it for now. **Owner decision (2026-12-16): accepted for now, and the owner will run multiple replicas**: epic IMM-3447, with IMM-3449 moving the listing broker to Postgres `LISTEN/NOTIFY`.
9. **ADR?** Recommended an ADR (0007) only if the owner approves the stored, per-user, listing-stream model. **Owner decision (2026-12-16): approved.** See `docs/adr/0007-notifications.md`.

**Summary of the owner's answers (2026-12-16):** 1, 2, 3, 4, 6 and 7 accepted as recommended; 5 changed to all organizations; 8 accepted with the multiple-replicas note above; 9 approved.
