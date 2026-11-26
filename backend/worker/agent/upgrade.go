package agent

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/idekube-project/idekube-platform/backend/worker"
)

// How often the leading agent looks whether the worker's agents should run
// another release.
const upgradeEach = time.Minute

// followRelease has the worker's agents run the control plane's release,
// when its settings say so and their chart allows it, until ctx ends.
func (a *Agent) followRelease(ctx context.Context) {
	tick := time.NewTicker(upgradeEach)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		if err := a.upgrade(ctx); err != nil && !errors.Is(err, worker.ErrNoSelfUpgrade) && ctx.Err() == nil {
			a.Log.Warn("following the control plane's release failed", "error", err)
		}
	}
}

// upgrade rolls the agents out to the release the settings name, the
// control plane's by default. A new agent starts before an old one stops,
// so that the worker's gateway never pauses; a rollout that does not
// finish is rolled back, and its image not tried again. What it is about
// to do is kept first, so that whichever agent leads next finishes it.
func (a *Agent) upgrade(ctx context.Context) error {
	a.mu.Lock()
	cfg, release, memory := a.settings, a.release, a.memory
	a.mu.Unlock()
	if !a.leading.Load() || memory.Maintenance != "" || a.draining.Load() || !cfg.Agent.AutoUpgrade || release == "" {
		return nil
	}
	rollout, err := a.Cluster.Rollout(ctx)
	if err != nil {
		return err
	}
	if memory.UpgradeFrom != "" {
		next := memory
		switch {
		case rollout.Failed:
			a.Log.Error("the agents did not roll out to a new release: back to the one before",
				"image", rollout.Image, "back_to", memory.UpgradeFrom)
			if err := a.Cluster.RollOut(ctx, memory.UpgradeFrom); err != nil {
				return err
			}
			next.FailedImage, next.UpgradeFrom = rollout.Image, ""
		case rollout.Done:
			a.Log.Info("the agents rolled out to a new release", "image", rollout.Image)
			next.UpgradeFrom = ""
		default:
			return nil
		}
		return a.keep(ctx, memory, next)
	}
	desired := cfg.Agent.Image
	if desired == "" {
		desired = retag(rollout.Image, release)
	}
	if desired == "" || desired == rollout.Image || desired == memory.FailedImage || !rollout.Done {
		return nil
	}
	next := memory
	next.UpgradeFrom = rollout.Image
	if err := a.keep(ctx, memory, next); err != nil {
		return err
	}
	a.Log.Info("rolling the agents out to the control plane's release", "image", desired, "from", rollout.Image)
	return a.Cluster.RollOut(ctx, desired)
}

// retag is image at tag; empty for an image pinned by digest, which the
// agents do not move from on their own.
func retag(image, tag string) string {
	if strings.Contains(image, "@") {
		return ""
	}
	name := image
	if i := strings.LastIndex(image, ":"); i > strings.LastIndex(image, "/") {
		name = image[:i]
	}
	return name + ":" + tag
}
