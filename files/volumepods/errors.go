package volumepods

import "errors"

// The kinds of failure the API maps to statuses.
var (
	// ErrRefused: the volume cannot be served now and a retry will not help
	// until something outside changes (409).
	ErrRefused = errors.New("volume cannot be browsed")
	// ErrStarting: the pod is not ready yet, or is going away (503, retry).
	ErrStarting = errors.New("volume files service is starting")
	// ErrBusy: the cap on live broker pods is reached (503, retry).
	ErrBusy = errors.New("too many volume brokers are running")
	// ErrCreate: the cluster refused or failed to make the pod (502).
	ErrCreate = errors.New("volume files service could not be started")
)

// Error is a failure with a reason that is safe to show the caller.
type Error struct {
	Kind   error
	Reason string
}

func (e *Error) Error() string { return e.Kind.Error() + ": " + e.Reason }
func (e *Error) Unwrap() error { return e.Kind }

func refuse(reason string) error   { return &Error{ErrRefused, reason} }
func starting(reason string) error { return &Error{ErrStarting, reason} }
