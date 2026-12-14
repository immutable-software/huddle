package main

import (
	"go.uber.org/zap"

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
func newVolumePods(cfg settings.Config, folders server.ProjectFolders, log *zap.Logger) (*volumepods.Manager, server.ProjectFolders) {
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
	m, err := volumepods.New(client, volumepods.Config{Namespace: cfg.AgentsNamespace, Image: cfg.FilesVolumePodImage, Token: cfg.FilesToken, MaxPods: cfg.FilesVolumePodMax})
	if err != nil {
		log.Warn("per-volume broker pods are off", zap.Error(err))
		return nil, folders
	}
	log.Info("per-volume broker pods are on", zap.String("namespace", cfg.AgentsNamespace))
	return m, volumepods.NewDispatcher(shared, m)
}
