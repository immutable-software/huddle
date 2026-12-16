package main

import (
	"context"
	"errors"
	"testing"

	"github.com/andrewmyhre/huddle/harness/runtime"
	"github.com/andrewmyhre/huddle/harness/runtime/kube"
	"github.com/andrewmyhre/huddle/harness/shellpod"
	"github.com/andrewmyhre/huddle/server"
)

type fakeShellSource struct {
	plan server.ShellPlan
	err  error
	got  shellpod.Request
}

func (f *fakeShellSource) ShellPlanFor(_ context.Context, req shellpod.Request) (server.ShellPlan, error) {
	f.got = req
	return f.plan, f.err
}

// The planner hands the manager the server's shell plan: the env the server
// built (which already lacks the harness's control credentials) and the launch
// spec, and never the scrub values.
func TestShellPlannerCarriesEnvAndSpec(t *testing.T) {
	env := map[string]string{"MY_SECRET": "s3", "HUDDLE_SESSION_ID": "sess"}
	src := &fakeShellSource{plan: server.ShellPlan{
		Env:    env,
		Values: [][]byte{[]byte("s3")},
		Spec:   runtime.Spec{LaunchKind: runtime.LaunchKindShell, ProjectID: "p", SessionID: "sess", Env: env},
	}}
	req := shellpod.Request{ProjectID: "p", SessionID: "sess", UserID: "u"}
	plan, err := shellPlannerFor(src)(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if src.got != req {
		t.Errorf("request = %+v", src.got)
	}
	if plan.Env["MY_SECRET"] != "s3" || plan.Env["HUDDLE_SESSION_ID"] != "sess" {
		t.Errorf("shell env missing: %v", plan.Env)
	}
	for _, name := range []string{"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN", "HUDDLE_HUB_TOKEN"} {
		if _, ok := plan.Env[name]; ok {
			t.Errorf("%s is in the shell env", name)
		}
	}
	if plan.Spec.LaunchKind != runtime.LaunchKindShell || plan.Spec.SessionID != "sess" {
		t.Errorf("spec = %+v", plan.Spec)
	}
}

func TestShellPlannerErrors(t *testing.T) {
	boom := errors.New("boom")
	if _, err := shellPlannerFor(&fakeShellSource{err: boom})(context.Background(), shellpod.Request{}); !errors.Is(err, boom) {
		t.Errorf("source error = %v", err)
	}
	if _, err := shellPlannerFor(nil)(context.Background(), shellpod.Request{}); !errors.Is(err, errShellNoPlanner) {
		t.Errorf("nil source error = %v", err)
	}
}

// A nil *kube.ShellManager must reach the route as a nil interface, so the
// route answers 404 instead of calling a nil manager.
func TestShellManagerTypedNil(t *testing.T) {
	var m *kube.ShellManager
	if got := shellManager(m); got != nil {
		t.Fatalf("shellManager(nil) = %#v, want a nil interface", got)
	}
	var d deps
	if shellManager(d.shellPods) != nil {
		t.Fatal("deps without shell pods gives a non-nil manager")
	}
}
