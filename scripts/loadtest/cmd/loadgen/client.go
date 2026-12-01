package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// apiClient routes requests to idekube.loadtest.local -> cpIP:80 and
// *.ws.loadtest.local -> workerIP:80 without needing DNS or /etc/hosts edits.
type apiClient struct {
	apiHost  string
	wsDomain string
	cpIP     string
	workerIP string
	http     *http.Client
}

func newAPIClient(cfg *commonConfig, timeout time.Duration) *apiClient {
	dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 60 * time.Second}
	tr := &http.Transport{
		MaxIdleConns:        2048,
		MaxIdleConnsPerHost: 512,
		MaxConnsPerHost:     1024,
		IdleConnTimeout:     90 * time.Second,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err == nil {
				lower := strings.ToLower(host)
				switch {
				case cfg.cpIP != "" && lower == strings.ToLower(cfg.apiHost):
					addr = net.JoinHostPort(cfg.cpIP, port)
				case cfg.workerIP != "" && (lower == strings.ToLower(cfg.wsDomain) || strings.HasSuffix(lower, "."+strings.ToLower(cfg.wsDomain))):
					addr = net.JoinHostPort(cfg.workerIP, port)
				}
			}
			return dialer.DialContext(ctx, network, addr)
		},
	}
	return &apiClient{
		apiHost:  cfg.apiHost,
		wsDomain: cfg.wsDomain,
		cpIP:     cfg.cpIP,
		workerIP: cfg.workerIP,
		http:     &http.Client{Transport: tr, Timeout: timeout},
	}
}

type reqOpts struct {
	token   string
	xff     string
	subject string
	group   string
	headers map[string]string
}

func (c *apiClient) doJSON(ctx context.Context, method, path string, body any, opts reqOpts, out any) (int, []byte, error) {
	var r io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return 0, nil, err
		}
		r = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://"+c.apiHost+path, r)
	if err != nil {
		return 0, nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if opts.token != "" {
		req.Header.Set("Authorization", "Bearer "+opts.token)
	}
	if opts.xff != "" {
		req.Header.Set("X-Forwarded-For", opts.xff)
	}
	if opts.subject != "" {
		req.Header.Set("X-Idekube-Subject", opts.subject)
	}
	if opts.group != "" {
		req.Header.Set("X-Idekube-Group", opts.group)
	}
	for k, v := range opts.headers {
		req.Header.Set(k, v)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return resp.StatusCode, nil, err
	}
	if resp.StatusCode >= 200 && resp.StatusCode < 300 && out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return resp.StatusCode, raw, fmt.Errorf("decoding %s %s: %w (body=%s)", method, path, err, truncate(string(raw), 240))
		}
	}
	return resp.StatusCode, raw, nil
}

func (c *apiClient) login(ctx context.Context, username, password, xff string) (string, error) {
	var resp struct {
		Tokens struct {
			AccessToken string `json:"access_token"`
		} `json:"tokens"`
	}
	code, raw, err := c.doJSON(ctx, http.MethodPost, "/v1/auth/login",
		map[string]string{"username": username, "password": password},
		reqOpts{xff: xff}, &resp)
	if err != nil {
		return "", err
	}
	if code != http.StatusOK || resp.Tokens.AccessToken == "" {
		return "", fmt.Errorf("login %s failed: HTTP %d: %s", username, code, truncate(string(raw), 200))
	}
	return resp.Tokens.AccessToken, nil
}

func (c *apiClient) workspaceToken(ctx context.Context, authToken, wsID, xff string) (string, error) {
	var resp struct {
		Token string `json:"token"`
	}
	code, raw, err := c.doJSON(ctx, http.MethodPost, "/v1/workspaces/"+wsID+"/token", nil,
		reqOpts{token: authToken, xff: xff}, &resp)
	if err != nil {
		return "", err
	}
	if code != http.StatusOK || resp.Token == "" {
		return "", fmt.Errorf("workspace token %s: HTTP %d: %s", wsID, code, truncate(string(raw), 160))
	}
	return resp.Token, nil
}

func (c *apiClient) hitWorkspaceGateway(ctx context.Context, wsID, wsToken, path, xff string) (int, int, error) {
	if path == "" {
		path = "/"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://%s.%s%s", wsID, c.wsDomain, path), nil)
	if err != nil {
		return 0, 0, err
	}
	req.Header.Set("x-idekube-token", wsToken)
	if xff != "" {
		req.Header.Set("X-Forwarded-For", xff)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, 0, err
	}
	defer resp.Body.Close()
	n, _ := io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	return resp.StatusCode, int(n), nil
}

func truncate(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

// syntheticIP generates deterministic distinct client IPs in 10.99.x.y.
func syntheticIP(idx int) string {
	hi := (idx / 250) % 250
	lo := (idx % 250) + 1
	return fmt.Sprintf("10.99.%d.%d", hi, lo)
}

// latencyRecorder collects thread-safe millisecond latency samples.
type latencyRecorder struct {
	mu      sync.Mutex
	samples []float64
}

func (l *latencyRecorder) add(d time.Duration) {
	l.mu.Lock()
	l.samples = append(l.samples, float64(d.Microseconds())/1000.0)
	l.mu.Unlock()
}

type latencySummary struct {
	Count int     `json:"count"`
	P50MS float64 `json:"p50_ms"`
	P95MS float64 `json:"p95_ms"`
	P99MS float64 `json:"p99_ms"`
	MaxMS float64 `json:"max_ms"`
	AvgMS float64 `json:"avg_ms"`
}

func (l *latencyRecorder) summary() latencySummary {
	l.mu.Lock()
	cp := slices.Clone(l.samples)
	l.mu.Unlock()
	if len(cp) == 0 {
		return latencySummary{}
	}
	slices.Sort(cp)
	var sum float64
	for _, v := range cp {
		sum += v
	}
	pct := func(p float64) float64 {
		idx := int(math.Ceil(p/100.0*float64(len(cp)))) - 1
		if idx < 0 {
			idx = 0
		}
		if idx >= len(cp) {
			idx = len(cp) - 1
		}
		return math.Round(cp[idx]*100) / 100
	}
	return latencySummary{
		Count: len(cp),
		P50MS: pct(50),
		P95MS: pct(95),
		P99MS: pct(99),
		MaxMS: math.Round(cp[len(cp)-1]*100) / 100,
		AvgMS: math.Round((sum/float64(len(cp)))*100) / 100,
	}
}

// promClient runs instant PromQL queries against ik-obs Prometheus.
type promClient struct {
	baseURL string
	http    *http.Client
}

func newPromClient(obsIP string) *promClient {
	return &promClient{
		baseURL: fmt.Sprintf("http://%s:9090", obsIP),
		http:    &http.Client{Timeout: 15 * time.Second},
	}
}

type promSample struct {
	Metric map[string]string `json:"metric"`
	Value  [2]any            `json:"value"`
}

func (p *promClient) query(ctx context.Context, expr string) ([]promSample, error) {
	u := p.baseURL + "/api/v1/query?query=" + url.QueryEscape(expr)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	resp, err := p.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("promql %q: HTTP %d: %s", expr, resp.StatusCode, truncate(string(raw), 200))
	}
	var parsed struct {
		Status string `json:"status"`
		Data   struct {
			Result []promSample `json:"result"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, err
	}
	if parsed.Status != "success" {
		return nil, fmt.Errorf("promql %q returned status=%s", expr, parsed.Status)
	}
	return parsed.Data.Result, nil
}

func (p *promClient) scalar(ctx context.Context, expr string) (float64, bool, error) {
	res, err := p.query(ctx, expr)
	if err != nil {
		return 0, false, err
	}
	if len(res) == 0 {
		return 0, false, nil
	}
	s, _ := res[0].Value[1].(string)
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0, false, err
	}
	return v, true, nil
}

// seedState is persisted by `seed` and consumed by burst/soak/chaos subcommands.
type seedState struct {
	SeededAt        time.Time         `json:"seeded_at"`
	WorkerID        string            `json:"worker_id"`
	WorkerName      string            `json:"worker_name"`
	TemplateIDs     []string          `json:"template_ids"`
	DefaultTemplate string            `json:"default_template_id"`
	CourseTeamIDs   []string          `json:"course_team_ids"`
	LMSTeamID       string            `json:"lms_team_id"`
	LMSUserID       string            `json:"lms_user_id"`
	LMSToken        string            `json:"lms_token"`
	LMSClientID     string            `json:"lms_client_id"`
	Students        int               `json:"students"`
	Teachers        int               `json:"teachers"`
	TotalPVCs       int               `json:"total_pvcs"`
	DAUAccounts     []seededAccount   `json:"dau_accounts"`
	CourseWorkspaces []seededWorkspace `json:"course_workspaces"`
	LMSWorkspaces   []seededWorkspace `json:"lms_workspaces"`
}

type seededAccount struct {
	UserID   string `json:"user_id"`
	Username string `json:"username"`
	Token    string `json:"token"`
	TeamID   string `json:"team_id"`
	CourseID string `json:"course_id"`
}

type seededWorkspace struct {
	ID      string `json:"id"`
	TeamID  string `json:"team_id"`
	UserID  string `json:"user_id"`
	Token   string `json:"token"`
	Course  int    `json:"course"`
}

func saveJSON(path string, v any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, raw, 0o600)
}

func loadSeedState(path string) (*seedState, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("reading state file %s (run `seed` first): %w", path, err)
	}
	var s seedState
	if err := json.Unmarshal(raw, &s); err != nil {
		return nil, err
	}
	return &s, nil
}
