package notification

import (
	"strings"
)

// Kind is one sort of notification: whether it is emailed unless someone
// says otherwise, and what its email says in each language. The UI writes
// it from the same params in its own messages.
type Kind struct {
	Name  string
	Email bool
	texts map[string]wording
}

type wording struct{ subject, body string }

// Announcements and test messages bring their own words; the others are
// written from their params, {name} standing for params["name"].
var kinds = []Kind{
	{Name: "announcement", Email: true},
	{Name: "workspace.idle", Email: false, texts: map[string]wording{
		"en": {"Your workspace {name} was stopped", "Your workspace {name} was stopped because nobody used it for a while. Start it again whenever you need it."},
		"zh": {"工作空间 {name} 已停止", "你的工作空间 {name} 因一段时间无人使用而被停止，需要时可以随时重新启动。"},
		"fr": {"Votre espace de travail {name} a été arrêté", "Votre espace de travail {name} a été arrêté faute d'utilisation. Redémarrez-le quand vous en avez besoin."},
	}},
	{Name: "workspace.credit", Email: true, texts: map[string]wording{
		"en": {"Your workspace {name} was stopped: no credit left", "Your workspace {name} was stopped because its team ran out of credit. Ask the team's administrators for more."},
		"zh": {"工作空间 {name} 已停止：额度用尽", "你的工作空间 {name} 因所在团队额度用尽而被停止，请联系团队管理员增加额度。"},
		"fr": {"Votre espace de travail {name} a été arrêté : plus de crédit", "Votre espace de travail {name} a été arrêté car son équipe n'a plus de crédit. Demandez-en aux administrateurs de l'équipe."},
	}},
	{Name: "workspace.failed", Email: true, texts: map[string]wording{
		"en": {"Your workspace {name} failed to start", "Your workspace {name} failed to start: {message}"},
		"zh": {"工作空间 {name} 启动失败", "你的工作空间 {name} 启动失败：{message}"},
		"fr": {"Votre espace de travail {name} n'a pas démarré", "Votre espace de travail {name} n'a pas démarré : {message}"},
	}},
	{Name: "template.approved", Email: true, texts: map[string]wording{
		"en": {"Your template {name} was approved", "Revision {revision} of your template {name} was approved and published."},
		"zh": {"模版 {name} 已通过审核", "你的模版 {name} 的第 {revision} 版已通过审核并发布。"},
		"fr": {"Votre modèle {name} a été approuvé", "La révision {revision} de votre modèle {name} a été approuvée et publiée."},
	}},
	{Name: "template.rejected", Email: true, texts: map[string]wording{
		"en": {"Your template {name} was rejected", "Revision {revision} of your template {name} was rejected: {note}"},
		"zh": {"模版 {name} 未通过审核", "你的模版 {name} 的第 {revision} 版未通过审核：{note}"},
		"fr": {"Votre modèle {name} a été refusé", "La révision {revision} de votre modèle {name} a été refusée : {note}"},
	}},
}

// test is the kind of the message an administrator sends to try the mail
// server; it is not among the preferences.
const test = "test"

func kindOf(name string) (Kind, bool) {
	for _, k := range kinds {
		if k.Name == name {
			return k, true
		}
	}
	return Kind{}, false
}

// written is what a notification of kind says in a language, falling back
// to English.
func written(kind string, locale string, params map[string]string) (string, string) {
	k, _ := kindOf(kind)
	t, ok := k.texts[locale]
	if !ok {
		t = k.texts["en"]
	}
	pairs := make([]string, 0, 2*len(params))
	for key, value := range params {
		pairs = append(pairs, "{"+key+"}", value)
	}
	fill := strings.NewReplacer(pairs...)
	return fill.Replace(t.subject), fill.Replace(t.body)
}
