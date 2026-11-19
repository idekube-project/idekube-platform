package tests

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/johannesboyne/gofakes3"
	"github.com/johannesboyne/gofakes3/backend/s3mem"

	"github.com/idekube-project/idekube-platform/backend/core/objectstore"
	workerv1 "github.com/idekube-project/idekube-platform/backend/gen/idekube/worker/v1"
)

// bucket gives the platform an object store: an S3 in memory with one bucket.
func (e *env) bucket() *httptest.Server {
	e.t.Helper()
	backend := s3mem.New()
	if err := backend.CreateBucket("idekube"); err != nil {
		e.t.Fatal(err)
	}
	server := httptest.NewServer(gofakes3.New(backend).Server())
	e.t.Cleanup(server.Close)
	set := e.PATCH("/v1/settings/object_storage", e.admin(), map[string]any{
		"endpoint": server.URL, "bucket": "idekube", "prefix": "test/", "access_key": "key", "secret_key": "secret", "path_style": true,
	})
	expect(e.t, set.status, http.StatusOK, set.body)
	return server
}

func TestObjectsAreKeptAndHandedOutSigned(t *testing.T) {
	e := setup(t)
	admin := e.admin()
	expect(t, e.POST("/v1/object-storage/check", admin, nil).get("code").(string), "object_storage_unset")
	e.bucket()
	expect(t, e.POST("/v1/object-storage/check", admin, nil).status, http.StatusNoContent)

	if err := objectstore.Put(e.ctx, "a/notes.txt", strings.NewReader("kept")); err != nil {
		t.Fatal(err)
	}
	read, err := objectstore.Open(e.ctx, "a/notes.txt")
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(read)
	_ = read.Close()
	expect(t, string(raw), "kept")

	signed, err := objectstore.Presign(e.ctx, "a/notes.txt", time.Minute, "")
	if err != nil {
		t.Fatal(err)
	}
	expect(t, strings.Contains(signed, "/idekube/test/a/notes.txt?"), true, signed)
	request, _ := http.NewRequestWithContext(e.ctx, http.MethodGet, signed, nil)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ = io.ReadAll(response.Body)
	_ = response.Body.Close()
	expect(t, string(raw), "kept")
	elsewhere, _ := objectstore.Presign(e.ctx, "a/notes.txt", time.Minute, "http://store.worker.internal:8333")
	expect(t, strings.HasPrefix(elsewhere, "http://store.worker.internal:8333/idekube/test/a/notes.txt?"), true, elsewhere)

	if err := objectstore.Delete(e.ctx, "a/notes.txt"); err != nil {
		t.Fatal(err)
	}
	if _, err := objectstore.Open(e.ctx, "a/notes.txt"); err == nil {
		t.Error("still there")
	}
	wrong := e.PATCH("/v1/settings/object_storage", admin, map[string]any{"bucket": "missing"})
	expect(t, wrong.status, http.StatusOK)
	expect(t, e.POST("/v1/object-storage/check", admin, nil).get("code").(string), "object_storage_unreachable")
	expect(t, e.PATCH("/v1/settings/object_storage", admin, map[string]any{"bucket": ""}).status, http.StatusUnprocessableEntity)
}

func TestAWorkspaceReadsOnlyTheBlobsItFetches(t *testing.T) {
	e := setup(t)
	e.bucket()
	e.turn("base", true)
	e.turn("probe", true)
	alice := e.alice()
	id := e.workspace(alice, e.template(), nil)["id"].(string)
	e.reconcile()
	ask := func(blob, token string) (*workerv1.BlobURL, error) {
		return e.fleet.Blob(e.ctx, e.local, &workerv1.Blob{Workspace: id, AccessToken: token, Blob: blob})
	}
	token := e.accessToken(id)
	url, err := ask("probe/files.tar.gz", token)
	if err != nil {
		t.Fatal(err)
	}
	expect(t, strings.Contains(url.Url, "/idekube/test/probe/files.tar.gz?"), true, url.Url)
	if _, err := ask("probe/other.tar.gz", token); err == nil {
		t.Error("a blob it does not fetch was handed out")
	}
	if _, err := ask("probe/files.tar.gz", "wrong"); err == nil {
		t.Error("a blob was handed out without the workspace's token")
	}
	// The worker may reach the store elsewhere.
	e.PATCH("/v1/workers/"+e.local.String(), e.admin(), map[string]any{"overrides": map[string]any{"object_storage_endpoint": "http://store.local:8333"}})
	url, err = ask("probe/files.tar.gz", token)
	if err != nil {
		t.Fatal(err)
	}
	expect(t, strings.HasPrefix(url.Url, "http://store.local:8333/"), true, url.Url)
}
