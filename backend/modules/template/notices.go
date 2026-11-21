package template

import (
	"context"
	"strconv"

	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/events"
	"github.com/idekube-project/idekube-platform/backend/core/notice"
	"github.com/idekube-project/idekube-platform/backend/modules/template/store"
)

// reviewed tells the author of a revision how its review went.
func reviewed(ctx context.Context, q db.DBTX, e events.Event) (*notice.Notice, error) {
	template, err := uuid.Parse(e.Target)
	if err != nil {
		return nil, apierr.Permanent(err)
	}
	number, _ := e.Detail["revision"].(float64)
	revision, err := store.New(q).GetRevision(ctx, store.GetRevisionParams{TemplateID: template, Number: int32(number)})
	if db.IsNotFound(err) || err == nil && revision.AuthorID == nil {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	name, _ := e.Detail["name"].(string)
	note, _ := e.Detail["note"].(string)
	return &notice.Notice{To: []uuid.UUID{*revision.AuthorID}, Link: "/templates/" + e.Target,
		Params: map[string]string{"name": name, "revision": strconv.Itoa(int(number)), "note": note}}, nil
}

var notices = []notice.Kind{
	{Name: "template.approved", Email: true, On: "template.approve", Tell: reviewed, Texts: map[string]notice.Text{
		"en": {Subject: "Your template {name} was approved", Body: "Revision {revision} of your template {name} was approved and published."},
		"zh": {Subject: "模版 {name} 已通过审核", Body: "你的模版 {name} 的第 {revision} 版已通过审核并发布。"},
		"fr": {Subject: "Votre modèle {name} a été approuvé", Body: "La révision {revision} de votre modèle {name} a été approuvée et publiée."},
	}},
	{Name: "template.rejected", Email: true, On: "template.reject", Tell: reviewed, Texts: map[string]notice.Text{
		"en": {Subject: "Your template {name} was rejected", Body: "Revision {revision} of your template {name} was rejected: {note}"},
		"zh": {Subject: "模版 {name} 未通过审核", Body: "你的模版 {name} 的第 {revision} 版未通过审核：{note}"},
		"fr": {Subject: "Votre modèle {name} a été refusé", Body: "La révision {revision} de votre modèle {name} a été refusée : {note}"},
	}},
}
