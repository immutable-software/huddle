# Notifications

IMM-3435, design in `docs/design/notifications.md`. The table is migration `000144` (IMM-3436); this page is the API (IMM-3438). The producers, the live stream, the retention job and the UI are the other issues of the epic.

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

## Who sees what

- **A person's own rows only.** Every query is scoped by the subject of the session; no path or body names a user. An id that is not the caller's (or is not a UUID) is **404**, the same answer as an id that does not exist, and changes nothing.
- **Tokens are refused.** A project, organization or install token gets 403 on every route (the guard's `checkToken` refuses a token on an Authenticated route), and the handlers refuse a caller without a session with 403 again. No credentials is 401.
- **Readable set.** Only rows in projects the caller can still read sessions in are listed, counted, changed or answered, by the same readable set as `GET /api/v1/activity` and `GET /api/v1/session-invitations` (all, or the readable organizations, or the readable projects; a row with no project follows its organization). A row for a project the caller has left the team of is hidden, not deleted, and returns if access returns. Read and dismiss of a hidden row are 404, and read-all does not touch it.

## Code

- `server/notifications.go`: `NotificationsAPI`, wired in `cmd/huddle-go/wiring.go` with the sessions API's readable set; routes in `cmd/huddle-go/routes.go` (`registerNotifications`); paths in `server/router.go`.
- `db/query/notifications_routes.sql` (`ListReadableNotifications`, `GetReadableNotification`, `CountReadableUnreadNotifications`, `MarkReadableNotificationsRead`) beside the table's own queries in `db/query/notifications.sql`. The read and dismiss writes reuse `MarkNotificationRead` and `DismissNotification`, which are scoped by the owner.
- Tests: `server/notifications_test.go` (in memory, with the SQL's rules), `db/notifications_routes_test.go` (the SQL, Postgres only), `cmd/huddle-go/notifications_test.go` (permissions).
