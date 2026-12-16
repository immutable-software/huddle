package main

import (
	"net/http"

	"github.com/andrewmyhre/huddle/db"
	"github.com/andrewmyhre/huddle/harness/shellpod"
	"github.com/andrewmyhre/huddle/server"
)

// registerSessionShell registers the session shell route (IMM-3407). With no
// pod manager (the feature is off) the route is still registered and answers
// 404, so the API's shape does not depend on the flag.
func registerSessionShell(router *server.Router, api *server.SessionAPI, sessions server.SessionStore, mgr shellpod.Manager, publicURL string, listener *db.Listener) error {
	var origins []string
	if publicURL != "" {
		origins = []string{publicURL}
	}
	shell := server.NewSessionShell(api, mgr, server.SessionShellOptions{AllowedOrigins: origins})
	if listener != nil {
		// A socket for a shell another replica holds displaces it over the
		// process's shared LISTEN connection (IMM-3459).
		shell.WithListener(listener)
	}
	if err := server.NewShellReauth(router.Access, sessions, shell); err != nil {
		return err
	}
	return server.Register(router, server.Operation{
		OperationID: "open-session-shell",
		Method:      http.MethodGet,
		Path:        server.SessionShellPath,
		Summary:     "Open a terminal in a session's shell pod (WebSocket)",
		Description: "IMM-3407, docs/design/session-shell.md. A WebSocket upgrade that relays the browser to the session's shell pod (a separate pod with the agent's working directory, volumes, project secrets, Kubernetes identity and egress). Binary frames are terminal bytes in both directions; text frames are JSON control: from the browser resize {cols,rows}, pause, resume and ping, from the server status (starting, ready, closed with a reason) and pong. Needs SessionShell: Open in the project (a Shell User or a Project Manager and above), AgentConversations: Read, and to be the session's starter, a joined participant or a Project Manager; every token (project, organization, install and personal) is refused, and so is a request whose Origin is not this server's own (403, also without one). 404 where the feature is off or for a session of another project. 429 at 2 open shells per person or 4 in all; a second connection to the same shell displaces the first. The permission is checked again every 60 seconds and a failure ends the shell with reason revoked; a shell ends after 8 hours. Opens and closes are audited (project audit kind session_shell, action open or close); terminal input and output are never logged or stored.",
		Tags:        []string{"sessions"},
		Permission:  server.InProject(server.Permission{Resource: server.SessionShell, Verb: server.Open}),
	}, shell.Open)
}
