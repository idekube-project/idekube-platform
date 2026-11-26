package tests

import (
	"archive/tar"
	"compress/gzip"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
)

const canvasIssuer = "https://canvas.instructure.com"

// lms is an LMS in the manner of Canvas: LTI 1.3 with dynamic registration,
// OAuth for its REST API, and a course with files.
type lms struct {
	*httptest.Server
	key        *rsa.PrivateKey
	mu         sync.Mutex
	registered map[string]any
	// refuses, when set, is the OpenID error the LMS answers launches with.
	refuses string
}

func (e *env) lms() *lms {
	e.t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		e.t.Fatal(err)
	}
	l := &lms{key: key}
	files := map[string]string{"11": "# Intro\n", "12": "print('lab 1')\n"}
	cdn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		_, _ = w.Write([]byte(files[strings.TrimPrefix(r.URL.Path, "/signed/")]))
	}))
	e.t.Cleanup(cdn.Close)
	mux := http.NewServeMux()
	reply := func(w http.ResponseWriter, v any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}
	mux.HandleFunc("GET /api/lti/security/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer reg-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		reply(w, map[string]any{
			"issuer": canvasIssuer, "authorization_endpoint": l.URL + "/api/lti/authorize_redirect",
			"token_endpoint": l.URL + "/login/oauth2/token", "jwks_uri": l.URL + "/api/lti/security/jwks",
			"registration_endpoint": l.URL + "/api/lti/registrations",
			"https://purl.imsglobal.org/spec/lti-platform-configuration": map[string]any{"product_family_code": "canvas"},
		})
	})
	mux.HandleFunc("POST /api/lti/registrations", func(w http.ResponseWriter, r *http.Request) {
		var tool map[string]any
		_ = json.NewDecoder(r.Body).Decode(&tool)
		l.mu.Lock()
		l.registered = tool
		l.mu.Unlock()
		reply(w, map[string]any{"client_id": "10000000000077"})
	})
	mux.HandleFunc("GET /api/lti/security/jwks", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, map[string]any{"keys": []map[string]any{{
			"kty": "RSA", "kid": "lms-1", "alg": "RS256", "use": "sig",
			"n": base64.RawURLEncoding.EncodeToString(key.N.Bytes()),
			"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.E)).Bytes()),
		}}})
	})
	mux.HandleFunc("POST /login/oauth2/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.Form.Get("code") != "good" || r.Form.Get("client_secret") != "api-secret" {
			w.WriteHeader(http.StatusBadRequest)
			reply(w, map[string]string{"error": "invalid_grant"})
			return
		}
		reply(w, map[string]any{"access_token": "api-token", "refresh_token": "api-refresh", "token_type": "Bearer", "expires_in": 3600})
	})
	authorized := func(w http.ResponseWriter, r *http.Request) bool {
		if r.Header.Get("Authorization") != "Bearer api-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return false
		}
		return true
	}
	mux.HandleFunc("GET /api/v1/courses/42/folders", func(w http.ResponseWriter, r *http.Request) {
		if authorized(w, r) {
			reply(w, []map[string]any{{"id": 1, "full_name": "course files"}, {"id": 2, "full_name": "course files/labs"}})
		}
	})
	mux.HandleFunc("GET /api/v1/courses/42/files", func(w http.ResponseWriter, r *http.Request) {
		if authorized(w, r) {
			reply(w, []map[string]any{
				{"id": 11, "folder_id": 1, "display_name": "README.md", "size": len(files["11"])},
				{"id": 12, "folder_id": 2, "display_name": "lab1.py", "size": len(files["12"])},
			})
		}
	})
	mux.HandleFunc("GET /api/v1/files/{id}", func(w http.ResponseWriter, r *http.Request) {
		if authorized(w, r) {
			id := r.PathValue("id")
			if id == "12" {
				reply(w, map[string]any{"url": cdn.URL + "/signed/12", "size": len(files["12"])})
				return
			}
			if id == "big" {
				reply(w, map[string]any{"url": cdn.URL + "/signed/12", "size": 2 << 20})
				return
			}
			reply(w, map[string]any{"url": l.URL + "/files/" + id + "/download", "size": len(files[id])})
		}
	})
	mux.HandleFunc("GET /files/{id}/download", func(w http.ResponseWriter, r *http.Request) {
		if authorized(w, r) {
			_, _ = w.Write([]byte(files[r.PathValue("id")]))
		}
	})
	l.Server = httptest.NewServer(mux)
	e.t.Cleanup(l.Close)
	return l
}

// connect registers the platform with the LMS by hand, with its REST API.
func (e *env) connectLMS(l *lms) string {
	e.t.Helper()
	admin := e.admin()
	e.PATCH("/v1/settings/platform", admin, map[string]any{"external_url": "https://idekube.example.org"})
	expect(e.t, e.turn("canvas", true).status, http.StatusOK)
	added := e.POST("/v1/canvas/platforms", admin, map[string]any{
		"title": "Canvas", "issuer": canvasIssuer, "client_id": "10000000000077", "base_url": l.URL,
		"auth_url": l.URL + "/api/lti/authorize_redirect", "token_url": l.URL + "/login/oauth2/token",
		"jwks_url": l.URL + "/api/lti/security/jwks",
	})
	expect(e.t, added.status, http.StatusCreated, added.body)
	id := added.get("id").(string)
	set := e.PUT("/v1/canvas/platforms/"+id, admin, map[string]any{
		"title": "Canvas", "api_client_id": "api-id", "api_client_secret": "api-secret",
		"learner_quota": map[string]any{"workspaces": 1, "cpu_m": 2000, "memory_mb": 4096, "storage_mb": 4096},
	})
	expect(e.t, set.status, http.StatusOK, set.body)
	return id
}

// person is someone of the course, as the LMS tells.
type person struct {
	sub, name, email string
	roles            []string
}

var (
	teacher = person{"t-1", "Tess Teacher", "tess@school.test", []string{"http://purl.imsglobal.org/vocab/lis/v2/membership#Instructor"}}
	student = person{"s-1", "Stu Student", "stu@school.test", []string{"http://purl.imsglobal.org/vocab/lis/v2/membership#Learner"}}
)

// launch goes through a launch as the browser would: the login, the LMS's
// answer with an id token, and where the platform sends it then. tamper
// changes the token's claims.
func (e *env) launch(l *lms, who person, message string, custom map[string]any, tamper func(jwt.MapClaims)) response {
	e.t.Helper()
	query := url.Values{"iss": {canvasIssuer}, "client_id": {"10000000000077"}, "login_hint": {who.sub}}
	login, _ := http.NewRequestWithContext(e.ctx, http.MethodGet, e.server.URL+"/v1/canvas/login?"+query.Encode(), nil)
	started, err := e.client.Do(login)
	if err != nil {
		e.t.Fatal(err)
	}
	_ = started.Body.Close()
	expect(e.t, started.StatusCode, http.StatusFound)
	sent, _ := url.Parse(started.Header.Get("Location"))
	expect(e.t, strings.HasPrefix(started.Header.Get("Location"), l.URL+"/api/lti/authorize_redirect?"), true)
	claims := jwt.MapClaims{
		"iss": canvasIssuer, "aud": "10000000000077", "sub": who.sub, "iat": time.Now().Unix(),
		"exp": time.Now().Add(5 * time.Minute).Unix(), "nonce": sent.Query().Get("nonce"),
		"name": who.name, "email": who.email,
		"https://purl.imsglobal.org/spec/lti/claim/message_type":  message,
		"https://purl.imsglobal.org/spec/lti/claim/version":       "1.3.0",
		"https://purl.imsglobal.org/spec/lti/claim/deployment_id": "1:abc",
		"https://purl.imsglobal.org/spec/lti/claim/roles":         who.roles,
		"https://purl.imsglobal.org/spec/lti/claim/context":       map[string]any{"id": "ctx-1", "title": "Intro to Programming", "label": "INTRO"},
		"https://purl.imsglobal.org/spec/lti/claim/custom":        custom,
		"https://purl.imsglobal.org/spec/lti-dl/claim/deep_linking_settings": map[string]any{
			"deep_link_return_url": l.URL + "/courses/42/deep_linking_response", "data": "opaque",
		},
	}
	if tamper != nil {
		tamper(claims)
	}
	token := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
	token.Header["kid"] = "lms-1"
	signed, err := token.SignedString(l.key)
	if err != nil {
		e.t.Fatal(err)
	}
	form := url.Values{"state": {sent.Query().Get("state")}, "id_token": {signed}}
	if l.refuses != "" {
		form = url.Values{"state": {sent.Query().Get("state")}, "error": {l.refuses}, "error_description": {"The launch has either expired or already been consumed"}}
	}
	request, _ := http.NewRequestWithContext(e.ctx, http.MethodPost, e.server.URL+"/v1/canvas/launch", strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for _, cookie := range started.Cookies() {
		request.AddCookie(cookie)
	}
	landed, err := e.client.Do(request)
	if err != nil {
		e.t.Fatal(err)
	}
	raw, _ := io.ReadAll(landed.Body)
	_ = landed.Body.Close()
	return response{status: landed.StatusCode, header: landed.Header, body: string(raw)}
}

// page reads what a browser would be shown at path.
func (e *env) page(path string) response {
	e.t.Helper()
	request, _ := http.NewRequestWithContext(e.ctx, http.MethodGet, e.server.URL+path, nil)
	shown, err := e.client.Do(request)
	if err != nil {
		e.t.Fatal(err)
	}
	raw, _ := io.ReadAll(shown.Body)
	_ = shown.Body.Close()
	return response{status: shown.StatusCode, header: shown.Header, body: string(raw)}
}

// landed is where a launch sends the browser: the picker or the activity's
// launch, by a link that signs no one in.
func (e *env) landed(launched response, page string) string {
	e.t.Helper()
	expect(e.t, launched.status, http.StatusFound, launched.body)
	target, _ := url.Parse(launched.header.Get("Location"))
	expect(e.t, strings.HasPrefix(target.Path, page), true, target)
	expect(e.t, target.RawQuery, "")
	return strings.TrimPrefix(target.Path, page)
}

func TestPlugins_CanvasLMSRegistersDynamically(t *testing.T) {
	extended(t)
	e := setup(t)
	l := e.lms()
	admin := e.admin()
	e.PATCH("/v1/settings/platform", admin, map[string]any{"external_url": "https://idekube.example.org"})
	e.turn("canvas", true)
	link := e.POST("/v1/canvas/registrations", admin, nil)
	expect(t, link.status, http.StatusOK, link.body)
	pasted, _ := url.Parse(link.get("url").(string))
	register := func() response {
		query := pasted.Query()
		query.Set("openid_configuration", l.URL+"/api/lti/security/openid-configuration")
		query.Set("registration_token", "reg-token")
		return e.page("/v1/canvas/register?" + query.Encode())
	}
	registered := register()
	expect(t, registered.status, http.StatusOK, registered.body)
	expect(t, registered.header.Get("X-Frame-Options"), "")
	expect(t, strings.Contains(registered.body.(string), "org.imsglobal.lti.close"), true)
	platforms := e.GET("/v1/canvas/platforms", admin)
	expect(t, platforms.get(0, "client_id").(string), "10000000000077")
	expect(t, platforms.get(0, "base_url").(string), l.URL)
	l.mu.Lock()
	tool := l.registered
	l.mu.Unlock()
	expect(t, tool["jwks_uri"].(string), "https://idekube.example.org/v1/canvas/jwks")
	expect(t, tool["initiate_login_uri"].(string), "https://idekube.example.org/v1/canvas/login")
	expect(t, register().status, http.StatusBadRequest)
}

func TestPlugins_CanvasTeacherPlacesActivityAndStudentWorks(t *testing.T) {
	extended(t)
	e := setup(t)
	e.bucket()
	l := e.lms()
	e.connectLMS(l)
	template := e.template()

	asTeacher, asStudent := e.user("tess"), e.user("stu")

	// The teacher places an activity from the course, once connected.
	id := e.landed(e.launch(l, teacher, "LtiDeepLinkingRequest", map[string]any{"canvas_course_id": "42"}, nil), "/lti/deep-link/")
	session := "/v1/canvas/deep-links/" + id
	opened := e.GET(session, nil)
	expect(t, opened.get("course").(string), "Intro to Programming")
	expect(t, opened.get("connected").(bool), false)
	expect(t, e.GET(session+"/templates", nil).get("code").(string), "canvas_not_connected")
	launch := e.GET("/v1/canvas/launches/"+id, asTeacher)
	expect(t, launch.get("connected").(string), "none", launch.body)
	expect(t, launch.get("placing").(bool), true)
	connected := e.POST("/v1/canvas/launches/"+id+"/connect", asTeacher, nil)
	expect(t, connected.status, http.StatusOK, connected.body)
	expect(t, connected.get("connected").(string), "you")
	// Connected to one account, the teacher cannot be connected to another.
	expect(t, e.POST("/v1/canvas/launches/"+id+"/connect", asStudent, nil).get("code").(string), "canvas_connected_elsewhere")
	opened = e.GET(session, nil)
	expect(t, opened.get("connected").(bool), true)
	expect(t, opened.get("authorized").(bool), false)
	expect(t, e.GET(session+"/templates", nil).status, http.StatusOK)
	expect(t, e.GET(session+"/files", nil).get("code").(string), "lms_unauthorized")
	// A teacher who declines is told so, and can ask again.
	declined, _ := url.Parse(e.POST(session+"/authorize", nil, nil).get("url").(string))
	refused := e.page("/v1/canvas/oauth/callback?state=" + url.QueryEscape(declined.Query().Get("state")) + "&error=access_denied&error_description=The+user+denied+access")
	expect(t, strings.Contains(refused.body.(string), "Not allowed: the LMS refused: The user denied access"), true, refused.body)
	started := e.POST(session+"/authorize", nil, nil)
	asked, _ := url.Parse(started.get("url").(string))
	expect(t, asked.Path, "/login/oauth2/auth")
	allowed := e.page("/v1/canvas/oauth/callback?state=" + url.QueryEscape(asked.Query().Get("state")) + "&code=good")
	expect(t, strings.Contains(allowed.body.(string), "<p>Allowed."), true, allowed.body)
	listed := e.GET(session+"/files", nil)
	expect(t, listed.status, http.StatusOK, listed.body)
	expect(t, listed.get(1, "path").(string), "labs/lab1.py")
	placed := e.POST(session, nil, map[string]any{
		"title": "Lab 1", "template_id": template, "cpu_m": 500, "memory_mb": 1024, "files": listed.body,
	})
	expect(t, placed.status, http.StatusOK, placed.body)
	expect(t, placed.get("return_url").(string), l.URL+"/courses/42/deep_linking_response")
	// The picker's link is spent.
	expect(t, e.GET(session, nil).status, http.StatusNotFound)

	// The LMS checks the answer against the platform's keys.
	keys := e.GET("/v1/canvas/jwks", nil).get("keys").([]any)
	key := keys[0].(map[string]any)
	n, _ := base64.RawURLEncoding.DecodeString(key["n"].(string))
	public := &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: 65537}
	answer := jwt.MapClaims{}
	if _, err := jwt.ParseWithClaims(placed.get("jwt").(string), answer, func(*jwt.Token) (any, error) { return public, nil },
		jwt.WithAudience(canvasIssuer), jwt.WithIssuer("10000000000077")); err != nil {
		t.Fatal(err)
	}
	expect(t, answer["https://purl.imsglobal.org/spec/lti-dl/claim/data"].(string), "opaque")
	item := answer["https://purl.imsglobal.org/spec/lti-dl/claim/content_items"].([]any)[0].(map[string]any)
	activity := item["custom"].(map[string]any)["activity"].(string)
	e.work()

	// A student opens it, signs in to the platform and connects.
	id = e.landed(e.launch(l, student, "LtiResourceLinkRequest", map[string]any{"activity": activity}, nil), "/lti/launches/")
	expect(t, e.GET("/v1/canvas/activities/"+activity, asStudent).status, http.StatusNotFound)
	launch = e.GET("/v1/canvas/launches/"+id, asStudent)
	expect(t, launch.get("connected").(string), "none", launch.body)
	expect(t, launch.get("activity"), nil)
	connected = e.POST("/v1/canvas/launches/"+id+"/connect", asStudent, nil)
	expect(t, connected.status, http.StatusOK, connected.body)
	expect(t, connected.get("activity").(string), activity)
	seen := e.GET("/v1/canvas/activities/"+activity, asStudent)
	expect(t, seen.get("state").(string), "ready", seen.body)
	expect(t, seen.get("teaches").(bool), false)
	expect(t, seen.get("workspace"), nil)
	team := seen.get("team_id").(string)
	expect(t, e.GET("/v1/teams/"+team, asStudent).get("usage", "quota", "workspaces").(json.Number).String(), "1")
	started = e.POST("/v1/canvas/activities/"+activity+"/workspace", asStudent, nil)
	expect(t, started.status, http.StatusOK, started.body)
	ws := started.get("workspace", "id").(string)
	expect(t, started.get("workspace", "cpu_m").(json.Number).String(), "500")
	expect(t, e.POST("/v1/canvas/activities/"+activity+"/workspace", asStudent, nil).get("workspace", "id").(string), ws)
	expect(t, e.POST("/v1/workspaces", asStudent, map[string]any{"name": "mine", "template_id": template, "team_id": team}).get("code").(string),
		"course_activity_only")

	// Its sidecar fetches the course files.
	e.reconcile()
	cfg := e.sidecar(e.local, ws)
	expect(t, len(cfg.Provision), 1)
	expect(t, cfg.Provision[0].Dir, "intro-to-programming/lab-1")
	signed, err := ask[*workerv1.BlobURL](e, e.ctx, e.local, &workerv1.Blob{Workspace: ws, AccessToken: e.accessToken(ws), Blob: cfg.Provision[0].GetFetch().Blob})
	if err != nil {
		t.Fatal(err)
	}
	request, _ := http.NewRequestWithContext(e.ctx, http.MethodGet, signed.Url, nil)
	fetched, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	unzipped, err := gzip.NewReader(fetched.Body)
	if err != nil {
		t.Fatal(err)
	}
	archive := tar.NewReader(unzipped)
	contents := map[string]string{}
	for header, err := archive.Next(); err == nil; header, err = archive.Next() {
		raw, _ := io.ReadAll(archive)
		contents[header.Name] = string(raw)
	}
	_ = fetched.Body.Close()
	expect(t, contents["labs/lab1.py"], "print('lab 1')\n", contents)
	expect(t, contents["README.md"], "# Intro\n")

	// The teacher may help in it.
	expect(t, e.GET("/v1/workspaces/"+ws, asTeacher).status, http.StatusOK)

	// Connected, the student is let in by the next launch; disconnected,
	// they stay in the course, and the next launch asks to connect again.
	id = e.landed(e.launch(l, student, "LtiResourceLinkRequest", map[string]any{"activity": activity}, nil), "/lti/launches/")
	expect(t, e.GET("/v1/canvas/launches/"+id, asStudent).get("activity").(string), activity)
	connections := e.GET("/v1/canvas/connections", asStudent)
	expect(t, connections.get(0, "name").(string), "Stu Student", connections.body)
	expect(t, e.DELETE("/v1/canvas/connections/"+connections.get(0, "platform_id").(string)+"/"+student.sub, asStudent).status, http.StatusNoContent)
	expect(t, e.GET("/v1/canvas/launches/"+id, asStudent).get("connected").(string), "none")
	expect(t, e.GET("/v1/canvas/activities/"+activity, asStudent).status, http.StatusOK)

	// Another platform account cannot claim a spent launch ID or hijack an already-enrolled LMS student's quota slot.
	outsider := e.user("outsider")
	expect(t, e.POST("/v1/canvas/launches/"+id+"/connect", outsider, nil).get("code").(string), "canvas_connected_elsewhere")
	freshID := e.landed(e.launch(l, student, "LtiResourceLinkRequest", map[string]any{"activity": activity}, nil), "/lti/launches/")
	expect(t, e.POST("/v1/canvas/launches/"+freshID+"/connect", outsider, nil).get("code").(string), "canvas_connected_elsewhere")
	expect(t, e.GET("/v1/teams/"+team, asStudent).get("usage", "quota", "workspaces").(json.Number).String(), "1")

	// Underreporting file size in the placement payload cannot bypass MaxFilesMB during bundling.
	expect(t, e.PATCH("/v1/settings/canvas", e.admin(), map[string]any{"max_files_mb": 1}).status, http.StatusOK)
	oversizeDL := e.landed(e.launch(l, teacher, "LtiDeepLinkingRequest", map[string]any{"canvas_course_id": "42"}, nil), "/lti/deep-link/")
	oversizePlaced := e.POST("/v1/canvas/deep-links/"+oversizeDL, nil, map[string]any{
		"title": "Oversize Lab", "template_id": template, "cpu_m": 500, "memory_mb": 1024,
		"files": []map[string]any{{"id": "big", "path": "big.bin", "size": 0}},
	})
	expect(t, oversizePlaced.status, http.StatusOK, oversizePlaced.body)
	oversizeClaims := jwt.MapClaims{}
	_, _, _ = jwt.NewParser().ParseUnverified(oversizePlaced.get("jwt").(string), oversizeClaims)
	oversizeActivity := oversizeClaims["https://purl.imsglobal.org/spec/lti-dl/claim/content_items"].([]any)[0].(map[string]any)["custom"].(map[string]any)["activity"].(string)
	e.work()
	expect(t, e.GET("/v1/canvas/activities/"+oversizeActivity, asTeacher).get("state").(string), "failed")
}

func TestPlugins_CanvasLaunchTakenOnlyAsSigned(t *testing.T) {
	extended(t)
	e := setup(t)
	l := e.lms()
	e.connectLMS(l)
	for name, tamper := range map[string]func(jwt.MapClaims){
		"another nonce":    func(c jwt.MapClaims) { c["nonce"] = "replayed" },
		"another audience": func(c jwt.MapClaims) { c["aud"] = "someone-else" },
		"expired":          func(c jwt.MapClaims) { c["exp"] = time.Now().Add(-time.Hour).Unix() },
		"another version":  func(c jwt.MapClaims) { c["https://purl.imsglobal.org/spec/lti/claim/version"] = "1.1" },
	} {
		landed := e.launch(l, teacher, "LtiDeepLinkingRequest", nil, tamper)
		if landed.status != http.StatusForbidden {
			t.Errorf("%s: %d %v", name, landed.status, landed.body)
		}
	}
	// A learner cannot place activities, nor reach a course that has none.
	expect(t, e.launch(l, student, "LtiDeepLinkingRequest", nil, nil).status, http.StatusForbidden)
	// The LMS's own refusal is what the person is told.
	l.refuses = "launch_no_longer_valid"
	refused := e.launch(l, teacher, "LtiDeepLinkingRequest", nil, nil)
	expect(t, refused.status, http.StatusForbidden)
	expect(t, strings.Contains(refused.body.(string), "expired or already been consumed"), true, refused.body)
}
