package main

import (
	"context"
	"errors"
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"

	"github.com/andrewmyhre/huddle/db"
	"github.com/andrewmyhre/huddle/harness/runtime"
	"github.com/andrewmyhre/huddle/harness/runtime/kube"
	"github.com/andrewmyhre/huddle/harness/shellpod"
	"github.com/andrewmyhre/huddle/server"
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

// shellPlanSource is what the planner reads a shell's plan from
// (server.SessionAPI.ShellPlanFor).
type shellPlanSource interface {
	ShellPlanFor(ctx context.Context, req shellpod.Request) (server.ShellPlan, error)
}

// shellPlannerFor adapts the server's shell launch plan to the pod manager's:
// the env (without the names a shell never gets) and the launch spec carry
// over; the scrub values stay with the server. It holds secrets: never log
// the plan.
func shellPlannerFor(src shellPlanSource) kube.ShellPlanner {
	return func(ctx context.Context, req shellpod.Request) (kube.ShellPlan, error) {
		if src == nil {
			return kube.ShellPlan{}, errShellNoPlanner
		}
		p, err := src.ShellPlanFor(ctx, req)
		if err != nil {
			return kube.ShellPlan{}, err
		}
		return kube.ShellPlan{Env: p.Env, Spec: p.Spec}, nil
	}
}

// errShellNoPlanner is the planner's answer when it has no plan source.
var errShellNoPlanner = errors.New("the session shell has no plan source")

// shellManager is the pod manager as the route takes it: a nil
// *kube.ShellManager is a nil interface (the route answers 404), not a typed
// nil that would pass the route's nil check and panic.
func shellManager(m *kube.ShellManager) shellpod.Manager {
	if m == nil {
		return nil
	}
	return m
}

// newShellPods builds the session shell pod manager when the deployment
// turned the feature on (HUDDLE_SHELL_MAX set), or nil: off, not on the
// kubernetes driver, or missing its image (all logged, never fatal).
// planner decides each shell's env and launch spec.
func newShellPods(cfg settings.Config, rt runtime.RuntimeDriver, planner kube.ShellPlanner, pool *pgxpool.Pool, log *zap.Logger) *kube.ShellManager {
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
		planner = shellPlannerFor(nil)
	}
	sc := kube.ShellConfig{Planner: planner, Image: image, APINamespace: own, Max: max}
	if pool != nil {
		// The caps are counted from the pod list under one lock every
		// replica shares, so they are exact across replicas (IMM-3459).
		sc.CreateLock = func(ctx context.Context, fn func(context.Context) error) error {
			return db.WithAdvisoryXactLock(ctx, pool, shellCreateLockKey, fn)
		}
	}
	m, err := kube.NewShellManager(kd, sc)
	if err != nil {
		log.Warn("session shells are off", zap.Error(err))
		return nil
	}
	log.Info("session shells are on", zap.String("namespace", cfg.AgentsNamespace), zap.Int("max", max))
	return m
}

// runShellSweep reaps idle and old session shells while this process is the
// leader (db.RunAsLeader, IMM-3458): the idle clock is the pod's last-attached
// annotation, so one reaper serves every replica. With no database it sweeps
// on its own. It returns when ctx ends.
func runShellSweep(ctx context.Context, m *kube.ShellManager, pool *pgxpool.Pool, log *zap.Logger) {
	warn := func(err error) { log.Warn("session shell sweep failed", zap.Error(err)) }
	if pool == nil {
		m.Run(ctx, warn)
		return
	}
	// replica-safe: leader-only, one process sweeps at a time.
	_ = db.RunAsLeader(ctx, pool, shellSweepLeaderKey, func(ctx context.Context) error {
		m.Run(ctx, warn)
		return nil
	})
}

// Advisory lock keys of the shell manager: the create lock the caps are
// counted under, and the leader lock of the reaper. Distinct constants, not
// hashes of other keys in the database.
const (
	shellCreateLockKey  int64 = 0x68756464_6c653301
	shellSweepLeaderKey int64 = 0x68756464_6c653302
)
