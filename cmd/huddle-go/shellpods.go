package main

import (
	"context"
	"errors"
	"os"
	"regexp"
	"strconv"
	"strings"

	"go.uber.org/zap"

	"github.com/andrewmyhre/huddle/harness/runtime"
	"github.com/andrewmyhre/huddle/harness/runtime/kube"
	"github.com/andrewmyhre/huddle/harness/shellpod"
	"github.com/andrewmyhre/huddle/settings"
	"github.com/andrewmyhre/huddle/volumes"
)

// Environment of the session shell (IMM-3396, docs/design/session-shell.md):
// the charts set HUDDLE_SHELL_MAX only with sessionShell.enabled, and
// HUDDLE_SHELL_IMAGE with it (the shell server's image, by digest).
const (
	shellMaxEnv   = "HUDDLE_SHELL_MAX"
	shellImageEnv = "HUDDLE_SHELL_IMAGE"
)

var shellImageRE = regexp.MustCompile(`@sha256:[0-9a-f]{64}$`)

// errShellPlannerPending is what the shell manager's planner answers until the
// WebSocket route supplies the plan source (server.sessionRunner.shellPlan,
// IMM-3404).
var errShellPlannerPending = errors.New("the session shell route has not supplied its planner")

// shellPlannerPending is the planner a manager starts with.
//
// TODO(IMM-3396 plan row 6): the route (server/sessionshell.go) sets
// deps.shellPlanner to a function that reads the session row and calls
// sessionRunner.shellPlan, mapping server.ShellPlan to kube.ShellPlan.
func shellPlannerPending(context.Context, shellpod.Request) (kube.ShellPlan, error) {
	return kube.ShellPlan{}, errShellPlannerPending
}

// newShellPods builds the session shell pod manager when the deployment
// turned the feature on (HUDDLE_SHELL_MAX set), or nil: off, not on the
// kubernetes driver, or missing its image (all logged, never fatal).
// planner decides each shell's env and launch spec.
func newShellPods(cfg settings.Config, rt runtime.RuntimeDriver, planner kube.ShellPlanner, log *zap.Logger) *kube.ShellManager {
	raw := strings.TrimSpace(os.Getenv(shellMaxEnv))
	if raw == "" {
		return nil
	}
	max, err := strconv.Atoi(raw)
	if err != nil || max < 0 {
		log.Warn("session shells are off: "+shellMaxEnv+" is not a whole number", zap.String("value", raw))
		return nil
	}
	kd, ok := rt.(*kube.Driver)
	if !ok || cfg.AgentsNamespace == "" {
		log.Warn("session shells are off: they need HUDDLE_RUNTIME_DRIVER=kubernetes and HUDDLE_AGENTS_NAMESPACE")
		return nil
	}
	image := strings.TrimSpace(os.Getenv(shellImageEnv))
	if !shellImageRE.MatchString(image) {
		log.Warn("session shells are off: " + shellImageEnv + " is not an image by digest (repository@sha256:...)")
		return nil
	}
	own, err := volumes.OwnNamespace()
	if err != nil {
		log.Warn("session shells are off: no own namespace", zap.Error(err))
		return nil
	}
	if planner == nil {
		planner = shellPlannerPending
	}
	m, err := kube.NewShellManager(kd, kube.ShellConfig{Planner: planner, Image: image, APINamespace: own, Max: max})
	if err != nil {
		log.Warn("session shells are off", zap.Error(err))
		return nil
	}
	log.Info("session shells are on", zap.String("namespace", cfg.AgentsNamespace), zap.Int("max", max))
	return m
}

// adoptShells takes the shell pods an earlier API process left into the
// manager's bookkeeping.
func adoptShells(ctx context.Context, m *kube.ShellManager, log *zap.Logger) {
	if m == nil {
		return
	}
	if err := m.Adopt(ctx); err != nil {
		log.Warn("adopting session shells failed", zap.Error(err))
	}
}
