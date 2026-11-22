package workspace

import (
	"context"

	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/events"
	"github.com/idekube-project/idekube-platform/backend/core/notice"
	"github.com/idekube-project/idekube-platform/backend/modules/workspace/store"
)

// Why the platform stops a workspace by itself, as the stop is audited. A
// module that stops workspaces for a reason of its own names the reason
// after itself.
const (
	ReasonIdle   = "idle"
	ReasonCredit = "credit"
	// A volume it mounts was lost.
	ReasonVolumeLost = "volume_lost"
)

// stopped tells whoever created a workspace that the platform stopped it
// for reason.
func stopped(reason string) func(context.Context, db.DBTX, events.Event) (*notice.Notice, error) {
	return func(ctx context.Context, q db.DBTX, e events.Event) (*notice.Notice, error) {
		if e.Detail["reason"] != reason {
			return nil, nil
		}
		ws, err := store.New(q).GetWorkspace(ctx, e.Target)
		if db.IsNotFound(err) || err == nil && ws.Workspace.CreatedBy == nil {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		name, _ := e.Detail["name"].(string)
		return &notice.Notice{To: []uuid.UUID{*ws.Workspace.CreatedBy}, Link: "/?ws=" + e.Target,
			Params: map[string]string{"name": name}}, nil
	}
}

// failed tells whoever created a workspace that it did not start.
func failed(_ context.Context, _ db.DBTX, e events.Event) (*notice.Notice, error) {
	named, ok := e.Detail["creator"].(string)
	if !ok {
		return nil, nil
	}
	creator, err := uuid.Parse(named)
	if err != nil {
		return nil, apierr.Permanent(err)
	}
	name, _ := e.Detail["name"].(string)
	message, _ := e.Detail["message"].(string)
	return &notice.Notice{To: []uuid.UUID{creator}, Link: "/?ws=" + e.Target,
		Params: map[string]string{"name": name, "message": message}}, nil
}

var notices = []notice.Kind{
	{Name: "workspace.idle", On: "workspace.stop", Tell: stopped(ReasonIdle), Texts: map[string]notice.Text{
		"en": {Subject: "Your workspace {name} was stopped", Body: "Your workspace {name} was stopped because nobody used it for a while. Start it again whenever you need it."},
		"zh": {Subject: "工作空间 {name} 已停止", Body: "你的工作空间 {name} 因一段时间无人使用而被停止，需要时可以随时重新启动。"},
		"fr": {Subject: "Votre espace de travail {name} a été arrêté", Body: "Votre espace de travail {name} a été arrêté faute d'utilisation. Redémarrez-le quand vous en avez besoin."},
	}},
	{Name: "workspace.credit", Email: true, On: "workspace.stop", Tell: stopped(ReasonCredit), Texts: map[string]notice.Text{
		"en": {Subject: "Your workspace {name} was stopped: no credit left", Body: "Your workspace {name} was stopped because its team ran out of credit. Ask the team's administrators for more."},
		"zh": {Subject: "工作空间 {name} 已停止：额度用尽", Body: "你的工作空间 {name} 因所在团队额度用尽而被停止，请联系团队管理员增加额度。"},
		"fr": {Subject: "Votre espace de travail {name} a été arrêté : plus de crédit", Body: "Votre espace de travail {name} a été arrêté car son équipe n'a plus de crédit. Demandez-en aux administrateurs de l'équipe."},
	}},
	{Name: "workspace.failed", Email: true, On: "workspace.failed", Tell: failed, Texts: map[string]notice.Text{
		"en": {Subject: "Your workspace {name} failed to start", Body: "Your workspace {name} failed to start: {message}"},
		"zh": {Subject: "工作空间 {name} 启动失败", Body: "你的工作空间 {name} 启动失败：{message}"},
		"fr": {Subject: "Votre espace de travail {name} n'a pas démarré", Body: "Votre espace de travail {name} n'a pas démarré : {message}"},
	}},
}
