package storage

import (
	"context"
	"slices"

	"github.com/google/uuid"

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
			"zh": {Subject: "存储卷 {name} 已丢失", Body: "存储卷 {name} 已从所在的集群中消失，其中的数据也随之丢失。挂载它的工作空间在它被重建为空卷或被卸载之前无法启动。"},
			"fr": {Subject: "Le volume {name} a été perdu", Body: "Le volume {name} a disparu du cluster qui le contenait, et ses données avec lui. Les espaces de travail qui le montent ne démarrent pas tant qu'il n'est pas recréé vide ou démonté."},
		}},
		{Name: "storage.volume_archived", Email: true, On: "volume.archived", Tell: archivedTo, Texts: map[string]notice.Text{
			"en": {Subject: "The volume {name} is archived", Body: "The volume {name} was moved to the archive, which costs less, and holds no storage on its worker any more. Restore it when you need it again; it is ready once what it held is back."},
			"zh": {Subject: "存储卷 {name} 已归档", Body: "存储卷 {name} 已移入归档（费用更低），不再占用工作节点上的存储。需要时可以恢复，数据恢复完成后即可使用。"},
			"fr": {Subject: "Le volume {name} est archivé", Body: "Le volume {name} a été déplacé dans l'archive, qui coûte moins, et n'occupe plus de stockage sur son nœud de travail. Restaurez-le quand vous en aurez besoin ; il est prêt une fois son contenu revenu."},
		}},
	}
}

// archivedTo tells whoever created an archived volume, or its team's owners
// once they are gone.
func archivedTo(ctx context.Context, q db.DBTX, e events.Event) (*notice.Notice, error) {
	volume, err := store.New(q).GetVolume(ctx, e.Target)
	if db.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	to := []uuid.UUID{}
	if volume.CreatedBy != nil {
		to = append(to, *volume.CreatedBy)
	} else if to, err = team.Owners(ctx, q, volume.TeamID); err != nil {
		return nil, err
	}
	return &notice.Notice{To: to, Link: "/volumes/" + volume.ID + "/edit", Params: map[string]string{"name": volume.Name}}, nil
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
