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
			"en": {Subject: "The volume {name} was lost", Body: "The underlying storage for volume {name} was lost along with its data. Workspaces that mount it cannot start until it is recreated empty or detached."},
			"zh": {Subject: "存储卷 {name} 已丢失", Body: "存储卷 {name} 的底层存储已丢失，其中的数据无法恢复。挂载它的工作空间在它被重建为空卷或卸载前无法启动。"},
			"fr": {Subject: "Le volume {name} a été perdu", Body: "Le stockage sous-jacent du volume {name} a été perdu avec ses données. Les espaces qui le montent ne peuvent pas démarrer tant qu'il n'est pas recréé vide ou détaché."},
		}},
		{Name: "storage.volume_archived", Email: true, On: "volume.archived", Tell: archivedTo, Texts: map[string]notice.Text{
			"en": {Subject: "The volume {name} is archived", Body: "The volume {name} was moved to the archive, which costs less, and freed its active storage. Restore it when you need it again; it is ready once its contents are back."},
			"zh": {Subject: "存储卷 {name} 已归档", Body: "存储卷 {name} 已移入归档（费用更低），并释放了所占用的活跃存储。需要时可以恢复，数据恢复完成后即可使用。"},
			"fr": {Subject: "Le volume {name} est archivé", Body: "Le volume {name} a été déplacé dans l'archive, qui coûte moins, et a libéré son stockage actif. Restaurez-le quand vous en aurez besoin ; il est prêt une fois son contenu revenu."},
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
