# ADR 0007: Notifications

Status: Accepted 2026-12-16 (IMM-3444, epic IMM-3435). The owner accepted every recommendation in `docs/design/notifications.md` section 11 as given, except decision 5, which is changed to all organizations (section 2 below). Decision 9 is approved by this record. Built in the epic's issues: the table (IMM-3436) and the retention sweep (IMM-3440) are on `main`; the producers (IMM-3437), the routes (IMM-3438), the UI data (IMM-3441), the bell (IMM-3442) and the panel (IMM-3443) follow in the same epic.

The design (`docs/design/notifications.md`) carries the longer argument and the alternatives it weighed. This record states the model that was accepted and what it commits the code to. Where the built code and this record disagree, the code and `docs/notifications.md` are right and this record is amended.

## 1. Context

Session invitations were the only notification, and they lived in one place: a `session_participants` row in state `invited`. Nothing remembered an invitation once it was answered or cancelled, a toast that was missed was gone, a mention of a person already in a session was recorded for a later notification that was never written, and there was nowhere for any other kind of event to land. The owner asked for invitations to be more prominent, with notifications built around them.

## 2. Owner decisions (2026-12-16)

- **The model** in section 3 is approved (design decision 9): stored rows, per person, read through the listing stream.
- **Stored rows, not derived** (decision 2). Derived state has no home for later kinds, read or dismissed state, or history.
- **A bell** in the header beside the avatar, not an avatar badge (decision 1). The collapsed rail keeps the same bell above its avatar.
- **Across all organizations** (decision 5, changed from the design's "selected organization"). The badge counts unread in every organization the person belongs to. The panel lists all of them, each row labelled with its own organization. There is no "N in other organizations" line and no per-organization filter on the count.
- **Two kinds in v1**: `session_invitation` and `session_mention`, where a mention of a person already in the session is a notification (decisions 2 and 3).
- **The Invitations group, the toast and the tab title stay** (decision 4), de-duplicated against the panel by session id.
- **Email digest and browser push are deferred** (decision 6). The invitation emails of IMM-3321 stay as the instant channel.
- **Retention**: 30 days after a row is dismissed or resolved, 90 days after an unresolved row is read, 180 days after creation whatever its state, and at most 200 rows per person (decision 7).
- **One API replica is accepted for now** (decision 8). The owner will run more than one replica (epic IMM-3447, `docs/design/multiple-replicas.md`). IMM-3449 (built) moved the listing broker's wake-ups to Postgres `LISTEN/NOTIFY`, so a person on any replica is woken by any change. Notifications ride that stream and need nothing more. Dev and prod still run one replica until the chart guards lift (IMM-3467).

## 3. Decision

### 3.1 One table, one row per notification

`notifications` (migration `000144_notifications.sql`): the recipient's subject (`user_id`, as `session_participants`), `kind`, `organization_id`, `project_id`, `session_id`, `actor_id` (`''` for the system), `dedupe_key`, a small `data` object, `created_at`, and the three state columns of 3.2. `UNIQUE (user_id, dedupe_key)` makes every producer idempotent.

- **No titles or names are stored.** The session title, project and organization names and the actor's name are read at read time, so a rename shows at once and nothing needs scrubbing. The one copied text is a mention's excerpt, cut to 500 characters.
- **Kinds are a text column** checked against a Go constant list. A new kind is a producer and a row renderer, not a migration.
- **Cascades** follow the session, project and organization. A person deleted from `users` is not cascaded; their rows age out by retention.

### 3.2 Read, dismissed and resolved are separate facts

| column | set by | meaning |
|---|---|---|
| `read_at` | the person opens the row or marks all read | they have seen it |
| `dismissed_at` | the person dismisses the row | removed from the list, kept until retention |
| `resolved_at`, `resolution` | the statement that changes the participant row | the thing it asked for is over: `acted`, `withdrawn` or `expired` |

A row is **unread** when all three are null. An invitation that was answered or withdrawn leaves the count at once, read or not. A resolved row stays visible, greyed, until it is dismissed or retained, so a person can find what they just did.

The participant table stays the source of truth. Join, dismiss, cancel and remove change `session_participants` and resolve the matching notification in **the same statement** (a CTE), so a notification cannot say "open" for an invitation the table calls closed. A re-invite after a dismiss creates a new row; the old one stays resolved.

### 3.3 Per person, never shared

Every notification query is scoped to the caller's subject. No path or body names a user, and no answer carries an email address. The routes are under `/api/v1/me/notifications`, permission `Authenticated` with no new Casbin rule. Project, organization and install tokens are refused with 403, because a token is not a person and a notification is a person's.

Rows are visible only while the person can still read sessions in the row's project (the same readable set as the invitations list). A row for a project the person has left is **hidden, not deleted**, and returns if access returns.

### 3.4 Producers write in the cause's own statement

A notification is written where the thing it reports is written, after the route's own permission check. Nothing else creates one; there is no create route.

- `session_invitation`: a participant row becomes `invited`, from the Participants tab or from a mention of a person with no row.
- `session_mention`: a message mentions a person who is joined or invited. One row per session while it is unread: a second mention updates that row (newest message, excerpt and sender) rather than adding one.

A mention of a person who has left or dismissed records the mention and gets no notification, as before: a declined invitation is not asked again by every mention.

### 3.5 The listing stream wakes; the count and the list are read

No new stream. The per-user listing stream (`docs/sessions-dashboard.md`) already wakes every list on a write. Each producer and resolver wakes the affected people from a `defer` after its write, and `TestListingWriteSitesWakeTheStreams` fails if a write site is missing. The stream stays content-free.

The bell reads `GET /api/v1/me/notifications/count` on each wake, a cheap total with the unread per organization. The panel reads the list only while it is open. Reads run once at start and after every reconnect, as the other live lists do.

### 3.6 Retention runs in the API

An hourly sweep (`server/notificationretention.go`) applies the four rules of decision 7, one rule at a time, in batches of 500 rows. A batch that deletes rows wakes the streams of the people who owned them. The limits are settings (`HUDDLE_NOTIFICATIONS_CLOSED_RETENTION`, `..._READ_RETENTION`, `..._CREATED_RETENTION`, `..._ROW_CAP`, `docs/deploy-config.md`); a duration of `0` switches its rule off. This repository had no retention job before this epic; the API's existing one-replica background pattern runs it.

### 3.7 Backfill

The migration writes one unread row per open invitation that exists on the day it lands, so the bell is not empty on day one.

## 4. Consequences

- **Later kinds are cheap.** `session_waiting`, workflow gates and failures, and a merged pull request each need a producer, a row renderer and a constant, with no change to the read model. Per-kind preferences and push or email digests can read the same rows, which is why the state is stored first.
- **Invitations have two readers for a while**: the Invitations group and the panel. They agree by construction (the same participant write resolves the row) and the panel de-duplicates by session id.
- **The stream is in memory.** Until IMM-3449 lands, a second API replica will not wake a person's bell on the other replica's writes. The bell still reads correctly on the next wake or reconnect. The fix is shared with every other list and is not specific to notifications.
- **Storage grows per person.** The row cap and the age rules bound it; the sweep is one more background job to watch.
- **Joins at read time** mean a list read touches the session, project, organization and user tables. The page size is capped at 100 and the count is a single indexed query.

## 5. Alternatives rejected

| alternative | why not |
|---|---|
| Derive invitations from `session_participants`, no table | fine for invitations alone; no home for mentions or later kinds, no read or dismissed state, no history |
| A generic event log with per-kind views | an audit table with a UI; it would store every message and run event |
| A new stream carrying the rows | a second connection and reconnect story, and rows on a channel that is content-free on purpose |
| Badge on the avatar only | no room for a list or for Join and Dismiss |
| Per-kind tables | repeats read and dismissed state and makes the bell a union of queries |
| Push and email first | both need the read and dismissed state, or a person is told twice |

## 6. Not decided here

Email digest, browser push, per-kind preferences, the `session_waiting` kind, workflow gate and failure kinds, and the merged-pull-request kind. Each is a later issue; this record does not approve any of them.

## 7. Work

The epic's issues build the model: IMM-3436 (table), IMM-3440 (retention), IMM-3437 (producers), IMM-3438 (routes, `docs/notifications.md`), IMM-3441 (UI data), IMM-3442 (bell), IMM-3443 (panel). The docs follow the built code in IMM-3444.
