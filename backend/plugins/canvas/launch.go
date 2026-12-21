package canvas

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"html/template"
	"net"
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
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/logging"
	"github.com/idekube-project/idekube-platform/backend/core/outbound"
	"github.com/idekube-project/idekube-platform/backend/core/platform"
	"github.com/idekube-project/idekube-platform/backend/core/security"
	"github.com/idekube-project/idekube-platform/backend/core/text"
	"github.com/idekube-project/idekube-platform/backend/modules/user"
	"github.com/idekube-project/idekube-platform/backend/plugins/canvas/store"
)

const maxLaunchBodyBytes = 128 << 10

var launchReadDeadline = 15 * time.Second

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
	Kind     LaunchKind `json:"kind,omitempty"`
	Platform uuid.UUID  `json:"platform"`
	Subject  string     `json:"subject"`
	Name     string     `json:"name"`
	Email    string     `json:"email"`
	Teaches  bool       `json:"teaches"`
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

// parseLaunchForm bounds read time and body size on unauthenticated LTI form endpoints.
func parseLaunchForm(w http.ResponseWriter, r *http.Request) error {
	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Now().Add(launchReadDeadline))
	defer func() { _ = rc.SetReadDeadline(time.Time{}) }()
	if r.Body != nil {
		r.Body = http.MaxBytesReader(w, r.Body, maxLaunchBodyBytes)
	}
	err := r.ParseForm()
	if err == nil {
		return nil
	}
	if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
		fail(w, r, http.StatusRequestEntityTooLarge, apierr.New(http.StatusRequestEntityTooLarge, "request_entity_too_large", "the launch request is too large"))
		return err
	}
	if ne, ok := errors.AsType[net.Error](err); ok && ne.Timeout() {
		fail(w, r, http.StatusRequestTimeout, apierr.New(http.StatusRequestTimeout, "timeout", "the launch request timed out"))
		return err
	}
	fail(w, r, http.StatusBadRequest, apierr.Invalid("invalid launch form"))
	return err
}

// validReturnURL verifies that rawReturn is an http(s) URL without credentials
// or control characters sharing the exact origin of the registered LMS baseURL.
func validReturnURL(baseRaw, rawReturn string) (string, bool) {
	trimmed := strings.TrimSpace(rawReturn)
	if trimmed == "" {
		return "", false
	}
	for _, r := range trimmed {
		if r < 0x20 || r == 0x7f {
			return "", false
		}
	}
	base, err := url.Parse(strings.TrimSpace(baseRaw))
	if err != nil || (base.Scheme != "http" && base.Scheme != "https") || base.Hostname() == "" {
		return "", false
	}
	cand, err := url.Parse(trimmed)
	if err != nil || cand.Opaque != "" || (cand.Scheme != "http" && cand.Scheme != "https") || cand.Hostname() == "" || cand.User != nil {
		return "", false
	}
	if !outbound.SameOrigin(base, cand) {
		return "", false
	}
	return cand.String(), true
}

// login answers the LMS's third-party initiated login: it sends the browser
// to the LMS to authenticate, bound to it by a cookie that its frame keeps.
func (c *Canvas) login(w http.ResponseWriter, r *http.Request) {
	w.Header().Del("X-Frame-Options")
	if err := parseLaunchForm(w, r); err != nil {
		return
	}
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
	if err := parseLaunchForm(w, r); err != nil {
		return
	}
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
		logging.For("canvas").WarnContext(ctx, "LTI launch verification failed", "platform", p.ID, "error", err)
		return "", apierr.Forbidden("lti_token", "could not verify the launch from your LMS; try launching again")
	}
	if said.Nonce != started.Nonce {
		return "", apierr.Forbidden("lti_token", "could not verify the launch from your LMS; try launching again")
	}
	if len(said.Audience) > 1 && said.AZP != p.ClientID {
		return "", apierr.Forbidden("lti_token", "this LMS launch is not configured for this platform")
	}
	if said.Version != "1.3.0" || said.Subject == "" || said.Context.ID == "" {
		return "", apierr.Forbidden("lti_token", "this activity must be launched from a course in your LMS")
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
		retURL, ok := validReturnURL(p.BaseURL, said.DeepLinking.ReturnURL)
		if !ok {
			return "", apierr.Forbidden("lti_token", "the LMS deep-linking return URL does not match the registered LMS")
		}
		l.Kind = LaunchDeepLink
		l.ReturnURL, l.Data = retURL, said.DeepLinking.Data
	case "LtiResourceLinkRequest":
		activity, _ := said.Custom["activity"].(string)
		id, err := uuid.Parse(activity)
		if err != nil {
			return "", apierr.NotFound("not_found", "the link names no activity of the platform")
		}
		a, err := q.GetActivity(ctx, id)
		if err == nil && (a.PlatformID != p.ID || a.ContextID != l.Context) {
			err = pgx.ErrNoRows
		}
		if db.IsNotFound(err) {
			return "", apierr.NotFound("not_found", "the activity is not of this course")
		}
		if err != nil {
			return "", err
		}
		l.Kind = LaunchResourceLink
		l.Activity = &id
	default:
		logging.For("canvas").WarnContext(ctx, "unsupported LTI launch message type", "platform", p.ID, "message_type", said.MessageType)
		return "", apierr.BadRequest("lti_message", "this LMS launch type is not supported")
	}
	// Someone connected records their course participation; instructors also
	// join the course's bound team as admins, while learners choose their team
	// when starting a workspace.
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
	if l.kind() == LaunchDeepLink {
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

// admit records an account's participation in the course of a launch.
// Instructors create or update the course and become admins of any shared team
// bound to it; learners only enroll and choose a team when starting an activity.
func (c *Canvas) admit(ctx context.Context, tx *db.Tx, p store.CanvasPlatform, l Launch, account uuid.UUID) error {
	u, err := user.Get(ctx, tx, account, false)
	if err != nil {
		return err
	}
	if u.Status != "active" {
		return apierr.Forbidden("account_inactive", "account is not active")
	}
	q := store.New(tx)
	course, courseErr := q.GetCourse(ctx, store.GetCourseParams{PlatformID: p.ID, ContextID: l.Context})
	if db.IsNotFound(courseErr) && !l.Teaches {
		return apierr.NotFound("not_found", "the course has no activities of the platform yet")
	}
	if courseErr != nil && !db.IsNotFound(courseErr) {
		return courseErr
	}
	// Lock the bound team before writing plugin rows to follow platform lock order.
	var boundTeam *uuid.UUID
	if courseErr == nil && l.Teaches && course.ActiveTeamID != nil {
		locked, err := c.p.Teams.Lock(ctx, tx, *course.ActiveTeamID)
		if err == nil && locked.PersonalUserID == nil {
			boundTeam = &locked.ID
		} else if err != nil && !apierr.IsNotFound(err) {
			return err
		}
	}
	if db.IsNotFound(courseErr) {
		if _, err := q.SaveCourse(ctx, store.SaveCourseParams{
			PlatformID: p.ID, ContextID: l.Context, Title: l.Course, APIID: l.APIID,
		}); err != nil {
			return err
		}
	} else if course.Title != l.Course || (l.APIID != "" && course.APIID != l.APIID) {
		if err := q.UpdateCourse(ctx, store.UpdateCourseParams{
			PlatformID: p.ID, ContextID: l.Context, Title: l.Course, APIID: l.APIID,
		}); err != nil {
			return err
		}
	}
	enrolled, err := q.EnrollInCourse(ctx, store.EnrollInCourseParams{
		PlatformID: p.ID, ContextID: l.Context, Subject: l.Subject, UserID: u.ID, Teaches: l.Teaches,
	})
	if db.IsNotFound(err) || err == nil && enrolled != u.ID {
		return apierr.Conflict("canvas_connected_elsewhere",
			"this LMS participant has already joined the course under another account")
	}
	if err != nil {
		return err
	}
	if boundTeam != nil {
		return c.p.Teams.Join(ctx, tx, *boundTeam, u.ID, "admin")
	}
	return nil
}

func cmpOr(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
