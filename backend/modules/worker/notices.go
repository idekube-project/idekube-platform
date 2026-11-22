package worker

import (
	"context"
	"fmt"
	"time"

	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/events"
	"github.com/idekube-project/idekube-platform/backend/core/jobs"
	"github.com/idekube-project/idekube-platform/backend/core/notice"
	"github.com/idekube-project/idekube-platform/backend/modules/worker/store"
)

// A worker silent for this long is told of: it is past a restart of its
// agents, and what runs on it is no longer charged.
const silentFor = 5 * time.Minute

// markOffline publishes, once each time, that a worker went silent.
func (w *Workers) markOffline(ctx context.Context, _ *jobs.Job) error {
	return db.In(ctx, w.d.Pool, func(tx *db.Tx) error {
		silent, err := store.New(tx).MarkOffline(ctx, silentFor.Seconds())
		if err != nil {
			return err
		}
		for _, s := range silent {
			if err := w.d.Events.Publish(ctx, tx, events.Event{
				ID: fmt.Sprintf("worker.offline:%s:%d", s.ID, s.SeenAt.UnixMicro()), Type: "worker.offline", Target: s.ID.String(),
				Detail: map[string]any{"name": s.Name, "title": s.Title},
			}); err != nil {
				return err
			}
		}
		return nil
	})
}

var notices = []notice.Kind{
	{Name: "worker.offline", Email: true, On: "worker.offline", Tell: offline, Texts: map[string]notice.Text{
		"en": {Subject: "The worker {name} went silent", Body: "No agent of the worker {name} has been heard from for five minutes. Its workspaces cannot be reached or changed until one is back; check its cluster and its agents."},
		"zh": {Subject: "工作节点 {name} 失去联系", Body: "工作节点 {name} 的 agent 已有五分钟没有任何响应。在 agent 恢复之前，它上面的工作空间无法访问也无法变更；请检查它的集群和 agent。"},
		"fr": {Subject: "Le worker {name} ne répond plus", Body: "Aucun agent du worker {name} ne donne de nouvelles depuis cinq minutes. Ses espaces de travail sont injoignables et ne peuvent être modifiés tant qu'aucun n'est de retour ; vérifiez son cluster et ses agents."},
	}},
}

// offline tells those who look after workers.
func offline(_ context.Context, _ db.DBTX, e events.Event) (*notice.Notice, error) {
	name, _ := e.Detail["name"].(string)
	return &notice.Notice{Holding: Manage, Link: "/workers/" + e.Target, Params: map[string]string{"name": name}}, nil
}
