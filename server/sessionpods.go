package server

import (
	"context"
	"sync"
	"time"
)

// podCacheTTL is how long a pod listing answers harness_live before the driver is asked again: a list page and its
// push-driven refetch share one read, and a flip shows within a second (IMM-3640).
const podCacheTTL = time.Second

// podCache holds the last listing of every session's live harness pods, the replica-shared view: the driver lists the
// cluster's pods, so a harness another replica launched counts.
type podCache struct {
	mu   sync.Mutex
	at   time.Time
	live map[string][]string
}

// harnessPods maps each session with a live harness pod to its pod names, wherever the pod was launched from. It
// reads the driver at most once a podCacheTTL; nil when the launcher cannot list pods or the read failed (callers then
// know only their own runs).
func (c *sessionRunner) harnessPods(ctx context.Context) map[string][]string {
	c.pods.mu.Lock()
	defer c.pods.mu.Unlock()
	if !c.pods.at.IsZero() && time.Since(c.pods.at) < podCacheTTL {
		return c.pods.live
	}
	live, ok, err := c.liveHarnessSessions(ctx)
	if err != nil || !ok {
		live = nil
	}
	c.pods.live, c.pods.at = live, time.Now()
	return live
}

// forgetPods drops the cached listing so the next read asks the driver (after a release).
func (c *sessionRunner) forgetPods() {
	c.pods.mu.Lock()
	c.pods.at = time.Time{}
	c.pods.mu.Unlock()
}

// harnessLive reports whether session id holds a harness: a run in flight here, or a pod the driver lists (a run on
// another replica, a pod still shutting down).
func (c *sessionRunner) harnessLive(ctx context.Context, id string) bool {
	if c.activeSession(id) != nil {
		return true
	}
	return len(c.harnessPods(ctx)[id]) > 0
}
