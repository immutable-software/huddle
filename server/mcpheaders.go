package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/andrewmyhre/huddle/db/sqlc"
	"github.com/andrewmyhre/huddle/mcpclient"
	"github.com/andrewmyhre/huddle/secretbox"
)

// Custom request headers of an MCP server (IMM-3623): zero to
// maxMCPHeaders {name, value} pairs the MCP proxy sends on every call to the
// server, besides whatever its auth_kind sends (an x-litellm-api-key for a
// LiteLLM gateway, a tenant id). Rows of mcp_server_headers (migration
// 000156).
//
// A plain value is shown and editable. A secret value is sealed with
// secretbox under the credentials key, the server's id and the header's
// name as additional data, so a ciphertext moved to another server or header
// does not open. It is write-only: no read returns it, nothing logs it, and
// an error never quotes it. The proxy opens it per call (MCPServerHeaders),
// never at launch, so a pod never holds it. It is dropped with the server
// and when the server moves to another url.
//
// Every tier takes them (IMM-3623 personal, IMM-3624 project, organization
// and install). A project server's secret header names a secret instead of
// holding a sealed value (secret_name): one of the secrets the project's
// sessions receive, its organization's or its own, the project's winning a
// name (IMM-3598). The proxy opens it per call, for a project server only.
// The one-header auth_kind header of the project, organization and install
// tiers is migrated to a header each (migration 000157,
// MigrateMCPTierHeaders) and no longer written.

// maxMCPHeaders is how many custom headers one server may have.
const maxMCPHeaders = 10

const mcpHeaderAADVersion = "huddle:mcp-header:v1:"

// mcpHeaderAAD binds a sealed value to its server and its header's name
// (ignoring case, as HTTP does).
func mcpHeaderAAD(server pgtype.UUID, name string) []byte {
	lower := strings.ToLower(name)
	b := make([]byte, 0, len(mcpHeaderAADVersion)+17+len(lower))
	b = append(b, mcpHeaderAADVersion...)
	b = append(b, server.Bytes[:]...)
	b = append(b, ':')
	return append(b, lower...)
}

// MCPHeaderInput is one header of a create or a patch.
type MCPHeaderInput struct {
	Name   string `json:"name" maxLength:"64" doc:"The header's name: an HTTP token of at most 64 characters. Refused: the headers that frame or route a request (Host, Content-Length, Connection, Transfer-Encoding and the like), the MCP protocol's own (Accept, Content-Type, Mcp-Session-Id, MCP-Protocol-Version, Last-Event-ID), and Authorization when auth_kind is oauth. Unique per server, ignoring case."`
	Value  string `json:"value,omitempty" doc:"The header's value. For a secret header it is write-only: never returned. On a patch, a secret header sent with no value keeps the value it has, unless the url changes in the same patch. Not with secret_name."`
	Secret bool   `json:"secret,omitempty" doc:"true: the value is secret and never returned (an API key). false (the default): the value is plain, shown on every read."`
	// SecretName is a project server's secret header: the name of a secret
	// its sessions receive.
	SecretName string `json:"secret_name,omitempty" doc:"A project server's secret header only (and required for one): the name of a secret the project's sessions receive, the project's own or its organization's (the project's wins a name). Its value is sent as the header on every call, read at the call, never returned. It must exist when it is set. Personal, organization and install servers take a value instead."`
}

// MCPHeader is one header as a read shows it.
type MCPHeader struct {
	Name   string `json:"name"`
	Secret bool   `json:"secret" doc:"true: the value is secret and never returned: sealed at rest, or (a project server) the value of the secret named by secret_name."`
	Value  string `json:"value,omitempty" doc:"A plain header's value. Never present for a secret header."`
	// SecretName is the secret a project server's secret header names: a
	// name, never a value.
	SecretName string `json:"secret_name,omitempty" doc:"A project server's secret header: the name of the secret whose value is sent. The value itself is never returned."`
}

// mcpHeadersOut is rows as a read shows them: a secret value never leaves.
func mcpHeadersOut(rows []sqlc.McpServerHeader) []MCPHeader {
	out := make([]MCPHeader, 0, len(rows))
	for _, r := range rows {
		h := MCPHeader{Name: r.Name, Secret: r.ValueCiphertext != nil || r.SecretName.Valid, SecretName: r.SecretName.String}
		if !h.Secret {
			h.Value = r.PlainValue.String
		}
		out = append(out, h)
	}
	return out
}

// mcpHeaderOwnedByProxy reports whether the proxy (or the server's auth
// kind) sets name itself, so a custom header may not.
func mcpHeaderOwnedByProxy(name, authKind string) bool {
	lower := strings.ToLower(name)
	if mcpReservedHeaders[lower] || strings.HasPrefix(lower, "proxy-") {
		return true
	}
	return lower == "authorization" && authKind == "oauth"
}

// validateMCPHeaderValueOf reports why value may not be the value of the
// header label names, or nil. The message never quotes the value.
func validateMCPHeaderValueOf(label, value string) error {
	switch {
	case value == "":
		return errMCPRule(label + " is empty")
	case len(value) > maxSecretValue:
		return errMCPRule(fmt.Sprintf("%s is longer than %d bytes", label, maxSecretValue))
	case !utf8.ValidString(value):
		return errMCPRule(label + " is not valid UTF-8")
	case !validMCPHeaderValue(value):
		return errMCPRule(label + " holds a control character, which a header value cannot")
	}
	return nil
}

// validateMCPHeaders checks a server's whole header list against its auth
// kind. A secret header with no value is accepted here; whether it has a
// value to keep is the write's to decide (mcpHeaderPlan). refs is a project
// server, whose secret headers name a secret (secret_name) and carry no
// value; every other tier's carry a value and name none.
func validateMCPHeaders(in []MCPHeaderInput, authKind string, refs bool) error {
	if len(in) > maxMCPHeaders {
		return errMCPRule(fmt.Sprintf("a server has at most %d headers", maxMCPHeaders))
	}
	seen := make(map[string]bool, len(in))
	for _, h := range in {
		if len(h.Name) > maxMCPHeaderName || !mcpHeaderToken.MatchString(h.Name) {
			return errMCPRule("a header's name must be a valid HTTP header name of at most 64 characters")
		}
		if mcpHeaderOwnedByProxy(h.Name, authKind) {
			if strings.EqualFold(h.Name, "authorization") {
				return errMCPRule("header Authorization is the OAuth sign-in's own; use auth_kind none to send your own")
			}
			return errMCPRule("header " + h.Name + " is reserved: the MCP proxy sets it, or it frames or routes the request")
		}
		lower := strings.ToLower(h.Name)
		if seen[lower] {
			return errMCPRule("header " + h.Name + " is listed twice")
		}
		seen[lower] = true
		switch {
		case h.SecretName != "" && !refs:
			return errMCPRule("header " + h.Name + ": secret_name names a project secret, which only a project server's header takes; enter the value instead")
		case h.SecretName != "" && !h.Secret:
			return errMCPRule("header " + h.Name + ": secret_name is for a secret header")
		case h.SecretName != "" && h.Value != "":
			return errMCPRule("header " + h.Name + " names a secret and carries a value; send one of them")
		case h.SecretName != "":
			if err := validateSecretName(h.SecretName); err != nil {
				return errMCPRule("header " + h.Name + ": secret_name: " + err.Error())
			}
			continue
		case refs && h.Secret:
			return errMCPRule("secret header " + h.Name + " needs secret_name: a project server's secret header names one of the project's or its organization's secrets")
		}
		if h.Secret && h.Value == "" {
			continue
		}
		if err := validateMCPHeaderValueOf("the value of header "+h.Name, h.Value); err != nil {
			return err
		}
	}
	return nil
}

// mcpHeaderInputsOf is a server's stored headers as a patch that changes
// nothing would send them: plain values as they are, secret ones empty (keep).
func mcpHeaderInputsOf(rows []sqlc.McpServerHeader) []MCPHeaderInput {
	out := make([]MCPHeaderInput, 0, len(rows))
	for _, r := range rows {
		out = append(out, MCPHeaderInput{Name: r.Name, Secret: r.ValueCiphertext != nil || r.SecretName.Valid,
			Value: r.PlainValue.String, SecretName: r.SecretName.String})
	}
	return out
}

// errMCPHeaderNoValue is a secret header with no value and none to keep.
func errMCPHeaderNoValue(name string, moved bool) error {
	if moved {
		return errMCPRule("enter the value of secret header " + name + " again: the url changed, and a secret is never sent to a new address")
	}
	return errMCPRule("enter the value of secret header " + name)
}

// mcpHeaderPlan turns a validated header list into the rows to store for
// server, sealing new secret values with seal. cur is what the server has
// now: a secret header with no value keeps cur's sealed value of the same
// name, unless moved (the url changed), when it is refused. dropMoved is a
// patch that did not send headers: on a move its secret headers go (a sealed
// value and a secret reference alike), the plain ones stay. A secret
// reference sent again is kept on a move: naming it is the consent.
func mcpHeaderPlan(server pgtype.UUID, by string, in []MCPHeaderInput, cur []sqlc.McpServerHeader, moved, dropMoved bool,
	seal func(name, value string) ([]byte, error)) ([]sqlc.InsertMCPServerHeaderParams, error) {
	kept := make(map[string][]byte, len(cur))
	for _, r := range cur {
		if r.ValueCiphertext != nil {
			kept[strings.ToLower(r.Name)] = r.ValueCiphertext
		}
	}
	out := make([]sqlc.InsertMCPServerHeaderParams, 0, len(in))
	for _, h := range in {
		p := sqlc.InsertMCPServerHeaderParams{ServerID: server, Position: int16(len(out)), Name: h.Name, UpdatedBy: by}
		switch {
		case !h.Secret:
			p.PlainValue = pgtype.Text{String: h.Value, Valid: true}
		case h.SecretName != "":
			if moved && dropMoved {
				continue
			}
			p.SecretName = pgtype.Text{String: h.SecretName, Valid: true}
		case h.Value != "":
			ct, err := seal(h.Name, h.Value)
			if err != nil {
				return nil, err
			}
			p.ValueCiphertext = ct
		default:
			ct, ok := kept[strings.ToLower(h.Name)]
			if moved && dropMoved {
				continue
			}
			if !ok || moved {
				return nil, errMCPHeaderNoValue(h.Name, moved && ok)
			}
			p.ValueCiphertext = ct
		}
		out = append(out, p)
	}
	return out, nil
}

// sealMCPHeader seals value for the header name of server.
func sealMCPHeader(box *secretbox.Box, server pgtype.UUID, name, value string) ([]byte, error) {
	if box == nil {
		return nil, errors.New("MCP headers: this server has no credentials key")
	}
	return box.Seal([]byte(value), mcpHeaderAAD(server, name))
}

// mcpServerHeaderQueries is the part of sqlc.Queries the proxy reads.
type mcpServerHeaderQueries interface {
	ListMCPServerHeaders(ctx context.Context, serverID pgtype.UUID) ([]sqlc.McpServerHeader, error)
}

// MCPServerHeaders reads a server's custom headers for MCPStore and opens
// the sealed ones per call.
type MCPServerHeaders struct {
	q   mcpServerHeaderQueries
	box *secretbox.Box
}

// NewMCPServerHeaders returns the reader. A nil box opens no secret header
// (a server that has one answers credential missing).
func NewMCPServerHeaders(q mcpServerHeaderQueries, box *secretbox.Box) *MCPServerHeaders {
	return &MCPServerHeaders{q: q, box: box}
}

// list is server's headers, or none.
func (s *MCPServerHeaders) list(ctx context.Context, server pgtype.UUID) ([]sqlc.McpServerHeader, error) {
	if s == nil || s.q == nil {
		return nil, nil
	}
	return s.q.ListMCPServerHeaders(ctx, server)
}

// mcpHeadersFingerprint names a header list with no value in it: a plain
// value and a ciphertext go in only as a hash, so a change to either makes a
// new connection.
func mcpHeadersFingerprint(rows []sqlc.McpServerHeader) string {
	h := sha256.New()
	for _, r := range rows {
		fmt.Fprintf(h, "%d:%s:%t:%q:", r.Position, strings.ToLower(r.Name), r.ValueCiphertext != nil, r.SecretName.String)
		v := sha256.Sum256(append([]byte(r.PlainValue.String), r.ValueCiphertext...))
		h.Write(v[:])
	}
	return "headers:" + hex.EncodeToString(h.Sum(nil))[:32]
}

// mcpCustomHeaderCredentials sends a server's custom headers and then its
// auth kind's (base, which may be nil): base's win a name they share. Sealed
// values are opened at each call, and so are secret references, through
// openSecret: the session's project's merged secrets, set for a project
// server only (nil answers credential missing, so a shared server never
// sends a project's secret).
type mcpCustomHeaderCredentials struct {
	base       mcpclient.Credentials
	rows       []sqlc.McpServerHeader
	server     pgtype.UUID
	box        *secretbox.Box
	openSecret func(ctx context.Context, name string) (string, bool, error)
}

func (c *mcpCustomHeaderCredentials) Headers(ctx context.Context, force bool) (http.Header, error) {
	out := make(http.Header, len(c.rows)+1)
	for _, r := range c.rows {
		v := r.PlainValue.String
		if r.SecretName.Valid {
			if c.openSecret == nil {
				return nil, mcpclient.ErrCredentialMissing
			}
			sv, ok, err := c.openSecret(ctx, r.SecretName.String)
			if err != nil {
				return nil, mcpclient.ErrNeedsAuth
			}
			if !ok || sv == "" {
				return nil, mcpclient.ErrCredentialMissing
			}
			v = sv
		} else if r.ValueCiphertext != nil {
			if c.box == nil {
				return nil, mcpclient.ErrCredentialMissing
			}
			plain, err := c.box.Open(r.ValueCiphertext, mcpHeaderAAD(c.server, r.Name))
			if err != nil {
				// A key problem, not the user's doing; the text names nothing.
				return nil, mcpclient.ErrNeedsAuth
			}
			v = string(plain)
		}
		if v == "" || !validMCPHeaderValue(v) {
			return nil, mcpclient.ErrCredentialInvalid
		}
		out.Set(r.Name, v)
	}
	if c.base != nil {
		h, err := c.base.Headers(ctx, force)
		if err != nil {
			return nil, err
		}
		for k, v := range h {
			out[http.CanonicalHeaderKey(k)] = v
		}
	}
	return out, nil
}
