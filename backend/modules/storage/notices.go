package storage

import (
	"context"
	"slices"

	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/events"
	"github.com/idekube-project/idekube-platform/backend/core/notice"
	"github.com/idekube-project/idekube-platform/backend/modules/storage/store"
	"github.com/idekube-project/idekube-platform/backend/modules/team"
)

func (v *Volumes) notices() []notice.Kind {
	return []notice.Kind{
		{Name: "storage.volume_lost", Email: true, On: "volume.lost", Tell: lostTo, Texts: map[string]notice.Text{
			"en": {Subject: "The volume {name} was lost", Body: "The volume {name} is gone from the cluster that held it, and its data with it. Workspaces that mount it do not start until it is recreated empty or no longer mounted."},
			"zh": {Subject: "数据卷 {name} 已丢失", Body: "数据卷 {name} 已从所在的集群中消失，其中的数据也随之丢失。挂载它的工作空间在它被重建为空卷或被卸载之前无法启动。"},
			"fr": {Subject: "Le volume {name} a été perdu", Body: "Le volume {name} a disparu du cluster qui le contenait, et ses données avec lui. Les espaces de travail qui le montent ne démarrent pas tant qu'il n'est pas recréé vide ou démonté."},
		}},
	}
}

// lostTo tells whoever created a lost volume and the owners of its team.
func lostTo(ctx context.Context, q db.DBTX, e events.Event) (*notice.Notice, error) {
	volume, err := store.New(q).GetVolume(ctx, e.Target)
	if db.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	to, err := team.Owners(ctx, q, volume.TeamID)
	if err != nil {
		return nil, err
	}
	if volume.CreatedBy != nil && !slices.Contains(to, *volume.CreatedBy) {
		to = append(to, *volume.CreatedBy)
	}
	if len(to) == 0 {
		return nil, nil
	}
	return &notice.Notice{To: to, Link: "/volumes",
		Params: map[string]string{"name": volume.Name}}, nil
}
