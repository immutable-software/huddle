package main

import (
	"testing"

	"go.uber.org/zap"

	"github.com/andrewmyhre/huddle/harness/runtime/local"
	"github.com/andrewmyhre/huddle/settings"
)

// The shell pod manager is built only behind the chart's flag (HUDDLE_SHELL_MAX)
// on the kubernetes driver with an image by digest; every other case is off
// and never fatal (IMM-3405).
func TestNewShellPodsIsOffUnlessConfigured(t *testing.T) {
	log := zap.NewNop()
	cfg := settings.Config{AgentsNamespace: "agents"}
	rt := local.New(log)

	t.Setenv(shellMaxEnv, "")
	if newShellPods(cfg, rt, nil, nil, log) != nil {
		t.Error("on without the flag")
	}
	t.Setenv(shellMaxEnv, "4")
	t.Setenv(shellImageEnv, "reg/huddle-go-shell@sha256:"+"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef")
	if newShellPods(cfg, rt, nil, nil, log) != nil {
		t.Error("on with the local driver")
	}
	t.Setenv(shellMaxEnv, "many")
	if newShellPods(cfg, rt, nil, nil, log) != nil {
		t.Error("on with a bad cap")
	}
	if shellImageRE.MatchString("reg/huddle-go-shell:latest") || shellImageRE.MatchString("reg/huddle-go-shell@sha256:set-by-pipeline") {
		t.Error("a tag or the placeholder passes as an image by digest")
	}
}
