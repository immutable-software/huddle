# Notifications

IMM-3435, design in `docs/design/notifications.md`. The table is migration `000144` (IMM-3436); this page is the API (IMM-3438). The rest of the epic is built too: the producers (IMM-3437), the retention sweep (IMM-3440), the UI data (IMM-3441), the bell (IMM-3442) and the panel (IMM-3443). The behaviour a person sees is in *What the person sees*; the decision and its model are in `docs/adr/0007-notifications.md`.

## API

Five routes under `/api/v1/me/notifications`, all permission `Authenticated`, like `GET /api/v1/me/settings` (`docs/user-settings.md`). They span **all** the caller's organizations (owner decision 5 of IMM-3435): there is no organization parameter, and each row names its own organization. The client is `ui/src/lib/notifications.ts`.

| Route | Does |
|---|---|
| `GET /api/v1/me/notifications?state=open\|all&limit=50&before=<RFC 3339>` | `{notifications: [...], unread: n}`, newest first. `state=open` (default) leaves out dismissed rows, `all` keeps them. `limit` is 1 to 100 (default 50). `before` is a cursor on `created_at`: pass the last row's `created_at` to get the next page (rows created strictly before it). `unread` is the caller's total unread, not the page's. |
| `GET /api/v1/me/notifications/count` | `{unread: n, by_organization: [{organization_id, unread}]}`. Cheap; what the badge reads. `unread` is the total across organizations; an organization with nothing unread is not listed. |
| `POST /api/v1/me/notifications/{id}/read` | 200 with the row. Idempotent: an already read row keeps its `read_at`. |
| `POST /api/v1/me/notifications/{id}/dismiss` | 200 with the row (a client may ignore the body). Idempotent. Dismissing also reads the row. |
| `POST /api/v1/me/notifications/read-all` | `{updated: n}`: the caller's open (not dismissed) unread rows are marked read; n is how many changed. |

A bad `state`, a `limit` outside 1 to 100 or a `before` that is not RFC 3339 is 422. Every error is problem JSON.

The row:

```json
{
  "id": "…", "kind": "session_invitation",
  "created_at": "2026-12-16T09:00:00Z", "read_at": null, "dismissed_at": null,
  "resolved_at": null, "resolution": null,
  "organization": {"id": "…", "slug": "acme", "name": "Acme"},
  "project": {"id": "…", "slug": "web", "name": "Web"},
  "session": {"id": "…", "title": "Fix the build"},
  "actor": {"user_id": "…"},
  "excerpt": ""
}
```

- `read_at`, `dismissed_at`, `resolved_at` and `resolution` are `null` until set. `resolution` is `acted`, `withdrawn` or `expired`.
- Unread means `read_at`, `dismissed_at` and `resolved_at` are all null (the count and `unread` use the same rule).
- `project` and `session` are always objects; their fields are empty strings for a notification without a project or session.
- `excerpt` is the mention's text from the row's `data` (the key `excerpt`, else `message`), cut to 500 characters, empty when there is none. Nothing else in `data` is shown.
- Names (organization, project, session title) are joined at read time, so a rename shows at once.
- `actor` is an id only. Resolve a name with `GET /api/v1/users`. No answer carries an email address.

## What the person sees

A notification is a person's own list of things that want their attention. There are two kinds in v1:

- **Session invitation** (`session_invitation`): someone invited them to a session, from the Participants tab or by an @mention of them in a session they are not in. Join or Dismiss answers it, and the row is then greyed as resolved until it is dismissed. If the invitation is cancelled, or they are removed before they answer, the row is greyed as withdrawn. Deleting a session deletes its rows with it.
- **Mention** (`session_mention`): someone @mentioned them in a session they have joined or been invited to. There is **one row per session while it is unread**: a second mention updates that row (newest message and excerpt, and it moves to the top) instead of adding another. A mention of a person who left or dismissed the session is recorded, and they get no notification, so a later mention does not ask them again.

**The bell** sits beside the avatar: in the sessions pane header between Settings and the avatar, on a phone in the top bar, and above the avatar in the collapsed rail. Its badge is the **unread count across all organizations** (owner decision 5, 2026-12-16), hidden at zero and cut to 9+ above nine; its accessible name carries the full number (`Notifications, 3 unread`). A new arrival pulses the badge once, unless the person prefers reduced motion. The tab title leads with the count as `(3) `; a pending invitation still takes the whole title (`! 1 invitation`).

**The panel** opens from the bell: a popover under it on a desktop, and a bottom sheet with a scrim and a close button at 640px and below. It lists rows newest first from **all organizations**, each row labelled with its own organization. An unread row has a dot. Opening a row's link opens the session and marks the row read. An invitation row has **Join** and **Dismiss**, which are the same actions as the Invitations group of the sessions pane (an invitation the list no longer holds has no buttons). Other rows have **Dismiss**. **Mark all read** is in the footer. An empty panel says "No notifications".

**Read, dismissed, resolved.** A row is unread while it is not read, not dismissed and not resolved. Dismissing removes a row from the panel; it is kept until retention. An answered or withdrawn invitation leaves the count at once, whether or not it was read. Rows for a project the person has left are hidden, not deleted, and return if access returns.

**What does not change.** The Invitations group, the invitation toast and the invitation tab title behave as before (`docs/sessions-dashboard.md`), and the invitation emails of IMM-3321 are still sent. No email or push is sent for a mention or any other notification in v1 (`docs/design/notifications.md`, section 10).

**Retention.** An hourly sweep deletes rows 30 days after they were dismissed or resolved, 90 days after an unresolved row was read, and 180 days after creation whatever their state. No person keeps more than 200 rows: the read ones go first, oldest first. The limits are settings (`HUDDLE_NOTIFICATIONS_*`, `docs/deploy-config.md`); `0` switches a rule off. Deleting rows wakes the listing stream of the people who owned them.

**On deploy.** The migration writes one unread row for each invitation that is open on the day it lands, so the bell is not empty at first.

**Live updates and replicas.** The bell and panel follow the per-person listing stream, as the other lists do. The listing broker is in memory, so with more than one API replica a person is woken only by changes made on their own replica until IMM-3449 moves the wake-ups to Postgres `LISTEN/NOTIFY`. Huddle will run more than one replica (epic IMM-3447, `docs/design/multiple-replicas.md`); until then the API runs one replica.

## Who sees what

- **A person's own rows only.** Every query is scoped by the subject of the session; no path or body names a user. An id that is not the caller's (or is not a UUID) is **404**, the same answer as an id that does not exist, and changes nothing.
- **Tokens are refused.** A project, organization or install token gets 403 on every route (the guard's `checkToken` refuses a token on an Authenticated route), and the handlers refuse a caller without a session with 403 again. No credentials is 401.
- **Readable set.** Only rows in projects the caller can still read sessions in are listed, counted, changed or answered, by the same readable set as `GET /api/v1/activity` and `GET /api/v1/session-invitations` (all, or the readable organizations, or the readable projects; a row with no project follows its organization). A row for a project the caller has left the team of is hidden, not deleted, and returns if access returns. Read and dismiss of a hidden row are 404, and read-all does not touch it.

## Code

- `server/notifications.go`: `NotificationsAPI`, wired in `cmd/huddle-go/wiring.go` with the sessions API's readable set; routes in `cmd/huddle-go/routes.go` (`registerNotifications`); paths in `server/router.go`.
- `db/query/notifications_routes.sql` (`ListReadableNotifications`, `GetReadableNotification`, `CountReadableUnreadNotifications`, `MarkReadableNotificationsRead`) beside the table's own queries in `db/query/notifications.sql`. The read and dismiss writes reuse `MarkNotificationRead` and `DismissNotification`, which are scoped by the owner.
- Tests: `server/notifications_test.go` (in memory, with the SQL's rules), `db/notifications_routes_test.go` (the SQL, Postgres only), `cmd/huddle-go/notifications_test.go` (permissions).
