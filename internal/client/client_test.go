package client

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func newTestClient() *Client {
	return New(10*time.Second, false, "brala-test")
}

func TestFetchBodyAndHash(t *testing.T) {
	body := []byte("hello world")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write(body)
	}))
	defer srv.Close()

	res, err := newTestClient().Fetch(context.Background(), srv.URL, Options{WantBody: true, WantHash: true})
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if string(res.Bytes) != string(body) {
		t.Errorf("body = %q, want %q", res.Bytes, body)
	}
	if res.Size != int64(len(body)) {
		t.Errorf("size = %d, want %d", res.Size, len(body))
	}
	sum := sha256.Sum256(body)
	if res.Digest != hex.EncodeToString(sum[:]) {
		t.Errorf("digest = %q, want %q", res.Digest, hex.EncodeToString(sum[:]))
	}
	if res.Status != 200 {
		t.Errorf("status = %d, want 200", res.Status)
	}
	if res.HasRedirect() {
		t.Errorf("HasRedirect = true, want false")
	}
}

func TestFetchSendsUserAgentAndIdentityEncoding(t *testing.T) {
	var gotUA, gotAE string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUA = r.Header.Get("User-Agent")
		gotAE = r.Header.Get("Accept-Encoding")
	}))
	defer srv.Close()

	c := New(5*time.Second, false, "custom-agent/9")
	if _, err := c.Fetch(context.Background(), srv.URL, Options{}); err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if gotUA != "custom-agent/9" {
		t.Errorf("User-Agent = %q, want custom-agent/9", gotUA)
	}
	if gotAE != "identity" {
		t.Errorf("Accept-Encoding = %q, want identity", gotAE)
	}
}

func TestFetchFollowsRedirectsAndRecordsHops(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/final", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("done"))
	})
	mux.HandleFunc("/hop2", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/final", http.StatusFound)
	})
	mux.HandleFunc("/start", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/hop2", http.StatusMovedPermanently)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	res, err := newTestClient().Fetch(context.Background(), srv.URL+"/start", Options{WantBody: true})
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if !res.HasRedirect() {
		t.Fatalf("HasRedirect = false, want true")
	}
	if len(res.Hops) != 3 {
		t.Fatalf("hops = %d, want 3", len(res.Hops))
	}
	if !strings.HasSuffix(res.OriginalURL(), "/start") {
		t.Errorf("OriginalURL = %q, want .../start", res.OriginalURL())
	}
	if !strings.HasSuffix(res.URL, "/final") {
		t.Errorf("final URL = %q, want .../final", res.URL)
	}
	if string(res.Bytes) != "done" {
		t.Errorf("body = %q, want done", res.Bytes)
	}
}

func TestFetchTooManyRedirects(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/loop", http.StatusFound)
	}))
	defer srv.Close()

	_, err := newTestClient().Fetch(context.Background(), srv.URL, Options{})
	if err == nil || !strings.Contains(err.Error(), "too many redirects") {
		t.Fatalf("err = %v, want too many redirects", err)
	}
}

func TestFetchNon2xxReturnsResultAndError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "nope", http.StatusNotFound)
	}))
	defer srv.Close()

	res, err := newTestClient().Fetch(context.Background(), srv.URL, Options{})
	if err == nil || !strings.Contains(err.Error(), "HTTP 404") {
		t.Fatalf("err = %v, want HTTP 404", err)
	}
	// Result is still returned so callers can report status/timing for failures.
	if res == nil || res.Status != 404 {
		t.Fatalf("res = %+v, want non-nil with status 404", res)
	}
}

func TestFetchContextCancel(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(2 * time.Second)
	}))
	defer srv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := newTestClient().Fetch(ctx, srv.URL, Options{})
	if err == nil {
		t.Fatalf("err = nil, want context cancellation error")
	}
}
