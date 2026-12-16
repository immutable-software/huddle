package main

import (
	"net/http"
	"testing"

	"github.com/andrewmyhre/huddle/server"
)

// TestNotificationsRoutesAreAuthenticated: the notifications routes
// (IMM-3438) are registered under /api/v1/me/notifications as Authenticated,
// which the guard refuses to every token. Their behaviour, the token refusal
// included, is tested in server/notifications_test.go with this permission.
func TestNotificationsRoutesAreAuthenticated(t *testing.T) {
	router, err := newRouter(deps{sessions: sessionsOf{}, authorizer: grantsOnly{}, notifications: server.NewNotificationsAPI(nil, nil, nil)})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]server.RouteInfo{}
	for _, r := range router.Routes() {
		got[r.OperationID] = r
	}
	for _, w := range []struct{ method, id, path string }{
		{http.MethodGet, "list-my-notifications", "/api/v1/me/notifications"},
		{http.MethodGet, "count-my-notifications", "/api/v1/me/notifications/count"},
		{http.MethodPost, "read-all-my-notifications", "/api/v1/me/notifications/read-all"},
		{http.MethodPost, "read-my-notification", "/api/v1/me/notifications/{id}/read"},
		{http.MethodPost, "dismiss-my-notification", "/api/v1/me/notifications/{id}/dismiss"},
	} {
		r, ok := got[w.id]
		if !ok {
			t.Errorf("route %s is not registered", w.id)
			continue
		}
		if r.Method != w.method || r.Path != w.path || r.Permission != server.Authenticated {
			t.Errorf("route %s = %+v, want %s %s Authenticated", w.id, r, w.method, w.path)
		}
	}
}
