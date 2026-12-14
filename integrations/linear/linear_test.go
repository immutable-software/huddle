package linear

import (
	"context"
	"strings"
	"testing"

	"github.com/andrewmyhre/huddle/integrations"
)

func TestRegistersAndSchemasCompile(t *testing.T) {
	reg := integrations.NewRegistry()
	if err := reg.Register(New()); err != nil {
		t.Fatal(err)
	}
	if !reg.HasLevel(integrations.KindLinear, integrations.LevelGlobal) || !reg.HasLevel(integrations.KindLinear, integrations.LevelOrg) {
		t.Fatal("linear must list the global and org levels")
	}
}

func TestSchemaFlags(t *testing.T) {
	g, err := integrations.CompileSchema(New().Schema(integrations.LevelGlobal))
	if err != nil {
		t.Fatal(err)
	}
	if err := g.Validate(map[string]any{"client_id": "abc", "client_secret": "s3cretvalue", "webhook_secret": "0123456789abcdef"}); err != nil {
		t.Fatalf("a full global config is refused: %v", err)
	}
	if err := g.Validate(map[string]any{"client_id": "abc"}); err == nil {
		t.Fatal("a global config without the client secret must be refused")
	}
	o, err := integrations.CompileSchema(New().Schema(integrations.LevelOrg))
	if err != nil {
		t.Fatal(err)
	}
	if err := o.Validate(map[string]any{"stage_overrides": map[string]any{"QA": "in_review"}}); err != nil {
		t.Fatalf("a valid org config is refused: %v", err)
	}
	if err := o.Validate(map[string]any{"stage_overrides": map[string]any{"QA": "nope"}}); err == nil {
		t.Fatal("an unknown stage must be refused by the schema")
	}
}

func TestValidateOrg(t *testing.T) {
	ov := func(m map[string]any) integrations.Config {
		return integrations.Config{Public: map[string]any{"stage_overrides": m}}
	}
	many := map[string]any{}
	for i := 0; i < 51; i++ {
		many[strings.Repeat("a", i+1)] = "todo"
	}
	cases := []struct {
		name string
		cfg  integrations.Config
		bad  string
	}{
		{"none", integrations.Config{Public: map[string]any{}}, ""},
		{"ok", ov(map[string]any{"QA": "in_review", "Waiting": "blocked"}), ""},
		{"empty name", ov(map[string]any{"": "todo"}), "empty"},
		{"blank name", ov(map[string]any{"  ": "todo"}), "empty"},
		{"untrimmed", ov(map[string]any{" QA": "todo"}), "space"},
		{"bad stage", ov(map[string]any{"QA": "review"}), "not a stage"},
		{"non string stage", ov(map[string]any{"QA": 3}), "not a stage"},
		{"dup case-insensitive", ov(map[string]any{"QA": "todo", "qa": "done"}), "same name"},
		{"too many", ov(many), "at most"},
		{"wrong type", integrations.Config{Public: map[string]any{"stage_overrides": []any{}}}, "object"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := New().Validate(context.Background(), integrations.LevelOrg, c.cfg)
			if c.bad == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), c.bad) {
				t.Fatalf("got %v, want an error containing %q", err, c.bad)
			}
		})
	}
}

func TestValidateGlobal(t *testing.T) {
	good := integrations.Config{Public: map[string]any{"client_id": "abc"}, Secrets: map[string]string{"client_secret": "s3cretvalue"}}
	if err := New().Validate(context.Background(), integrations.LevelGlobal, good); err != nil {
		t.Fatal(err)
	}
	for name, cfg := range map[string]integrations.Config{
		"no id":     {Public: map[string]any{}, Secrets: map[string]string{"client_secret": "s3cretvalue"}},
		"no secret": {Public: map[string]any{"client_id": "abc"}},
	} {
		if err := New().Validate(context.Background(), integrations.LevelGlobal, cfg); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
}
