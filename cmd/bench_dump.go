package cmd

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const benchDumpSchema = "brala-bench-v1"

// phaseNote documents the (non-additive) timing decomposition for any consumer
// who only has the JSON file. Kept short on purpose — the longer story lives
// in the README.
const phaseNote = "total_ms ~= redirect_ms + ttfb_ms + download_ms. " +
	"dns_ms, connect_ms, tls_ms are sub-phases of ttfb_ms on the final hop, " +
	"populated only when conn_reused is false."

type benchDump struct {
	Schema       string `json:"schema"`
	BralaVersion string `json:"brala_version"`
	RunID        string `json:"run_id"`
	Timestamp    string `json:"timestamp"`
	URL          string `json:"url"`
	Base         string `json:"base"`
	// Seed is the int64 RNG seed serialized as a string so consumers using
	// float64-based JSON parsers (Python json, JS, pd.read_json) don't lose
	// precision on values above 2^53.
	Seed      string             `json:"seed"`
	PhaseNote string             `json:"phase_note"`
	Flags     benchDumpFlags     `json:"flags"`
	Sections  []benchDumpSection `json:"sections"`
}

type benchDumpFlags struct {
	Targets []string `json:"targets"`
	// Count: -1 means "all"; 0 means skipped; otherwise the requested sample size.
	Count       int     `json:"count"`
	Concurrency int     `json:"concurrency"`
	Checksum    bool    `json:"checksum"`
	Check       bool    `json:"check"`
	TimeoutMs   float64 `json:"timeout_ms"`
	Insecure    bool    `json:"insecure,omitempty"`
	UserAgent   string  `json:"user_agent"`
}

type benchDumpSection struct {
	Label  string          `json:"label"`
	Failed int             `json:"failed"`
	Items  []benchDumpItem `json:"items"`
}

type benchDumpItem struct {
	Kind        string `json:"kind"`
	Item        string `json:"item"`
	URL         string `json:"url"`
	FinalURL    string `json:"final_url,omitempty"`
	Status      int    `json:"status"`
	HTTPVersion string `json:"http_version,omitempty"`
	ContentType string `json:"content_type,omitempty"`
	// ContentLength mirrors net/http: actual byte count when the server
	// declared one, -1 when omitted (chunked transfer or HTTP/2 framing).
	ContentLength int64  `json:"content_length"`
	CacheControl  string `json:"cache_control,omitempty"`
	// AgeS is the Age response header in seconds; omitted when not present,
	// so consumers see NaN (not 0) for non-edge-cached responses.
	AgeS        *int    `json:"age_s,omitempty"`
	Bytes       int64   `json:"bytes"`
	OK          bool    `json:"ok"`
	Error       string  `json:"error,omitempty"`
	Redirected  bool    `json:"redirected"`
	DNSms       float64 `json:"dns_ms"`
	ConnectMs   float64 `json:"connect_ms"`
	TLSms       float64 `json:"tls_ms"`
	RedirectMs  float64 `json:"redirect_ms"`
	TTFBms      float64 `json:"ttfb_ms"`
	DownloadMs  float64 `json:"download_ms"`
	TotalMs     float64 `json:"total_ms"`
	ConnReused  bool    `json:"conn_reused"`
	HashChecked bool    `json:"hash_checked"`
}

// writeBenchDump serializes the bench run into a self-contained JSON file
// inside cfg.resultDir and returns the resolved path. The directory must
// already exist.
func writeBenchDump(cfg benchConfig, rawURL, base string, started time.Time, sections []*benchSection) (string, error) {
	name := benchDumpFilename(rawURL, cfg.count, started)
	path, err := nextFreeBenchFile(cfg.resultDir, name)
	if err != nil {
		return "", err
	}
	dump := buildBenchDump(cfg, rawURL, base, started, sections)
	f, err := os.Create(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	enc := json.NewEncoder(f)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	if err := enc.Encode(dump); err != nil {
		return "", err
	}
	return path, nil
}

func buildBenchDump(cfg benchConfig, rawURL, base string, started time.Time, sections []*benchSection) *benchDump {
	d := &benchDump{
		Schema:       benchDumpSchema,
		BralaVersion: version,
		RunID:        newRunID(),
		Timestamp:    started.UTC().Format(time.RFC3339Nano),
		URL:          rawURL,
		Base:         base,
		Seed:         strconv.FormatInt(cfg.seed, 10),
		PhaseNote:    phaseNote,
		Flags: benchDumpFlags{
			Targets:     targetsToStrings(cfg.targets),
			Count:       cfg.count,
			Concurrency: cfg.concurrency,
			Checksum:    cfg.checksum,
			Check:       cfg.check,
			TimeoutMs:   ms(cfg.timeout),
			Insecure:    cfg.insecure,
			UserAgent:   cfg.userAgent,
		},
	}
	for _, sec := range sections {
		d.Sections = append(d.Sections, sectionToDump(sec))
	}
	return d
}

// newRunID returns a random RFC 4122 v4 UUID for tagging a single run, so
// dumps merged across files can be grouped without timestamp+seed collisions.
func newRunID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40 // version 4
	b[8] = (b[8] & 0x3f) | 0x80 // RFC 4122 variant
	h := hex.EncodeToString(b[:])
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:32]
}

func sectionToDump(sec *benchSection) benchDumpSection {
	out := benchDumpSection{Label: sec.Label, Failed: sec.Failed}
	out.Items = make([]benchDumpItem, 0, len(sec.Results))
	for _, o := range sec.Results {
		out.Items = append(out.Items, outcomeToDump(o))
	}
	return out
}

func outcomeToDump(o benchOutcome) benchDumpItem {
	j := benchDumpItem{
		Kind:          o.Item.Kind,
		Item:          o.Item.Label,
		URL:           o.Item.URL,
		OK:            o.Err == nil,
		ContentLength: -1, // overwritten below when a response was received
	}
	if o.Err != nil {
		j.Error = o.Err.Error()
	}
	if o.Res != nil {
		j.FinalURL = o.Res.URL
		j.Status = o.Res.Status
		j.HTTPVersion = o.Res.HTTPVersion
		j.ContentType = o.Res.ContentType
		j.ContentLength = o.Res.ContentLength
		j.CacheControl = o.Res.CacheControl
		j.AgeS = o.Res.Age
		j.Bytes = o.Res.Size
		j.Redirected = o.Res.HasRedirect()
		t := o.Res.Timing
		j.DNSms = ms(t.DNS)
		j.ConnectMs = ms(t.Connect)
		j.TLSms = ms(t.TLS)
		j.RedirectMs = ms(t.Redirect)
		j.TTFBms = ms(t.TTFB)
		j.DownloadMs = ms(t.Download)
		j.TotalMs = ms(t.Total)
		j.ConnReused = t.ConnReused
	}
	j.HashChecked = o.HashChecked
	return j
}

func targetsToStrings(t benchTargets) []string {
	var out []string
	if t.manifests {
		out = append(out, "manifests")
	}
	if t.thumbs {
		out = append(out, "thumbs")
	}
	if t.assets {
		out = append(out, "assets")
	}
	return out
}

// benchDumpFilename builds a filename like
// "brala_bench_<host>_<path>_n20_2026-05-27_143052.json" from the bench URL,
// requested sample count, and timestamp. The path slug is omitted when the URL
// has no path beyond "/".
func benchDumpFilename(rawURL string, count int, ts time.Time) string {
	stamp := ts.Format("2006-01-02_150405")
	countPart := benchCountFilenamePart(count)
	parts := []string{"brala_bench"}
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" {
		parts = append(parts, countPart, stamp)
		return strings.Join(parts, "_") + ".json"
	}
	parts = append(parts, sanitizeForFilename(u.Host))
	if pathSlug := sanitizeForFilename(strings.Trim(u.Path, "/")); pathSlug != "" {
		parts = append(parts, pathSlug)
	}
	parts = append(parts, countPart, stamp)
	return strings.Join(parts, "_") + ".json"
}

func benchCountFilenamePart(count int) string {
	if count == countAll {
		return "nall"
	}
	return "n" + strconv.Itoa(count)
}

var filenameUnsafe = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

func sanitizeForFilename(s string) string {
	s = filenameUnsafe.ReplaceAllString(s, "_")
	return strings.Trim(s, "_")
}

// nextFreeBenchFile returns the first path in dir that doesn't already exist,
// trying name first then name with "_1", "_2", ... suffixes before ".json".
func nextFreeBenchFile(dir, name string) (string, error) {
	stem := strings.TrimSuffix(name, ".json")
	for i := range 1000 {
		candidate := filepath.Join(dir, name)
		if i > 0 {
			candidate = filepath.Join(dir, fmt.Sprintf("%s_%d.json", stem, i))
		}
		_, err := os.Stat(candidate)
		if os.IsNotExist(err) {
			return candidate, nil
		}
		if err != nil {
			return "", err
		}
	}
	return "", fmt.Errorf("could not find an unused filename for %q in %s after 1000 tries", name, dir)
}
