package server

import (
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
)

// {{run.id}}, {{run.url}}, {{run.root_id}} and {{run.root_url}} (IMM-3529).

func TestRunTemplateParse(t *testing.T) {
	t.Parallel()
	refs, err := templateRefs("{{run.id}} {{ run.url }} {{run.root_id}} {{run.root_url}} {{run}}")
	if err != nil {
		t.Fatal(err)
	}
	want := []templateRef{{Kind: refRun, Name: "id"}, {Kind: refRun, Name: "url"}, {Kind: refRun, Name: "root_id"}, {Kind: refRun, Name: "root_url"}, {Kind: refInput, Name: "run"}}
	if len(refs) != len(want) {
		t.Fatalf("refs = %+v", refs)
	}
	for i := range want {
		if refs[i].Kind != want[i].Kind || refs[i].Name != want[i].Name {
			t.Errorf("ref %d = %+v, want %+v", i, refs[i], want[i])
		}
	}
	for _, bad := range []string{"{{run.}}", "{{run.nope}}", "{{run.id.x}}", "{{run.ID}}"} {
		if _, err := parseTemplate(bad); err == nil {
			t.Errorf("%q must not parse", bad)
		}
	}
}

func TestRunTemplateResolve(t *testing.T) {
	t.Parallel()
	uid := func(b byte) pgtype.UUID { return pgtype.UUID{Bytes: [16]byte{b}, Valid: true} }
	top, child, proj := uid(1), uid(2), uid(9)
	e := (&WorkflowEngine{}).WithPublicURL(" https://huddle.example/ ")
	walk := func(run, root pgtype.UUID) *runWalk {
		w := &runWalk{e: e}
		w.run.ID, w.run.ProjectID, w.run.RootRunID = run, proj, root
		return w
	}
	const tmpl = "{{run.id}}|{{run.url}}|{{run.root_id}}|{{run.root_url}}"
	topID, childID, projID := uuidString(top), uuidString(child), uuidString(proj)
	page := func(id string) string { return "https://huddle.example/?run=" + id + "&run_project=" + projID }

	got, err := renderTemplate(tmpl, templateScope{Run: walk(top, pgtype.UUID{}).templateRun()})
	if want := topID + "|" + page(topID) + "|" + topID + "|" + page(topID); err != nil || got != want {
		t.Errorf("top run = %q, %v, want %q", got, err, want)
	}
	// In a child run, run is the child; root is the top run.
	got, err = renderTemplate(tmpl, templateScope{Run: walk(child, top).templateRun()})
	if want := childID + "|" + page(childID) + "|" + topID + "|" + page(topID); err != nil || got != want {
		t.Errorf("child run = %q, %v, want %q", got, err, want)
	}
	// No public address: the path alone. No run in scope: empty.
	rel := (&runWalk{e: &WorkflowEngine{}, run: walk(top, pgtype.UUID{}).run}).templateRun()
	if !strings.HasPrefix(rel.URL, "/?run="+topID) {
		t.Errorf("url without a public address = %q", rel.URL)
	}
	if got, _ := renderTemplate("[{{run.id}}]", templateScope{}); got != "[]" {
		t.Errorf("no run in scope = %q", got)
	}
	// A prompt substitutes them too, and a value is not expanded again.
	sc := templateScope{Run: walk(child, top).templateRun()}
	if got := substitute("run {{run.id}} of {{ run.root_id }} {{run.bogus}}", nil, nil, sc); got != "run "+childID+" of "+topID+" {{run.bogus}}" {
		t.Errorf("prompt = %q", got)
	}
}

func TestRunTemplateGraphNoWarning(t *testing.T) {
	t.Parallel()
	callee := &graphCallee{Name: "Build", Inputs: []WorkflowDeclaredInput{{Name: "link", Required: true}}}
	s := gstep("a", "A", kindSubWorkflow)
	s.CallWorkflow, s.Callee, s.InputMap = "w2", callee, map[string]string{"link": "{{run.url}} {{run.root_id}}"}
	if got := kindsOf(validateGraph([]graphStep{s}, nil, nil)); got != "" {
		t.Errorf("warnings = %q, want none", got)
	}
}

func TestRunNameReservedForInputs(t *testing.T) {
	t.Parallel()
	_, err := cleanWorkflowInputs([]WorkflowDeclaredInputIn{{Name: "run", Label: "Run"}})
	if err == nil || !strings.Contains(err.Error(), "reserved") {
		t.Errorf("an input named run: %v", err)
	}
	if _, err := cleanWorkflowInputs([]WorkflowDeclaredInputIn{{Name: "runner", Label: "Runner"}}); err != nil {
		t.Errorf("runner is fine: %v", err)
	}
	if reservedVariableNames["run"] != true {
		t.Error("run must be a reserved variable name")
	}
}
