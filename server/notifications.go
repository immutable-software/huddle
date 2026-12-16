package server

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"go.uber.org/zap"

	"github.com/andrewmyhre/huddle/db/sqlc"
)

// Notifications routes (IMM-3438, docs/notifications.md, design in
// docs/design/notifications.md section 6). Five routes under
// /api/v1/me/notifications, all Authenticated: a notification is a person's,
// so every token (project, organization and install) is refused by the guard
// with 403, and the handlers refuse a caller without a session again. Every
// query is scoped by the caller's subject, so another person's id finds
// nothing (404). Rows span all the caller's organizations (owner decision 5 of
// IMM-3435) and only those in projects the caller can still read sessions in,
// by the same readable set as the Activity listing. No answer carries an
// email: the actor is an id, resolved by GET /api/v1/users.

const (
	// notificationsDefaultLimit and notificationsMaxLimit bound one list page.
	notificationsDefaultLimit = 50
	notificationsMaxLimit     = 100
	// maxNotificationExcerpt is the longest excerpt, in characters.
	maxNotificationExcerpt = 500
)

// notificationQueries is the storage the routes use; *sqlc.Queries satisfies it.
type notificationQueries interface {
	ListReadableNotifications(ctx context.Context, arg sqlc.ListReadableNotificationsParams) ([]sqlc.ListReadableNotificationsRow, error)
	GetReadableNotification(ctx context.Context, arg sqlc.GetReadableNotificationParams) (sqlc.GetReadableNotificationRow, error)
	CountReadableUnreadNotifications(ctx context.Context, arg sqlc.CountReadableUnreadNotificationsParams) ([]sqlc.CountReadableUnreadNotificationsRow, error)
	MarkNotificationRead(ctx context.Context, arg sqlc.MarkNotificationReadParams) (sqlc.Notification, error)
	DismissNotification(ctx context.Context, arg sqlc.DismissNotificationParams) (sqlc.Notification, error)
	MarkReadableNotificationsRead(ctx context.Context, arg sqlc.MarkReadableNotificationsReadParams) (int64, error)
}

// NotificationsAPI serves the /api/v1/me/notifications routes.
type NotificationsAPI struct {
	q   notificationQueries
	log *zap.Logger
	// readable is the projects the caller reads sessions in (the Activity
	// listing's set): all, or the organization ids and the project ids.
	readable func(ctx context.Context, sub string) (all bool, orgs, projects []pgtype.UUID, err error)
}

// NewNotificationsAPI returns the handlers over q, with the readable set of
// sessions. Both may be nil, as the OpenAPI command passes: the handlers then
// answer 500.
func NewNotificationsAPI(q notificationQueries, sessions *SessionAPI, log *zap.Logger) *NotificationsAPI {
	if log == nil {
		log = zap.NewNop()
	}
	a := &NotificationsAPI{q: q, log: log}
	if sessions != nil {
		a.readable = sessions.activityReadable
	}
	return a
}

// NotificationRef names an organization or project of a notification.
type NotificationRef struct {
	ID   string `json:"id" doc:"Empty when the notification has no project."`
	Slug string `json:"slug"`
	Name string `json:"name"`
}

// NotificationSession names the session a notification is about.
type NotificationSession struct {
	ID    string `json:"id" doc:"Empty when the notification has no session."`
	Title string `json:"title"`
}

// NotificationActor is who caused a notification. Resolve the name with GET /api/v1/users; no email is ever here.
type NotificationActor struct {
	UserID string `json:"user_id" doc:"The person's id; empty for the system."`
}

// Notification is one row of the caller's notifications.
type Notification struct {
	ID          string              `json:"id" format:"uuid"`
	Kind        string              `json:"kind" doc:"session_invitation or session_mention; a client treats an unknown kind as plain."`
	CreatedAt   time.Time           `json:"created_at"`
	ReadAt      *time.Time          `json:"read_at" nullable:"true"`
	DismissedAt *time.Time          `json:"dismissed_at" nullable:"true"`
	ResolvedAt  *time.Time          `json:"resolved_at" nullable:"true"`
	Resolution  *string             `json:"resolution" nullable:"true" enum:"acted,withdrawn,expired" doc:"How the ask ended: acted (joined or dismissed), withdrawn (cancelled or removed), expired (session gone or access lost). Null while open."`
	Org         NotificationRef     `json:"organization"`
	Project     NotificationRef     `json:"project"`
	Session     NotificationSession `json:"session"`
	Actor       NotificationActor   `json:"actor"`
	Excerpt     string              `json:"excerpt" doc:"The message that mentioned the person, cut to 500 characters; empty for a row without one."`
}

// notificationRow is the columns of a notification as the three joined
// queries return them; each Row type converts to it.
type notificationRow struct {
	ID               pgtype.UUID
	UserID           string
	Kind             string
	OrganizationID   pgtype.UUID
	ProjectID        pgtype.UUID
	SessionID        pgtype.UUID
	ActorID          string
	DedupeKey        string
	Data             []byte
	CreatedAt        pgtype.Timestamptz
	ReadAt           pgtype.Timestamptz
	DismissedAt      pgtype.Timestamptz
	ResolvedAt       pgtype.Timestamptz
	Resolution       pgtype.Text
	OrganizationSlug string
	OrganizationName string
	ProjectSlug      pgtype.Text
	ProjectName      pgtype.Text
	SessionTitle     pgtype.Text
}

func optTime(t pgtype.Timestamptz) *time.Time {
	if !t.Valid {
		return nil
	}
	v := t.Time
	return &v
}

// notificationExcerpt is the mention's text from the row's data, cut to 500
// characters. A producer writes it as "excerpt" (or "message"); anything else
// in data is not shown.
func notificationExcerpt(data []byte) string {
	var d struct {
		Excerpt string `json:"excerpt"`
		Message string `json:"message"`
	}
	if len(data) == 0 || json.Unmarshal(data, &d) != nil {
		return ""
	}
	text := d.Excerpt
	if text == "" {
		text = d.Message
	}
	if rs := []rune(text); len(rs) > maxNotificationExcerpt {
		text = string(rs[:maxNotificationExcerpt])
	}
	return text
}

func notificationOf(r notificationRow) Notification {
	n := Notification{
		ID: uuidString(r.ID), Kind: r.Kind, CreatedAt: r.CreatedAt.Time,
		ReadAt: optTime(r.ReadAt), DismissedAt: optTime(r.DismissedAt), ResolvedAt: optTime(r.ResolvedAt),
		Org:     NotificationRef{ID: uuidString(r.OrganizationID), Slug: r.OrganizationSlug, Name: r.OrganizationName},
		Project: NotificationRef{Slug: r.ProjectSlug.String, Name: r.ProjectName.String},
		Session: NotificationSession{Title: r.SessionTitle.String},
		Actor:   NotificationActor{UserID: r.ActorID},
		Excerpt: notificationExcerpt(r.Data),
	}
	if r.ProjectID.Valid {
		n.Project.ID = uuidString(r.ProjectID)
	}
	if r.SessionID.Valid {
		n.Session.ID = uuidString(r.SessionID)
	}
	if r.Resolution.Valid {
		v := r.Resolution.String
		n.Resolution = &v
	}
	return n
}

// notificationsScope is the caller and what they may read.
type notificationsScope struct {
	user     string
	all      bool
	orgs     []pgtype.UUID
	projects []pgtype.UUID
}

// scope is the caller's subject and readable set, or 403 for a caller that is
// not a signed-in person (the guard already answered for tokens).
func (a *NotificationsAPI) scope(ctx context.Context) (notificationsScope, error) {
	s, ok := SessionFromContext(ctx)
	if !ok || s.UserID == "" {
		return notificationsScope{}, huma.Error403Forbidden("only a signed-in user has notifications")
	}
	if a.q == nil || a.readable == nil {
		return notificationsScope{}, a.internal(ctx, "notifications are not configured", errors.New("no store"))
	}
	all, orgs, projects, err := a.readable(ctx, s.UserID)
	if err != nil {
		return notificationsScope{}, a.internal(ctx, "read notification access", err)
	}
	if orgs == nil {
		orgs = []pgtype.UUID{}
	}
	if projects == nil {
		projects = []pgtype.UUID{}
	}
	return notificationsScope{user: s.UserID, all: all, orgs: orgs, projects: projects}, nil
}

func (a *NotificationsAPI) internal(ctx context.Context, what string, err error) error {
	a.log.Warn(what+" failed", zap.String("request_id", RequestIDFromContext(ctx)), zap.Error(err))
	return huma.Error500InternalServerError("notifications failed; try again")
}

// unread is the caller's unread count per organization and in total.
func (a *NotificationsAPI) unread(ctx context.Context, sc notificationsScope) (int64, []NotificationOrgCount, error) {
	rows, err := a.q.CountReadableUnreadNotifications(ctx, sqlc.CountReadableUnreadNotificationsParams{
		UserID: sc.user, AllProjects: sc.all, ReadableOrganizationIds: sc.orgs, ReadableProjectIds: sc.projects,
	})
	if err != nil {
		return 0, nil, a.internal(ctx, "count notifications", err)
	}
	var total int64
	by := make([]NotificationOrgCount, 0, len(rows))
	for _, r := range rows {
		total += r.Unread
		by = append(by, NotificationOrgCount{OrganizationID: uuidString(r.OrganizationID), Unread: int(r.Unread)})
	}
	return total, by, nil
}

// ListNotificationsInput is the request of GET /api/v1/me/notifications.
type ListNotificationsInput struct {
	State  string `query:"state" enum:"open,all" default:"open" doc:"open (default) leaves out dismissed rows; all keeps them."`
	Limit  int    `query:"limit" minimum:"1" maximum:"100" default:"50" doc:"Rows to return, 1 to 100."`
	Before string `query:"before" required:"false" format:"date-time" doc:"Cursor: rows created before this RFC 3339 time, newest first. Pass the created_at of the last row of the previous page."`
}

// ListNotificationsOutput is the response of GET /api/v1/me/notifications.
type ListNotificationsOutput struct {
	Body struct {
		Notifications []Notification `json:"notifications" nullable:"false" doc:"The caller's notifications across all their organizations, newest first."`
		Unread        int            `json:"unread" doc:"The caller's unread notifications in all organizations, not only this page."`
	}
}

// List is GET /api/v1/me/notifications.
func (a *NotificationsAPI) List(ctx context.Context, in *ListNotificationsInput) (*ListNotificationsOutput, error) {
	sc, err := a.scope(ctx)
	if err != nil {
		return nil, err
	}
	var before pgtype.Timestamptz
	if in.Before != "" {
		t, err := time.Parse(time.RFC3339Nano, in.Before)
		if err != nil {
			return nil, huma.Error422UnprocessableEntity("invalid before", &huma.ErrorDetail{Location: "query.before", Message: "before must be an RFC 3339 time", Value: in.Before})
		}
		before = pgtype.Timestamptz{Time: t, Valid: true}
	}
	limit := in.Limit
	if limit <= 0 {
		limit = notificationsDefaultLimit
	}
	if limit > notificationsMaxLimit {
		limit = notificationsMaxLimit
	}
	rows, err := a.q.ListReadableNotifications(ctx, sqlc.ListReadableNotificationsParams{
		UserID: sc.user, AllProjects: sc.all, ReadableOrganizationIds: sc.orgs, ReadableProjectIds: sc.projects,
		IncludeDismissed: in.State == "all", BeforeCreatedAt: before, RowLimit: int32(limit),
	})
	if err != nil {
		return nil, a.internal(ctx, "list notifications", err)
	}
	total, _, err := a.unread(ctx, sc)
	if err != nil {
		return nil, err
	}
	out := &ListNotificationsOutput{}
	out.Body.Notifications = make([]Notification, 0, len(rows))
	for _, r := range rows {
		out.Body.Notifications = append(out.Body.Notifications, notificationOf(notificationRow(r)))
	}
	out.Body.Unread = int(total)
	return out, nil
}

// NotificationOrgCount is one organization's unread count.
type NotificationOrgCount struct {
	OrganizationID string `json:"organization_id" format:"uuid"`
	Unread         int    `json:"unread"`
}

// NotificationCountOutput is the response of GET /api/v1/me/notifications/count.
type NotificationCountOutput struct {
	Body struct {
		Unread         int                    `json:"unread" doc:"The total across all the caller's organizations."`
		ByOrganization []NotificationOrgCount `json:"by_organization" nullable:"false" doc:"Each organization with unread notifications."`
	}
}

// Count is GET /api/v1/me/notifications/count, what the badge reads.
func (a *NotificationsAPI) Count(ctx context.Context, _ *struct{}) (*NotificationCountOutput, error) {
	sc, err := a.scope(ctx)
	if err != nil {
		return nil, err
	}
	total, by, err := a.unread(ctx, sc)
	if err != nil {
		return nil, err
	}
	out := &NotificationCountOutput{}
	out.Body.Unread = int(total)
	out.Body.ByOrganization = by
	return out, nil
}

// NotificationInput names one notification.
type NotificationInput struct {
	ID string `path:"id" doc:"The notification's id."`
}

// NotificationOutput is the response of the read and dismiss routes: the row as it now is.
type NotificationOutput struct {
	Body Notification
}

func errNotificationNotFound() error { return huma.Error404NotFound("notification not found") }

// change finds the caller's readable notification id, applies mark, and
// answers the row as it now is. A bad id, another person's id and a row in a
// project the caller no longer reads are all 404.
func (a *NotificationsAPI) change(ctx context.Context, id string, mark func(sc notificationsScope, nid pgtype.UUID) error) (*NotificationOutput, error) {
	sc, err := a.scope(ctx)
	if err != nil {
		return nil, err
	}
	nid, err := parseUUID(id)
	if err != nil {
		return nil, errNotificationNotFound()
	}
	get := func() (sqlc.GetReadableNotificationRow, error) {
		return a.q.GetReadableNotification(ctx, sqlc.GetReadableNotificationParams{ID: nid, UserID: sc.user, AllProjects: sc.all, ReadableOrganizationIds: sc.orgs, ReadableProjectIds: sc.projects})
	}
	fail := func(what string, err error) error {
		if errors.Is(err, pgx.ErrNoRows) {
			return errNotificationNotFound()
		}
		return a.internal(ctx, what, err)
	}
	if _, err := get(); err != nil {
		return nil, fail("read notification", err)
	}
	if err := mark(sc, nid); err != nil {
		return nil, fail("change notification", err)
	}
	row, err := get()
	if err != nil {
		return nil, fail("read notification", err)
	}
	return &NotificationOutput{Body: notificationOf(notificationRow(row))}, nil
}

// Read is POST /api/v1/me/notifications/{id}/read: 200 with the row; idempotent.
func (a *NotificationsAPI) Read(ctx context.Context, in *NotificationInput) (*NotificationOutput, error) {
	return a.change(ctx, in.ID, func(sc notificationsScope, nid pgtype.UUID) error {
		_, err := a.q.MarkNotificationRead(ctx, sqlc.MarkNotificationReadParams{ID: nid, UserID: sc.user})
		return err
	})
}

// Dismiss is POST /api/v1/me/notifications/{id}/dismiss: 200 with the row
// (dismissing also reads it); idempotent.
func (a *NotificationsAPI) Dismiss(ctx context.Context, in *NotificationInput) (*NotificationOutput, error) {
	return a.change(ctx, in.ID, func(sc notificationsScope, nid pgtype.UUID) error {
		_, err := a.q.DismissNotification(ctx, sqlc.DismissNotificationParams{ID: nid, UserID: sc.user})
		return err
	})
}

// ReadAllOutput is the response of POST /api/v1/me/notifications/read-all.
type ReadAllOutput struct {
	Body struct {
		Updated int `json:"updated" doc:"How many notifications were marked read."`
	}
}

// ReadAll is POST /api/v1/me/notifications/read-all: marks the caller's open
// unread notifications, in all their organizations, read.
func (a *NotificationsAPI) ReadAll(ctx context.Context, _ *struct{}) (*ReadAllOutput, error) {
	sc, err := a.scope(ctx)
	if err != nil {
		return nil, err
	}
	n, err := a.q.MarkReadableNotificationsRead(ctx, sqlc.MarkReadableNotificationsReadParams{
		UserID: sc.user, AllProjects: sc.all, ReadableOrganizationIds: sc.orgs, ReadableProjectIds: sc.projects,
	})
	if err != nil {
		return nil, a.internal(ctx, "mark notifications read", err)
	}
	out := &ReadAllOutput{}
	out.Body.Updated = int(n)
	return out, nil
}
