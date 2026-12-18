package main

import (
	"net/http"

	"github.com/andrewmyhre/huddle/server"
)

// The workflow routes (IMM-2028, epic IMM-1997): an organization's workflows
// under /orgs/{orgID}/workflows. Workflows is an organization-scoped
// permission here because docs/roles.md scopes the Workflow Manager role to
// an organization (IMM-2254). The Workflow Manager and the Organization Owner
// hold every verb; the Organization Manager and Admin hold Read only. No token
// holds any of it.
var (
	workflowsRead   = server.InOrganization(server.Permission{Resource: server.Workflows, Verb: server.Read})
	workflowsCreate = server.InOrganization(server.Permission{Resource: server.Workflows, Verb: server.Create})
	workflowsPatch  = server.InOrganization(server.Permission{Resource: server.Workflows, Verb: server.Patch})
	workflowsDelete = server.InOrganization(server.Permission{Resource: server.Workflows, Verb: server.Delete})
)

const (
	workflowReadNeeds  = " in the organization (a Workflow Manager, Organization Owner, Organization Manager or Organization Admin); every project, organization and install token is refused (a personal token with manage_workflows is not, and is decided as its user)."
	workflowWriteNeeds = " in the organization (a Workflow Manager or Organization Owner); every project, organization and install token is refused (a personal token with manage_workflows is not, and is decided as its user)."
	// workflowDefReadNeeds and workflowDefWriteNeeds are the workflow
	// routes' own (IMM-3495): an organization token may reach them, the step,
	// link and group routes (workflowReadNeeds, workflowWriteNeeds) still not.
	workflowDefReadNeeds  = " in the organization (a Workflow Manager, Organization Owner, Organization Manager or Organization Admin). An organization token of that organization reaches it with a Custom set holding that permission (IMM-3495); a project or install token is refused (a personal token with manage_workflows reaches it too, and is decided as its user)."
	workflowDefWriteNeeds = " in the organization (a Workflow Manager or Organization Owner). An organization token of that organization reaches it with a Custom set holding that permission (IMM-3495), recorded as token:org:<organization id>:<name>; a project or install token is refused (a personal token with manage_workflows reaches it too, and is decided as its user)."
)

// registerWorkflows registers the workflow routes.
func registerWorkflows(router *server.Router, a *server.WorkflowAPI) error {
	tags := []string{"workflows"}
	for _, err := range []error{
		server.Register(router, server.Operation{
			OperationID: "list-workflows", Method: http.MethodGet, Path: server.OrganizationWorkflowsPath,
			Summary:     "List an organization's workflows",
			Description: "The organization's workflows, by name. Needs Workflows: Read" + workflowDefReadNeeds,
			Tags:        tags, Permission: workflowsRead,
		}, a.List),
		server.Register(router, server.Operation{
			OperationID: "create-workflow", Method: http.MethodPost, Path: server.OrganizationWorkflowsPath,
			Summary:     "Create a workflow",
			Description: "Creates an empty workflow: a name and an optional description. Steps and links are added by their own routes. 422 for a blank or over-long name or description, 409 for a name the organization already has (ignoring case). Needs Workflows: Create" + workflowDefWriteNeeds,
			Tags:        tags, Permission: workflowsCreate, DefaultStatus: http.StatusCreated,
		}, a.Create),
		server.Register(router, server.Operation{
			OperationID: "get-workflow", Method: http.MethodGet, Path: server.OrganizationWorkflowPath,
			Summary:     "Read one workflow",
			Description: "The workflow. 404 for one that another organization has. Needs Workflows: Read" + workflowDefReadNeeds,
			Tags:        tags, Permission: workflowsRead,
		}, a.Get),
		server.Register(router, server.Operation{
			OperationID: "patch-workflow", Method: http.MethodPatch, Path: server.OrganizationWorkflowPath,
			Summary:     "Rename a workflow or change its description",
			Description: "Changes the name, the description or both; a field left out is kept. 422 and 409 as for create. Needs Workflows: Patch" + workflowDefWriteNeeds,
			Tags:        tags, Permission: workflowsPatch,
		}, a.Patch),
		server.Register(router, server.Operation{
			OperationID: "delete-workflow", Method: http.MethodDelete, Path: server.OrganizationWorkflowPath,
			Summary:     "Delete a workflow",
			Description: "Removes the workflow. 404 as for read. Needs Workflows: Delete" + workflowDefWriteNeeds,
			Tags:        tags, Permission: workflowsDelete,
		}, a.Delete),
		server.Register(router, server.Operation{
			OperationID: "export-workflow", Method: http.MethodGet, Path: server.WorkflowExportPath,
			Summary:     "Export a workflow as YAML",
			Description: "The workflow as a version 1 YAML file (application/yaml, Content-Disposition attachment, filename <slug>.yaml): inputs, steps with their kinds and fields, answers, links and canvas places, by step key and never by id. Run history, ids and who changed it are not in the file. 404 as for read. Needs Workflows: Read" + workflowDefReadNeeds,
			Tags:        tags, Permission: workflowsRead,
		}, a.Export),
		server.Register(router, server.Operation{
			OperationID: "import-workflow", Method: http.MethodPost, Path: server.OrganizationWorkflowImportPath,
			Summary:     "Import a workflow from YAML",
			Description: "Creates a NEW workflow from a version 1 YAML file (the request body, at most 1 MiB), with its steps, answers, links, inputs and canvas places, in one transaction. A called workflow (sub_workflow, for_each) is found by name in this organization; the file's own name means the new workflow itself. 400 with every problem and its YAML path when the file is not valid, and nothing is written. A name the organization already has gets a suffix: \"Name (2)\", \"Name (3)\". The file carries every step's prompt, so an organization token that may import writes the prompts of the workflow it creates. Needs Workflows: Create" + workflowDefWriteNeeds,
			Tags:        tags, Permission: workflowsCreate, DefaultStatus: http.StatusCreated,
		}, a.Import),
	} {
		if err != nil {
			return err
		}
	}
	return nil
}
