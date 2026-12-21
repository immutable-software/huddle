package db

import (
	"context"
	"testing"
)

// Migration 000153 (IMM-3527): a prompt step's profile may be a template, and
// steps gain provider_name and model, which only a prompt step may set. Down
// clears a templated profile (it has no meaning before) and restores the name
// rule. Runs only where HUDDLE_TEST_DATABASE_URL is set (CI).
func TestWorkflowStepAgentMigration(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	pool, n := migrateBefore(t, "000153")
	if n < 140 {
		t.Fatalf("%d migrations before 000153, want at least 140; the control is broken", n)
	}
	const org, wf = "53000000-0000-4000-8000-000000000001", "53000000-0000-4000-8000-000000000002"
	if _, err := pool.Exec(ctx, `INSERT INTO organizations (id, slug, name, created_by) VALUES ($1, 'agent-mig', 'Agent', 'u1')`, org); err != nil {
		t.Fatalf("seed organization: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO workflows (id, organization_id, name, created_by, updated_by) VALUES ($1, $2, 'W', 'u1', 'u1')`, wf, org); err != nil {
		t.Fatalf("seed workflow: %v", err)
	}
	pos := 0
	// extra names provider_name and model, set to 'p' and 'm'; "" leaves them out
	// (before the migration they do not exist).
	insert := func(id, kind, profile string, extra string) error {
		pos++
		values := ""
		if extra != "" {
			values = ", 'p', 'm'"
		}
		_, err := pool.Exec(ctx, `INSERT INTO workflow_steps (id, workflow_id, kind, name, profile_name, position, created_by, updated_by`+extra+`)
			VALUES ($1, $2, $3, $6, $4, $5, 'u1', 'u1'`+values+`)`, id, wf, kind, profile, pos, "step "+id)
		return err
	}
	if err := insert("53000000-0000-4000-8000-0000000000a0", "prompt", "{{reviewer_profile}}", ""); err == nil {
		t.Fatal("before 000153 a templated profile was stored; the control is broken")
	}
	up := migrationSection(t, "000153_workflow_step_agent_templates.sql", true)
	if _, err := pool.Exec(ctx, up); err != nil {
		t.Fatalf("up: %v", err)
	}
	for _, c := range []struct {
		id, kind, profile, extra string
		ok                       bool
	}{
		{"53000000-0000-4000-8000-0000000000a1", "prompt", "coder", "", true},
		{"53000000-0000-4000-8000-0000000000a2", "prompt", "{{reviewer_profile}}", ", provider_name, model", true},
		{"53000000-0000-4000-8000-0000000000a3", "prompt", "Not A Name", "", false},
		{"53000000-0000-4000-8000-0000000000a4", "join", "", ", provider_name, model", false},
		{"53000000-0000-4000-8000-0000000000a5", "join", "", "", true},
	} {
		err := insert(c.id, c.kind, c.profile, c.extra)
		if (err == nil) != c.ok {
			t.Errorf("%s %s profile %q extra %q: err %v, want ok %v", c.id, c.kind, c.profile, c.extra, err, c.ok)
		}
	}
	var provider, model string
	if err := pool.QueryRow(ctx, `SELECT provider_name, model FROM workflow_steps WHERE id = '53000000-0000-4000-8000-0000000000a1'`).Scan(&provider, &model); err != nil || provider != "" || model != "" {
		t.Errorf("defaults = %q, %q (%v), want empty", provider, model, err)
	}
	if _, err := pool.Exec(ctx, migrationSection(t, "000153_workflow_step_agent_templates.sql", false)); err != nil {
		t.Fatalf("down: %v", err)
	}
	var profile string
	if err := pool.QueryRow(ctx, `SELECT profile_name FROM workflow_steps WHERE id = '53000000-0000-4000-8000-0000000000a2'`).Scan(&profile); err != nil || profile != "" {
		t.Errorf("after down the templated profile = %q (%v), want cleared", profile, err)
	}
	if _, err := pool.Exec(ctx, up); err != nil {
		t.Fatalf("up again: %v", err)
	}
}
