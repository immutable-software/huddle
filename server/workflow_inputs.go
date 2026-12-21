package server

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/danielgtaylor/huma/v2"
)

// The declared inputs of a workflow (IMM-3034, epic IMM-3032; owner decision
// 2026-12-04). A workflow declares named inputs and the person starting a run
// fills them in. A step's prompt uses {{name}} placeholders, substituted when
// the run executes the step (the engine, IMM-3035). A required input that is
// missing is refused when the run starts.
//
// They are stored as a jsonb array on the workflow, in the order declared.

const (
	maxWorkflowInputs           = 20
	maxWorkflowInputName        = 40
	maxWorkflowInputLabel       = 100
	maxWorkflowInputDescription = 500
	// maxWorkflowInputValue is the longest value a run takes for one input.
	maxWorkflowInputValue = 10000
	// IMM-3528: a choice input has 1 to 50 options of at most 100 characters.
	maxWorkflowInputOptions      = 50
	maxWorkflowInputOptionLength = 100
)

// The input types (IMM-3528). Text is the default and what every input was
// before types; the value of every type reaches a template as text.
const (
	inputTypeText   = "text"
	inputTypeChoice = "choice"
	inputTypeNumber = "number"
	inputTypeYesNo  = "yes_no"
)

// workflowInputName is the name rule: a placeholder {{name}} is always one
// token, so a name starts with a letter and holds lowercase letters, digits
// and underscores.
var workflowInputName = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// WorkflowDeclaredInput is one declared input.
type WorkflowDeclaredInput struct {
	Name        string   `json:"name" pattern:"^[a-z][a-z0-9_]*$" maxLength:"40" doc:"The placeholder name: a prompt writes {{name}}. A lowercase letter, then lowercase letters, digits and underscores, at most 40 characters. Unique in the workflow."`
	Label       string   `json:"label" doc:"What the person starting a run sees: 1 to 100 characters once trimmed."`
	Required    bool     `json:"required" doc:"A run cannot start without a value for a required input."`
	Description string   `json:"description" doc:"Help for the person filling it in, at most 500 characters; empty when none."`
	Type        string   `json:"type,omitempty" required:"false" enum:"text,choice,number,yes_no" doc:"What the value is (IMM-3528): text (the default), choice (one of options), number (min, max, integer) or yes_no (the value is true or false). A run still hands every value to a template as text."`
	Options     []string `json:"options,omitempty" doc:"The choices of a choice input, 1 to 50 distinct strings of at most 100 characters."`
	Min         *float64 `json:"min,omitempty" doc:"A number input's smallest value."`
	Max         *float64 `json:"max,omitempty" doc:"A number input's largest value."`
	Integer     bool     `json:"integer,omitempty" doc:"A number input takes whole numbers only."`
	Default     string   `json:"default,omitempty" doc:"The value used when a run gives none or a blank one, valid for the type (a choice's option, a number in range, true or false); empty when there is none. It fills a required input too."`
}

// WorkflowDeclaredInputIn is one entry of the inputs a caller sends.
type WorkflowDeclaredInputIn struct {
	Name        string   `json:"name" doc:"The placeholder name: a lowercase letter, then lowercase letters, digits and underscores, at most 40 characters. Unique in the workflow."`
	Label       string   `json:"label" doc:"What the person starting a run sees: 1 to 100 characters once trimmed."`
	Required    bool     `json:"required,omitempty" required:"false" doc:"Omitted is false."`
	Description string   `json:"description,omitempty" required:"false" doc:"At most 500 characters. Omitted is empty."`
	Type        string   `json:"type,omitempty" required:"false" enum:"text,choice,number,yes_no" doc:"Omitted is text (IMM-3528)."`
	Options     []string `json:"options,omitempty" required:"false" doc:"Choice only: 1 to 50 distinct strings of at most 100 characters. 422 on another type."`
	Min         *float64 `json:"min,omitempty" required:"false" doc:"Number only: the smallest value."`
	Max         *float64 `json:"max,omitempty" required:"false" doc:"Number only: the largest value, not below min."`
	Integer     bool     `json:"integer,omitempty" required:"false" doc:"Number only: whole numbers."`
	Default     string   `json:"default,omitempty" required:"false" doc:"Omitted or empty is no default. Otherwise valid for the type; it fills the input when a run gives none, required or not."`
}

// cleanWorkflowInputs validates the list a caller sends: at most 20, unique
// names of the form above, a label of 1 to 100 characters, a description of at
// most 500, and no NUL character anywhere (Postgres jsonb cannot hold one).
func cleanWorkflowInputs(in []WorkflowDeclaredInputIn) ([]WorkflowDeclaredInput, error) {
	if len(in) > maxWorkflowInputs {
		return nil, huma.Error422UnprocessableEntity(fmt.Sprintf("a workflow takes at most %d inputs", maxWorkflowInputs))
	}
	out := make([]WorkflowDeclaredInput, 0, len(in))
	seen := map[string]bool{}
	for i, x := range in {
		where := fmt.Sprintf("inputs[%d]: ", i)
		name, label := x.Name, strings.TrimSpace(x.Label)
		switch {
		case hasNULChar(x.Name) || hasNULChar(x.Label) || hasNULChar(x.Description):
			return nil, huma.Error422UnprocessableEntity(where + "must not contain a NUL character")
		case len(name) > maxWorkflowInputName || !workflowInputName.MatchString(name):
			return nil, huma.Error422UnprocessableEntity(where + "name must be a lowercase letter then lowercase letters, digits or underscores, at most 40 characters")
		case name == "run":
			return nil, huma.Error422UnprocessableEntity(where + "name " + quote(name) + " is reserved: {{run.id}} and {{run.url}} read the run")
		case seen[name]:
			return nil, huma.Error422UnprocessableEntity(where + "name " + quote(name) + " is declared twice")
		case utf8.RuneCountInString(label) < 1 || utf8.RuneCountInString(label) > maxWorkflowInputLabel:
			return nil, huma.Error422UnprocessableEntity(where + "label must be 1 to 100 characters")
		case utf8.RuneCountInString(x.Description) > maxWorkflowInputDescription:
			return nil, huma.Error422UnprocessableEntity(where + "description must be at most 500 characters")
		}
		d := WorkflowDeclaredInput{Name: name, Label: label, Required: x.Required, Description: x.Description,
			Type: x.Type, Options: x.Options, Min: x.Min, Max: x.Max, Integer: x.Integer, Default: x.Default}
		if err := cleanInputType(&d); err != nil {
			return nil, huma.Error422UnprocessableEntity(where + err.Error())
		}
		seen[name] = true
		out = append(out, d)
	}
	return out, nil
}

// inputsJSON is the stored form of the inputs.
func inputsJSON(in []WorkflowDeclaredInput) []byte {
	if in == nil {
		in = []WorkflowDeclaredInput{}
	}
	b, _ := json.Marshal(in) // a slice of plain structs cannot fail
	return b
}

// inputsOf reads the stored form; a damaged value is no inputs.
func inputsOf(raw []byte) []WorkflowDeclaredInput {
	out := []WorkflowDeclaredInput{}
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &out)
	}
	if out == nil {
		out = []WorkflowDeclaredInput{}
	}
	for i := range out {
		if out[i].Type == "" {
			out[i].Type = inputTypeText // stored before types (IMM-3528)
		}
	}
	return out
}

// snapshotInputsOf is the inputs as a run's snapshot keeps them: text, the
// default type, is left out (IMM-3528), so a workflow with only text inputs
// snapshots exactly as it did before types. A snapshot reader treats an
// empty type as text.
func snapshotInputsOf(raw []byte) []WorkflowDeclaredInput {
	out := inputsOf(raw)
	for i := range out {
		if out[i].Type == inputTypeText {
			out[i].Type = ""
		}
	}
	return out
}

// cleanInputType checks and normalises the type fields of one input
// (IMM-3528): an empty type is text, the options belong to a choice and the
// bounds to a number, and a default must be a valid value of the type.
func cleanInputType(d *WorkflowDeclaredInput) error {
	if d.Type == "" {
		d.Type = inputTypeText
	}
	if hasNULChar(d.Default) {
		return fmt.Errorf("must not contain a NUL character")
	}
	for _, o := range d.Options {
		if hasNULChar(o) {
			return fmt.Errorf("must not contain a NUL character")
		}
	}
	if d.Type != inputTypeChoice && len(d.Options) > 0 {
		return fmt.Errorf("options belong to a choice input")
	}
	if d.Type != inputTypeNumber && (d.Min != nil || d.Max != nil || d.Integer) {
		return fmt.Errorf("min, max and integer belong to a number input")
	}
	switch d.Type {
	case inputTypeText, inputTypeYesNo:
	case inputTypeChoice:
		if len(d.Options) < 1 || len(d.Options) > maxWorkflowInputOptions {
			return fmt.Errorf("a choice input takes 1 to %d options", maxWorkflowInputOptions)
		}
		seen := map[string]bool{}
		opts := make([]string, 0, len(d.Options))
		for _, o := range d.Options {
			o = strings.TrimSpace(o)
			switch {
			case o == "" || utf8.RuneCountInString(o) > maxWorkflowInputOptionLength:
				return fmt.Errorf("each option must be 1 to %d characters", maxWorkflowInputOptionLength)
			case seen[o]:
				return fmt.Errorf("option %s is listed twice", quote(o))
			}
			seen[o] = true
			opts = append(opts, o)
		}
		d.Options = opts
	case inputTypeNumber:
		for _, f := range []*float64{d.Min, d.Max} {
			if f != nil && (math.IsNaN(*f) || math.IsInf(*f, 0)) {
				return fmt.Errorf("min and max must be finite numbers")
			}
		}
		if d.Min != nil && d.Max != nil && *d.Min > *d.Max {
			return fmt.Errorf("min is above max")
		}
	default:
		return fmt.Errorf("type must be text, choice, number or yes_no")
	}
	d.Default = strings.TrimSpace(d.Default)
	if d.Default != "" {
		v, err := checkInputValue(*d, d.Default)
		if err != nil {
			return fmt.Errorf("default: %s", err.Error())
		}
		d.Default = v
	}
	return nil
}

// checkInputValue checks one non-blank value against the input's type and
// returns it in its stored form: a number trimmed as written, yes/no as true
// or false (true, false, yes, no, on, off, 1, 0 in any case), a choice as an
// option exactly.
func checkInputValue(d WorkflowDeclaredInput, v string) (string, error) {
	switch d.Type {
	case inputTypeChoice:
		for _, o := range d.Options {
			if v == o {
				return v, nil
			}
		}
		v = strings.TrimSpace(v)
		for _, o := range d.Options {
			if v == o {
				return v, nil
			}
		}
		return "", fmt.Errorf("%s is not one of the options (%s)", quote(v), strings.Join(d.Options, ", "))
	case inputTypeNumber:
		v = strings.TrimSpace(v)
		f, err := strconv.ParseFloat(v, 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return "", fmt.Errorf("%s is not a number", quote(v))
		}
		if d.Integer && f != math.Trunc(f) {
			return "", fmt.Errorf("%s is not a whole number", quote(v))
		}
		if d.Min != nil && f < *d.Min {
			return "", fmt.Errorf("%s is below the minimum %s", quote(v), strconv.FormatFloat(*d.Min, 'f', -1, 64))
		}
		if d.Max != nil && f > *d.Max {
			return "", fmt.Errorf("%s is above the maximum %s", quote(v), strconv.FormatFloat(*d.Max, 'f', -1, 64))
		}
		return v, nil
	case inputTypeYesNo:
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "true", "yes", "on", "1":
			return "true", nil
		case "false", "no", "off", "0":
			return "false", nil
		}
		return "", fmt.Errorf("%s is not yes or no (true or false)", quote(strings.TrimSpace(v)))
	}
	return v, nil
}
