package server

import (
	"reflect"
	"strings"
	"testing"

	"github.com/andrewmyhre/huddle/db/sqlc"
)

// Typed run inputs (IMM-3528). No database.

func f64(v float64) *float64 { return &v }

func TestCleanWorkflowInputsTypes(t *testing.T) {
	t.Parallel()
	ok, err := cleanWorkflowInputs([]WorkflowDeclaredInputIn{
		{Name: "plain", Label: "Plain"},
		{Name: "severity", Label: "Severity", Type: "choice", Options: []string{" blocker ", "major", "minor", "nit"}, Default: "major"},
		{Name: "passes", Label: "Passes", Type: "number", Min: f64(1), Max: f64(5), Integer: true, Default: " 3 "},
		{Name: "dry", Label: "Dry run", Type: "yes_no", Default: "No"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if ok[0].Type != "text" || ok[1].Options[0] != "blocker" || ok[2].Default != "3" || ok[3].Default != "false" {
		t.Fatalf("normalised: %+v", ok)
	}
	bad := map[string]WorkflowDeclaredInputIn{
		"unknown type":          {Name: "a", Label: "A", Type: "date"},
		"choice without opts":   {Name: "a", Label: "A", Type: "choice"},
		"options on text":       {Name: "a", Label: "A", Options: []string{"x"}},
		"dup option":            {Name: "a", Label: "A", Type: "choice", Options: []string{"x", " x"}},
		"blank option":          {Name: "a", Label: "A", Type: "choice", Options: []string{"x", " "}},
		"51 options":            {Name: "a", Label: "A", Type: "choice", Options: make([]string, 51)},
		"long option":           {Name: "a", Label: "A", Type: "choice", Options: []string{strings.Repeat("x", 101)}},
		"default not an option": {Name: "a", Label: "A", Type: "choice", Options: []string{"x"}, Default: "y"},
		"bounds on text":        {Name: "a", Label: "A", Min: f64(1)},
		"min above max":         {Name: "a", Label: "A", Type: "number", Min: f64(5), Max: f64(1)},
		"default not a number":  {Name: "a", Label: "A", Type: "number", Default: "x"},
		"default below min":     {Name: "a", Label: "A", Type: "number", Min: f64(2), Default: "1"},
		"default above max":     {Name: "a", Label: "A", Type: "number", Max: f64(2), Default: "3"},
		"default not whole":     {Name: "a", Label: "A", Type: "number", Integer: true, Default: "1.5"},
		"default not yes/no":    {Name: "a", Label: "A", Type: "yes_no", Default: "maybe"},
	}
	for name, in := range bad {
		if in.Type == "choice" && len(in.Options) == 51 {
			for i := range in.Options {
				in.Options[i] = string(rune('a'+i%26)) + string(rune('a'+i/26))
			}
		}
		if _, err := cleanWorkflowInputs([]WorkflowDeclaredInputIn{in}); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestCleanRunInputsTyped(t *testing.T) {
	t.Parallel()
	declared := []WorkflowDeclaredInput{
		{Name: "sev", Type: "choice", Options: []string{"blocker", "major"}, Default: "major", Required: true},
		{Name: "n", Type: "number", Min: f64(1), Max: f64(5), Integer: true},
		{Name: "dry", Type: "yes_no"},
		{Name: "note"}, // a legacy input: no type
		{Name: "must", Required: true},
	}
	got, err := cleanRunInputs(declared, map[string]string{"must": "x", "n": " 2 ", "dry": "Yes", "sev": " "})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"must": "x", "n": "2", "dry": "true", "sev": "major"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	// A blank optional typed value is no value.
	got, err = cleanRunInputs(declared, map[string]string{"must": "x", "n": "", "dry": " "})
	if err != nil || !reflect.DeepEqual(got, map[string]string{"must": "x", "sev": "major"}) {
		t.Fatalf("blank optional: %v, %v", got, err)
	}
	for name, in := range map[string]map[string]string{
		"not an option": {"must": "x", "sev": "minor"},
		"not a number":  {"must": "x", "n": "two"},
		"below min":     {"must": "x", "n": "0"},
		"above max":     {"must": "x", "n": "6"},
		"not whole":     {"must": "x", "n": "2.5"},
		"not yes/no":    {"must": "x", "dry": "maybe"},
	} {
		if _, err := cleanRunInputs(declared, in); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := cleanRunInputs(declared, map[string]string{}); err == nil || !strings.Contains(err.Error(), "must") {
		t.Errorf("required without default still missing: %v", err)
	}
	// A legacy input stored without a type stays free text.
	if got, err := cleanRunInputs(inputsOf([]byte(`[{"name":"a","label":"A"}]`)), map[string]string{"a": "anything"}); err != nil || got["a"] != "anything" {
		t.Errorf("legacy: %v, %v", got, err)
	}
	if in := inputsOf([]byte(`[{"name":"a","label":"A"}]`)); in[0].Type != "text" {
		t.Errorf("legacy type = %q", in[0].Type)
	}
}

func TestWorkflowYAMLTypedInputsRoundTrip(t *testing.T) {
	t.Parallel()
	w, steps, links, callee := yamlFixture()
	clean, err := cleanWorkflowInputs([]WorkflowDeclaredInputIn{
		{Name: "issue", Label: "Issue", Required: true},
		{Name: "sev", Label: "Severity", Type: "choice", Options: []string{"blocker", "nit"}, Default: "nit"},
		{Name: "n", Label: "Passes", Type: "number", Min: f64(1), Max: f64(9), Integer: true, Default: "2"},
		{Name: "dry", Label: "Dry", Type: "yes_no", Default: "true"},
	})
	if err != nil {
		t.Fatal(err)
	}
	w = sqlc.Workflow{ID: w.ID, Name: w.Name, Inputs: inputsJSON(clean)}
	first, err := ExportWorkflowYAML(w, steps, links, callee, nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(first), "type: text") {
		t.Errorf("text is the default and is left out:\n%s", first)
	}
	doc, probs := ImportWorkflowYAML(first)
	if len(probs) > 0 {
		t.Fatalf("import refused its export: %v\n%s", probs, first)
	}
	second, err := marshalDoc(*doc)
	if err != nil || string(first) != string(second) {
		t.Fatalf("round trip changed the file (%v):\n%s---\n%s", err, first, second)
	}
	var got []WorkflowDeclaredInputIn
	for _, in := range doc.Inputs {
		got = append(got, docInputIn(in))
	}
	again, err := cleanWorkflowInputs(got)
	if err != nil || !reflect.DeepEqual(again, clean) {
		t.Fatalf("inputs changed: %+v vs %+v (%v)", again, clean, err)
	}
	// A bad default in a file is a problem with a path.
	bad := strings.Replace(string(first), "default: nit", "default: gone", 1)
	if _, probs := ImportWorkflowYAML([]byte(bad)); len(probs) == 0 || !strings.Contains(probs[0].Path, "inputs[1]") {
		t.Errorf("bad default: %v", probs)
	}
}
