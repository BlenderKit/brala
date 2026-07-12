package library

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/BlenderKit/brala/internal/client"
	"github.com/BlenderKit/brala/internal/manifest"
)

func testServer(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.FileServer(http.Dir("../../testdata/library-min")))
	t.Cleanup(srv.Close)
	return srv.URL + "/"
}

func testClient() *client.Client {
	return client.New(10*time.Second, false, "brala-test")
}

func TestFetchChainSuccess(t *testing.T) {
	base := testServer(t)
	c := testClient()
	ctx := context.Background()

	meta, _, _, err := FetchMeta(ctx, c, base)
	if err != nil {
		t.Fatalf("FetchMeta: %v", err)
	}
	if meta.Name != "Your Asset Library" {
		t.Errorf("meta.Name = %q", meta.Name)
	}

	idx, idxRes, _, err := FetchIndex(ctx, c, base, meta)
	if err != nil {
		t.Fatalf("FetchIndex: %v", err)
	}
	if idx.AssetCount != 3 || idx.FileCount != 3 {
		t.Errorf("index counts = %d/%d, want 3/3", idx.AssetCount, idx.FileCount)
	}
	if idxRes.Size == 0 {
		t.Errorf("index result missing size")
	}

	if len(idx.Pages) != 1 {
		t.Fatalf("pages = %d, want 1", len(idx.Pages))
	}
	page, _, _, probs, err := FetchPage(ctx, c, base, idx.Pages[0])
	if err != nil {
		t.Fatalf("FetchPage: %v", err)
	}
	if len(probs) != 0 {
		t.Errorf("FetchPage problems = %v, want none", probs)
	}
	if len(page.Assets) != 3 || len(page.Files) != 3 {
		t.Errorf("page assets/files = %d/%d, want 3/3", len(page.Assets), len(page.Files))
	}

	// The composed helpers must surface every file and thumbnail in the page.
	if got := len(AllFiles([]manifest.Page{*page})); got != 3 {
		t.Errorf("AllFiles = %d, want 3", got)
	}
	if got := len(AllThumbnails([]manifest.Page{*page})); got != 3 {
		t.Errorf("AllThumbnails = %d, want 3", got)
	}
}

func TestFetchIndexHashMismatch(t *testing.T) {
	// Serve a meta whose v1 hash won't match the real asset-index body.
	const badMeta = `{
		"api_versions": {"v1": {"url": "_v1/asset-index.json", "hash": "SHA256:0000000000000000000000000000000000000000000000000000000000000000"}},
		"name": "Lib",
		"contact": {"name": "n", "url": "u", "email": "e"}
	}`
	mux := http.NewServeMux()
	mux.HandleFunc("/_asset-library-meta.json", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(badMeta))
	})
	mux.Handle("/", http.FileServer(http.Dir("../../testdata/library-min")))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	c := testClient()
	ctx := context.Background()
	meta, _, _, err := FetchMeta(ctx, c, srv.URL+"/")
	if err != nil {
		t.Fatalf("FetchMeta: %v", err)
	}
	_, _, _, err = FetchIndex(ctx, c, srv.URL+"/", meta)
	if err == nil || !strings.Contains(err.Error(), "hash mismatch") {
		t.Fatalf("err = %v, want hash mismatch", err)
	}
}
