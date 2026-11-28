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
	cfg, release := a.settings, a.release
	a.mu.Unlock()
	if !a.leading.Load() || a.draining.Load() || !cfg.Agent.AutoUpgrade || release == "" {
		return nil
	}
	memory, err := a.refreshMemory(ctx)
	if err != nil {
		return err
	}
	if memory.Maintenance != "" {
		return nil
	}
	rollout, err := a.Cluster.Rollout(ctx)
	if err != nil {
		return err
	}
	if memory.UpgradeFrom != "" {
		switch {
		case rollout.Failed:
			// Persist FailedImage BEFORE calling RollOut so a crash between
			// RollOut and clearing UpgradeFrom never lets the next leader
			// mistake the completed rollback for a successful upgrade and
			// retry the broken image in an infinite loop.
			if rollout.Image == memory.UpgradeFrom {
				// Rollback RollOut already reached the Deployment spec before a
				// previous crash; wait for it to finish instead of overwriting
				// FailedImage with the rollback target.
				return nil
			}
			if rollout.Image != "" {
				if err := a.updateMemory(ctx, func(cur worker.Memory) worker.Memory {
					cur.FailedImage = rollout.Image
					return cur
				}); err != nil {
					return err
				}
			}
			a.Log.Error("the agents did not roll out to a new release: back to the one before",
				"image", rollout.Image, "back_to", memory.UpgradeFrom)
			if err := a.Cluster.RollOut(ctx, memory.UpgradeFrom); err != nil {
				return err
			}
		case rollout.Done:
			if rollout.Image == memory.UpgradeFrom {
				a.Log.Warn("the agents completed rolling back to the previous release", "image", rollout.Image)
			} else {
				a.Log.Info("the agents rolled out to a new release", "image", rollout.Image)
			}
		default:
			return nil
		}
		return a.updateMemory(ctx, func(cur worker.Memory) worker.Memory {
			cur.UpgradeFrom = ""
			return cur
		})
	}
	desired := cfg.Agent.Image
	if desired == "" {
		desired = retag(rollout.Image, release)
	}
	if desired == "" || desired == rollout.Image || desired == memory.FailedImage || !rollout.Done {
		return nil
	}
	if err := a.updateMemory(ctx, func(cur worker.Memory) worker.Memory {
		cur.UpgradeFrom = rollout.Image
		return cur
	}); err != nil {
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
