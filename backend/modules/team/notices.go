package team

import (
	"context"

	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/events"
	"github.com/idekube-project/idekube-platform/backend/core/notice"
)

// ownersAt tells a team's owners about an event, linking to pathSuffix under the team page.
func ownersAt(suffix string) func(context.Context, db.DBTX, events.Event) (*notice.Notice, error) {
	return func(ctx context.Context, q db.DBTX, e events.Event) (*notice.Notice, error) {
		id, err := uuid.Parse(e.Target)
		if err != nil {
			return nil, err
		}
		to, err := Owners(ctx, q, id)
		if err != nil {
			return nil, err
		}
		params := map[string]string{}
		for _, key := range []string{"name", "balance", "hours", "days", "plan"} {
			params[key], _ = e.Detail[key].(string)
		}
		return &notice.Notice{To: to, Link: "/teams/" + e.Target + suffix, Params: params}, nil
	}
}

var notices = []notice.Kind{
	{Name: "team.credit_low", Email: true, On: "team.credit_low", Tell: ownersAt("?tab=credits"), Texts: map[string]notice.Text{
		"en": {Subject: "The team {name} runs low on credit", Body: "The team {name} has {balance} credits left, which last about {hours} hours at what it spends now. Once they run out, its workspaces are stopped."},
		"zh": {Subject: "团队 {name} 额度即将用尽", Body: "团队 {name} 还剩 {balance} 额度，按当前消耗大约还能用 {hours} 小时。额度用尽后，它的工作空间会被停止。"},
		"fr": {Subject: "L'équipe {name} manque bientôt de crédit", Body: "L'équipe {name} a encore {balance} crédits, soit environ {hours} heures à son rythme actuel. Une fois épuisés, ses espaces de travail sont arrêtés."},
	}},
	{Name: "team.credit_exhausted", Email: true, On: "team.credit_exhausted", Tell: ownersAt("?tab=credits"), Texts: map[string]notice.Text{
		"en": {Subject: "The team {name} has no credit left", Body: "The team {name} has run out of credit: its workspaces are stopped and none starts. Its volumes are kept and still charged; after {days} days without credit, they are frozen."},
		"zh": {Subject: "团队 {name} 额度已用尽", Body: "团队 {name} 的额度已用尽：它的工作空间已被停止，也无法启动。存储卷会保留并继续计费；连续 {days} 天没有额度后，存储卷会被冻结。"},
		"fr": {Subject: "L'équipe {name} n'a plus de crédit", Body: "L'équipe {name} n'a plus de crédit : ses espaces de travail sont arrêtés et aucun ne démarre. Ses volumes sont conservés et toujours facturés ; après {days} jours sans crédit, ils sont gelés."},
	}},
	{Name: "team.credit_frozen", Email: true, On: "team.credit_frozen", Tell: ownersAt("?tab=credits"), Texts: map[string]notice.Text{
		"en": {Subject: "The volumes of the team {name} are frozen", Body: "The team {name} has had no credit for {days} days: its volumes are kept and still charged, but none is made or grown until it has credit again."},
		"zh": {Subject: "团队 {name} 的存储卷已冻结", Body: "团队 {name} 已连续 {days} 天没有额度：存储卷会保留并继续计费，但在恢复额度之前不能新建或扩容。"},
		"fr": {Subject: "Les volumes de l'équipe {name} sont gelés", Body: "L'équipe {name} est sans crédit depuis {days} jours : ses volumes sont conservés et toujours facturés, mais aucun n'est créé ni agrandi tant qu'elle n'a pas de crédit."},
	}},
	{Name: "team.quota_override_expired", Email: true, On: "team.quota_override_expired", Tell: ownersAt("?tab=quota"), Texts: map[string]notice.Text{
		"en": {Subject: "Temporary quota for the team {name} has expired", Body: "The temporary resource quota override for the team {name} has expired and reverted to its baseline quota. Existing workspaces, volumes and teams are not interrupted, but new usage above the baseline quota is blocked."},
		"zh": {Subject: "团队 {name} 的临时资源配额已到期", Body: "团队 {name} 的临时资源配额已到期并恢复为基础配额。已有的工作空间、存储卷和共享团队不受影响，但超出基础配额的新增或扩容将被拒绝。"},
		"fr": {Subject: "Le quota temporaire de l'équipe {name} a expiré", Body: "Le dépassement temporaire de quota de l'équipe {name} a expiré et est revenu à son quota de base. Les espaces de travail, volumes et équipes existants restent actifs, mais tout nouvel usage dépassant le quota de base est bloqué."},
	}},
	{Name: "team.plan_override_expired", Email: true, On: "team.plan_override_expired", Tell: ownersAt("?tab=quota"), Texts: map[string]notice.Text{
		"en": {Subject: "Temporary plan for the team {name} has expired", Body: "The temporary plan {plan} for the team {name} has expired and reverted to its baseline plan. Existing workspaces, volumes and teams are not interrupted, but new usage is checked against the baseline plan."},
		"zh": {Subject: "团队 {name} 的临时套餐已到期", Body: "团队 {name} 的临时套餐 {plan} 已到期并恢复为基础套餐。已有的工作空间、存储卷和共享团队不受影响，但后续新增或扩容将按基础套餐检查。"},
		"fr": {Subject: "L'offre temporaire de l'équipe {name} a expiré", Body: "L'offre temporaire {plan} de l'équipe {name} a expiré et est revenue à son offre de base. Les espaces de travail, volumes et équipes existants restent actifs, mais tout nouvel usage est vérifié selon l'offre de base."},
	}},
}
