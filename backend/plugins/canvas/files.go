package canvas

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/valkey-io/valkey-go"
	"golang.org/x/oauth2"

	"github.com/idekube-project/idekube-platform/backend/core/api"
	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/logging"
	"github.com/idekube-project/idekube-platform/backend/core/platform"
	"github.com/idekube-project/idekube-platform/backend/core/security"
	"github.com/idekube-project/idekube-platform/backend/plugins/canvas/store"
)

// The REST API of an LMS is reached with what a teacher allowed: the files
// of their courses. Only Canvas's is spoken.

func (c *Canvas) authorizeKey(state string) string { return c.d.Bus.Key("canvas", "authorize", state) }

// grant is what an authorization in progress remembers.
type grant struct {
	User     uuid.UUID `json:"user"`
	Platform uuid.UUID `json:"platform"`
	Verifier string    `json:"verifier"`
	Browser  string    `json:"browser"`
}

func (c *Canvas) oauth(p store.CanvasPlatform) (*oauth2.Config, error) {
	if p.APIClientID == "" || p.APIClientSecret == nil {
		return nil, apierr.Conflict("lms_api_unset", "the platform has no developer key for the REST API of %s", p.Title)
	}
	secret, err := c.d.Signer.Open(p.APIClientSecret)
	if err != nil {
		return nil, err
	}
	return &oauth2.Config{
		ClientID: p.APIClientID, ClientSecret: string(secret),
		RedirectURL: platform.ExternalURL(c.d.Settings) + "/v1/canvas/oauth/callback",
		Endpoint: oauth2.Endpoint{
			AuthURL: p.BaseURL + "/login/oauth2/auth", TokenURL: p.BaseURL + "/login/oauth2/token",
			AuthStyle: oauth2.AuthStyleInParams,
		},
	}, nil
}

// authorization starts a teacher's allowing the platform to read their files,
// bound to the browser via api.Flow and protected by PKCE.
func (c *Canvas) authorization(ctx context.Context, user uuid.UUID, p store.CanvasPlatform) (string, http.Cookie, error) {
	external, err := platform.RequireExternalURL(c.d.Settings)
	if err != nil {
		return "", http.Cookie{}, err
	}
	config, err := c.oauth(p)
	if err != nil {
		return "", http.Cookie{}, err
	}
	cookie, bound := api.Flow(external, 10*time.Minute)
	state, verifier := security.Token(24), security.Token(48)
	raw, _ := json.Marshal(grant{User: user, Platform: p.ID, Verifier: verifier, Browser: bound})
	valkeyClient := c.d.Bus.Client
	if err := valkeyClient.Do(ctx, valkeyClient.B().Set().Key(c.authorizeKey(state)).Value(string(raw)).Ex(10*time.Minute).Build()).Error(); err != nil {
		return "", http.Cookie{}, err
	}
	return config.AuthCodeURL(state, oauth2.S256ChallengeOption(verifier)), cookie, nil
}

var authorized = template.Must(template.New("authorized").Parse(`<!doctype html>
<html><head><meta charset="utf-8"><title>IDEKube</title></head>
<body style="font-family:sans-serif;padding:2rem"><p>{{.Message}}</p>
<script>window.opener && window.opener.postMessage({source: "idekube-canvas", authorized: {{.OK}}}, "*"); window.close()</script>
</body></html>`))

// callback ends an authorization, in the window the teacher opened for it.
func (c *Canvas) callback(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	browser := ""
	if cookie, err := r.Cookie(api.FlowCookie); err == nil {
		browser = cookie.Value
	}
	err := c.authorized(r.Context(), r.URL.Query(), browser)
	page := struct {
		Message string
		OK      bool
	}{"Allowed. You may close this window.", true}
	if err != nil {
		logging.For("canvas").WarnContext(r.Context(), "an authorization failed", "error", err)
		page.Message, page.OK = "Not allowed: "+err.Error(), false
	}
	_ = authorized.Execute(w, page)
}

func (c *Canvas) authorized(ctx context.Context, answer url.Values, browser string) error {
	valkeyClient := c.d.Bus.Client
	state := answer.Get("state")
	raw, err := valkeyClient.Do(ctx, valkeyClient.B().Getdel().Key(c.authorizeKey(state)).Build()).ToString()
	if err != nil || state == "" {
		return errors.New("the authorization expired; start again")
	}
	if refused := answer.Get("error"); refused != "" {
		return fmt.Errorf("the LMS refused: %s", cmp.Or(answer.Get("error_description"), refused))
	}
	var g grant
	if err := json.Unmarshal([]byte(raw), &g); err != nil {
		return err
	}
	if !api.Bound(browser, g.Browser) {
		return errors.New("the authorization was started in another browser; start again")
	}
	p, err := store.New(c.d.Pool).GetPlatform(ctx, g.Platform)
	if err != nil {
		return err
	}
	config, err := c.oauth(p)
	if err != nil {
		return err
	}
	httpCtx := context.WithValue(ctx, oauth2.HTTPClient, client)
	token, err := config.Exchange(httpCtx, answer.Get("code"), oauth2.VerifierOption(g.Verifier))
	if err != nil {
		return err
	}
	return c.keep(ctx, c.d.Pool, g.User, p.ID, token)
}

func (c *Canvas) keep(ctx context.Context, q db.DBTX, user, p uuid.UUID, token *oauth2.Token) error {
	var refresh []byte
	if token.RefreshToken != "" {
		refresh = c.d.Signer.Seal([]byte(token.RefreshToken))
	}
	var expires *time.Time
	if !token.Expiry.IsZero() {
		expires = &token.Expiry
	}
	return store.New(q).SaveToken(ctx, store.SaveTokenParams{
		UserID: user, PlatformID: p, AccessToken: c.d.Signer.Seal([]byte(token.AccessToken)),
		RefreshToken: refresh, ExpiresAt: expires,
	})
}

// How long a replica holds the Valkey lock while refreshing one token.
const refreshLockTTL = 35 * time.Second

var releaseRefreshLock = valkey.NewLuaScript(`
if redis.call('GET', KEYS[1]) == ARGV[1] then
  return redis.call('DEL', KEYS[1])
end
return 0`)

func (c *Canvas) refreshLockKey(user, platform uuid.UUID) string {
	return c.d.Bus.Key("canvas", "refresh", user.String(), platform.String())
}

func tokenFresh(row store.CanvasToken) bool {
	return row.ExpiresAt == nil || time.Until(*row.ExpiresAt) > time.Minute || row.RefreshToken == nil
}

func newerExpiry(stored *time.Time, candidate time.Time) bool {
	if stored == nil {
		return true
	}
	if candidate.IsZero() {
		return false
	}
	return stored.After(candidate)
}

func (c *Canvas) readToken(ctx context.Context, user uuid.UUID, p store.CanvasPlatform) (store.CanvasToken, string, error) {
	row, err := store.New(c.d.Pool).GetToken(ctx, store.GetTokenParams{UserID: user, PlatformID: p.ID})
	if db.IsNotFound(err) {
		return store.CanvasToken{}, "", apierr.Conflict("lms_unauthorized", "allow the platform to read your files on %s first", p.Title)
	}
	if err != nil {
		return store.CanvasToken{}, "", err
	}
	raw, err := c.d.Signer.Open(row.AccessToken)
	if err != nil {
		return store.CanvasToken{}, "", err
	}
	return row, string(raw), nil
}

// token is a teacher's access token for the REST API, renewed when it runs
// out without holding a database transaction across the OAuth exchange.
func (c *Canvas) token(ctx context.Context, user uuid.UUID, p store.CanvasPlatform) (string, error) {
	row, access, err := c.readToken(ctx, user, p)
	if err != nil {
		return "", err
	}
	if tokenFresh(row) {
		return access, nil
	}
	key := user.String() + ":" + p.ID.String()
	ch := c.refreshing.DoChan(key, func() (any, error) {
		rctx, cancel := context.WithTimeout(c.ctx, refreshLockTTL)
		defer cancel()
		return c.refreshToken(rctx, user, p)
	})
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case res := <-ch:
		if res.Err != nil {
			return "", res.Err
		}
		return res.Val.(string), nil
	}
}

func (c *Canvas) refreshToken(ctx context.Context, user uuid.UUID, p store.CanvasPlatform) (string, error) {
	release, err := c.acquireRefreshLock(ctx, user, p)
	if err != nil {
		return "", err
	}
	defer release()

	row, access, err := c.readToken(ctx, user, p)
	if err != nil {
		return "", err
	}
	if tokenFresh(row) {
		return access, nil
	}

	config, err := c.oauth(p)
	if err != nil {
		return "", err
	}
	refresh, err := c.d.Signer.Open(row.RefreshToken)
	if err != nil {
		return "", err
	}
	httpCtx := context.WithValue(ctx, oauth2.HTTPClient, client)
	renewed, err := config.TokenSource(httpCtx, &oauth2.Token{RefreshToken: string(refresh)}).Token()
	if err != nil {
		// Another replica may have spent the refresh token and persisted a
		// fresh token meanwhile; check before reporting unauthorized.
		if latest, latestAccess, readErr := c.readToken(ctx, user, p); readErr == nil && tokenFresh(latest) {
			return latestAccess, nil
		}
		logging.For("canvas").WarnContext(ctx, "refreshing LMS token failed", "user", user, "platform", p.ID, "error", err)
		return "", apierr.Conflict("lms_unauthorized", "allow the platform to read your files on %s again", p.Title)
	}

	var savedAccess string
	err = db.In(ctx, c.d.Pool, func(tx *db.Tx) error {
		current, err := store.New(tx).LockToken(ctx, store.LockTokenParams{UserID: user, PlatformID: p.ID})
		if db.IsNotFound(err) {
			return apierr.Conflict("lms_unauthorized", "allow the platform to read your files on %s first", p.Title)
		}
		if err != nil {
			return err
		}
		if !bytes.Equal(current.AccessToken, row.AccessToken) && (tokenFresh(current) || newerExpiry(current.ExpiresAt, renewed.Expiry)) {
			raw, err := c.d.Signer.Open(current.AccessToken)
			if err != nil {
				return err
			}
			savedAccess = string(raw)
			return nil
		}
		savedAccess = renewed.AccessToken
		return c.keep(ctx, tx, user, p.ID, renewed)
	})
	return savedAccess, err
}

// acquireRefreshLock keeps a one-time refresh token from being spent by two replicas.
func (c *Canvas) acquireRefreshLock(ctx context.Context, user uuid.UUID, p store.CanvasPlatform) (func(), error) {
	unavailable := apierr.New(http.StatusServiceUnavailable, "unavailable", "the LMS token refresh cannot be coordinated; try again")
	unavailable.RetryAfter = 1
	if c.d.Bus == nil {
		return nil, unavailable
	}
	lockKey := c.refreshLockKey(user, p.ID)
	owner := security.Token(16)
	err := c.d.Bus.Client.Do(ctx, c.d.Bus.Client.B().Set().Key(lockKey).Value(owner).Nx().Px(refreshLockTTL).Build()).Error()
	if err != nil {
		if valkey.IsValkeyNil(err) {
			unavailable.Message = "the LMS token is being refreshed; try again"
		} else {
			logging.For("canvas").WarnContext(ctx, "refresh lock unavailable", "user", user, "platform", p.ID, "error", err)
		}
		return nil, unavailable
	}
	return func() {
		rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		_ = releaseRefreshLock.Exec(rctx, c.d.Bus.Client, []string{lockKey}, []string{owner}).Error()
	}, nil
}

// File is a course file a teacher may give an activity.
type File struct {
	ID   string `json:"id"`
	Path string `json:"path" doc:"Within the course's files, e.g. labs/lab1.py."`
	Size int64  `json:"size"`
}

// sameOrigin reports whether candidate shares the same http(s) scheme and host as base.
func sameOrigin(base, candidate *url.URL) bool {
	if base == nil || candidate == nil {
		return false
	}
	if candidate.Scheme != "http" && candidate.Scheme != "https" {
		return false
	}
	return strings.EqualFold(base.Scheme, candidate.Scheme) && strings.EqualFold(base.Host, candidate.Host)
}

// apiGet reads a page of the REST API and the link to the next one.
func apiGet(ctx context.Context, address, token string, into any) (string, error) {
	baseParsed, err := url.Parse(address)
	if err != nil {
		return "", err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return "", err
	}
	request.Header.Set("Authorization", "Bearer "+token)
	response, err := client.Do(request)
	if err != nil {
		return "", err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode == http.StatusUnauthorized {
		return "", apierr.Conflict("lms_unauthorized", "the LMS refused the platform's access; allow it again")
	}
	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("%s answered %s", address, response.Status)
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 16<<20)).Decode(into); err != nil {
		return "", err
	}
	for part := range strings.SplitSeq(response.Header.Get("Link"), ",") {
		if strings.Contains(part, `rel="next"`) {
			rawNext := strings.Trim(strings.TrimSpace(strings.SplitN(part, ";", 2)[0]), "<>")
			nextParsed, err := url.Parse(rawNext)
			if err != nil || !sameOrigin(baseParsed, nextParsed) {
				return "", fmt.Errorf("pagination link rejected: %s", rawNext)
			}
			return rawNext, nil
		}
	}
	return "", nil
}

// all reads every page of a list of the REST API, up to a bound.
func all[T any](ctx context.Context, address, token string) ([]T, error) {
	var out []T
	for page := 0; address != "" && page < 20; page++ {
		var items []T
		next, err := apiGet(ctx, address, token, &items)
		if err != nil {
			return nil, err
		}
		out, address = append(out, items...), next
	}
	return out, nil
}

// files lists the files of a course, with their paths in its folders.
func files(ctx context.Context, p store.CanvasPlatform, course, token string) ([]File, error) {
	if course == "" {
		return nil, apierr.Conflict("lms_course_unknown", "the LMS did not say which course this is; launch the platform from it again")
	}
	base := p.BaseURL + "/api/v1/courses/" + url.PathEscape(course)
	folders, err := all[struct {
		ID       int64  `json:"id"`
		FullName string `json:"full_name"`
	}](ctx, base+"/folders?per_page=100", token)
	if err != nil {
		return nil, err
	}
	paths := map[int64]string{}
	for _, f := range folders {
		// The root is "course files"; the paths start below it.
		_, below, _ := strings.Cut(f.FullName, "/")
		paths[f.ID] = below
	}
	listed, err := all[struct {
		ID          int64  `json:"id"`
		FolderID    int64  `json:"folder_id"`
		DisplayName string `json:"display_name"`
		Size        int64  `json:"size"`
	}](ctx, base+"/files?per_page=100", token)
	if err != nil {
		return nil, err
	}
	out := make([]File, len(listed))
	for i, f := range listed {
		path := f.DisplayName
		if dir := paths[f.FolderID]; dir != "" {
			path = dir + "/" + f.DisplayName
		}
		out[i] = File{ID: fmt.Sprint(f.ID), Path: path, Size: f.Size}
	}
	return out, nil
}

// download opens a course file.
func download(ctx context.Context, p store.CanvasPlatform, id, token string) (io.ReadCloser, int64, error) {
	var file struct {
		URL  string `json:"url"`
		Size int64  `json:"size"`
	}
	if _, err := apiGet(ctx, p.BaseURL+"/api/v1/files/"+url.PathEscape(id), token, &file); err != nil {
		return nil, 0, err
	}
	baseParsed, err := url.Parse(p.BaseURL)
	if err != nil {
		return nil, 0, err
	}
	fileParsed, err := url.Parse(file.URL)
	if err != nil || (fileParsed.Scheme != "http" && fileParsed.Scheme != "https") {
		return nil, 0, fmt.Errorf("file %s: invalid download URL", id)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, file.URL, nil)
	if err != nil {
		return nil, 0, err
	}
	// Attach the LMS OAuth token only when downloading from the LMS origin itself;
	// pre-signed object storage / CDN URLs carry their own signature and must not see it.
	if strings.EqualFold(fileParsed.Scheme, baseParsed.Scheme) && strings.EqualFold(fileParsed.Host, baseParsed.Host) {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	response, err := downloadClient.Do(request)
	if err != nil {
		return nil, 0, err
	}
	if response.StatusCode != http.StatusOK {
		_ = response.Body.Close()
		return nil, 0, fmt.Errorf("file %s: the LMS answered %s", id, response.Status)
	}
	return response.Body, file.Size, nil
}
