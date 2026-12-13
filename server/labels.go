package server

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/andrewmyhre/huddle/db/sqlc"
)

// Labels (IMM-3301, epic IMM-3131): a project defines labels (a name and a
// colour) and puts any of them on its sessions, so the session list can show
// and filter by them.
//
// Who may do what: anyone who may edit a session may attach and detach labels
// on it (AgentConversations: Patch, a Contributor's, as renaming a session
// is), and listing labels needs AgentConversations: Read (docs/roles.md).
// Creating, renaming, recolouring and deleting a label change what every
// member sees, so they need the same Patch right.
//
// The colour is a name from the UI's tone palette, never a hex value; the
// migration's CHECK holds the same list. A name is unique in its project,
// ignoring case. Deleting a label drops it from every session that has it.

const (
	maxLabelName = 40
	// maxLabelBulk bounds the sessions of one bulk attach.
	maxLabelBulk = 200
	// maxLabelsPerProject bounds the labels a project may define.
	maxLabelsPerProject = 200
)

// labelColors are the colours a label may take: the UI's tone palette, the
// --tone-* tokens of ui/src/app.css, by name.
var labelColors = []string{"gray", "blue", "green", "amber", "red", "orange", "purple", "teal", "pink"}

// labelQueries is what the label routes read and write.
type labelQueries interface {
	ListProjectLabels(ctx context.Context, projectID pgtype.UUID) ([]sqlc.Label, error)
	GetProjectLabel(ctx context.Context, arg sqlc.GetProjectLabelParams) (sqlc.Label, error)
	CreateLabel(ctx context.Context, arg sqlc.CreateLabelParams) (sqlc.Label, error)
	UpdateLabel(ctx context.Context, arg sqlc.UpdateLabelParams) (sqlc.Label, error)
	DeleteLabel(ctx context.Context, arg sqlc.DeleteLabelParams) (int64, error)
	AttachLabelToSessions(ctx context.Context, arg sqlc.AttachLabelToSessionsParams) (int64, error)
	DetachLabelFromSession(ctx context.Context, arg sqlc.DetachLabelFromSessionParams) (int64, error)
	ListLabelsOfSessions(ctx context.Context, sessionIds []pgtype.UUID) ([]sqlc.ListLabelsOfSessionsRow, error)
}

// SessionLabel is a label as a session list shows it.
type SessionLabel struct {
	ID    string `json:"id" format:"uuid"`
	Name  string `json:"name" doc:"1 to 40 characters."`
	Color string `json:"color" doc:"A colour of the UI's tone palette: gray, blue, green, amber, red, orange, purple, teal or pink."`
}

// Label is a project's label.
type Label struct {
	ID        string `json:"id" format:"uuid"`
	ProjectID string `json:"project_id" format:"uuid"`
	Name      string `json:"name" doc:"1 to 40 characters, no leading or trailing space; unique in the project, ignoring case."`
	Color     string `json:"color" doc:"A colour of the UI's tone palette: gray, blue, green, amber, red, orange, purple, teal or pink."`
}

func labelOut(l sqlc.Label) Label {
	return Label{ID: uuidString(l.ID), ProjectID: uuidString(l.ProjectID), Name: l.Name, Color: l.Color}
}

func cleanLabelName(name string) (string, error) {
	name = strings.TrimSpace(name)
	switch n := utf8.RuneCountInString(name); {
	case n == 0:
		return "", huma.Error422UnprocessableEntity("a label's name must not be blank")
	case n > maxLabelName:
		return "", huma.Error422UnprocessableEntity("a label's name must be at most 40 characters")
	case hasNULChar(name):
		return "", huma.Error422UnprocessableEntity("a label's name must not contain a NUL character")
	case strings.ContainsAny(name, "\r\n\t"):
		return "", huma.Error422UnprocessableEntity("a label's name must not contain a newline or tab")
	}
	return name, nil
}

func cleanLabelColor(c string) (string, error) {
	for _, ok := range labelColors {
		if c == ok {
			return c, nil
		}
	}
	return "", huma.Error422UnprocessableEntity("a label's colour must be one of " + strings.Join(labelColors, ", "))
}

func errNoSuchLabel() error { return huma.Error404NotFound("no such label") }

func errLabelNameTaken() error {
	return huma.Error409Conflict("the project already has a label with that name")
}

// labelOf reads the project's label the path names, or 404.
func (a *SessionAPI) labelOf(ctx context.Context, project pgtype.UUID, idRaw string) (sqlc.Label, error) {
	id, err := parseUUID(idRaw)
	if err != nil || !id.Valid {
		return sqlc.Label{}, errNoSuchLabel()
	}
	l, err := a.q.GetProjectLabel(ctx, sqlc.GetProjectLabelParams{ProjectID: project, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return l, errNoSuchLabel()
	}
	if err != nil {
		return l, a.internal(ctx, "read label", err)
	}
	return l, nil
}

// ListLabelsInput names a project.
type ListLabelsInput struct {
	ProjectID string `path:"projectID" doc:"The project's id or its slug."`
}

// ListLabelsOutput is the response of GET .../labels.
type ListLabelsOutput struct {
	Body struct {
		Labels []Label `json:"labels" nullable:"false" doc:"The project's labels, by name (ignoring case)."`
	}
}

// ListLabels is GET /api/v1/projects/{projectID}/labels.
func (a *SessionAPI) ListLabels(ctx context.Context, in *ListLabelsInput) (*ListLabelsOutput, error) {
	p, err := a.project(ctx, in.ProjectID)
	if err != nil {
		return nil, err
	}
	rows, err := a.q.ListProjectLabels(ctx, p.ID)
	if err != nil {
		return nil, a.internal(ctx, "list labels", err)
	}
	out := &ListLabelsOutput{}
	out.Body.Labels = make([]Label, 0, len(rows))
	for _, r := range rows {
		out.Body.Labels = append(out.Body.Labels, labelOut(r))
	}
	return out, nil
}

// CreateLabelInput is the request of POST .../labels.
type CreateLabelInput struct {
	ProjectID string `path:"projectID" doc:"The project's id or its slug."`
	Body      struct {
		Name  string `json:"name" doc:"1 to 40 characters once trimmed, no NUL character, newline or tab. Unique in the project, ignoring case: 409 when taken."`
		Color string `json:"color" doc:"One of gray, blue, green, amber, red, orange, purple, teal or pink."`
	}
}

// LabelOutput is the response of the label writes.
type LabelOutput struct {
	// Status is the success status Register applies (Operation.DefaultStatus).
	Status int
	Body   struct {
		Label Label `json:"label"`
	}
}

// CreateLabel is POST /api/v1/projects/{projectID}/labels.
func (a *SessionAPI) CreateLabel(ctx context.Context, in *CreateLabelInput) (*LabelOutput, error) {
	p, err := a.project(ctx, in.ProjectID)
	if err != nil {
		return nil, err
	}
	name, err := cleanLabelName(in.Body.Name)
	if err != nil {
		return nil, err
	}
	color, err := cleanLabelColor(in.Body.Color)
	if err != nil {
		return nil, err
	}
	// Counted in the handler, not the insert, so two creates racing at the
	// limit can both pass it; the cap is a guard against runaway use, not a quota.
	existing, err := a.q.ListProjectLabels(ctx, p.ID)
	if err != nil {
		return nil, a.internal(ctx, "count labels", err)
	}
	if len(existing) >= maxLabelsPerProject {
		return nil, huma.Error422UnprocessableEntity("a project holds at most 200 labels; delete one before creating another")
	}
	id, err := newUUID()
	if err != nil {
		return nil, a.internal(ctx, "create label", err)
	}
	l, err := a.q.CreateLabel(ctx, sqlc.CreateLabelParams{ID: id, ProjectID: p.ID, Name: name, Color: color})
	if isUniqueViolation(err) {
		return nil, errLabelNameTaken()
	}
	if err != nil {
		return nil, a.internal(ctx, "create label", err)
	}
	out := &LabelOutput{}
	out.Body.Label = labelOut(l)
	return out, nil
}

// PatchLabelInput is the request of PATCH .../labels/{labelID}.
type PatchLabelInput struct {
	ProjectID string `path:"projectID" doc:"The project's id or its slug."`
	LabelID   string `path:"labelID" format:"uuid" doc:"Label id."`
	Body      struct {
		Name  *string `json:"name,omitempty" required:"false" doc:"The new name, as on create. Omit to keep it."`
		Color *string `json:"color,omitempty" required:"false" doc:"The new colour, as on create. Omit to keep it."`
	}
}

// PatchLabel is PATCH /api/v1/projects/{projectID}/labels/{labelID}.
func (a *SessionAPI) PatchLabel(ctx context.Context, in *PatchLabelInput) (*LabelOutput, error) {
	p, err := a.project(ctx, in.ProjectID)
	if err != nil {
		return nil, err
	}
	cur, err := a.labelOf(ctx, p.ID, in.LabelID)
	if err != nil {
		return nil, err
	}
	name, color := cur.Name, cur.Color
	if in.Body.Name != nil {
		if name, err = cleanLabelName(*in.Body.Name); err != nil {
			return nil, err
		}
	}
	if in.Body.Color != nil {
		if color, err = cleanLabelColor(*in.Body.Color); err != nil {
			return nil, err
		}
	}
	l, err := a.q.UpdateLabel(ctx, sqlc.UpdateLabelParams{ProjectID: p.ID, ID: cur.ID, Name: name, Color: color})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errNoSuchLabel()
	}
	if isUniqueViolation(err) {
		return nil, errLabelNameTaken()
	}
	if err != nil {
		return nil, a.internal(ctx, "update label", err)
	}
	a.listingChanged(p.ID)
	out := &LabelOutput{}
	out.Body.Label = labelOut(l)
	return out, nil
}

// DeleteLabelInput is the request of DELETE .../labels/{labelID}.
type DeleteLabelInput struct {
	ProjectID string `path:"projectID" doc:"The project's id or its slug."`
	LabelID   string `path:"labelID" format:"uuid" doc:"Label id."`
}

// DeleteLabel is DELETE /api/v1/projects/{projectID}/labels/{labelID}.
func (a *SessionAPI) DeleteLabel(ctx context.Context, in *DeleteLabelInput) (*LabelNoContentOutput, error) {
	p, err := a.project(ctx, in.ProjectID)
	if err != nil {
		return nil, err
	}
	l, err := a.labelOf(ctx, p.ID, in.LabelID)
	if err != nil {
		return nil, err
	}
	if _, err := a.q.DeleteLabel(ctx, sqlc.DeleteLabelParams{ProjectID: p.ID, ID: l.ID}); err != nil {
		return nil, a.internal(ctx, "delete label", err)
	}
	a.listingChanged(p.ID)
	return &LabelNoContentOutput{}, nil
}

// LabelNoContentOutput is the empty answer of the label deletes, attach and detach.
type LabelNoContentOutput struct {
	// Status is the success status Register applies (Operation.DefaultStatus).
	Status int
}

// SessionLabelInput names a label on a session.
type SessionLabelInput struct {
	ProjectID string `path:"projectID" doc:"The project's id or its slug."`
	SessionID string `path:"sessionID" format:"uuid" doc:"Session id."`
	LabelID   string `path:"labelID" format:"uuid" doc:"Label id."`
}

// AttachLabel is PUT /api/v1/projects/{projectID}/labels/{labelID}/sessions/{sessionID}.
func (a *SessionAPI) AttachLabel(ctx context.Context, in *SessionLabelInput) (*LabelNoContentOutput, error) {
	row, err := a.session(ctx, in.ProjectID, in.SessionID)
	if err != nil {
		return nil, err
	}
	l, err := a.labelOf(ctx, row.ProjectID, in.LabelID)
	if err != nil {
		return nil, err
	}
	if _, err := a.q.AttachLabelToSessions(ctx, sqlc.AttachLabelToSessionsParams{LabelID: l.ID, ProjectID: row.ProjectID, SessionIds: []pgtype.UUID{row.ID}}); err != nil {
		return nil, a.internal(ctx, "attach label", err)
	}
	a.listingChanged(row.ProjectID)
	return &LabelNoContentOutput{}, nil
}

// DetachLabel is DELETE /api/v1/projects/{projectID}/labels/{labelID}/sessions/{sessionID}.
func (a *SessionAPI) DetachLabel(ctx context.Context, in *SessionLabelInput) (*LabelNoContentOutput, error) {
	row, err := a.session(ctx, in.ProjectID, in.SessionID)
	if err != nil {
		return nil, err
	}
	l, err := a.labelOf(ctx, row.ProjectID, in.LabelID)
	if err != nil {
		return nil, err
	}
	if _, err := a.q.DetachLabelFromSession(ctx, sqlc.DetachLabelFromSessionParams{SessionID: row.ID, LabelID: l.ID, ProjectID: row.ProjectID}); err != nil {
		return nil, a.internal(ctx, "detach label", err)
	}
	a.listingChanged(row.ProjectID)
	return &LabelNoContentOutput{}, nil
}

// AttachLabelBulkInput is the request of POST .../labels/{labelID}/sessions.
type AttachLabelBulkInput struct {
	ProjectID string `path:"projectID" doc:"The project's id or its slug."`
	LabelID   string `path:"labelID" format:"uuid" doc:"Label id."`
	Body      struct {
		SessionIDs []string `json:"session_ids" minItems:"1" maxItems:"200" nullable:"false" doc:"The sessions to label, 1 to 200. All or none: one the caller cannot see, or of another project, fails the call with 404 and labels nothing."`
	}
}

// AttachLabelBulkOutput is the response of POST .../labels/{labelID}/sessions.
type AttachLabelBulkOutput struct {
	Body struct {
		Attached int64 `json:"attached" doc:"How many of the sessions did not carry the label yet."`
	}
}

// AttachLabelBulk is POST /api/v1/projects/{projectID}/labels/{labelID}/sessions.
func (a *SessionAPI) AttachLabelBulk(ctx context.Context, in *AttachLabelBulkInput) (*AttachLabelBulkOutput, error) {
	p, err := a.project(ctx, in.ProjectID)
	if err != nil {
		return nil, err
	}
	if len(in.Body.SessionIDs) == 0 || len(in.Body.SessionIDs) > maxLabelBulk {
		return nil, huma.Error422UnprocessableEntity("session_ids must hold 1 to 200 sessions")
	}
	l, err := a.labelOf(ctx, p.ID, in.LabelID)
	if err != nil {
		return nil, err
	}
	seen := map[pgtype.UUID]bool{}
	ids := make([]pgtype.UUID, 0, len(in.Body.SessionIDs))
	for _, raw := range in.Body.SessionIDs {
		row, err := a.session(ctx, in.ProjectID, raw)
		if err != nil {
			return nil, err
		}
		if !seen[row.ID] {
			seen[row.ID] = true
			ids = append(ids, row.ID)
		}
	}
	n, err := a.q.AttachLabelToSessions(ctx, sqlc.AttachLabelToSessionsParams{LabelID: l.ID, ProjectID: p.ID, SessionIds: ids})
	if err != nil {
		return nil, a.internal(ctx, "attach label", err)
	}
	a.listingChanged(p.ID)
	out := &AttachLabelBulkOutput{}
	out.Body.Attached = n
	return out, nil
}

// fillLabels sets Labels on each of a project listing's sessions: one read for
// a page of rows the caller was already allowed to read.
func (a *SessionAPI) fillLabels(ctx context.Context, cs []Conversation) error {
	ids := make([]pgtype.UUID, 0, len(cs))
	for i := range cs {
		if id, err := parseUUID(cs[i].ID); err == nil {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	rows, err := a.q.ListLabelsOfSessions(ctx, ids)
	if err != nil {
		return a.internal(ctx, "list session labels", err)
	}
	by := make(map[string][]SessionLabel, len(cs))
	for _, r := range rows {
		k := uuidString(r.SessionID)
		by[k] = append(by[k], SessionLabel{ID: uuidString(r.ID), Name: r.Name, Color: r.Color})
	}
	for i := range cs {
		cs[i].Labels = by[cs[i].ID]
	}
	return nil
}
