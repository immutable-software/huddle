package main

import (
	"net/http"

	"github.com/andrewmyhre/huddle/server"
)

// The Admin's directory (IMM-2931): every organization, project and session
// and the people in each, read-only and metadata only, for the global Admin
// who holds no role in any of them. One permission, InstallDirectory: Read,
// held by the Admin and by no organization role, project role or token; the
// handlers refuse a token too. Every list is audited in the instance's audit
// (kind directory, action list).
var installDirectoryRead = server.Permission{Resource: server.InstallDirectory, Verb: server.Read}

const directoryNote = " Read-only and metadata only: never a transcript, message, event, file, prompt or secret (reading a session stays behind the project roles). Paged: pass nextCursor as cursor. Writes an audit event in the instance's audit (kind directory, action list). Global Admin only (InstallDirectory: Read); every token (project, organization and install) is refused."

// registerDirectory registers the directory routes.
func registerDirectory(router *server.Router, a *server.DirectoryAPI, pods *server.DirectoryPodsAPI) error {
	tags := []string{"admin", "directory"}
	for _, err := range []error{
		server.Register(router, server.Operation{
			OperationID: "list-directory-organizations", Method: http.MethodGet, Path: server.AdminDirectoryOrganizationsPath,
			Summary:     "List every organization with its project and member counts",
			Description: "Every organization on the instance by slug, with its id, name, creation time and how many projects and members it has." + directoryNote,
			Tags:        tags, Permission: installDirectoryRead,
		}, a.ListOrganizations),
		server.Register(router, server.Operation{
			OperationID: "list-directory-organization-members", Method: http.MethodGet, Path: server.AdminDirectoryOrgMembersPath,
			Summary:     "List the people who hold a role in an organization",
			Description: "One row per person and role bound in the organization itself, by person then role. A person whose role is only in one of its projects is listed under that project. 404 for an organization that does not exist." + directoryNote,
			Tags:        tags, Permission: installDirectoryRead,
		}, a.ListOrganizationMembers),
		server.Register(router, server.Operation{
			OperationID: "list-directory-projects", Method: http.MethodGet, Path: server.AdminDirectoryProjectsPath,
			Summary:     "List every project with its member and session counts",
			Description: "Every project of every organization, by organization name, organization id, project name and project id, with its organization and how many members and sessions it has. Filter with organizationId." + directoryNote,
			Tags:        tags, Permission: installDirectoryRead,
		}, a.ListProjects),
		server.Register(router, server.Operation{
			OperationID: "list-directory-project-members", Method: http.MethodGet, Path: server.AdminDirectoryProjectMembersPath,
			Summary:     "List the people who hold a role in a project",
			Description: "One row per person and role bound in the project, by person then role. 404 for a project that does not exist." + directoryNote,
			Tags:        tags, Permission: installDirectoryRead,
		}, a.ListProjectMembers),
		server.Register(router, server.Operation{
			OperationID: "list-directory-sessions", Method: http.MethodGet, Path: server.AdminDirectorySessionsPath,
			Summary:     "List every session with its project, organization, state and last activity",
			Description: "Every session of every project, newest activity first, with its title, state, project, organization, who started it and when it last changed. Filter with organizationId, projectId and state." + directoryNote,
			Tags:        tags, Permission: installDirectoryRead,
		}, a.ListSessions),
		server.Register(router, server.Operation{
			OperationID: "list-directory-session-participants", Method: http.MethodGet, Path: server.AdminDirectorySessionParticipantsPath,
			Summary:     "List the people in a session",
			Description: "The owner, the joined and the invited, by person, each with their role and state. A person who left or declined is not listed. 404 for a session that does not exist." + directoryNote,
			Tags:        tags, Permission: installDirectoryRead,
		}, a.ListSessionParticipants),
		server.Register(router, server.Operation{
			OperationID: "list-directory-pods", Method: http.MethodGet, Path: server.AdminDirectoryPodsPath,
			Summary:     "List every live agent pod with its session, owner, state, node and memory request",
			Description: "Every harness pod the install runs now, by pod name: its session and project, organization, owner, state (running, waiting for a person, idle since when, ending, or unknown), the node it is scheduled on and the memory its containers request, with the total. Not paged. listed is false on an install whose driver has no cluster to list. 503 when the cluster cannot be read; try again." + directoryNote,
			Tags:        tags, Permission: installDirectoryRead,
		}, pods.ListPods),
		server.Register(router, server.Operation{
			OperationID: "stream-directory-pods", Method: http.MethodGet, Path: server.AdminDirectoryPodsStreamPath,
			Summary:     "Stream agent pod changes as server-sent events",
			Description: "IMM-3737: tells the Admin's agent pods list when to read again. It sends `event: pods` at once and whenever the list may have changed: a run started or ended (a pod launched or gone), a session's state changed (running, waiting, idle, stopping, lost), a pod was released, a sub-agent started or ended. The data is `{\"reason\":\"structure\"}` and carries nothing else, so read GET /admin/directory/pods on each event, the first included. Signals are at least 2 seconds apart. Replica-safe over Postgres LISTEN/NOTIFY. A heartbeat comment every 15 seconds re-authorizes the credentials (`event: error` with {\"reason\":\"unauthorized\",\"retry\":false} ends the stream for good); the stream ends after five minutes so the browser reconnects with fresh credentials; 429 at 20 open streams per person. Global Admin only (InstallDirectory: Read); every token is refused. Metadata only: no content.",
			Tags:        tags, Permission: installDirectoryRead,
		}, pods.StreamPods),
	} {
		if err != nil {
			return err
		}
	}
	return nil
}
