package server

import (
	"context"
	"sort"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/andrewmyhre/huddle/db/sqlc"
)

// memHeaderRows is mcp_server_headers for the fake stores (IMM-3624): a
// server's rows in position order.
type memHeaderRows map[pgtype.UUID][]sqlc.McpServerHeader

func (h memHeaderRows) clone() memHeaderRows {
	out := make(memHeaderRows, len(h))
	for k, v := range h {
		out[k] = append([]sqlc.McpServerHeader(nil), v...)
	}
	return out
}

func (h memHeaderRows) list(server pgtype.UUID) []sqlc.McpServerHeader {
	return append([]sqlc.McpServerHeader(nil), h[server]...)
}

// of is every row of the servers keep accepts, by server and position.
func (h memHeaderRows) of(keep func(pgtype.UUID) bool) []sqlc.McpServerHeader {
	var out []sqlc.McpServerHeader
	for id, rows := range h {
		if keep(id) {
			out = append(out, rows...)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].ServerID != out[j].ServerID {
			return uuidString(out[i].ServerID) < uuidString(out[j].ServerID)
		}
		return out[i].Position < out[j].Position
	})
	return out
}

func (h memHeaderRows) insert(a sqlc.InsertMCPServerHeaderParams) {
	h[a.ServerID] = append(h[a.ServerID], sqlc.McpServerHeader{ServerID: a.ServerID, Position: a.Position, Name: a.Name,
		PlainValue: a.PlainValue, ValueCiphertext: append([]byte(nil), a.ValueCiphertext...), SecretName: a.SecretName, UpdatedBy: a.UpdatedBy})
	if a.ValueCiphertext == nil {
		rows := h[a.ServerID]
		rows[len(rows)-1].ValueCiphertext = nil
	}
}

// The project fake's header methods.

func (m *memMCPStore) ListMCPServerHeaders(_ context.Context, id pgtype.UUID) ([]sqlc.McpServerHeader, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.hdrs.list(id), nil
}

func (m *memMCPStore) ListProjectMCPServerHeaders(_ context.Context, project pgtype.UUID) ([]sqlc.McpServerHeader, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	own := map[pgtype.UUID]bool{}
	for _, r := range m.rows {
		if r.ProjectID == project {
			own[r.ID] = true
		}
	}
	return m.hdrs.of(func(id pgtype.UUID) bool { return own[id] }), nil
}

func (t *memMCPTx) ListMCPServerHeaders(_ context.Context, id pgtype.UUID) ([]sqlc.McpServerHeader, error) {
	return t.hdrs.list(id), nil
}

func (t *memMCPTx) DeleteMCPServerHeaders(_ context.Context, id pgtype.UUID) error {
	delete(t.hdrs, id)
	return nil
}

func (t *memMCPTx) InsertMCPServerHeader(_ context.Context, a sqlc.InsertMCPServerHeaderParams) error {
	t.hdrs.insert(a)
	return nil
}

// HasMergedSecretNamed is the project's secrets, then its organization's.
func (t *memMCPTx) HasMergedSecretNamed(_ context.Context, a sqlc.HasMergedSecretNamedParams) (bool, error) {
	return t.m.secrets[a.Name] || t.m.orgSecrets[a.Name], nil
}

// The organization and install fake's header methods.

func (m *memTieredStore) ListMCPServerHeaders(_ context.Context, id pgtype.UUID) ([]sqlc.McpServerHeader, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.hdrs.list(id), nil
}

func (m *memTieredStore) ListMCPServerHeadersInRealm(_ context.Context, a sqlc.ListMCPServerHeadersInRealmParams) ([]sqlc.McpServerHeader, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	in := map[pgtype.UUID]bool{}
	for _, r := range m.rows {
		if inRealm(r, a.ProjectID, a.OrganizationID) {
			in[r.ID] = true
		}
	}
	return m.hdrs.of(func(id pgtype.UUID) bool { return in[id] }), nil
}

func (t *memTieredTx) ListMCPServerHeaders(_ context.Context, id pgtype.UUID) ([]sqlc.McpServerHeader, error) {
	return t.hdrs.list(id), nil
}

func (t *memTieredTx) DeleteMCPServerHeaders(_ context.Context, id pgtype.UUID) error {
	delete(t.hdrs, id)
	return nil
}

func (t *memTieredTx) InsertMCPServerHeader(_ context.Context, a sqlc.InsertMCPServerHeaderParams) error {
	t.hdrs.insert(a)
	return nil
}
