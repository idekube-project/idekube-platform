package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"
)

const (
	sidecarPrefix       = "/.idekube/api"
	gatewayTokenHdr     = "X-Idekube-Token"
	tokenSafetySlack    = time.Minute
	maxSidecarJSONBytes = 16 << 20
)

func decodeSidecarJSON(r io.Reader, limit int64, out any) error {
	lr := &io.LimitedReader{R: r, N: limit + 1}
	err := json.NewDecoder(lr).Decode(out)
	if lr.N <= 0 {
		return fmt.Errorf("sidecar JSON response exceeded %d bytes", limit)
	}
	return err
}

// SidecarClient accesses a running workspace's files, tasks and SSH WebSocket
// tunnel through its worker gateway using short-lived workspace tokens.
type SidecarClient struct {
	client      *Client
	workspaceID string
}

// Sidecar returns a SidecarClient bound to workspaceID.
func (c *Client) Sidecar(workspaceID string) *SidecarClient {
	return &SidecarClient{client: c, workspaceID: workspaceID}
}

func (c *Client) cachedWorkspaceToken(ctx context.Context, workspaceID string) (WorkspaceToken, error) {
	c.sidecarMu.Lock()
	tok, ok := c.sidecarTokens[workspaceID]
	c.sidecarMu.Unlock()
	if ok && time.Now().Add(tokenSafetySlack).Before(tok.ExpiresAt) {
		return tok, nil
	}
	fresh, err := c.IssueWorkspaceToken(ctx, workspaceID)
	if err != nil {
		return WorkspaceToken{}, err
	}
	c.sidecarMu.Lock()
	c.sidecarTokens[workspaceID] = fresh
	c.sidecarMu.Unlock()
	return fresh, nil
}

func validSidecarURL(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Opaque != "" || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil {
		return "", fmt.Errorf("invalid workspace sidecar URL")
	}
	if strings.EqualFold(u.Hostname(), "idekube.local") {
		return "", fmt.Errorf("invalid workspace sidecar URL")
	}
	return strings.TrimRight(u.String(), "/"), nil
}

func (s *SidecarClient) do(ctx context.Context, method, subPath string, query url.Values, body io.Reader, contentType string, extra map[string]string) (*http.Response, error) {
	tok, err := s.client.cachedWorkspaceToken(ctx, s.workspaceID)
	if err != nil {
		return nil, err
	}
	base, err := validSidecarURL(tok.URL)
	if err != nil {
		return nil, err
	}
	headers := map[string]string{gatewayTokenHdr: tok.Token}
	maps.Copy(headers, extra)
	target := base + sidecarPrefix + subPath
	return s.client.Stream(ctx, method, target, query, body, contentType, headers)
}

// ListFiles lists volumes (when dirPath is empty or "/") or entries inside a volume directory.
func (s *SidecarClient) ListFiles(ctx context.Context, dirPath string) (FileListing, error) {
	q := url.Values{}
	if dirPath != "" && dirPath != "/" {
		q.Set("path", dirPath)
	}
	resp, err := s.do(ctx, http.MethodGet, "/files", q, nil, "", nil)
	if err != nil {
		return FileListing{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	var out FileListing
	if err := decodeSidecarJSON(resp.Body, maxSidecarJSONBytes, &out); err != nil {
		return FileListing{}, err
	}
	return out, nil
}

// ReadFile reads up to maxBytes from a regular file inside a workspace volume.
// When maxBytes <= 0, up to 256 KiB are read.
func (s *SidecarClient) ReadFile(ctx context.Context, filePath string, maxBytes int64) ([]byte, bool, error) {
	if maxBytes <= 0 {
		maxBytes = 256 << 10
	}
	q := url.Values{"path": {filePath}}
	// Request maxBytes+1 so we know reliably whether the file is larger than maxBytes.
	rangeHdr := map[string]string{"Range": fmt.Sprintf("bytes=0-%d", maxBytes)}
	resp, err := s.do(ctx, http.MethodGet, "/files/content", q, nil, "", rangeHdr)
	if err != nil {
		var apiErr *APIError
		// An empty 0-byte file answers 416 Range Not Satisfiable for bytes=0-N.
		if ok := isStatus(err, http.StatusRequestedRangeNotSatisfiable, &apiErr); ok {
			return []byte{}, false, nil
		}
		return nil, false, err
	}
	defer func() { _ = resp.Body.Close() }()
	if strings.EqualFold(resp.Header.Get("Content-Type"), "application/zip") {
		return nil, false, fmt.Errorf("%s is a directory, not a regular file", filePath)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, false, err
	}
	truncated := int64(len(data)) > maxBytes
	if truncated {
		data = data[:maxBytes]
	}
	return data, truncated, nil
}

func isStatus(err error, code int, out **APIError) bool {
	if apiErr, ok := errors.AsType[*APIError](err); ok && apiErr.Status == code {
		*out = apiErr
		return true
	}
	return false
}

// OpenDownload opens a download stream for a file (or a folder as a zip archive)
// and returns the body reader along with its Content-Type header.
func (s *SidecarClient) OpenDownload(ctx context.Context, remotePath string) (io.ReadCloser, string, error) {
	resp, err := s.do(ctx, http.MethodGet, "/files/content", url.Values{"path": {remotePath}}, nil, "", nil)
	if err != nil {
		return nil, "", err
	}
	return resp.Body, resp.Header.Get("Content-Type"), nil
}

// Download streams a file (or a folder as a zip archive) into w and returns its Content-Type.
func (s *SidecarClient) Download(ctx context.Context, remotePath string, w io.Writer) (string, error) {
	body, ct, err := s.OpenDownload(ctx, remotePath)
	if err != nil {
		return "", err
	}
	defer func() { _ = body.Close() }()
	_, err = io.Copy(w, body)
	return ct, err
}

// Upload writes r atomically to remotePath inside a workspace volume.
func (s *SidecarClient) Upload(ctx context.Context, remotePath string, r io.Reader, overwrite bool) error {
	q := url.Values{"path": {remotePath}}
	if overwrite {
		q.Set("overwrite", "true")
	}
	resp, err := s.do(ctx, http.MethodPut, "/files/content", q, r, "application/octet-stream", nil)
	if err != nil {
		return err
	}
	return resp.Body.Close()
}

// CreateFolder creates a directory at remotePath inside a workspace volume.
func (s *SidecarClient) CreateFolder(ctx context.Context, remotePath string) error {
	resp, err := s.do(ctx, http.MethodPost, "/folders", url.Values{"path": {remotePath}}, bytes.NewReader(nil), "", nil)
	if err != nil {
		return err
	}
	return resp.Body.Close()
}

// DeleteFile deletes a file or directory tree inside a workspace volume.
func (s *SidecarClient) DeleteFile(ctx context.Context, remotePath string) error {
	resp, err := s.do(ctx, http.MethodDelete, "/files", url.Values{"path": {remotePath}}, nil, "", nil)
	if err != nil {
		return err
	}
	return resp.Body.Close()
}

// ListTasks returns the status and log tails of a workspace's startup tasks.
func (s *SidecarClient) ListTasks(ctx context.Context) ([]TaskState, error) {
	resp, err := s.do(ctx, http.MethodGet, "/tasks", nil, nil, "", nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	var out []TaskState
	if err := decodeSidecarJSON(resp.Body, maxSidecarJSONBytes, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// GetTaskLog fetches full or tailed output of one workspace task.
func (s *SidecarClient) GetTaskLog(ctx context.Context, name string, tailBytes int64) (TaskLog, error) {
	q := url.Values{}
	if tailBytes > 0 {
		q.Set("tail_bytes", strconv.FormatInt(tailBytes, 10))
	}
	resp, err := s.do(ctx, http.MethodGet, "/tasks/"+url.PathEscape(name)+"/log", q, nil, "", nil)
	if err != nil {
		return TaskLog{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	var out TaskLog
	if err := decodeSidecarJSON(resp.Body, maxSidecarJSONBytes, &out); err != nil {
		return TaskLog{}, err
	}
	return out, nil
}

// DialSSH opens a binary WebSocket tunnel to the workspace's SSH endpoint (/ssh/)
// authenticated with a fresh X-Idekube-Token header and wraps it as a net.Conn.
func (s *SidecarClient) DialSSH(ctx context.Context) (net.Conn, error) {
	tok, err := s.client.cachedWorkspaceToken(ctx, s.workspaceID)
	if err != nil {
		return nil, err
	}
	base, err := validSidecarURL(tok.URL)
	if err != nil {
		return nil, err
	}
	header := http.Header{}
	header.Set(gatewayTokenHdr, tok.Token)
	if s.client.UserAgent != "" {
		header.Set("User-Agent", s.client.UserAgent)
	}
	return DialTunnel(ctx, s.client.HTTP, base+"/ssh/", header)
}

// DialTunnel opens the binary WebSocket tunnel of a workspace's SSH endpoint
// at address, as ws://, wss://, http:// or https://, and wraps it as a
// net.Conn. The tunnel needs no platform credentials: the SSH server behind
// it accepts the keys of the workspace's people. A nil hc dials with
// http.DefaultClient.
func DialTunnel(ctx context.Context, hc *http.Client, address string, header http.Header) (net.Conn, error) {
	wsConn, resp, err := websocket.Dial(ctx, address, &websocket.DialOptions{ //nolint:bodyclose
		HTTPClient: hc,
		HTTPHeader: header,
	})
	if err != nil {
		if resp != nil {
			return nil, fmt.Errorf("dialing SSH tunnel %s (HTTP %d): %w", address, resp.StatusCode, err)
		}
		return nil, fmt.Errorf("dialing SSH tunnel %s: %w", address, err)
	}
	return websocket.NetConn(ctx, wsConn, websocket.MessageBinary), nil
}
