package server

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"go.uber.org/zap"

	"github.com/andrewmyhre/go-web-base/core/logging"
	"github.com/andrewmyhre/huddle/db/sqlc"
	"github.com/andrewmyhre/huddle/integrations"
)

// The shared inbound webhook route (IMM-2997, ADR 0004 section 4.1). One route
// per integration kind, registered Public: GitHub and Slack sign with their
// own scheme and cannot hold a Huddle token, so everything the Guard would have
// done is done here, in this order, before any integration code that parses:
//
//  1. read at most IntegrationEventMaxBytes (413 past it);
//  2. the kind's EventReceiver.Verify checks the signature, with no
//     organization looked up yet (an install-level secret, held by the
//     receiver);
//  3. only a verified event is routed, by the installation or team id
//     (Linear: workspace id) it carries: a Slack team or Linear workspace
//     belongs to at most one organization (the unique indexes of migrations
//     000086 and 000139), and a GitHub installation to every organization
//     holding it (organization_github_installations, migration 000141);
//  4. for each organization the delivery is claimed, handled and marked done
//     (IMM-3416): a replay for an organization already done is skipped, and a
//     failure in any organization is a 500, so GitHub's redelivery reaches only
//     the organizations that did not finish.
//
// A bad or missing signature, a signature that fails for any reason, and a
// verified event for an installation nobody has bound all answer the same 401
// with the same body, so the route is not an oracle for which installations
// exist.
const (
	// IntegrationEventsPath is the full route, API prefix included, like every
	// other path constant.
	IntegrationEventsPath = APIPrefix + "/integrations/{kind}/events"
	// IntegrationEventMaxBytes is the body bound (ADR 0004 section 4.1).
	IntegrationEventMaxBytes = 1 << 20
	// IntegrationEventRetention is how long a delivery id is remembered.
	IntegrationEventRetention = 7 * 24 * time.Hour

	// IntegrationEventClaimStale is how long a claim whose handler has not
	// finished is believed to be running. Past it, a redelivery takes over.
	IntegrationEventClaimStale = 2 * time.Minute

	integrationEventSweepEvery = time.Hour
	integrationEventUnauth     = "the delivery could not be verified"
)

// IntegrationEventStore is what the route reads and writes (*sqlc.Queries in
// production).
type IntegrationEventStore interface {
	ListGitHubIntegrationsByInstallation(ctx context.Context, installationID int64) ([]sqlc.ListGitHubIntegrationsByInstallationRow, error)
	ListGitHubInstallationHolders(ctx context.Context, installationID int64) ([]sqlc.ListGitHubInstallationHoldersRow, error)
	GetSlackIntegrationByTeam(ctx context.Context, teamID string) (sqlc.GetSlackIntegrationByTeamRow, error)
	GetLinearIntegrationByWorkspace(ctx context.Context, workspaceID string) (sqlc.GetLinearIntegrationByWorkspaceRow, error)
	ClaimIntegrationEvent(ctx context.Context, arg sqlc.ClaimIntegrationEventParams) (int64, error)
	ReclaimIntegrationEvent(ctx context.Context, arg sqlc.ReclaimIntegrationEventParams) (int64, error)
	CompleteIntegrationEvent(ctx context.Context, arg sqlc.CompleteIntegrationEventParams) error
	ForgetIntegrationEvent(ctx context.Context, arg sqlc.ForgetIntegrationEventParams) error
	ExpireIntegrationEventsSeen(ctx context.Context, retentionSeconds float64) (int64, error)
}

// IntegrationEventsAPI serves the inbound webhook route.
type IntegrationEventsAPI struct {
	reg   *integrations.Registry
	store IntegrationEventStore
	host  func(orgID string) integrations.Host
	log   *zap.Logger
}

// NewIntegrationEventsAPI returns the route's handlers over the registry of
// integrations. host builds the Host an event's handler gets for its
// organization; nil gives the handler a nil Host, which only an integration
// that needs none may accept.
func NewIntegrationEventsAPI(reg *integrations.Registry, store IntegrationEventStore, host func(orgID string) integrations.Host, log *zap.Logger) *IntegrationEventsAPI {
	if log == nil {
		log = zap.NewNop()
	}
	return &IntegrationEventsAPI{reg: reg, store: store, host: host, log: log}
}

// Handler serves POST /api/v1/integrations/{kind}/events.
func (a *IntegrationEventsAPI) Handler() http.Handler {
	return http.HandlerFunc(a.serve)
}

func (a *IntegrationEventsAPI) serve(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	kind := integrationEventKind(r.URL.Path)
	if a.reg == nil || a.store == nil {
		writeProblem(w, http.StatusNotFound, "no such integration")
		return
	}
	recv := a.receiver(kind)
	if recv == nil {
		writeProblem(w, http.StatusNotFound, "no such integration")
		return
	}
	if r.ContentLength > IntegrationEventMaxBytes {
		writeProblem(w, http.StatusRequestEntityTooLarge, "the body is too large")
		return
	}
	// Read the raw bytes; nothing below parses them until Verify has passed.
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, IntegrationEventMaxBytes))
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeProblem(w, http.StatusRequestEntityTooLarge, "the body is too large")
			return
		}
		writeProblem(w, http.StatusBadRequest, "the body could not be read")
		return
	}
	ev, err := recv.Verify(r, body, integrations.Config{})
	if err != nil {
		a.log.Info("integrations: inbound event refused", zap.String("scope", logging.ScopeAPI), zap.String("kind", kind))
		writeProblem(w, http.StatusUnauthorized, integrationEventUnauth)
		return
	}
	if ev.NoRoute {
		// Verified, and about no organization (GitHub's ping): acknowledged.
		w.WriteHeader(http.StatusOK)
		return
	}
	orgs, ok := a.route(ctx, kind, ev.Type, ev.ExternalID)
	if !ok {
		// Same answer as a bad signature: an unbound installation is not
		// told apart from a forged delivery.
		a.log.Info("integrations: inbound event for no organization", zap.String("scope", logging.ScopeAPI), zap.String("kind", kind))
		writeProblem(w, http.StatusUnauthorized, integrationEventUnauth)
		return
	}
	if ev.ReplayKey == "" || len(ev.ReplayKey) > 256 {
		writeProblem(w, http.StatusBadRequest, "the delivery has no usable id")
		return
	}
	// Each organization is claimed, handled and completed on its own (claims
	// are keyed by organization). One that fails does not stop the others;
	// the answer is then a 500, and the provider's redelivery skips the
	// organizations already done.
	status, problem := http.StatusOK, ""
	for _, org := range orgs {
		if st, msg := a.deliver(ctx, recv, kind, org, ev); st != http.StatusOK && status == http.StatusOK {
			status, problem = st, msg
		}
	}
	if status != http.StatusOK {
		writeProblem(w, status, problem)
		return
	}
	w.WriteHeader(http.StatusOK)
}

// deliver claims the delivery for one organization, runs the handler and
// marks it done. It answers 200 for a delivery handled now or before, and the
// status and problem to answer otherwise.
func (a *IntegrationEventsAPI) deliver(ctx context.Context, recv integrations.EventReceiver, kind string, org pgtype.UUID, ev integrations.Event) (int, string) {
	orgID := uuidString(org)
	claim := sqlc.ClaimIntegrationEventParams{Kind: kind, OrganizationID: org, DeliveryKey: ev.ReplayKey}
	n, err := a.store.ClaimIntegrationEvent(ctx, claim)
	if err == nil && n == 0 {
		// Seen before. A claim whose handler never finished (a pod died
		// mid-handle) is taken over once it is stale; a finished or
		// in-flight one is a replay.
		n, err = a.store.ReclaimIntegrationEvent(ctx, sqlc.ReclaimIntegrationEventParams{
			Kind: kind, OrganizationID: org, DeliveryKey: ev.ReplayKey, StaleSeconds: IntegrationEventClaimStale.Seconds(),
		})
	}
	if err != nil {
		a.log.Warn("integrations: record delivery failed", zap.String("scope", logging.ScopeAPI), zap.String("kind", kind),
			zap.String("organization", orgID), zap.Error(err))
		return http.StatusInternalServerError, "the delivery could not be recorded"
	}
	if n == 0 {
		return http.StatusOK, ""
	}
	ev.Kind, ev.Org = kind, orgID
	var h integrations.Host
	if a.host != nil {
		h = a.host(orgID)
	}
	if err := recv.Handle(ctx, h, ev); err != nil {
		// Forget the delivery so the provider's redelivery is handled.
		if ferr := a.store.ForgetIntegrationEvent(context.WithoutCancel(ctx), sqlc.ForgetIntegrationEventParams(claim)); ferr != nil {
			a.log.Warn("integrations: forget delivery failed", zap.String("scope", logging.ScopeAPI), zap.String("kind", kind), zap.Error(ferr))
		}
		a.log.Warn("integrations: inbound event failed", zap.String("scope", logging.ScopeAPI), zap.String("kind", kind),
			zap.String("organization", orgID), zap.Error(err))
		return http.StatusInternalServerError, "the event could not be handled"
	}
	if err := a.store.CompleteIntegrationEvent(context.WithoutCancel(ctx), sqlc.CompleteIntegrationEventParams(claim)); err != nil {
		// Handled, but not marked: a redelivery after the stale window runs
		// Handle again, which is why Handle must be idempotent.
		a.log.Warn("integrations: mark delivery done failed", zap.String("scope", logging.ScopeAPI), zap.String("kind", kind), zap.Error(err))
	}
	return http.StatusOK, ""
}

// receiver is the EventReceiver registered for kind, or nil.
func (a *IntegrationEventsAPI) receiver(kind string) integrations.EventReceiver {
	i, err := a.reg.Get(kind)
	if err != nil {
		return nil
	}
	recv, _ := i.(integrations.EventReceiver)
	return recv
}

// githubInstallationEvent is GitHub's event type for an installation being
// deleted, suspended or unsuspended.
const githubInstallationEvent = "installation"

// route finds the organizations bound to the verified external id: at most
// one for Slack and Linear, every organization holding the installation for
// GitHub. A GitHub `installation` event reaches every holder, enabled or not,
// so a turned-off organization's binding is removed or flagged too; every
// other event reaches only the holders with GitHub enabled. ok is false when
// there is none.
func (a *IntegrationEventsAPI) route(ctx context.Context, kind, eventType, externalID string) ([]pgtype.UUID, bool) {
	if externalID == "" {
		return nil, false
	}
	var org pgtype.UUID
	switch kind {
	case integrations.KindGitHub:
		id, err := strconv.ParseInt(externalID, 10, 64)
		if err != nil || id < 1 {
			return nil, false
		}
		var orgs []pgtype.UUID
		if eventType == githubInstallationEvent {
			rows, err := a.store.ListGitHubInstallationHolders(ctx, id)
			if err != nil {
				a.logLookup(kind, err)
				return nil, false
			}
			for _, r := range rows {
				orgs = append(orgs, r.OrganizationID)
			}
		} else {
			rows, err := a.store.ListGitHubIntegrationsByInstallation(ctx, id)
			if err != nil {
				a.logLookup(kind, err)
				return nil, false
			}
			for _, r := range rows {
				orgs = append(orgs, r.OrganizationID)
			}
		}
		return orgs, len(orgs) > 0
	case integrations.KindSlack:
		row, err := a.store.GetSlackIntegrationByTeam(ctx, externalID)
		if err != nil {
			a.logLookup(kind, err)
			return nil, false
		}
		org = row.OrganizationID
	case integrations.KindLinear:
		row, err := a.store.GetLinearIntegrationByWorkspace(ctx, externalID)
		if err != nil {
			a.logLookup(kind, err)
			return nil, false
		}
		org = row.OrganizationID
	default:
		return nil, false
	}
	return []pgtype.UUID{org}, true
}

func (a *IntegrationEventsAPI) logLookup(kind string, err error) {
	if !errors.Is(err, pgx.ErrNoRows) {
		a.log.Warn("integrations: route lookup failed", zap.String("scope", logging.ScopeAPI), zap.String("kind", kind), zap.Error(err))
	}
}

// integrationEventKind is the {kind} of a request path.
func integrationEventKind(p string) string {
	i := strings.LastIndex(p, "/integrations/")
	if i < 0 {
		return ""
	}
	k, _, _ := strings.Cut(p[i+len("/integrations/"):], "/")
	return k
}

// Sweep deletes delivery ids older than IntegrationEventRetention now and
// hourly until ctx ends. Each pass is one DELETE by age, so any number of
// replicas may run it.
func (a *IntegrationEventsAPI) Sweep(ctx context.Context) {
	// replica-safe: each pass is one DELETE by age, so any number of replicas may run it
	t := time.NewTicker(integrationEventSweepEvery)
	defer t.Stop()
	for {
		a.sweepOnce(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (a *IntegrationEventsAPI) sweepOnce(ctx context.Context) {
	sctx, cancel := context.WithTimeout(ctx, labWriteTimeout)
	defer cancel()
	n, err := a.store.ExpireIntegrationEventsSeen(sctx, IntegrationEventRetention.Seconds())
	switch {
	case err != nil && ctx.Err() == nil:
		a.log.Warn("integrations: clear old delivery ids failed", zap.String("scope", logging.ScopeAPI), zap.Error(err))
	case n > 0:
		a.log.Info("integrations: old delivery ids cleared", zap.String("scope", logging.ScopeAPI), zap.Int64("cleared", n))
	}
}
