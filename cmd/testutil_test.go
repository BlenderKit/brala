package cmd

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/BlenderKit/brala/internal/manifest"
	"github.com/BlenderKit/brala/internal/output"
)

// Paths within testdata/library-min, as requested over HTTP.
const (
	pathMeta  = "/_asset-library-meta.json"
	pathIndex = "/_v1/asset-index.json"
	pathPage  = "/_v1/assets-00000.json"
	pathAsset = "/models/cube.blend"
	pathThumb = "/models/cube_thumbnails/Object/cube.webp"
)

// libMod injects a fault for a single request path. The zero value is "serve
// the real file unchanged". Fields are checked in priority order: location,
// then status, then body/corrupt/contentType mutations of the served file.
type libMod struct {
	location    string // if set, redirect here (status defaults to 302)
	status      int    // if non-zero, respond with this HTTP status
	body        []byte // if non-nil, replace the served body
	corrupt     bool   // flip a byte so the SHA-256 no longer matches
	contentType string // override the Content-Type header
}

// serveLibrary serves testdata/library-min over HTTP and returns the base URL
// (with trailing slash). mods optionally injects per-path faults; pass nil for
// a pristine library. The server is torn down via t.Cleanup.
func serveLibrary(t *testing.T, mods map[string]libMod) string {
	t.Helper()
	fs := http.FileServer(http.Dir("../testdata/library-min"))
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// A redirect target carries ?__redir=1 so it serves the real file instead
		// of bouncing again — this breaks what would otherwise be a redirect loop
		// (mods are keyed by path, which is unchanged across the hop).
		if r.URL.Query().Get("__redir") == "1" {
			fs.ServeHTTP(w, r)
			return
		}
		mod, ok := mods[r.URL.Path]
		if !ok {
			fs.ServeHTTP(w, r)
			return
		}
		switch {
		case mod.location != "":
			status := mod.status
			if status == 0 {
				status = http.StatusFound
			}
			http.Redirect(w, r, mod.location, status)
			return
		case mod.status != 0:
			http.Error(w, "injected fault", mod.status)
			return
		}
		// Capture the real file, then mutate body/headers as configured.
		rec := httptest.NewRecorder()
		fs.ServeHTTP(rec, r)
		body := rec.Body.Bytes()
		if mod.body != nil {
			body = mod.body
		}
		if mod.corrupt && len(body) > 0 {
			body = append([]byte(nil), body...)
			body[0] ^= 0xff
		}
		ct := rec.Header().Get("Content-Type")
		if mod.contentType != "" {
			ct = mod.contentType
		}
		if ct != "" {
			w.Header().Set("Content-Type", ct)
		}
		w.WriteHeader(rec.Code)
		_, _ = w.Write(body)
	})
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv.URL + "/"
}

// serveJSONLibrary serves an in-memory single-page library built around the
// given page JSON. The asset-index and meta are generated with matching
// hashes and aggregate counts, so only the page content itself can be at
// fault — handy for testing structural validation end-to-end.
func serveJSONLibrary(t *testing.T, page []byte) string {
	t.Helper()
	hash := func(b []byte) string {
		sum := sha256.Sum256(b)
		return "SHA256:" + hex.EncodeToString(sum[:])
	}
	var p manifest.Page
	if err := json.Unmarshal(page, &p); err != nil {
		t.Fatalf("serveJSONLibrary: bad page JSON: %v", err)
	}
	var size int64
	for _, f := range p.Files {
		size += f.SizeInBytes
	}
	index := fmt.Sprintf(
		`{"schema_version":"1.0.0","asset_size_bytes":%d,"asset_count":%d,"file_count":%d,"pages":[{"url":"_v1/assets-00000.json","hash":%q}]}`,
		size, len(p.Assets), len(p.Files), hash(page))
	meta := fmt.Sprintf(
		`{"api_versions":{"v1":{"url":"_v1/asset-index.json","hash":%q}},"name":"Generated Lib","contact":{"name":"n","url":"https://e","email":"e@e"}}`,
		hash([]byte(index)))

	mux := http.NewServeMux()
	serve := func(path string, body []byte) {
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(body)
		})
	}
	serve(pathMeta, []byte(meta))
	serve(pathIndex, []byte(index))
	serve(pathPage, page)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv.URL + "/"
}

// brushProblemPage builds a page with five BRUSH assets missing their mode
// property (indices 0-4) and one OBJECT asset missing bl_versions (index 5):
// six problems across two kinds, exercising grouping and elision.
func brushProblemPage(t *testing.T) []byte {
	t.Helper()
	const fileHash = "SHA256:0b169bed32cd0d28a93151c0377e0729e0f8246639828f6fe60d00db49161421"
	page := manifest.Page{
		AssetCount: 6,
		FileCount:  1,
		Files: []manifest.File{
			{Path: "brushs/x/b.blend", SizeInBytes: 10, Hash: fileHash, BlenderVersion: "2.92.0"},
		},
	}
	for i := range 5 {
		page.Assets = append(page.Assets, manifest.Asset{
			Name:       fmt.Sprintf("Brush %d", i),
			IDType:     "BRUSH",
			Files:      []string{"brushs/x/b.blend"},
			BlVersions: &manifest.BlVersions{Min: "5.2"},
		})
	}
	page.Assets = append(page.Assets, manifest.Asset{
		Name:   "Cube",
		IDType: "OBJECT",
		Files:  []string{"brushs/x/b.blend"},
	})
	body, err := json.Marshal(page)
	if err != nil {
		t.Fatalf("marshal page: %v", err)
	}
	return body
}

// resetFlags restores every cobra-bound package flag to its init default so a
// command can be executed repeatedly in one test binary without state leaking
// between runs.
func resetFlags() {
	flagTimeout = 60 * time.Second
	flagInsecure = false
	flagUserAgent = "brala/" + version
	flagVerbose = 0
	flagQuiet = 0

	flagBenchCount.n = 20
	flagBenchConcurrency = 1
	flagBenchSeed = 0
	flagBenchChecksum = true
	flagBenchCheck = true
	flagBenchTargets = nil
	flagBenchResultDir = ""

	flagListFormat = formatValue{v: formatPath}
	flagListOneline = false
}

// runCLI executes the brala root command with the given args, capturing the
// result (stdout) and log (stderr) channels separately. Flags are reset first.
func runCLI(t *testing.T, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	resetFlags()
	var outBuf, logBuf bytes.Buffer
	restore := output.SetWriters(&logBuf, &outBuf)
	defer restore()
	rootCmd.SetArgs(args)
	err = rootCmd.ExecuteContext(context.Background())
	return outBuf.String(), logBuf.String(), err
}
