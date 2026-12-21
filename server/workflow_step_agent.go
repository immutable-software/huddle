package server

import (
	"fmt"
	"sort"
	"strings"
	"unicode"

	"github.com/danielgtaylor/huma/v2"

	"github.com/andrewmyhre/huddle/skills"
)

// A prompt step's agent (IMM-3527, epic IMM-3524): the profile, provider and
// model its session runs on. Each is a literal name, or a template over the
// run's inputs and earlier outputs (the same {{ ... }} forms an input mapping
// takes, workflow_templates.go), so a workflow can let the person who starts a
// run choose the agent for each role:
//
//	profile: '{{reviewer_profile}}'
//	model:   '{{implementer_model}}'
//
// At save (the step routes and import) a literal is checked by its own rule and
// a template only for being well formed; the graph check warns about what it
// reads (unknown_variable, unknown_step_ref, unknown_field and the rest), as it
// does for a mapping. When the step runs the template is rendered and the value
// is checked exactly as a literal is (renderStepAgent, then the session layer's
// profile resolution and the project's allowed providers and models), so an
// unusable value fails the step with a reason that names the value and the
// template it came from (stepAgentValue.describe).
//
// Model tags (IMM-3520) are the seam left open here: a model value of the form
// tag:<name> is parsed by parseStepModel, and resolveStepModel is the one place
// a tag will be resolved to a model from the providers the project may use.
// Until then a tag is refused at save (a literal) and at the run (rendered),
// saying model tags are not available yet.

const (
	// maxStepAgentTemplate is the most a templated profile, provider or model
	// may hold (the table's CHECK allows the same).
	maxStepAgentTemplate = 500
	// maxStepProviderName is a provider's name rule (ProviderInput.Name), or a
	// uuid id, which is shorter.
	maxStepProviderName = 100
	// maxStepModelName is a profile's model rule (profiles_model_check).
	maxStepModelName = 200
	// modelTagPrefix marks a model value that names a tag (IMM-3520), not a model.
	modelTagPrefix = "tag:"
)

// stepAgent is a prompt step's profile, provider and model as stored: each a
// name, a template, or empty for not set.
type stepAgent struct {
	Profile, Provider, Model string
}

// isAgentTemplate is whether a stored agent value is a template rather than a
// literal: it holds an expression.
func isAgentTemplate(s string) bool { return strings.Contains(s, "{{") }

// cleanStepAgent trims the step's agent and refuses what the step routes
// refuse: a literal that breaks its rule, a template that is not well formed or
// is too long, a model tag (until IMM-3520), and a provider with no model (a
// model on one provider says nothing about another, as on a session create).
func cleanStepAgent(a stepAgent) (stepAgent, error) {
	a = stepAgent{Profile: strings.TrimSpace(a.Profile), Provider: strings.TrimSpace(a.Provider), Model: strings.TrimSpace(a.Model)}
	for _, f := range []struct{ field, value string }{{"profile", a.Profile}, {"provider", a.Provider}, {"model", a.Model}} {
		if err := checkAgentValue(f.field, f.value); err != nil {
			return stepAgent{}, huma.Error422UnprocessableEntity(err.Error())
		}
	}
	if a.Provider != "" && a.Model == "" {
		return stepAgent{}, huma.Error422UnprocessableEntity("model is required when provider is given: a model on one provider says nothing about another")
	}
	return a, nil
}

// checkAgentValue checks one stored value: empty, a template, or a literal by
// the field's rule.
func checkAgentValue(field, v string) error {
	switch {
	case v == "":
		return nil
	case isAgentTemplate(v):
		if len([]rune(v)) > maxStepAgentTemplate {
			return fmt.Errorf("%s is a template of more than %d characters", field, maxStepAgentTemplate)
		}
		if _, err := parseTemplate(v); err != nil {
			return fmt.Errorf("%s is not a well-formed template: %v", field, err)
		}
		return nil
	}
	return checkAgentLiteral(field, v)
}

// checkAgentLiteral is the rule a literal value (or a rendered template) must
// meet. The wording of the profile's is the classic editor's and the new
// editor's (ui/src/lib/components/workflowEditor/settings.ts PROFILE_NAME_RULE).
func checkAgentLiteral(field, v string) error {
	switch field {
	case "profile":
		if skills.ValidateName(v) != nil {
			return fmt.Errorf("profile must be a profile name: 1 to 64 lowercase letters, digits and single hyphens, or empty for the project default")
		}
	case "provider":
		if len([]rune(v)) > maxStepProviderName || strings.ContainsFunc(v, unicode.IsControl) {
			return fmt.Errorf("provider must be a provider's name or id: at most %d characters, no control characters", maxStepProviderName)
		}
	case "model":
		if len([]rune(v)) > maxStepModelName || strings.ContainsFunc(v, unicode.IsControl) {
			return fmt.Errorf("model must be a model name: at most %d characters, no control characters", maxStepModelName)
		}
		if _, err := parseStepModel(v); err != nil {
			return err
		}
	}
	return nil
}

// stepModelRef is a model value parsed: a model by name, or (IMM-3520) a tag.
type stepModelRef struct {
	Name string
	Tag  string
}

// parseStepModel reads a literal or rendered model value. tag:<name> is a tag,
// which is refused until model tags exist (IMM-3520 makes it a stepModelRef
// with Tag set and resolveStepModel resolves it); anything else is a model name.
func parseStepModel(v string) (stepModelRef, error) {
	if tag, ok := strings.CutPrefix(v, modelTagPrefix); ok {
		return stepModelRef{Tag: tag}, fmt.Errorf("model %q names a model tag, and model tags are not available yet (IMM-3520): name a model", v)
	}
	return stepModelRef{Name: v}, nil
}

// resolveStepModel is the model a parsed reference runs on. Today it is the
// name itself; IMM-3520 resolves a tag here, from the providers the project may
// use, and may then also choose the provider.
func resolveStepModel(r stepModelRef) string { return r.Name }

// stepAgentValue is one of a step's agent values as the run resolved it.
type stepAgentValue struct {
	// Value is what the step runs with: the literal, or the rendered template,
	// trimmed. Empty is not set.
	Value string
	// From is the template it was rendered from; empty for a literal.
	From string
	// Input is the run input the template reads when it is exactly one input
	// reference, such as {{implementer_model}}, so a refusal can name it.
	Input string
}

// describe names the value for a refusal: `model "x"`, and where it came from
// when it was a template: `(from run input "implementer_model")` or
// `(rendered from {{steps.plan.output.model}})`.
func (v stepAgentValue) describe(field string) string {
	s := fmt.Sprintf("%s %q", field, v.Value)
	switch {
	case v.Input != "":
		s += fmt.Sprintf(" (from run input %q)", v.Input)
	case v.From != "":
		s += " (rendered from " + v.From + ")"
	}
	return s
}

// stepAgentLaunch is a step's agent rendered for one execution.
type stepAgentLaunch struct {
	Profile, Provider, Model stepAgentValue
}

// renderStepAgent renders a step's agent in the run's scope and checks each
// rendered value as a literal is checked at save. A template that renders
// empty (an optional input left blank) is not set, so the step falls back to
// the profile's choice or the project default, as a literal left empty does.
// inputs are the run's declared input names, to say which input a value came
// from. The error is the step's failure reason.
func renderStepAgent(a stepAgent, sc templateScope, inputs map[string]bool) (stepAgentLaunch, error) {
	var out stepAgentLaunch
	for _, f := range []struct {
		field string
		raw   string
		dst   *stepAgentValue
	}{{"profile", a.Profile, &out.Profile}, {"provider", a.Provider, &out.Provider}, {"model", a.Model, &out.Model}} {
		raw := strings.TrimSpace(f.raw)
		if !isAgentTemplate(raw) {
			*f.dst = stepAgentValue{Value: raw}
		} else {
			v, err := renderTemplate(raw, sc)
			if err != nil {
				return stepAgentLaunch{}, fmt.Errorf("its %s template %s is not well formed: %v", f.field, raw, err)
			}
			*f.dst = stepAgentValue{Value: strings.TrimSpace(v), From: raw, Input: singleInputRef(raw, inputs)}
		}
		if f.dst.Value == "" {
			continue
		}
		if err := checkAgentLiteral(f.field, f.dst.Value); err != nil {
			return stepAgentLaunch{}, fmt.Errorf("%s is not usable: %v", f.dst.describe(f.field), err)
		}
	}
	if out.Model.Value != "" {
		ref, err := parseStepModel(out.Model.Value)
		if err != nil {
			return stepAgentLaunch{}, fmt.Errorf("%s is not usable: %v", out.Model.describe("model"), err)
		}
		out.Model.Value = resolveStepModel(ref)
	}
	if out.Provider.Value != "" && out.Model.Value == "" {
		what := "no model"
		if out.Model.From != "" {
			what = "an empty " + out.Model.describe("model")
		}
		return stepAgentLaunch{}, fmt.Errorf("%s needs a model, and the step has %s: a model on one provider says nothing about another", out.Provider.describe("provider"), what)
	}
	return out, nil
}

// singleInputRef is the input name a template reads when it is exactly one
// {{name}} expression naming a declared input, else "".
func singleInputRef(tmpl string, inputs map[string]bool) string {
	parts, err := parseTemplate(strings.TrimSpace(tmpl))
	if err != nil || len(parts) != 1 || parts[0].Ref == nil || parts[0].Ref.Kind != refInput || !inputs[parts[0].Ref.Name] {
		return ""
	}
	return parts[0].Ref.Name
}

// agentTemplates are the step's templated agent values keyed by field, for the
// graph check (a literal reads nothing).
func agentTemplates(a stepAgent) map[string]string {
	m := map[string]string{}
	for k, v := range map[string]string{"profile": a.Profile, "provider": a.Provider, "model": a.Model} {
		if isAgentTemplate(v) {
			m[k] = v
		}
	}
	return m
}

// agentTemplateList is the step's templated agent values in field order.
func agentTemplateList(a stepAgent) []string {
	return sortedValues(agentTemplates(a))
}

// sortedValues are m's values ordered by key.
func sortedValues(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		out = append(out, m[k])
	}
	return out
}

// agentWarnings are the reference warnings of a prompt step's templated agent
// (IMM-3527), the checks an approval gate's message gets (gateWarnings): a field
// a step does not declare (unknown_field), a step that is not there, ambiguous
// or out of sight (unknown_step_ref, ambiguous_step_ref, body_step_ref,
// read_before_run), and item.<path> or item_index outside a body
// (item_outside_body). A bare name that is neither an input nor a variable is
// unknown_variable, and a variable not upstream variable_not_upstream, from the
// variable check (templateNames reads the agent too). Each is advice: the run
// renders what it can, and a value that is then unusable fails the step.
func agentWarnings(steps []graphStep, sc graphScopes) []GraphWarning {
	var out []GraphWarning
	for _, s := range steps {
		if len(s.Agent) == 0 {
			continue
		}
		names := make([]string, 0, len(s.Agent))
		for n := range s.Agent {
			names = append(names, n)
		}
		sort.Strings(names)
		var refs []templateRef
		for _, n := range names {
			if rs, err := templateRefs(s.Agent[n]); err == nil {
				refs = append(refs, rs...)
			}
		}
		out = append(out, fieldWarnings(graphStep{ID: s.ID, Name: s.Name, Kind: s.Kind, InputMap: s.Agent, Parent: s.Parent}, sc, names)...)
		seen := map[string]bool{}
		for _, r := range refs {
			if r.Kind != refStep || seen[r.Name] {
				continue
			}
			seen[r.Name] = true
			if w, ok := sc.refWarning(s, r.Name); ok {
				out = append(out, w)
			}
		}
		if s.Parent != "" {
			continue
		}
		for _, r := range refs {
			expr := ""
			switch {
			case r.Kind == refItemIndex:
				expr = "{{item_index}}"
			case r.Kind == refItem && len(r.Path) > 0:
				expr = "{{item." + strings.Join(r.Path, ".") + "}}"
			}
			if expr != "" {
				out = append(out, GraphWarning{Kind: warnItemOutsideBody, StepID: s.ID,
					Message: "step " + quote(s.Name) + " chooses its agent with " + quote(expr) + ", but it is not in a for-each body, so the value is empty"})
				break
			}
		}
	}
	return out
}
