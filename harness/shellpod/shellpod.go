// Package shellpod is the contract between the session shell route
// (server/sessionshell.go) and the shell pod manager
// (harness/runtime/kube). Types only.
package shellpod

import "context"

// Request names the session whose shell is wanted and who asks.
type Request struct {
	OrgID     string
	ProjectID string
	SessionID string
	UserID    string
}

// Endpoint is where a ready huddle-shell server listens and the
// bearer token it expects.
type Endpoint struct {
	URL   string // ws://<pod ip>:7681/shell
	Token string
}

// Manager builds, places, adopts and reaps session shell pods.
type Manager interface {
	// Ensure returns a ready shell for the session, creating or
	// adopting its pod. It fails when a cap is reached.
	Ensure(ctx context.Context, req Request) (Endpoint, error)
	// Close deletes the session's shell pod, if any.
	Close(ctx context.Context, sessionID string) error
}
