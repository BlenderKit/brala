// Package client wraps net/http with per-phase timing via httptrace.
//
// Redirects are followed manually so each hop's URL and status are recorded
// separately and the time spent on redirects is tracked.
package client

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const maxRedirects = 10

// Timing holds per-phase durations for a single Fetch call.
// On the final (non-redirect) request: DNS/Connect/TLS are 0 when the
// connection was reused from the pool. Redirect aggregates the wallclock
// spent on intermediate hops.
type Timing struct {
	DNS        time.Duration
	Connect    time.Duration
	TLS        time.Duration
	Redirect   time.Duration
	TTFB       time.Duration
	Download   time.Duration
	Total      time.Duration
	ConnReused bool
}

// Hop records one step in a redirect chain. The last hop is the final response.
type Hop struct {
	URL    string
	Status int
}

// Result is what Fetch returns: timings, redirect chain, and optionally body/hash.
type Result struct {
	URL           string // final URL (same as last Hop.URL)
	Status        int    // final status code
	HTTPVersion   string // resp.Proto on the final hop, e.g. "HTTP/2.0"
	ContentType   string // Content-Type header on the final hop
	ContentLength int64  // Content-Length header; -1 when not provided (chunked / HTTP/2 framing)
	CacheControl  string // Cache-Control header on the final hop
	Age           *int   // parsed Age header in seconds on the final hop; nil when missing or unparseable
	Bytes         []byte // populated when Options.WantBody
	Size          int64  // body size in bytes
	Digest        string // lowercase hex SHA-256 when Options.WantHash
	Hops          []Hop  // entire chain: original → ... → final
	Timing        Timing
}

// Options controls what Fetch retains from the response body.
type Options struct {
	WantBody bool // keep the full body in Result.Bytes
	WantHash bool // compute streaming SHA-256
}

// Client is a reusable HTTP client. Construct via New.
type Client struct {
	http      *http.Client
	userAgent string
}

func New(timeout time.Duration, insecure bool, userAgent string) *Client {
	tr := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		TLSClientConfig:       &tls.Config{InsecureSkipVerify: insecure},
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          100,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}
	return &Client{
		http: &http.Client{
			Timeout:   timeout,
			Transport: tr,
			// Always handle redirects manually so we can time each hop.
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		userAgent: userAgent,
	}
}

// Fetch issues a GET, follows redirects manually, and returns timing data
// plus the body (if requested) and its SHA-256 (if requested).
func (c *Client) Fetch(ctx context.Context, target string, opts Options) (*Result, error) {
	started := time.Now()
	result := &Result{}
	currentURL := target
	var redirectTime time.Duration

	for redirects := 0; ; redirects++ {
		if redirects > maxRedirects {
			return nil, fmt.Errorf("too many redirects (>%d) starting from %s", maxRedirects, target)
		}

		var dnsStart, connStart, tlsStart, ttfbAt time.Time
		var dnsDur, connDur, tlsDur time.Duration
		var reused bool

		trace := &httptrace.ClientTrace{
			DNSStart: func(httptrace.DNSStartInfo) { dnsStart = time.Now() },
			DNSDone: func(httptrace.DNSDoneInfo) {
				if !dnsStart.IsZero() {
					dnsDur = time.Since(dnsStart)
				}
			},
			ConnectStart: func(_, _ string) { connStart = time.Now() },
			ConnectDone: func(_, _ string, _ error) {
				if !connStart.IsZero() {
					connDur = time.Since(connStart)
				}
			},
			TLSHandshakeStart: func() { tlsStart = time.Now() },
			TLSHandshakeDone: func(tls.ConnectionState, error) {
				if !tlsStart.IsZero() {
					tlsDur = time.Since(tlsStart)
				}
			},
			GotConn:              func(info httptrace.GotConnInfo) { reused = info.Reused },
			GotFirstResponseByte: func() { ttfbAt = time.Now() },
		}

		hopStart := time.Now()
		req, err := http.NewRequestWithContext(
			httptrace.WithClientTrace(ctx, trace), "GET", currentURL, nil)
		if err != nil {
			return nil, fmt.Errorf("build request for %s: %w", currentURL, err)
		}
		req.Header.Set("User-Agent", c.userAgent)
		req.Header.Set("Accept-Encoding", "identity")

		resp, err := c.http.Do(req)
		if err != nil {
			return nil, fmt.Errorf("GET %s: %w", currentURL, err)
		}

		// Redirect: record hop, advance to Location.
		if resp.StatusCode >= 300 && resp.StatusCode < 400 && resp.Header.Get("Location") != "" {
			loc := resp.Header.Get("Location")
			_, _ = io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			result.Hops = append(result.Hops, Hop{URL: currentURL, Status: resp.StatusCode})
			next, err := url.Parse(loc)
			if err != nil {
				return nil, fmt.Errorf("GET %s: invalid Location %q: %w", currentURL, loc, err)
			}
			currentURL = req.URL.ResolveReference(next).String()
			redirectTime += time.Since(hopStart)
			continue
		}

		// Final response. Drain and record it even for non-2xx statuses so callers
		// can report status, headers, size, and timing for HTTP failures.
		bodyStart := time.Now()
		size, digest, body, err := drain(resp.Body, opts)
		resp.Body.Close()
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", currentURL, err)
		}
		bodyEnd := time.Now()

		var ttfb time.Duration
		if !ttfbAt.IsZero() {
			ttfb = ttfbAt.Sub(hopStart)
		}

		result.Hops = append(result.Hops, Hop{URL: currentURL, Status: resp.StatusCode})
		result.URL = currentURL
		result.Status = resp.StatusCode
		result.HTTPVersion = resp.Proto
		result.ContentType = resp.Header.Get("Content-Type")
		result.ContentLength = resp.ContentLength
		result.CacheControl = resp.Header.Get("Cache-Control")
		if age, err := strconv.Atoi(strings.TrimSpace(resp.Header.Get("Age"))); err == nil {
			result.Age = &age
		}
		result.Bytes = body
		result.Size = size
		result.Digest = digest
		result.Timing = Timing{
			DNS:        dnsDur,
			Connect:    connDur,
			TLS:        tlsDur,
			Redirect:   redirectTime,
			TTFB:       ttfb,
			Download:   bodyEnd.Sub(bodyStart),
			Total:      time.Since(started),
			ConnReused: reused,
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return result, fmt.Errorf("GET %s: HTTP %d", currentURL, resp.StatusCode)
		}
		return result, nil
	}
}

func drain(r io.Reader, opts Options) (size int64, digest string, body []byte, err error) {
	var sinks []io.Writer
	var buf *bytes.Buffer
	var h = sha256.New()

	if opts.WantHash {
		sinks = append(sinks, h)
	}
	if opts.WantBody {
		buf = &bytes.Buffer{}
		sinks = append(sinks, buf)
	}

	var w io.Writer
	switch len(sinks) {
	case 0:
		w = io.Discard
	case 1:
		w = sinks[0]
	default:
		w = io.MultiWriter(sinks...)
	}

	n, err := io.Copy(w, r)
	if err != nil {
		return 0, "", nil, err
	}
	if opts.WantHash {
		digest = hex.EncodeToString(h.Sum(nil))
	}
	if buf != nil {
		body = buf.Bytes()
	}
	return n, digest, body, nil
}

// HasRedirect reports whether the request was redirected at least once.
func (r *Result) HasRedirect() bool { return len(r.Hops) > 1 }

// OriginalURL returns the first URL in the redirect chain.
func (r *Result) OriginalURL() string {
	if len(r.Hops) == 0 {
		return r.URL
	}
	return r.Hops[0].URL
}
