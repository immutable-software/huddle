package server

import (
	"context"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"

	"github.com/andrewmyhre/huddle/db/sqlc"
	"github.com/andrewmyhre/huddle/secretbox"
)

// Sealed header credentials of the organization and install tiers (IMM-2744,
// plan item 4d of docs/personal-organization.md, epic IMM-2724).
//
// A project's header server sends one of the project's secrets. An
// organization or install server has no project, so its value is a row of
// mcp_server_header_secrets: sealed with secretbox under the credentials key,
// the server's id as additional data, so a ciphertext moved to another server
// does not open. The tier's routes write it (header_value on a create or a
// patch, which needs that tier's Patch or Create permission) and nothing
// returns it: the server shows only header_value_set. The MCP proxy opens it
// per call (MCPTierHeaderSecrets), never at launch, so a pod never holds it.
// It is dropped with the server, when the server leaves auth kind header, and
// when its url changes (a credential is never sent to an address its owner did
// not register it for).
//
// No longer written (IMM-3624): a custom secret header (mcpheaders.go)
// replaces it, and MigrateMCPTierHeaders moves each one there at start. The
// opener stays for a server whose credential could not be moved.

const mcpTierHeaderAADVersion = "huddle:mcp-tier-header:v1:"

// mcpTierHeaderAAD binds a ciphertext to its server.
func mcpTierHeaderAAD(server pgtype.UUID) []byte {
	b := make([]byte, 0, len(mcpTierHeaderAADVersion)+16)
	b = append(b, mcpTierHeaderAADVersion...)
	return append(b, server.Bytes[:]...)
}

// sealMCPTierHeader seals value for server.
func sealMCPTierHeader(box *secretbox.Box, server pgtype.UUID, value string) ([]byte, error) {
	if box == nil {
		return nil, errors.New("MCP header credentials: this server has no credentials key")
	}
	return box.Seal([]byte(value), mcpTierHeaderAAD(server))
}

// mcpTierHeaderQueries is the part of sqlc.Queries the proxy reads.
type mcpTierHeaderQueries interface {
	GetMCPServerHeaderSecret(ctx context.Context, serverID pgtype.UUID) ([]byte, error)
}

// MCPTierHeaderSecrets opens an organization or install server's header
// credential, for MCPStore.
type MCPTierHeaderSecrets struct {
	q   mcpTierHeaderQueries
	box *secretbox.Box
}

// NewMCPTierHeaderSecrets returns the opener. A nil box opens nothing.
func NewMCPTierHeaderSecrets(q mcpTierHeaderQueries, box *secretbox.Box) *MCPTierHeaderSecrets {
	return &MCPTierHeaderSecrets{q: q, box: box}
}

// Open returns the server's value, and false when it has none. Like
// OpenSecret it logs nothing and opens only the row asked for.
func (s *MCPTierHeaderSecrets) Open(ctx context.Context, server pgtype.UUID) (string, bool, error) {
	if s == nil || s.q == nil {
		return "", false, nil
	}
	ct, err := s.q.GetMCPServerHeaderSecret(ctx, server)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	} else if err != nil {
		return "", false, err
	}
	if s.box == nil {
		return "", false, errors.New("MCP header credentials: this server has no credentials key")
	}
	plain, err := s.box.Open(ct, mcpTierHeaderAAD(server))
	if err != nil {
		return "", false, errors.New("MCP header credentials: the stored value does not open")
	}
	return string(plain), true, nil
}

var _ mcpTierHeaderQueries = (*sqlc.Queries)(nil)

// mcpTierHeaderMigrationTx is the part of sqlc.Queries MigrateMCPTierHeaders
// writes through, in one transaction.
type mcpTierHeaderMigrationTx interface {
	ListLegacyTierHeaderServers(ctx context.Context) ([]sqlc.ListLegacyTierHeaderServersRow, error)
	ListMCPServerHeaders(ctx context.Context, serverID pgtype.UUID) ([]sqlc.McpServerHeader, error)
	InsertMCPServerHeader(ctx context.Context, arg sqlc.InsertMCPServerHeaderParams) error
	ClearLegacyMCPHeaderAuth(ctx context.Context, id pgtype.UUID) (int64, error)
	DeleteMCPServerHeaderSecret(ctx context.Context, serverID pgtype.UUID) (int64, error)
}

// MigrateMCPTierHeaders moves every organization and install server still on
// auth_kind header to a custom header (IMM-3624): its sealed credential is
// opened under the old binding (the server alone), sealed again under a
// header's (the server and the header's name), stored as a secret header of
// the same name, and the server becomes auth_kind none. The server sends the
// same request as before. Migration 000157 does the same for project servers
// in SQL; a re-seal needs the key, so this runs at start.
//
// It is idempotent and safe on several replicas at once: the servers are
// read with FOR UPDATE and each one's move is conditional on it still being
// a header server. A server whose credential does not open, or that has no
// room for another header, is left as it is (the proxy still sends it the
// old way) and logged by id, never by value. It returns how many moved.
func MigrateMCPTierHeaders(ctx context.Context, pool *pgxpool.Pool, box *secretbox.Box, log *zap.Logger) (int, error) {
	if pool == nil || box == nil {
		return 0, nil
	}
	var moved int
	err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		var err error
		moved, err = migrateMCPTierHeaders(ctx, sqlc.New(tx), box, log)
		return err
	})
	return moved, err
}

func migrateMCPTierHeaders(ctx context.Context, tx mcpTierHeaderMigrationTx, box *secretbox.Box, log *zap.Logger) (int, error) {
	if log == nil {
		log = zap.NewNop()
	}
	rows, err := tx.ListLegacyTierHeaderServers(ctx)
	if err != nil {
		return 0, err
	}
	moved := 0
	for _, r := range rows {
		id := zap.String("server", uuidString(r.ID))
		if !r.HeaderName.Valid || r.HeaderName.String == "" {
			log.Warn("MCP header migration: a header server names no header; left as it is", id)
			continue
		}
		plain, err := box.Open(r.ValueCiphertext, mcpTierHeaderAAD(r.ID))
		if err != nil {
			log.Warn("MCP header migration: the stored credential does not open; left as it is", id)
			continue
		}
		cur, err := tx.ListMCPServerHeaders(ctx, r.ID)
		if err != nil {
			return moved, err
		}
		clash := len(cur) >= maxMCPHeaders
		for _, h := range cur {
			clash = clash || strings.EqualFold(h.Name, r.HeaderName.String)
		}
		if clash {
			log.Warn("MCP header migration: no room for the header, or one of its name exists; left as it is", id)
			continue
		}
		ct, err := sealMCPHeader(box, r.ID, r.HeaderName.String, string(plain))
		if err != nil {
			return moved, err
		}
		if err := tx.InsertMCPServerHeader(ctx, sqlc.InsertMCPServerHeaderParams{ServerID: r.ID, Position: int16(len(cur)),
			Name: r.HeaderName.String, ValueCiphertext: ct, UpdatedBy: r.UpdatedBy}); err != nil {
			return moved, err
		}
		if _, err := tx.ClearLegacyMCPHeaderAuth(ctx, r.ID); err != nil {
			return moved, err
		}
		if _, err := tx.DeleteMCPServerHeaderSecret(ctx, r.ID); err != nil {
			return moved, err
		}
		moved++
	}
	return moved, nil
}
