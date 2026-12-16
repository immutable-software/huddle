package server

import (
	"context"

	"github.com/andrewmyhre/huddle/harness/runtime"
	"github.com/andrewmyhre/huddle/harness/shellpod"
)

// ShellPlanFor is the plan of the session's shell pod (IMM-3407, IMM-3404),
// read afresh from the session row and everything a launch of it would read
// as it is now: the project's secrets, its egress, its volume mounts, a new
// GitHub token for its repositories, and its image's pod resources. The
// harness's own sources (instructions, MCP servers, skills, launch profile)
// are left out: a shell has none of them. It holds secrets: never log it.
func (a *SessionAPI) ShellPlanFor(ctx context.Context, req shellpod.Request) (ShellPlan, error) {
	row, err := a.session(ctx, req.ProjectID, req.SessionID)
	if err != nil {
		return ShellPlan{}, err
	}
	project, err := a.project(ctx, uuidString(row.ProjectID))
	if err != nil {
		return ShellPlan{}, err
	}
	p, err := a.resumePlan(ctx, project, row)
	if err != nil {
		return ShellPlan{}, err
	}
	if p, err = a.withProjectSecrets(ctx, project.ID, p); err != nil {
		return ShellPlan{}, err
	}
	if p, err = a.withProjectEgress(ctx, project.ID, p); err != nil {
		return ShellPlan{}, err
	}
	if p, err = a.withMounts(ctx, project, p); err != nil {
		return ShellPlan{}, err
	}
	p = a.withGitHubAccess(ctx, project, p)
	imageID := ""
	if row.ImageID.Valid {
		imageID = uuidString(row.ImageID)
	}
	if p, err = a.withImageResources(ctx, imageID, p); err != nil {
		return ShellPlan{}, err
	}
	stored, err := a.storedResources(ctx, row.ID)
	if err != nil {
		return ShellPlan{}, err
	}
	if p.resources, err = a.launchResources(ctx, row.ID, p.resources, stored, runtime.Resources{}); err != nil {
		return ShellPlan{}, err
	}
	return a.runner.shellPlan(row, p), nil
}
