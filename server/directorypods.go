package server

import (
	"context"
	"sort"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5/pgtype"
	"go.uber.org/zap"

	"github.com/andrewmyhre/huddle/db/sqlc"
	"github.com/andrewmyhre/huddle/harness/runtime"
)

// The Admin's agent pods list (IMM-3676, epic IMM-3645): every live harness
// pod on the install, with its session, project, organization, owner, state,
// node and memory request. Global Admin only (InstallDirectory: Read, refused
// to every token, as the rest of the directory). Metadata only: nothing the
// harness says, no message, event, file, prompt or secret, and the pod's env,
// args and logs are never read. A plain read writes an audit event in the
// instance's audit (kind directory, action list). A live re-read (IMM-3738:
// `?live=true`, which the page sends on each stream signal and slow poll after
// it opened) returns the same list but writes no audit event, so a busy
// install does not flood the audit with identical rows.

// Agent pod states of the list (AdminPod.State).
const (
	AdminPodRunning = "running"
	AdminPodWaiting = "waiting"
	AdminPodIdle    = "idle"
	AdminPodEnding  = "ending"
	AdminPodUnknown = "unknown"
)

// DirectoryPodsStore is the pods list's storage (*sqlc.Queries).
type DirectoryPodsStore interface {
	ListPodSessions(ctx context.Context, ids []pgtype.UUID) ([]sqlc.ListPodSessionsRow, error)
	InsertInstanceAuditEvent(ctx context.Context, arg sqlc.InsertInstanceAuditEventParams) error
}

// DirectoryPodsAPI serves the Admin's agent pods list.
type DirectoryPodsAPI struct {
	store    DirectoryPodsStore
	sessions *SessionAPI
	log      *zap.Logger
}

// NewDirectoryPodsAPI returns the handler. sessions supplies the live view of
// the sessions in flight on this server (for waiting); store is used only when
// the handler runs, so the OpenAPI command passes nil.
func NewDirectoryPodsAPI(store DirectoryPodsStore, sessions *SessionAPI, log *zap.Logger) *DirectoryPodsAPI {
	if log == nil {
		log = zap.NewNop()
	}
	return &DirectoryPodsAPI{store: store, sessions: sessions, log: log}
}

// AdminPod is one live harness pod in the Admin's list, with its session's
// metadata (the owner is the person who started the session).
type AdminPod struct {
	Name              string    `json:"name" doc:"The harness pod's name."`
	SessionID         string    `json:"sessionId" format:"uuid" doc:"The session the pod serves."`
	SessionName       string    `json:"sessionName" doc:"The session's title: its name, not its content. Empty when the session row is gone."`
	OrganizationID    string    `json:"organizationId" format:"uuid" doc:"The organization of the session's project. Empty when the session row is gone."`
	OrganizationName  string    `json:"organizationName" doc:"That organization's name. Not unique: every personal organization is named Personal."`
	OrganizationSlug  string    `json:"organizationSlug" doc:"That organization's slug."`
	ProjectID         string    `json:"projectId" format:"uuid" doc:"The session's project."`
	ProjectName       string    `json:"projectName" doc:"That project's name."`
	Owner             string    `json:"owner" doc:"The subject of whoever started the session."`
	OwnerName         string    `json:"ownerName" doc:"That person's display name, when they have signed in."`
	State             string    `json:"state" enum:"running,waiting,idle,ending,unknown" doc:"running: a turn is in flight (or queued). waiting: a permission prompt or question is open for a person (only for a session in flight on the server that answers this request; another replica's run reads as running). idle: between turns, holding its pod until stopped or released, since lastActivityAt. ending: the session has failed, been interrupted or stopped while its pod still runs. unknown: the pod has no session row."`
	LastActivityAt    time.Time `json:"lastActivityAt" doc:"When the session last changed. For an idle pod, that is since when it has been idle."`
	Node              string    `json:"node" doc:"The node the pod is scheduled on. Empty until it is scheduled."`
	MemoryRequest     int64     `json:"memoryRequestBytes" doc:"The memory the pod's containers request, in bytes, summed."`
	PodCreatedAt      time.Time `json:"podCreatedAt" doc:"When the pod was created."`
	ParentSessionID   string    `json:"parentSessionId" doc:"IMM-3735. The session that dispatched this one (this is its sub-agent), or empty for a session of a person. The parent may hold no pod of its own."`
	ParentSessionName string    `json:"parentSessionName" doc:"The parent's title: its name, not its content. Empty when there is no parent."`
	ParentProjectID   string    `json:"parentProjectId" doc:"The parent's project. Empty when there is no parent."`
}

// AdminPodTotals adds up the list.
type AdminPodTotals struct {
	Pods          int   `json:"pods" doc:"How many live harness pods the list has."`
	MemoryRequest int64 `json:"memoryRequestBytes" doc:"The memory all of them request together, in bytes."`
}

// ListAdminPodsOutput is the response of GET .../directory/pods.
type ListAdminPodsOutput struct {
	Body struct {
		Listed bool           `json:"listed" doc:"false when this install's driver cannot list pods (it has no cluster): pods is then empty, and nothing is wrong."`
		Pods   []AdminPod     `json:"pods" nullable:"false" doc:"By name. Not paged: the live pods of one install."`
		Totals AdminPodTotals `json:"totals"`
		AsOf   time.Time      `json:"asOf" doc:"When the cluster was read."`
	}
}

// ListPodsInput is the query of GET .../directory/pods.
type ListPodsInput struct {
	Live bool `query:"live" doc:"IMM-3738. true: a live re-read of a page already open (the pods stream, or its slow poll). The list is the same, but no audit event is written. Left out (false) for a plain read, which is audited."`
}

// ListPods is GET /api/v1/admin/directory/pods.
func (a *DirectoryPodsAPI) ListPods(ctx context.Context, in *ListPodsInput) (*ListAdminPodsOutput, error) {
	actor, err := grantActor(ctx, "list the agent pods")
	if err != nil {
		return nil, err
	}
	live := in != nil && in.Live
	out := &ListAdminPodsOutput{}
	out.Body.Pods = []AdminPod{}
	pods, listed, err := a.sessions.runner.livePods(ctx)
	if err != nil {
		a.log.Error("directory: list the agent pods", zap.String("request_id", RequestIDFromContext(ctx)), zap.Error(err))
		return nil, huma.Error503ServiceUnavailable("could not list the agent pods; try again")
	}
	out.Body.Listed = listed
	out.Body.AsOf = a.sessions.runner.now()
	if !listed {
		return out, a.auditRead(ctx, actor, live, "returned 0 (no pod listing)")
	}
	ids := make([]pgtype.UUID, 0, len(pods))
	for _, p := range pods {
		var id pgtype.UUID
		if id.Scan(p.SessionID) == nil {
			ids = append(ids, id)
		}
	}
	rows, err := a.store.ListPodSessions(ctx, ids)
	if err != nil {
		return nil, a.internal(ctx, "list the agent pods", err)
	}
	byID := make(map[string]sqlc.ListPodSessionsRow, len(rows))
	for _, r := range rows {
		byID[uuidString(r.ID)] = r
	}
	for _, p := range pods {
		out.Body.Pods = append(out.Body.Pods, a.podRow(p, byID))
		out.Body.Totals.MemoryRequest += p.MemoryRequest
	}
	sort.Slice(out.Body.Pods, func(i, j int) bool { return out.Body.Pods[i].Name < out.Body.Pods[j].Name })
	out.Body.Totals.Pods = len(out.Body.Pods)
	if err := a.auditRead(ctx, actor, live, detailOf(len(out.Body.Pods), false)); err != nil {
		return nil, err
	}
	return out, nil
}

// podRow is one pod's row: its session's metadata, and the state the session
// row and the live view in flight here give it.
func (a *DirectoryPodsAPI) podRow(p runtime.LivePod, byID map[string]sqlc.ListPodSessionsRow) AdminPod {
	row := AdminPod{
		Name: p.Name, SessionID: p.SessionID, Node: p.Node, MemoryRequest: p.MemoryRequest,
		PodCreatedAt: p.CreatedAt, State: AdminPodUnknown,
	}
	r, ok := byID[p.SessionID]
	if !ok {
		return row
	}
	row.SessionName = r.Title
	row.OrganizationID = uuidString(r.OrganizationID)
	row.OrganizationName = r.OrganizationName
	row.OrganizationSlug = r.OrganizationSlug
	row.ProjectID = uuidString(r.ProjectID)
	row.ProjectName = r.ProjectName
	row.Owner = r.CreatedBy
	row.OwnerName = r.CreatedByName
	row.LastActivityAt = r.UpdatedAt.Time
	if r.ParentSessionID.Valid {
		row.ParentSessionID = uuidString(r.ParentSessionID)
		row.ParentSessionName = r.ParentTitle.String
		row.ParentProjectID = uuidString(r.ParentProjectID)
	}
	row.State = a.podState(p.SessionID, r.Status)
	return row
}

// podState is the state of a session with a live pod: waiting when a session
// in flight here has a prompt or question open, else by its stored status.
func (a *DirectoryPodsAPI) podState(id, status string) string {
	if run := a.sessions.runner.activeSession(id); run != nil && activityDerive(run).waiting {
		return AdminPodWaiting
	}
	switch status {
	case SessionRunning, SessionQueued:
		return AdminPodRunning
	case SessionIdle:
		return AdminPodIdle
	}
	return AdminPodEnding
}

// internal logs a failed read and answers 500 without its cause.
func (a *DirectoryPodsAPI) internal(ctx context.Context, what string, err error) error {
	a.log.Error("directory: "+what, zap.String("request_id", RequestIDFromContext(ctx)), zap.Error(err))
	return huma.Error500InternalServerError("could not " + what)
}

// auditRead writes the list's audit event unless the read is a live re-read
// (IMM-3738), which writes none. A plain list that cannot be audited is not
// answered.
func (a *DirectoryPodsAPI) auditRead(ctx context.Context, actor string, live bool, detail string) error {
	if live {
		return nil
	}
	return a.auditPods(ctx, actor, detail)
}

// auditPods writes the list's audit event. A list that cannot be audited is
// not answered.
func (a *DirectoryPodsAPI) auditPods(ctx context.Context, actor, detail string) error {
	id, err := newUUID()
	if err == nil {
		err = a.store.InsertInstanceAuditEvent(ctx, sqlc.InsertInstanceAuditEventParams{
			ID: id, Actor: actor, Kind: "directory", Action: "list", Subject: "agent pods", Detail: detail,
		})
	}
	if err != nil {
		return a.internal(ctx, "record the agent pods list in the audit", err)
	}
	return nil
}
