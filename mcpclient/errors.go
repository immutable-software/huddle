package mcpclient

import (
	"errors"
	"fmt"
)

var (
	// ErrNeedsAuth is a 401 that a forced credential refresh did not fix, or a
	// credential provider that has nothing to offer: the project has to
	// connect the server again.
	ErrNeedsAuth = errors.New("mcpclient: the server needs authorization")
	// ErrCredentialMissing is a credential provider that has no credential to
	// send (a header's project secret that is not set). It is an
	// ErrNeedsAuth, and the one a caller can tell apart.
	ErrCredentialMissing = fmt.Errorf("%w: the credential is not set", ErrNeedsAuth)
	// ErrCredentialInvalid is a credential that cannot be sent (a header value
	// with a line break). Also an ErrNeedsAuth; it names nothing of the value.
	ErrCredentialInvalid = fmt.Errorf("%w: the credential is not a valid header value", ErrNeedsAuth)
	// ErrCredentialBusy is a credential provider that could not renew its
	// credential right now (the authorization server did not answer). It is
	// not an ErrNeedsAuth: the grant may be fine, so a caller must not tell
	// the user to connect again.
	ErrCredentialBusy = errors.New("mcpclient: the credential could not be renewed right now")
	// ErrTooLarge is a response over Options.MaxResponseBytes.
	ErrTooLarge = errors.New("mcpclient: response too large")
	// ErrTimeout is a request that ran past its deadline.
	ErrTimeout = errors.New("mcpclient: request timed out")
	// ErrUnreachable is a server that could not be reached or that answered
	// something that is not MCP. It wraps the cause.
	ErrUnreachable = errors.New("mcpclient: server unreachable")
	// ErrForbiddenAddr is an address CheckAddr refused.
	ErrForbiddenAddr = errors.New("mcpclient: address not allowed")
	// ErrClosed is a call on a Client after Close.
	ErrClosed = errors.New("mcpclient: client closed")
	// ErrNotMCP is a server that answered, but not as an MCP server does (a
	// content type or an envelope that is no JSON-RPC answer). It is also an
	// ErrUnreachable, so a caller that does not care keeps working.
	ErrNotMCP = errors.New("mcpclient: the server did not answer as an MCP server")
)

// StatusError is an HTTP status the server answered with that is not a
// success. It is wrapped in ErrUnreachable (errors.As finds it); a 401 is an
// ErrNeedsAuth instead. It carries the code only, never the body.
type StatusError struct{ Code int }

func (e *StatusError) Error() string { return fmt.Sprintf("status %d", e.Code) }

// multiErr is an error whose text is msg and that matches every kind.
type multiErr struct {
	msg   string
	kinds []error
}

func (e *multiErr) Error() string   { return e.msg }
func (e *multiErr) Unwrap() []error { return e.kinds }

// notMCP is an ErrUnreachable that is also an ErrNotMCP, with the text an
// ErrUnreachable of that format has always had.
func notMCP(format string, args ...any) error {
	return &multiErr{msg: ErrUnreachable.Error() + ": " + fmt.Sprintf(format, args...), kinds: []error{ErrUnreachable, ErrNotMCP}}
}

// statusErr is an ErrUnreachable that carries the status code.
func statusErr(code int) error {
	return &multiErr{msg: fmt.Sprintf("%s: status %d", ErrUnreachable, code), kinds: []error{ErrUnreachable, &StatusError{Code: code}}}
}

// RPCError is a JSON-RPC error object the remote server answered with.
type RPCError struct {
	Code    int
	Message string
}

func (e *RPCError) Error() string {
	return fmt.Sprintf("mcp error %d: %s", e.Code, e.Message)
}
