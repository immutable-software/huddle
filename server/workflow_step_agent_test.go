package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/andrewmyhre/huddle/db/sqlc"
)

// IMM-3527: a prompt step's profile, provider and model may be templates over
// the run's inputs and earlier outputs.

func TestCleanStepAgent(t *testing.T) {
	t.Parallel()
	ok := []stepAgent{
		{},
		{Profile: " coder "},
		{Profile: "{{reviewer_profile}}"},
		{Model: "claude-sonnet-5-5"},
		{Model: "qwen3:8b"},
		{Model: "{{implementer_model}}"},
		{Provider: "Local GPU", Model: "qwen3:8b"},
		{Provider: "{{steps.plan.output.provider}}", Model: "{{steps.plan.output.model}}"},
		{Profile: "x-{{item}}"},
	}
	for _, a := range ok {
		if _, err := cleanStepAgent(a); err != nil {
			t.Errorf("%+v refused: %v", a, err)
		}
	}
	if got, _ := cleanStepAgent(stepAgent{Profile: " coder ", Model: " m "}); got.Profile != "coder" || got.Model != "m" {
		t.Errorf("not trimmed: %+v", got)
	}
	bad := map[string]struct {
		a    stepAgent
		want string
	}{
		"profile not a name":      {stepAgent{Profile: "Coder"}, "profile must be a profile name"},
		"profile template broken": {stepAgent{Profile: "{{reviewer_profile"}, "profile is not a well-formed template"},
		"model template bad ref":  {stepAgent{Model: "{{Not Valid}}"}, "model is not a well-formed template"},
		"template too long":       {stepAgent{Model: "{{a}}" + strings.Repeat("x", maxStepAgentTemplate)}, "more than 500"},
		"model too long":          {stepAgent{Model: strings.Repeat("m", maxStepModelName+1)}, "model must be a model name"},
		"provider too long":       {stepAgent{Provider: strings.Repeat("p", maxStepProviderName+1), Model: "m"}, "provider must be"},
		"provider control":        {stepAgent{Provider: "a\nb", Model: "m"}, "provider must be"},
		"provider without model":  {stepAgent{Provider: "local"}, "model is required when provider is given"},
		"model tag":               {stepAgent{Model: "tag:coder"}, "model tags are not available yet (IMM-3520)"},
	}
	for name, c := range bad {
		_, err := cleanStepAgent(c.a)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err %v, want %q", name, err, c.want)
		}
		var se interface{ GetStatus() int }
		if !errors.As(err, &se) || se.GetStatus() != http.StatusUnprocessableEntity {
			t.Errorf("%s: %v is not a 422", name, err)
		}
	}
}

func TestRenderStepAgent(t *testing.T) {
	t.Parallel()
	plan := json.RawMessage(`{"answer":"Go","output":{"model":"gpt-x","provider":"openai"}}`)
	sc := templateScope{
		Inputs: map[string]string{"implementer_model": " claude-opus-5-5 ", "reviewer_profile": "reviewer", "blank": "", "bad_profile": "Not A Name", "tagged": "tag:coder"},
		Steps: func(slug string) (json.RawMessage, bool) {
			return plan, slug == "plan"
		},
	}
	inputs := map[string]bool{"implementer_model": true, "reviewer_profile": true, "blank": true, "bad_profile": true, "tagged": true}

	got, err := renderStepAgent(stepAgent{Profile: "{{reviewer_profile}}", Model: "{{implementer_model}}"}, sc, inputs)
	if err != nil {
		t.Fatal(err)
	}
	if got.Profile.Value != "reviewer" || got.Model.Value != "claude-opus-5-5" || got.Model.Input != "implementer_model" || got.Model.From != "{{implementer_model}}" {
		t.Errorf("rendered %+v", got)
	}
	// A literal stays as it is and has no source.
	if got, err := renderStepAgent(stepAgent{Profile: "coder", Model: "m"}, sc, inputs); err != nil || got.Profile.Value != "coder" || got.Profile.From != "" || got.Model.Value != "m" {
		t.Errorf("literal: %+v %v", got, err)
	}
	// An earlier step's output.
	if got, err := renderStepAgent(stepAgent{Provider: "{{steps.plan.output.provider}}", Model: "{{steps.plan.output.model}}"}, sc, inputs); err != nil ||
		got.Provider.Value != "openai" || got.Model.Value != "gpt-x" || got.Model.Input != "" {
		t.Errorf("step output: %+v %v", got, err)
	}
	// An optional input left blank is not set: the profile's, else the default.
	if got, err := renderStepAgent(stepAgent{Model: "{{blank}}"}, sc, inputs); err != nil || got.Model.Value != "" {
		t.Errorf("blank: %+v %v", got, err)
	}
	for name, c := range map[string]struct {
		a    stepAgent
		want string
	}{
		"bad profile from input": {stepAgent{Profile: "{{bad_profile}}"}, `profile "Not A Name" (from run input "bad_profile") is not usable: profile must be a profile name`},
		"tag from input":         {stepAgent{Model: "{{tagged}}"}, `model "tag:coder" (from run input "tagged") is not usable: model "tag:coder" names a model tag`},
		"provider, blank model":  {stepAgent{Provider: "openai", Model: "{{blank}}"}, `provider "openai" needs a model, and the step has an empty model "" (from run input "blank")`},
		"composite template":     {stepAgent{Profile: "{{reviewer_profile}} X"}, `profile "reviewer X" (rendered from {{reviewer_profile}} X) is not usable`},
	} {
		_, err := renderStepAgent(c.a, sc, inputs)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err %v, want %q", name, err, c.want)
		}
	}
}

func TestStepAgentErrorNamesTheSource(t *testing.T) {
	t.Parallel()
	l := StepLaunch{Model: "gpt-x", Agent: stepAgentLaunch{Model: stepAgentValue{Value: "gpt-x", From: "{{implementer_model}}", Input: "implementer_model"}}}
	err := stepAgentError(l, "", errors.New("the project may not use model gpt-x on this provider"))
	want := `the step's model "gpt-x" (from run input "implementer_model") is not usable in this project: the project may not use model gpt-x on this provider`
	if err.Error() != want {
		t.Errorf("got  %q\nwant %q", err, want)
	}
	l = StepLaunch{Profile: "ghost", Agent: stepAgentLaunch{Profile: stepAgentValue{Value: "ghost", From: "{{p}}", Input: "p"}}}
	err = stepAgentError(l, "profile", errors.New(`dispatch refused: unknown profile "ghost"; the available profiles are coder`))
	if want := `the step's profile "ghost" (from run input "p") is not usable in this project: unknown profile "ghost"; the available profiles are coder`; err.Error() != want {
		t.Errorf("got  %q\nwant %q", err, want)
	}
	// A literal provider and model are named, without a source.
	l = StepLaunch{Provider: "nope", Model: "m"}
	if got := stepAgentError(l, "", errors.New("no such provider")).Error(); got != `the step's provider "nope" and model "m" are not usable in this project: no such provider` {
		t.Errorf("literal: %q", got)
	}
	// Nothing named: the error as it is.
	if got := stepAgentError(StepLaunch{}, "", errors.New("x")).Error(); got != "x" {
		t.Errorf("none: %q", got)
	}
}

// agentRun stores a one-step run whose step has the agent a, with inputs.
func agentRun(f *noticeFix, a stepAgent, declared []WorkflowDeclaredInput, inputs map[string]string) pgtype.UUID {
	snap := (&engineFix{}).snapshot(flowSpec{names: []string{"A"}, inputs: declared})
	snap.Steps[0].Profile, snap.Steps[0].Provider, snap.Steps[0].Model = a.Profile, a.Provider, a.Model
	id, _ := newUUID()
	raw, _ := json.Marshal(snap)
	in, _ := json.Marshal(inputs)
	f.store.runs[id] = &sqlc.WorkflowRun{ID: id, Status: RunPending, Snapshot: raw, Inputs: in, StartedBy: testSub}
	return id
}

var agentInputs = []WorkflowDeclaredInput{{Name: "implementer_model", Label: "Model"}, {Name: "implementer_profile", Label: "Profile"}}

func TestWorkflowEngineStepAgentFromInput(t *testing.T) {
	t.Parallel()
	f := newNoticeFix(t, answers(nil))
	id := agentRun(f, stepAgent{Profile: "{{implementer_profile}}", Model: "{{implementer_model}}"}, agentInputs,
		map[string]string{"implementer_model": "claude-sonnet-5-5", "implementer_profile": "coder"})
	f.run(id)
	if r := f.store.runs[id]; r.Status != RunFinished {
		t.Fatalf("run is %s: %s", r.Status, r.Error)
	}
	f.sess.mu.Lock()
	defer f.sess.mu.Unlock()
	if len(f.sess.launches) != 1 {
		t.Fatalf("%d launches", len(f.sess.launches))
	}
	l := f.sess.launches[0]
	if l.Model != "claude-sonnet-5-5" || l.Profile != "coder" || l.Provider != "" || l.Agent.Model.Input != "implementer_model" {
		t.Errorf("launch agent = profile %q provider %q model %q (%+v)", l.Profile, l.Provider, l.Model, l.Agent)
	}
}

func TestWorkflowEngineStepAgentLiteralUnchanged(t *testing.T) {
	t.Parallel()
	f := newNoticeFix(t, answers(nil))
	id := agentRun(f, stepAgent{Profile: "coder"}, nil, nil)
	f.run(id)
	f.sess.mu.Lock()
	defer f.sess.mu.Unlock()
	if l := f.sess.launches[0]; l.Profile != "coder" || l.Model != "" || l.Provider != "" || l.Agent.Profile.From != "" {
		t.Errorf("launch = %+v", l)
	}
}

func TestWorkflowEngineStepAgentBadValueFails(t *testing.T) {
	t.Parallel()
	f := newNoticeFix(t, answers(nil))
	id := agentRun(f, stepAgent{Profile: "{{implementer_profile}}"}, agentInputs, map[string]string{"implementer_profile": "Big Coder"})
	f.run(id)
	r := f.store.runs[id]
	if r.Status != RunFailed {
		t.Fatalf("run is %s, want failed", r.Status)
	}
	want := `step "A" failed: profile "Big Coder" (from run input "implementer_profile") is not usable: profile must be a profile name`
	if !strings.Contains(r.Error, want) {
		t.Errorf("error %q\nwant it to contain %q", r.Error, want)
	}
	f.sess.mu.Lock()
	defer f.sess.mu.Unlock()
	if len(f.sess.launches) != 0 {
		t.Errorf("a session was started for an unusable agent: %d launches", len(f.sess.launches))
	}
	steps := f.store.steps[id]
	if len(steps) != 1 || steps[0].Status != RunFailed || !strings.Contains(steps[0].Error, "Big Coder") {
		t.Errorf("execution = %+v", steps)
	}
}

// refuseModel is a session layer that refuses one model as the project would.
type refuseModel struct {
	*noticeSessions
	model string
}

func (r refuseModel) StartStep(ctx context.Context, l StepLaunch) error {
	if l.Model == r.model {
		return stepAgentError(l, "", errors.New("the project may not use model "+l.Model+" on this provider"))
	}
	return r.noticeSessions.StartStep(ctx, l)
}

func TestWorkflowEngineStepAgentRefusedByProjectFails(t *testing.T) {
	t.Parallel()
	f := newNoticeFix(t, answers(nil))
	f.eng.steps = refuseModel{noticeSessions: f.sess, model: "gpt-x"}
	id := agentRun(f, stepAgent{Model: "{{implementer_model}}"}, agentInputs, map[string]string{"implementer_model": "gpt-x"})
	f.run(id)
	r := f.store.runs[id]
	want := `could not start its session: the step's model "gpt-x" (from run input "implementer_model") is not usable in this project: the project may not use model gpt-x on this provider`
	if r.Status != RunFailed || !strings.Contains(r.Error, want) {
		t.Errorf("run %s: %q\nwant it to contain %q", r.Status, r.Error, want)
	}
}

func TestRunSnapshotStepAgentJSON(t *testing.T) {
	t.Parallel()
	b, _ := json.Marshal(RunSnapshotStep{ID: "x", Name: "A", Profile: "coder"})
	if strings.Contains(string(b), `"provider"`) || strings.Contains(string(b), `"model"`) {
		t.Errorf("an unset provider and model must be absent, so an older run reads the same: %s", b)
	}
	b, _ = json.Marshal(RunSnapshotStep{ID: "x", Name: "A", Profile: "{{p}}", Provider: "local", Model: "{{implementer_model}}"})
	var back RunSnapshotStep
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	if back.Profile != "{{p}}" || back.Provider != "local" || back.Model != "{{implementer_model}}" {
		t.Errorf("round trip = %+v from %s", back, b)
	}
}

func TestWorkflowGraphAgentTemplates(t *testing.T) {
	t.Parallel()
	inputs := []WorkflowDeclaredInput{{Name: "implementer_model", Label: "M"}}
	plan := graphStep{ID: "p", Name: "Plan", OutputFields: []OutputField{{Name: "model", Label: "Model", Type: fieldText}}}
	kinds := func(a map[string]string) []string {
		s := graphStep{ID: "s", Name: "Build", Agent: a}
		var out []string
		for _, w := range validateGraph([]graphStep{plan, s}, []graphLink{{From: "p", To: "s"}}, inputs) {
			if w.StepID == "s" {
				out = append(out, w.Kind+": "+w.Message)
			}
		}
		return out
	}
	if got := kinds(map[string]string{"model": "{{implementer_model}}", "profile": "{{steps.plan.output.model}}"}); len(got) != 0 {
		t.Errorf("a declared input and a declared field warned: %v", got)
	}
	for tmpl, want := range map[string]string{
		"{{implementer_modle}}":      warnUnknownVariable,
		"{{steps.nope.output.x}}":    warnUnknownStepRef,
		"{{steps.plan.output.size}}": warnUnknownField,
		"{{item.model}}":             warnItemOutsideBody,
	} {
		got := kinds(map[string]string{"model": tmpl})
		if len(got) != 1 || !strings.HasPrefix(got[0], want+":") {
			t.Errorf("%s: %v, want one %s", tmpl, got, want)
		}
	}
	if got := agentTemplates(stepAgent{Profile: "coder", Provider: "{{p}}", Model: ""}); len(got) != 1 || got["provider"] != "{{p}}" {
		t.Errorf("agentTemplates = %v, want only the template", got)
	}
}

func TestWorkflowStepAgentRoutes(t *testing.T) {
	rig := newStepRig(t)
	s := rig.add(rig.flowA, map[string]any{"name": "Build", "profile": "{{implementer_profile}}", "model": " {{implementer_model}} "})
	if s.Profile != "{{implementer_profile}}" || s.Model != "{{implementer_model}}" || s.Provider != "" {
		t.Fatalf("created = %+v", s)
	}
	rec := rig.send(http.MethodPatch, rig.path(rig.orgA, rig.flowA, s.ID), map[string]any{"provider": "local", "model": "qwen3:8b"})
	rig.want(rec, http.StatusOK)
	if got := decodeStep(t, rec.Body.String()); got.Provider != "local" || got.Model != "qwen3:8b" || got.Profile != "{{implementer_profile}}" {
		t.Errorf("patch = %+v, want provider and model set and the profile kept", got)
	}
	// Clearing the model while a provider is kept is refused: a provider needs a model.
	rig.want(rig.send(http.MethodPatch, rig.path(rig.orgA, rig.flowA, s.ID), map[string]any{"model": nil}), http.StatusUnprocessableEntity)
	rec = rig.send(http.MethodPatch, rig.path(rig.orgA, rig.flowA, s.ID), map[string]any{"provider": nil, "model": "", "profile": "coder"})
	rig.want(rec, http.StatusOK)
	if got := decodeStep(t, rec.Body.String()); got.Provider != "" || got.Model != "" || got.Profile != "coder" {
		t.Errorf("clear = %+v", got)
	}
	for name, body := range map[string]map[string]any{
		"broken template":        {"name": "x1", "model": "{{implementer_model"},
		"provider without model": {"name": "x2", "provider": "local"},
		"model tag":              {"name": "x3", "model": "tag:coder"},
		"profile not a name":     {"name": "x4", "profile": "Big Coder"},
		"join with a model":      {"name": "x5", "kind": "join", "model": "m"},
		"join with a provider":   {"name": "x6", "kind": "join", "provider": "p", "model": "m"},
	} {
		if rec := rig.send(http.MethodPost, rig.path(rig.orgA, rig.flowA, ""), body); rec.Code != http.StatusUnprocessableEntity {
			t.Errorf("create %s: %d %s, want 422", name, rec.Code, rec.Body)
		}
	}
}

func TestWorkflowYAMLStepAgentRoundTrip(t *testing.T) {
	t.Parallel()
	w := sqlc.Workflow{ID: yid(1), Name: "Roles", Inputs: inputsJSON([]WorkflowDeclaredInput{{Name: "implementer_model", Label: "Model"}})}
	steps := []stepRow{
		{WorkflowStep: sqlc.WorkflowStep{ID: yid(10), Name: "Build", Prompt: "p", Kind: kindPrompt, ProfileName: "{{implementer_profile}}", ProviderName: "Local GPU", Model: "{{implementer_model}}"}},
		{WorkflowStep: sqlc.WorkflowStep{ID: yid(11), Name: "Review", Prompt: "p", Kind: kindPrompt, ProfileName: "reviewer"}},
	}
	first, err := ExportWorkflowYAML(w, steps, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"profile: '{{implementer_profile}}'", "provider: Local GPU", "model: '{{implementer_model}}'", "profile: reviewer"} {
		if !strings.Contains(string(first), want) {
			t.Errorf("export lacks %q:\n%s", want, first)
		}
	}
	if strings.Count(string(first), "model:") != 1 || strings.Count(string(first), "provider:") != 1 {
		t.Errorf("a step without provider or model must leave them out:\n%s", first)
	}
	doc, probs := ImportWorkflowYAML(first)
	if len(probs) > 0 {
		t.Fatalf("import refused its own export: %v\n%s", probs, first)
	}
	if s := doc.Steps[0]; s.Profile != "{{implementer_profile}}" || s.Provider != "Local GPU" || s.Model != "{{implementer_model}}" {
		t.Errorf("imported %+v", s)
	}
	second, err := marshalDoc(*doc)
	if err != nil {
		t.Fatal(err)
	}
	if string(first) != string(second) {
		t.Fatalf("export, import, marshal changed the file:\n--- first\n%s--- second\n%s", first, second)
	}
	for yaml, path := range map[string]string{
		"    provider: local\n":              "steps[0].model",
		"    model: '{{implementer_model'\n": "steps[0].model",
		"    model: tag:coder\n":             "steps[0].model",
		"    profile: Big Coder\n":           "steps[0].profile",
		"    kind: join\n    model: m\n":     "steps[0].model",
	} {
		_, probs := ImportWorkflowYAML([]byte("version: 1\nname: F\nsteps:\n  - key: a\n    name: A\n" + yaml))
		found := false
		for _, p := range probs {
			found = found || p.Path == path
		}
		if !found {
			t.Errorf("%q: problems %v, want one at %s", yaml, probs, path)
		}
	}
}

// startStepRig is the no-Postgres session rig with a project default of
// Claude / claude-test; the provider allows claude-test and claude-other.
func startStepRig(t *testing.T) (*convAPIRig, *SessionStepRunner, pgtype.UUID) {
	t.Helper()
	rig := newConvAPIRig(t, nil)
	rig.api.WithActivityAccess(ActivityAccess{Authorizer: rig.authz})
	rig.authz.set(grantsIn(rig.project, convCreate, convRead, msgCreate, msgRead, promptAnswer, rulesRead, rulesCreate))
	project := mustUUID(t, rig.project)
	rig.db.mu.Lock()
	pr := rig.db.projects[project]
	pr.DefaultProviderID, pr.DefaultModel = mustUUID(t, rig.provider), pgtype.Text{String: "claude-test", Valid: true}
	rig.db.projects[project] = pr
	rig.db.mu.Unlock()
	return rig, &SessionStepRunner{api: rig.api, q: sqlc.New(noSessionDB{})}, project
}

// TestStartStepRunsOnTheStepsModel: a step's model (rendered from a run input)
// runs on the project default's provider; a provider and model by name run on
// those; a model the provider does not allow is refused naming the value and
// the input. Kills: StartStep ignoring the launch's Model (the session runs
// on claude-test), or a refusal that does not say where the model came from.
func TestStartStepRunsOnTheStepsModel(t *testing.T) {
	t.Parallel()
	rig, runner, project := startStepRig(t)
	model := func(l StepLaunch) (string, error) {
		id, err := newUUID()
		if err != nil {
			t.Fatal(err)
		}
		l.SessionID, l.Project, l.StartedBy, l.Title, l.Prompt = id, project, testSub, "step", "do it"
		if err := runner.StartStep(context.Background(), l); err != nil {
			return "", err
		}
		rig.db.mu.Lock()
		defer rig.db.mu.Unlock()
		return rig.db.convs[id].Model, nil
	}
	if got, err := model(StepLaunch{}); err != nil || got != "claude-test" {
		t.Fatalf("no agent: %q %v, want the project default", got, err)
	}
	fromInput := stepAgentLaunch{Model: stepAgentValue{Value: "claude-other", From: "{{implementer_model}}", Input: "implementer_model"}}
	if got, err := model(StepLaunch{Model: "claude-other", Agent: fromInput}); err != nil || got != "claude-other" {
		t.Errorf("model from input: %q %v, want claude-other", got, err)
	}
	if got, err := model(StepLaunch{Provider: "Claude", Model: "claude-other"}); err != nil || got != "claude-other" {
		t.Errorf("provider by name: %q %v, want claude-other", got, err)
	}
	bad := stepAgentLaunch{Model: stepAgentValue{Value: "gpt-x", From: "{{implementer_model}}", Input: "implementer_model"}}
	_, err := model(StepLaunch{Model: "gpt-x", Agent: bad})
	if err == nil || !strings.Contains(err.Error(), `the step's model "gpt-x" (from run input "implementer_model") is not usable in this project`) {
		t.Errorf("disallowed model: %v", err)
	}
	_, err = model(StepLaunch{Provider: "Nope", Model: "claude-test"})
	if err == nil || !strings.Contains(err.Error(), `the step's provider "Nope" and model "claude-test" are not usable in this project: no such provider`) {
		t.Errorf("unknown provider: %v", err)
	}
	_, err = model(StepLaunch{Provider: "Claude"})
	if err == nil || !strings.Contains(err.Error(), `provider "Claude" is not usable in this project: a provider needs a model`) {
		t.Errorf("provider without model: %v", err)
	}
	_, err = model(StepLaunch{Profile: "ghost", Agent: stepAgentLaunch{Profile: stepAgentValue{Value: "ghost", From: "{{p}}", Input: "p"}}})
	if err == nil || !strings.Contains(err.Error(), `the step's profile "ghost" (from run input "p") is not usable in this project: unknown profile "ghost"`) {
		t.Errorf("unknown profile: %v", err)
	}
}
