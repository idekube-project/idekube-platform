package workspace

import (
	"context"

	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/events"
	"github.com/idekube-project/idekube-platform/backend/core/notice"
	"github.com/idekube-project/idekube-platform/backend/modules/team"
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
	// It did not run within the start timeout, e.g. for want of room.
	ReasonUnschedulable = "unschedulable"
	// Nobody remained connected past the team's disconnect timeout.
	ReasonDisconnected = "disconnected"
	// It ran continuously past the team's maximum runtime limit.
	ReasonMaxRuntime = "max_runtime"
	// Its worker is being drained for maintenance.
	ReasonWorkerDrain = "worker_drain"
)

// Whom what befalls a workspace concerns: whoever created it, or the
// owners of its team once that account is gone.
func concerned(ctx context.Context, q db.DBTX, w store.Workspace) ([]uuid.UUID, error) {
	if w.CreatedBy != nil {
		return []uuid.UUID{*w.CreatedBy}, nil
	}
	return team.Owners(ctx, q, w.TeamID)
}

// told tells whom a workspace concerns of an event about it, with the
// params the event's detail names.
func told(ctx context.Context, q db.DBTX, e events.Event, params ...string) (*notice.Notice, error) {
	ws, err := store.New(q).GetWorkspace(ctx, e.Target)
	if db.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	to, err := concerned(ctx, q, ws.Workspace)
	if err != nil {
		return nil, err
	}
	said := map[string]string{"name": ws.Workspace.Name}
	for _, p := range params {
		said[p], _ = e.Detail[p].(string)
	}
	return &notice.Notice{To: to, Link: "/?ws=" + e.Target, Params: said}, nil
}

// stopped tells whom a workspace concerns that the platform stopped it for
// reason.
func stopped(reason string) func(context.Context, db.DBTX, events.Event) (*notice.Notice, error) {
	return func(ctx context.Context, q db.DBTX, e events.Event) (*notice.Notice, error) {
		if e.Detail["reason"] != reason {
			return nil, nil
		}
		return told(ctx, q, e)
	}
}

// failed tells whom a workspace concerns that it did not start.
func failed(ctx context.Context, q db.DBTX, e events.Event) (*notice.Notice, error) {
	return told(ctx, q, e, "message")
}

var notices = []notice.Kind{
	{Name: "workspace.idle", On: "workspace.stop", Tell: stopped(ReasonIdle), Texts: map[string]notice.Text{
		"en": {Subject: "Your workspace {name} was stopped", Body: "Your workspace {name} was stopped because nobody used it for a while. Start it again whenever you need it."},
		"zh": {Subject: "工作空间 {name} 已停止", Body: "你的工作空间 {name} 因一段时间无人使用而被停止，需要时可以随时重新启动。"},
		"fr": {Subject: "Votre espace de travail {name} a été arrêté", Body: "Votre espace de travail {name} a été arrêté faute d'utilisation. Redémarrez-le quand vous en avez besoin."},
	}},
	{Name: "workspace.disconnected", On: "workspace.stop", Tell: stopped(ReasonDisconnected), Texts: map[string]notice.Text{
		"en": {Subject: "Your workspace {name} was stopped after disconnecting", Body: "Your workspace {name} was stopped because no active connection remained within its team's disconnect timeout. Start it again whenever you need it."},
		"zh": {Subject: "工作空间 {name} 因断开连接已停止", Body: "你的工作空间 {name} 在团队设置的断连超时内没有活跃连接，已被停止。需要时可以随时重新启动。"},
		"fr": {Subject: "Votre espace de travail {name} a été arrêté après déconnexion", Body: "Votre espace de travail {name} a été arrêté car aucune connexion active n'est restée dans le délai fixé par l'équipe. Redémarrez-le quand vous en avez besoin."},
	}},
	{Name: "workspace.max_runtime", On: "workspace.stop", Tell: stopped(ReasonMaxRuntime), Texts: map[string]notice.Text{
		"en": {Subject: "Your workspace {name} reached its maximum runtime", Body: "Your workspace {name} was stopped because it reached its team's maximum continuous runtime limit. Start it again whenever you need it."},
		"zh": {Subject: "工作空间 {name} 已达到最长运行时间", Body: "你的工作空间 {name} 已达到团队设置的最长连续运行时间上限而被停止，需要时可以随时重新启动。"},
		"fr": {Subject: "Votre espace de travail {name} a atteint sa durée maximale", Body: "Votre espace de travail {name} a été arrêté car il a atteint la durée maximale d'exécution continue fixée par l'équipe. Redémarrez-le quand vous en avez besoin."},
	}},
	{Name: "workspace.credit", Email: true, On: "workspace.stop", Tell: stopped(ReasonCredit), Texts: map[string]notice.Text{
		"en": {Subject: "Your workspace {name} was stopped: no credit left", Body: "Your workspace {name} was stopped because its team ran out of credit. Ask the team's administrators for more."},
		"zh": {Subject: "工作空间 {name} 已停止：额度用尽", Body: "你的工作空间 {name} 因所在团队额度用尽而被停止，请联系团队管理员增加额度。"},
		"fr": {Subject: "Votre espace de travail {name} a été arrêté : plus de crédit", Body: "Votre espace de travail {name} a été arrêté car son équipe n'a plus de crédit. Demandez-en aux administrateurs de l'équipe."},
	}},
	{Name: "workspace.unreachable", Email: true, On: "workspace.unreachable",
		Tell: func(ctx context.Context, q db.DBTX, e events.Event) (*notice.Notice, error) {
			return told(ctx, q, e, "worker")
		},
		Texts: map[string]notice.Text{
			"en": {Subject: "Your workspace {name} cannot be reached", Body: "Your workspace {name} cannot be reached: its worker {worker} has not been heard from for a few minutes. It is not charged meanwhile, and is found again on its own once the worker is back."},
			"zh": {Subject: "工作空间 {name} 无法访问", Body: "你的工作空间 {name} 无法访问：它所在的工作节点 {worker} 已有几分钟没有响应。在此期间不会计费，工作节点恢复后它会自动恢复。"},
			"fr": {Subject: "Votre espace de travail {name} est injoignable", Body: "Votre espace de travail {name} est injoignable : son worker {worker} ne donne plus de nouvelles depuis quelques minutes. Il n'est pas facturé entre-temps, et revient de lui-même quand le worker est de retour."},
		}},
	{Name: "workspace.unschedulable", Email: true, On: "workspace.stop",
		Tell: func(ctx context.Context, q db.DBTX, e events.Event) (*notice.Notice, error) {
			if e.Detail["reason"] != ReasonUnschedulable {
				return nil, nil
			}
			return told(ctx, q, e, "message")
		},
		Texts: map[string]notice.Text{
			"en": {Subject: "Your workspace {name} was stopped: it did not start", Body: "Your workspace {name} was stopped because it did not start in time, and no longer holds its team's quota. Its worker said: {message}. Start it again later, or ask for less."},
			"zh": {Subject: "工作空间 {name} 已停止：未能启动", Body: "你的工作空间 {name} 未能在规定时间内启动，已被停止，不再占用团队配额。工作节点给出的原因：{message}。请稍后重新启动，或者申请更少的资源。"},
			"fr": {Subject: "Votre espace de travail {name} a été arrêté : il n'a pas démarré", Body: "Votre espace de travail {name} a été arrêté car il n'a pas démarré à temps, et ne retient plus le quota de son équipe. Son worker a dit : {message}. Redémarrez-le plus tard, ou demandez moins."},
		}},
	{Name: "workspace.revision_required", On: "workspace.require_revision",
		Tell: func(ctx context.Context, q db.DBTX, e events.Event) (*notice.Notice, error) {
			return told(ctx, q, e, "revision")
		},
		Texts: map[string]notice.Text{
			"en": {Subject: "Your workspace {name} takes a new revision of its template", Body: "The people of its template have every workspace made from it take its revision {revision}: your workspace {name} takes it when it next starts, whether it upgrades on its own or not."},
			"zh": {Subject: "工作空间 {name} 将使用模板的新版本", Body: "模板的维护者要求所有由它创建的工作空间使用版本 {revision}：你的工作空间 {name} 会在下次启动时采用它，无论是否开启了自动升级。"},
			"fr": {Subject: "Votre espace de travail {name} prend une nouvelle révision de son modèle", Body: "Les responsables de son modèle font prendre à chaque espace créé à partir de lui sa révision {revision} : votre espace de travail {name} la prend quand il redémarre, qu'il se mette à jour de lui-même ou non."},
		}},
	{Name: "workspace.failed", Email: true, On: "workspace.failed", Tell: failed, Texts: map[string]notice.Text{
		"en": {Subject: "Your workspace {name} failed to start", Body: "Your workspace {name} failed to start: {message}"},
		"zh": {Subject: "工作空间 {name} 启动失败", Body: "你的工作空间 {name} 启动失败：{message}"},
		"fr": {Subject: "Votre espace de travail {name} n'a pas démarré", Body: "Votre espace de travail {name} n'a pas démarré : {message}"},
	}},
	{Name: "workspace.worker_drain", Email: true, On: "workspace.stop", Tell: stopped(ReasonWorkerDrain), Texts: map[string]notice.Text{
		"en": {Subject: "Your workspace {name} was stopped for worker maintenance", Body: "Your workspace {name} was stopped because its worker is being drained for maintenance. Its volumes are being archived."},
		"zh": {Subject: "工作空间 {name} 因工作节点维护已停止", Body: "你的工作空间 {name} 因所在工作节点正在排空维护而被停止，其存储卷正在归档。"},
		"fr": {Subject: "Votre espace de travail {name} a été arrêté pour maintenance", Body: "Votre espace de travail {name} a été arrêté car son worker est en cours de vidange pour maintenance. Ses volumes sont en cours d'archivage."},
	}},
}
