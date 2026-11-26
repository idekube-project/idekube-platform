package canvas

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"html/template"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/audit"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/logging"
	"github.com/idekube-project/idekube-platform/backend/core/platform"
	"github.com/idekube-project/idekube-platform/backend/core/security"
	"github.com/idekube-project/idekube-platform/backend/core/text"
	"github.com/idekube-project/idekube-platform/backend/modules/team"
	"github.com/idekube-project/idekube-platform/backend/modules/user"
	"github.com/idekube-project/idekube-platform/backend/plugins/canvas/store"
)

const (
	// A launch has this long between its login and its id token.
	launchTTL = 10 * time.Minute
	// What a launch said is kept this long: to sign in and connect, or to
	// place what a teacher chose.
	launchedTTL = time.Hour
	stateCookie = "idekube_lti_state"

	claimMessageType = "https://purl.imsglobal.org/spec/lti/claim/message_type"
	claimVersion     = "https://purl.imsglobal.org/spec/lti/claim/version"
	claimDeployment  = "https://purl.imsglobal.org/spec/lti/claim/deployment_id"
	claimContext     = "https://purl.imsglobal.org/spec/lti/claim/context"
	claimRoles       = "https://purl.imsglobal.org/spec/lti/claim/roles"
	claimCustom      = "https://purl.imsglobal.org/spec/lti/claim/custom"
	claimDeepLinking = "https://purl.imsglobal.org/spec/lti-dl/claim/deep_linking_settings"
)

// launch is what the login of a launch keeps until its id token comes.
type launch struct {
	Platform uuid.UUID `json:"platform"`
	Nonce    string    `json:"nonce"`
}

// Launch is what a launch said, kept for whoever continues it. It acts as an
// account only once the person it names is connected to one, by the
// account's owner signed in to the platform: a launch signs no one in.
type Launch struct {
	Platform uuid.UUID `json:"platform"`
	Subject  string    `json:"subject"`
	Name     string    `json:"name"`
	Email    string    `json:"email"`
	Teaches  bool      `json:"teaches"`
	// The course: its LTI context, its title and its id in the REST API.
	Context string `json:"context"`
	Course  string `json:"course"`
	APIID   string `json:"api_id"`
	// Opening an activity.
	Activity *uuid.UUID `json:"activity,omitempty"`
	// Placing one: where to answer the LMS.
	ReturnURL  string     `json:"return_url,omitempty"`
	Data       string     `json:"data,omitempty"`
	Deployment string     `json:"deployment"`
	ClaimedBy  *uuid.UUID `json:"claimed_by,omitempty"`
}

func (c *Canvas) launchKey(state string) string { return c.d.Bus.Key("canvas", "launch", state) }
func (c *Canvas) launchedKey(id string) string  { return c.d.Bus.Key("canvas", "launched", id) }

func (c *Canvas) launchRoutes(a *api.API) {
	a.HandleFunc("GET /v1/canvas/login", c.login)
	a.HandleFunc("POST /v1/canvas/login", c.login)
	a.HandleFunc("POST /v1/canvas/launch", c.launch)
}

var failure = template.Must(template.New("failure").Parse(`<!doctype html>
<html><head><meta charset="utf-8"><title>IDEKube</title></head>
<body style="font-family:sans-serif;padding:2rem"><p>{{.}}</p></body></html>`))

// fail tells, inside the LMS's frame, why a launch stopped.
func fail(w http.ResponseWriter, r *http.Request, status int, err error) {
	logging.For("canvas").WarnContext(r.Context(), "a launch failed", "error", err)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	message := "The launch failed. Try again from the course."
	if known, ok := errors.AsType[*apierr.Error](err); ok {
		message = known.Message
	}
	_ = failure.Execute(w, message)
}

// login answers the LMS's third-party initiated login: it sends the browser
// to the LMS to authenticate, bound to it by a cookie that its frame keeps.
func (c *Canvas) login(w http.ResponseWriter, r *http.Request) {
	w.Header().Del("X-Frame-Options")
	_ = r.ParseForm()
	in := r.Form
	rows, err := store.New(c.d.Pool).PlatformOf(r.Context(), store.PlatformOfParams{Issuer: in.Get("iss"), ClientID: in.Get("client_id")})
	if err != nil || len(rows) != 1 {
		fail(w, r, http.StatusBadRequest, apierr.NotFound("not_found", "this LMS is not registered with the platform"))
		return
	}
	p := rows[0]
	state, nonce := security.Token(24), security.Token(24)
	raw, _ := json.Marshal(launch{Platform: p.ID, Nonce: nonce})
	client := c.d.Bus.Client
	if err := client.Do(r.Context(), client.B().Set().Key(c.launchKey(state)).Value(string(raw)).Ex(launchTTL).Build()).Error(); err != nil {
		fail(w, r, http.StatusServiceUnavailable, err)
		return
	}
	// Partitioned, so that it is kept inside the LMS's frame.
	w.Header().Add("Set-Cookie", (&http.Cookie{
		Name: stateCookie, Value: state, Path: "/v1/canvas/", MaxAge: int(launchTTL.Seconds()),
		Secure: true, HttpOnly: true, SameSite: http.SameSiteNoneMode,
	}).String()+"; Partitioned")
	_, launched, _ := c.endpoints()
	query := url.Values{
		"scope": {"openid"}, "response_type": {"id_token"}, "response_mode": {"form_post"}, "prompt": {"none"},
		"client_id": {p.ClientID}, "redirect_uri": {launched}, "login_hint": {in.Get("login_hint")},
		"state": {state}, "nonce": {nonce},
	}
	if hint := in.Get("lti_message_hint"); hint != "" {
		query.Set("lti_message_hint", hint)
	}
	http.Redirect(w, r, p.AuthURL+"?"+query.Encode(), http.StatusFound)
}

// claims are what an id token says about a launch.
type claims struct {
	jwt.RegisteredClaims
	Nonce       string         `json:"nonce"`
	Name        string         `json:"name"`
	Email       string         `json:"email"`
	MessageType string         `json:"https://purl.imsglobal.org/spec/lti/claim/message_type"`
	Version     string         `json:"https://purl.imsglobal.org/spec/lti/claim/version"`
	Deployment  string         `json:"https://purl.imsglobal.org/spec/lti/claim/deployment_id"`
	AZP         string         `json:"azp"`
	Roles       []string       `json:"https://purl.imsglobal.org/spec/lti/claim/roles"`
	Custom      map[string]any `json:"https://purl.imsglobal.org/spec/lti/claim/custom"`
	Context     struct {
		ID    string `json:"id"`
		Label string `json:"label"`
		Title string `json:"title"`
	} `json:"https://purl.imsglobal.org/spec/lti/claim/context"`
	DeepLinking struct {
		ReturnURL string `json:"deep_link_return_url"`
		Data      string `json:"data"`
	} `json:"https://purl.imsglobal.org/spec/lti-dl/claim/deep_linking_settings"`
}

// launch takes the id token of a launch and sends the browser on: a teacher
// placing an activity to the picker, inside the LMS's frame; someone opening
// one to a tab of its own, where they sign in to the platform.
func (c *Canvas) launch(w http.ResponseWriter, r *http.Request) {
	w.Header().Del("X-Frame-Options")
	_ = r.ParseForm()
	state := r.PostForm.Get("state")
	cookie, err := r.Cookie(stateCookie)
	if err != nil || state == "" || cookie.Value != state {
		fail(w, r, http.StatusForbidden, apierr.Forbidden("lti_state", "the browser did not keep the launch's cookie; allow cookies for the platform, or open the activity in a new tab"))
		return
	}
	if refused := r.PostForm.Get("error"); refused != "" {
		fail(w, r, http.StatusForbidden, apierr.Forbidden("lti_refused", "the LMS refused the launch: %s", cmp.Or(r.PostForm.Get("error_description"), refused)))
		return
	}
	target, err := c.launched(r.Context(), state, r.PostForm.Get("id_token"))
	if err != nil {
		fail(w, r, http.StatusForbidden, err)
		return
	}
	http.Redirect(w, r, target, http.StatusFound)
}

func (c *Canvas) launched(ctx context.Context, state, token string) (string, error) {
	client := c.d.Bus.Client
	raw, err := client.Do(ctx, client.B().Getdel().Key(c.launchKey(state)).Build()).ToString()
	if err != nil {
		return "", apierr.Forbidden("lti_state", "the launch expired; start it again")
	}
	var started launch
	if err := json.Unmarshal([]byte(raw), &started); err != nil {
		return "", err
	}
	p, err := store.New(c.d.Pool).GetPlatform(ctx, started.Platform)
	if err != nil {
		return "", err
	}
	keys, err := c.keys(p.JWKSURL)
	if err != nil {
		return "", err
	}
	var said claims
	if _, err := jwt.ParseWithClaims(token, &said, keys.Keyfunc,
		jwt.WithValidMethods([]string{"RS256"}), jwt.WithIssuer(p.Issuer), jwt.WithAudience(p.ClientID),
		jwt.WithExpirationRequired(), jwt.WithIssuedAt(), jwt.WithLeeway(time.Minute),
	); err != nil {
		return "", apierr.Forbidden("lti_token", "the LMS's token is not valid: %v", err)
	}
	if said.Nonce != started.Nonce {
		return "", apierr.Forbidden("lti_token", "the LMS's token is not of this launch")
	}
	if len(said.Audience) > 1 && said.AZP != p.ClientID {
		return "", apierr.Forbidden("lti_token", "the LMS's token is for another tool")
	}
	if said.Version != "1.3.0" || said.Subject == "" || said.Context.ID == "" {
		return "", apierr.Forbidden("lti_token", "the launch is not one of a course in LTI 1.3")
	}
	l := Launch{
		Platform: p.ID, Subject: said.Subject, Name: said.Name, Email: said.Email, Teaches: instructs(said.Roles),
		Context: said.Context.ID, Course: text.Clip(strings.TrimSpace(cmpOr(said.Context.Title, said.Context.Label, said.Context.ID)), 128),
		Deployment: said.Deployment,
	}
	if id, _ := said.Custom["canvas_course_id"].(string); !strings.HasPrefix(id, "$") {
		l.APIID = id
	}
	q := store.New(c.d.Pool)
	switch said.MessageType {
	case "LtiDeepLinkingRequest":
		if !l.Teaches {
			return "", apierr.Forbidden("forbidden", "only instructors place activities")
		}
		l.ReturnURL, l.Data = said.DeepLinking.ReturnURL, said.DeepLinking.Data
	case "LtiResourceLinkRequest":
		activity, _ := said.Custom["activity"].(string)
		id, err := uuid.Parse(activity)
		if err != nil {
			return "", apierr.NotFound("not_found", "the link names no activity of the platform")
		}
		course, err := q.GetCourse(ctx, store.GetCourseParams{PlatformID: p.ID, ContextID: l.Context})
		if err == nil {
			var a store.CanvasActivity
			if a, err = q.GetActivity(ctx, id); err == nil && a.TeamID != course.TeamID {
				err = pgx.ErrNoRows
			}
		}
		if db.IsNotFound(err) {
			return "", apierr.NotFound("not_found", "the activity is not of this course")
		}
		if err != nil {
			return "", err
		}
		l.Activity = &id
	default:
		return "", apierr.BadRequest("lti_message", "the platform does not handle %s", said.MessageType)
	}
	// Someone connected joins the course as what the LMS says they are now.
	err = db.In(ctx, c.d.Pool, func(tx *db.Tx) error {
		person, err := store.New(tx).PersonOf(ctx, store.PersonOfParams{PlatformID: p.ID, Subject: l.Subject})
		if db.IsNotFound(err) {
			return nil
		}
		if err != nil {
			return err
		}
		l.ClaimedBy = &person.UserID
		return c.admit(ctx, tx, p, l, person.UserID)
	})
	if err != nil {
		return "", err
	}
	id := security.Token(16)
	kept, _ := json.Marshal(l)
	if err := client.Do(ctx, client.B().Set().Key(c.launchedKey(id)).Value(string(kept)).Ex(launchedTTL).Build()).Error(); err != nil {
		return "", err
	}
	base := platform.ExternalURL(c.d.Settings)
	if l.ReturnURL != "" {
		return base + "/lti/deep-link/" + id, nil
	}
	return base + "/lti/launches/" + id, nil
}

// instructs tells whether the roles of a launch are those of someone who
// teaches the course.
func instructs(roles []string) bool {
	return slices.ContainsFunc(roles, func(role string) bool {
		for _, teaching := range []string{"#Instructor", "#TeachingAssistant", "#ContentDeveloper", "#Administrator", "/Administrator"} {
			if strings.HasSuffix(role, teaching) {
				return true
			}
		}
		return false
	})
}

// admit has an account join the course of a launch as what the LMS says
// they are there. The first instructor admitted makes its team.
func (c *Canvas) admit(ctx context.Context, tx *db.Tx, p store.CanvasPlatform, l Launch, account uuid.UUID) error {
	u, err := user.Get(ctx, tx, account, false)
	if err != nil {
		return err
	}
	if u.Status != "active" {
		return apierr.Forbidden("account_inactive", "account is not active")
	}
	_, err = c.course(ctx, tx, p, l, u.ID)
	return err
}

// course is the team of the course of a launch, which the account joins.
func (c *Canvas) course(ctx context.Context, tx *db.Tx, p store.CanvasPlatform, l Launch, account uuid.UUID) (store.CanvasCourse, error) {
	q := store.New(tx)
	course, err := q.GetCourse(ctx, store.GetCourseParams{PlatformID: p.ID, ContextID: l.Context})
	switch {
	case db.IsNotFound(err) && !l.Teaches:
		return course, apierr.NotFound("not_found", "the course has no activities of the platform yet")
	case db.IsNotFound(err):
		created, err := c.p.Teams.Create(ctx, tx, l.Course, "A course of "+p.Title, account)
		if err != nil {
			return course, err
		}
		course = store.CanvasCourse{PlatformID: p.ID, ContextID: l.Context, TeamID: created.ID, Title: l.Course, APIID: l.APIID}
		if err := q.AddCourse(ctx, store.AddCourseParams{
			PlatformID: p.ID, ContextID: l.Context, TeamID: created.ID, Title: l.Course, APIID: l.APIID,
		}); err != nil {
			return course, err
		}
		if err := c.d.Audit.Record(ctx, tx, nil, "canvas.course", created.ID.String(), audit.Detail{"title": l.Course}); err != nil {
			return course, err
		}
	case err != nil:
		return course, err
	default:
		if err := q.UpdateCourse(ctx, store.UpdateCourseParams{PlatformID: p.ID, ContextID: l.Context, Title: l.Course, APIID: l.APIID}); err != nil {
			return course, err
		}
	}
	locked, err := c.p.Teams.Lock(ctx, tx, course.TeamID)
	if err != nil {
		return course, err
	}
	enrolled, err := q.EnrollInCourse(ctx, store.EnrollInCourseParams{
		PlatformID: p.ID, ContextID: l.Context, Subject: l.Subject, UserID: account, Teaches: l.Teaches,
	})
	if db.IsNotFound(err) || err == nil && enrolled != account {
		return course, apierr.Conflict("canvas_connected_elsewhere",
			"this LMS participant has already joined the course under another account")
	}
	if err != nil {
		return course, err
	}
	role := "member"
	if l.Teaches {
		role = "admin"
	}
	if err := c.p.Teams.Join(ctx, tx, locked.ID, account, role); err != nil {
		return course, err
	}
	return course, c.scale(ctx, tx, p, course)
}

// scale makes a course's quota what its learners add, when the platform says.
func (c *Canvas) scale(ctx context.Context, tx *db.Tx, p store.CanvasPlatform, course store.CanvasCourse) error {
	// What a platform kept before a dimension was added is that dimension's default.
	each := team.DefaultQuota()
	if err := json.Unmarshal(p.LearnerQuota, &each); err != nil || each.Workspaces == 0 {
		return err
	}
	learners, err := store.New(tx).CountCourseLearners(ctx, store.CountCourseLearnersParams{
		PlatformID: p.ID, ContextID: course.ContextID,
	})
	if err != nil {
		return err
	}
	n := max(learners, 1)
	quota := team.Quota{
		Workspaces: each.Workspaces * n, CPUm: each.CPUm * n, MemoryMB: each.MemoryMB * n, StorageMB: each.StorageMB * n,
		GPU: each.GPU * n, ArchiveMB: each.ArchiveMB * n, BandwidthMbps: each.BandwidthMbps * n,
		Accelerators: map[string]int64{},
	}
	for class, devices := range each.Accelerators {
		quota.Accelerators[class] = devices * n
	}
	return c.p.Teams.SetQuota(ctx, tx, course.TeamID, quota)
}

func cmpOr(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
