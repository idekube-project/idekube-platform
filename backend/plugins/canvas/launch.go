package canvas

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"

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
	userstore "github.com/idekube-project/idekube-platform/backend/modules/user/store"
	"github.com/idekube-project/idekube-platform/backend/plugins/canvas/store"
)

const (
	// A launch has this long between its login and its id token.
	launchTTL = 10 * time.Minute
	// A teacher has this long to place what they chose.
	deepLinkTTL = time.Hour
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

// DeepLink is a teacher placing an activity, between the launch and the answer.
type DeepLink struct {
	Platform   uuid.UUID `json:"platform"`
	Team       uuid.UUID `json:"team"`
	User       uuid.UUID `json:"user"`
	Course     string    `json:"course"`
	ReturnURL  string    `json:"return_url"`
	Data       string    `json:"data,omitempty"`
	Deployment string    `json:"deployment"`
}

func (c *Canvas) launchKey(state string) string { return c.d.Bus.Key("canvas", "launch", state) }
func (c *Canvas) deepLinkKey(id string) string  { return c.d.Bus.Key("canvas", "deeplink", id) }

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

// launch takes the id token of a launch: whoever it names is signed in,
// joins the course's team, and lands where the launch leads.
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
	var l launch
	if err := json.Unmarshal([]byte(raw), &l); err != nil {
		return "", err
	}
	p, err := store.New(c.d.Pool).GetPlatform(ctx, l.Platform)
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
	if said.Nonce != l.Nonce {
		return "", apierr.Forbidden("lti_token", "the LMS's token is not of this launch")
	}
	if len(said.Audience) > 1 && said.AZP != p.ClientID {
		return "", apierr.Forbidden("lti_token", "the LMS's token is for another tool")
	}
	if said.Version != "1.3.0" || said.Subject == "" || said.Context.ID == "" {
		return "", apierr.Forbidden("lti_token", "the launch is not one of a course in LTI 1.3")
	}
	var target string
	err = db.In(ctx, c.d.Pool, func(tx *db.Tx) error {
		u, err := c.account(ctx, tx, p, said)
		if err != nil {
			return err
		}
		course, err := c.course(ctx, tx, p, said, u)
		if err != nil {
			return err
		}
		ticket, err := c.p.Auth.SignIn(ctx, tx, u, "canvas")
		if err != nil {
			return err
		}
		base := platform.ExternalURL(c.d.Settings)
		switch said.MessageType {
		case "LtiDeepLinkingRequest":
			if !instructs(said.Roles) {
				return apierr.Forbidden("forbidden", "only instructors place activities")
			}
			id := security.Token(16)
			session, _ := json.Marshal(DeepLink{
				Platform: p.ID, Team: course.TeamID, User: u.ID, Course: course.Title,
				ReturnURL: said.DeepLinking.ReturnURL, Data: said.DeepLinking.Data, Deployment: said.Deployment,
			})
			if err := client.Do(ctx, client.B().Set().Key(c.deepLinkKey(id)).Value(string(session)).Ex(deepLinkTTL).Build()).Error(); err != nil {
				return err
			}
			target = base + "/lti/deep-link/" + id + "?" + url.Values{"ticket": {ticket}}.Encode()
		case "LtiResourceLinkRequest":
			activity, _ := said.Custom["activity"].(string)
			id, err := uuid.Parse(activity)
			if err != nil {
				return apierr.NotFound("not_found", "the link names no activity of the platform")
			}
			a, err := store.New(tx).GetActivity(ctx, id)
			if db.IsNotFound(err) || err == nil && a.TeamID != course.TeamID {
				return apierr.NotFound("not_found", "the activity is not of this course")
			}
			if err != nil {
				return err
			}
			target = base + "/lti/activities/" + id.String() + "?" + url.Values{"ticket": {ticket}}.Encode()
		default:
			return apierr.BadRequest("lti_message", "the platform does not handle %s", said.MessageType)
		}
		return nil
	})
	return target, err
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

var unsafe = regexp.MustCompile(`[^A-Za-z0-9._@-]+`)

// account is who a launch names: the account linked to their identity on the
// LMS, or a new one when the platform makes them.
func (c *Canvas) account(ctx context.Context, tx *db.Tx, p store.CanvasPlatform, said claims) (userstore.User, error) {
	provider := "canvas:" + p.ID.String()
	u, ok, err := user.Identified(ctx, tx, provider, said.Subject)
	switch {
	case err != nil:
		return u, err
	case ok && u.Status != "active":
		return u, apierr.Forbidden("account_inactive", "account is not active")
	case ok:
		return u, nil
	case !p.AutoCreate:
		return u, apierr.Forbidden("lti_no_account", "no account is linked to this person; ask an administrator of the platform")
	}
	base := strings.Trim(unsafe.ReplaceAllString(said.Email, "-"), "-._@")
	if base == "" {
		base = "lms-" + strings.ToLower(unsafe.ReplaceAllString(said.Subject, ""))
	}
	base = text.Clip(base, 56)
	in := user.UserCreate{Username: base, DisplayName: text.Clip(said.Name, 128)}
	if said.Email != "" {
		in.Email = api.Some(said.Email)
	}
	for n := 2; ; n++ {
		taken, err := user.ByUsername(ctx, tx, in.Username)
		if err != nil {
			return u, err
		}
		if taken == nil {
			break
		}
		in.Username = fmt.Sprintf("%s-%d", base, n)
	}
	if err := user.Validate(in); err != nil {
		in.Email = api.Nullable[string]{}
	}
	if u, err = c.p.Users.Create(ctx, tx, nil, in); err != nil {
		return u, err
	}
	return u, user.Identify(ctx, tx, provider, said.Subject, u.ID)
}

// course is the team of the course of a launch, which the person joins as
// what they are there. The first instructor to launch from it makes it.
func (c *Canvas) course(ctx context.Context, tx *db.Tx, p store.CanvasPlatform, said claims, u userstore.User) (store.CanvasCourse, error) {
	q := store.New(tx)
	title := text.Clip(strings.TrimSpace(cmpOr(said.Context.Title, said.Context.Label, said.Context.ID)), 128)
	apiID, _ := said.Custom["canvas_course_id"].(string)
	if strings.HasPrefix(apiID, "$") {
		apiID = ""
	}
	course, err := q.GetCourse(ctx, store.GetCourseParams{PlatformID: p.ID, ContextID: said.Context.ID})
	teaches := instructs(said.Roles)
	switch {
	case db.IsNotFound(err) && !teaches:
		return course, apierr.NotFound("not_found", "the course has no activities of the platform yet")
	case db.IsNotFound(err):
		created, err := c.p.Teams.Create(ctx, tx, title, "A course of "+p.Title, u.ID)
		if err != nil {
			return course, err
		}
		course = store.CanvasCourse{PlatformID: p.ID, ContextID: said.Context.ID, TeamID: created.ID, Title: title, APIID: apiID}
		if err := q.AddCourse(ctx, store.AddCourseParams{
			PlatformID: p.ID, ContextID: said.Context.ID, TeamID: created.ID, Title: title, APIID: apiID,
		}); err != nil {
			return course, err
		}
		if err := c.d.Audit.Record(ctx, tx, nil, "canvas.course", created.ID.String(), audit.Detail{"title": title}); err != nil {
			return course, err
		}
	case err != nil:
		return course, err
	default:
		if err := q.UpdateCourse(ctx, store.UpdateCourseParams{PlatformID: p.ID, ContextID: said.Context.ID, Title: title, APIID: apiID}); err != nil {
			return course, err
		}
	}
	locked, err := c.p.Teams.Lock(ctx, tx, course.TeamID)
	if err != nil {
		return course, err
	}
	role := "member"
	if teaches {
		role = "admin"
	}
	if err := c.p.Teams.Join(ctx, tx, locked.ID, u.ID, role); err != nil {
		return course, err
	}
	return course, c.scale(ctx, tx, p, locked.ID)
}

// scale makes a course's quota what its learners add, when the platform says.
func (c *Canvas) scale(ctx context.Context, tx *db.Tx, p store.CanvasPlatform, id uuid.UUID) error {
	// What a platform kept before a dimension was added is that dimension's default.
	each := team.DefaultQuota()
	if err := json.Unmarshal(p.LearnerQuota, &each); err != nil || each.Workspaces == 0 {
		return err
	}
	learners, err := c.p.Teams.Members(ctx, tx, id, "member")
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
	return c.p.Teams.SetQuota(ctx, tx, id, quota)
}

func cmpOr(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
