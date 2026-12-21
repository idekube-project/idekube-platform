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
	if !a.leading.Load() || !a.mode().allowsBackground() || !cfg.Agent.AutoUpgrade || release == "" {
		return nil
	}
	memory, err := a.refreshMemory(ctx)
	if err != nil {
		return err
	}
	if memory.EffectiveHoldKind() != worker.HoldNone {
		return nil
	}
	rollout, err := a.Cluster.Rollout(ctx)
	if err != nil {
		return err
	}
	switch memory.EffectiveUpgradePhase() {
	case worker.UpgradeRollingOut:
		switch rollout.Status {
		case worker.RolloutFailed:
			if rollout.Image == memory.UpgradeFrom {
				// Rollback already reached the Deployment spec; move to RollingBack and wait.
				return a.updateMemory(ctx, func(cur worker.Memory) worker.Memory {
					cur.UpgradePhase = worker.UpgradeRollingBack
					return cur
				})
			}
			// Persist FailedImage and UpgradeRollingBack BEFORE calling RollOut
			// so a crash never lets the next leader retry the broken image.
			if err := a.updateMemory(ctx, func(cur worker.Memory) worker.Memory {
				if rollout.Image != "" {
					cur.FailedImage = rollout.Image
				}
				cur.UpgradePhase = worker.UpgradeRollingBack
				return cur
			}); err != nil {
				return err
			}
			a.Log.Error("the agents did not roll out to a new release: back to the one before",
				"image", rollout.Image, "back_to", memory.UpgradeFrom)
			if err := a.Cluster.RollOut(ctx, memory.UpgradeFrom); err != nil {
				return err
			}
			return nil
		case worker.RolloutComplete:
			if rollout.Image == memory.UpgradeFrom {
				// Pre-rollout crash before RollOut(target) reached the Deployment, or
				// a rollback completed before a previous leader recorded UpgradeRollingBack.
				if memory.UpgradeTarget != "" && memory.UpgradeTarget != memory.FailedImage {
					a.Log.Info("resuming interrupted agent rollout", "image", memory.UpgradeTarget, "from", memory.UpgradeFrom)
					return a.Cluster.RollOut(ctx, memory.UpgradeTarget)
				}
				a.Log.Warn("the agents completed rolling back to the previous release", "image", rollout.Image)
			} else {
				a.Log.Info("the agents rolled out to a new release", "image", rollout.Image)
			}
			return a.updateMemory(ctx, func(cur worker.Memory) worker.Memory {
				cur.UpgradeFrom = ""
				cur.UpgradeTarget = ""
				cur.UpgradePhase = worker.UpgradeIdle
				return cur
			})
		case worker.RolloutProgressing:
			return nil
		}
	case worker.UpgradeRollingBack:
		if rollout.Image != memory.UpgradeFrom {
			// RollOut(UpgradeFrom) failed transiently on the prior attempt; retry rollback.
			a.Log.Warn("retrying agent rollback to previous release", "image", rollout.Image, "back_to", memory.UpgradeFrom)
			return a.Cluster.RollOut(ctx, memory.UpgradeFrom)
		}
		if rollout.Status != worker.RolloutComplete {
			return nil
		}
		a.Log.Warn("the agents completed rolling back to the previous release", "image", rollout.Image)
		return a.updateMemory(ctx, func(cur worker.Memory) worker.Memory {
			cur.UpgradeFrom = ""
			cur.UpgradeTarget = ""
			cur.UpgradePhase = worker.UpgradeIdle
			return cur
		})
	case worker.UpgradeIdle:
	}

	desired := cfg.Agent.Image
	if desired == "" {
		desired = retag(rollout.Image, release)
	}
	if desired == "" || desired == rollout.Image || desired == memory.FailedImage || rollout.Status != worker.RolloutComplete {
		return nil
	}
	if err := a.updateMemory(ctx, func(cur worker.Memory) worker.Memory {
		cur.UpgradeFrom = rollout.Image
		cur.UpgradeTarget = desired
		cur.UpgradePhase = worker.UpgradeRollingOut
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
