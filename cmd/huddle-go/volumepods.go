package main

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"

	"github.com/andrewmyhre/huddle/db"

	"github.com/andrewmyhre/huddle/files/brokerclient"
	"github.com/andrewmyhre/huddle/files/volumepods"
	"github.com/andrewmyhre/huddle/server"
	"github.com/andrewmyhre/huddle/settings"
)

// newVolumePods builds the per-volume broker pod manager (IMM-3320) and the
// files client that routes to it. It returns folders unchanged and a nil
// manager when HUDDLE_FILES_VOLUME_POD_IMAGE is unset, or when the broker, the
// agents namespace or the cluster is missing (logged, never fatal: nfs
// volumes keep working through the shared broker).
func newVolumePods(cfg settings.Config, pool *pgxpool.Pool, folders server.ProjectFolders, log *zap.Logger) (*volumepods.Manager, server.ProjectFolders) {
	if cfg.FilesVolumePodImage == "" {
		return nil, folders
	}
	shared, ok := folders.(*brokerclient.Client)
	if !ok || cfg.AgentsNamespace == "" {
		log.Warn("per-volume broker pods are off: they need the files broker (URL and token) and HUDDLE_AGENTS_NAMESPACE")
		return nil, folders
	}
	client, _, err := inCluster()
	if err != nil {
		log.Warn("per-volume broker pods are off: no cluster client", zap.Error(err))
		return nil, folders
	}
	m, err := volumepods.New(client, volumepods.Config{Namespace: cfg.AgentsNamespace, Image: cfg.FilesVolumePodImage, Token: cfg.FilesToken, MaxPods: cfg.FilesVolumePodMax,
		Lock: volumePodsLock(pool), Lead: volumePodsLead(pool)})
	if err != nil {
		log.Warn("per-volume broker pods are off", zap.Error(err))
		return nil, folders
	}
	log.Info("per-volume broker pods are on", zap.String("namespace", cfg.AgentsNamespace))
	return m, volumepods.NewDispatcher(shared, m)
}

// Advisory lock keys of the broker manager, distinct from every other key.
const (
	// volumePodsLockKey serialises the cap check and the create across
	// replicas, so the cap is exact.
	volumePodsLockKey int64 = 0x6875646c_76706c6b
	// volumePodsLeaderKey elects the one replica that reaps idle pods.
	volumePodsLeaderKey int64 = 0x6875646c_76706c64
)

// volumePodsLock runs fn in a transaction that holds volumePodsLockKey. A
// nil pool (a test) gives a nil lock: one process.
func volumePodsLock(pool *pgxpool.Pool) func(context.Context, func(context.Context) error) error {
	if pool == nil {
		return nil
	}
	return func(ctx context.Context, fn func(context.Context) error) error {
		tx, err := pool.Begin(ctx)
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, volumePodsLockKey); err != nil {
			return err
		}
		if err := fn(ctx); err != nil {
			return err
		}
		return tx.Commit(ctx)
	}
}

// volumePodsLead runs the reaper only while this replica holds the leader
// lock (db.RunAsLeader).
func volumePodsLead(pool *pgxpool.Pool) func(context.Context, func(context.Context) error) error {
	if pool == nil {
		return nil
	}
	return func(ctx context.Context, fn func(context.Context) error) error {
		return db.RunAsLeader(ctx, pool, volumePodsLeaderKey, fn)
	}
}
