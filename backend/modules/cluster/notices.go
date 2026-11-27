package cluster

import (
	"context"

	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/events"
	"github.com/idekube-project/idekube-platform/backend/core/notice"
	"github.com/idekube-project/idekube-platform/backend/modules/cluster/store"
	"github.com/idekube-project/idekube-platform/backend/modules/team"
)

// told tells whoever created a cluster of an event about it, or its team's
// owners once that account is gone; of an event of
// a cluster stopped, only when the platform stopped it for reason. Its
// nodes say nothing of their own: one notice tells of the cluster.
func told(reason string) func(context.Context, db.DBTX, events.Event) (*notice.Notice, error) {
	return func(ctx context.Context, q db.DBTX, e events.Event) (*notice.Notice, error) {
		if reason != "" && e.Detail["reason"] != reason {
			return nil, nil
		}
		cluster, err := store.New(q).GetCluster(ctx, e.Target)
		if db.IsNotFound(err) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		// Once the account that created it is gone, the team's owners.
		to := []uuid.UUID{}
		if cluster.CreatedBy != nil {
			to = append(to, *cluster.CreatedBy)
		} else if to, err = team.Owners(ctx, q, cluster.TeamID); err != nil {
			return nil, err
		}
		return &notice.Notice{To: to, Link: "/clusters?c=" + cluster.ID,
			Params: map[string]string{"name": cluster.Name}}, nil
	}
}

var notices = []notice.Kind{
	{Name: "cluster.unschedulable", Email: true, On: "cluster.unschedulable", Tell: told(""), Texts: map[string]notice.Text{
		"en": {Subject: "Your cluster {name} was stopped: no room for it", Body: "Your cluster {name} was stopped because not enough capacity was available for all nodes in time. Start it again later, or make it smaller."},
		"zh": {Subject: "集群 {name} 已停止：资源不足", Body: "你的集群 {name} 已被停止，因为当前未能及时获得足够资源容纳全部节点。请稍后重新启动，或者减少节点数。"},
		"fr": {Subject: "Votre grappe {name} a été arrêtée : pas de place", Body: "Votre grappe {name} a été arrêtée faute de capacité disponible pour tous ses nœuds à temps. Redémarrez-la plus tard, ou réduisez-la."},
	}},
	{Name: "cluster.idle", On: "cluster.stop", Tell: told(reasonIdle), Texts: map[string]notice.Text{
		"en": {Subject: "Your cluster {name} was stopped", Body: "Your cluster {name} was stopped because nobody used any of its nodes for a while. Start it again whenever you need it."},
		"zh": {Subject: "集群 {name} 已停止", Body: "你的集群 {name} 因所有节点一段时间无人使用而被停止，需要时可以随时重新启动。"},
		"fr": {Subject: "Votre grappe {name} a été arrêtée", Body: "Votre grappe {name} a été arrêtée car aucun de ses nœuds n'a servi depuis un moment. Redémarrez-la quand vous en avez besoin."},
	}},
}
