package cmd

import (
	"strings"
	"testing"
)

func TestCheckHappyPath(t *testing.T) {
	base := serveLibrary(t, nil)
	stdout, stderr, err := runCLI(t, "check", base)
	if err != nil {
		t.Fatalf("check failed: %v\nstderr:\n%s", err, stderr)
	}
	if !strings.Contains(stdout, "✓ library at "+base+" is valid") {
		t.Errorf("stdout missing marked validity line:\n%s", stdout)
	}
	// Spot-check progress on the log channel and the aggregate cross-checks.
	for _, want := range []string{
		"meta structure valid",
		"asset-index structure valid",
		"asset_count aggregate matches (3)",
		"file_count aggregate matches (3)",
		"asset_size_bytes aggregate matches (343069)",
	} {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr missing %q:\n%s", want, stderr)
		}
	}
}

func TestCheckCorruptIndexHashMismatch(t *testing.T) {
	base := serveLibrary(t, map[string]libMod{
		pathIndex: {corrupt: true},
	})
	_, stderr, err := runCLI(t, "check", base)
	if err == nil {
		t.Fatalf("expected error on corrupt asset-index")
	}
	if !strings.Contains(stderr, "hash mismatch") {
		t.Errorf("stderr missing hash mismatch:\n%s", stderr)
	}
}

func TestCheckCorruptPageHashMismatch(t *testing.T) {
	base := serveLibrary(t, map[string]libMod{
		pathPage: {corrupt: true},
	})
	_, _, err := runCLI(t, "check", base)
	if err == nil {
		t.Fatalf("expected error on corrupt page")
	}
}

func TestCheckMetaNotFound(t *testing.T) {
	base := serveLibrary(t, map[string]libMod{
		pathMeta: {status: 404},
	})
	_, stderr, err := runCLI(t, "check", base)
	if err == nil {
		t.Fatalf("expected error on missing meta")
	}
	if !strings.Contains(stderr, "HTTP 404") {
		t.Errorf("stderr missing HTTP 404:\n%s", stderr)
	}
}

func TestCheckMalformedMetaJSON(t *testing.T) {
	base := serveLibrary(t, map[string]libMod{
		pathMeta: {body: []byte("{not json")},
	})
	_, stderr, err := runCLI(t, "check", base)
	if err == nil {
		t.Fatalf("expected error on malformed meta JSON")
	}
	if !strings.Contains(stderr, "invalid JSON") {
		t.Errorf("stderr missing invalid JSON:\n%s", stderr)
	}
}

func TestCheckFollowsIndexRedirect(t *testing.T) {
	// The index is fetched from a different path; the manual redirect handling
	// must still verify the hash against the final body and report the hop.
	base := serveLibrary(t, map[string]libMod{
		pathIndex: {location: "/_v1/asset-index.json?__redir=1"},
	})
	// The redirect target carries the __redir marker so the server returns the
	// real index body, so the hash still matches against meta.
	stdout, stderr, err := runCLI(t, "check", base)
	if err != nil {
		t.Fatalf("check with redirect failed: %v\nstderr:\n%s", err, stderr)
	}
	if !strings.Contains(stderr, "redirected to") {
		t.Errorf("stderr missing redirect note:\n%s", stderr)
	}
	if !strings.Contains(stdout, "is valid") {
		t.Errorf("stdout missing validity line:\n%s", stdout)
	}
}

func TestCheckFollowsMetaRedirect(t *testing.T) {
	base := serveLibrary(t, map[string]libMod{
		pathMeta: {location: pathMeta + "?__redir=1"},
	})
	stdout, stderr, err := runCLI(t, "check", base)
	if err != nil {
		t.Fatalf("check with meta redirect failed: %v\nstderr:\n%s", err, stderr)
	}
	if !strings.Contains(stderr, "redirected to: ") ||
		!strings.Contains(stderr, pathMeta+"?__redir=1") {
		t.Errorf("stderr missing meta redirect note:\n%s", stderr)
	}
	if !strings.Contains(stdout, "is valid") {
		t.Errorf("stdout missing validity line:\n%s", stdout)
	}
}

func TestCheckReportsAllProblemsGrouped(t *testing.T) {
	base := serveJSONLibrary(t, brushProblemPage(t))
	stdout, stderr, err := runCLI(t, "check", base)
	if err == nil {
		t.Fatalf("expected check to fail on page with problems")
	}
	// Brush problems: three examples, then the rest elided. The other kind
	// (bl_versions) must still be shown in full despite the elision.
	for _, want := range []string{
		"6 structure problem(s)",
		`BRUSH asset "Brush 0"`,
		`BRUSH asset "Brush 1"`,
		`BRUSH asset "Brush 2"`,
		"[... and 2 more similar issues]",
		"assets[5].bl_versions is required",
	} {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr missing %q:\n%s", want, stderr)
		}
	}
	if strings.Contains(stderr, `"Brush 3"`) || strings.Contains(stderr, `"Brush 4"`) {
		t.Errorf("stderr shows elided brush problems:\n%s", stderr)
	}
	// Aggregate cross-checks still run: the page parsed fully.
	if !strings.Contains(stderr, "asset_count aggregate matches (6)") {
		t.Errorf("stderr missing aggregate cross-check:\n%s", stderr)
	}
	if !strings.Contains(stdout, "✗ 6 problem(s) found") {
		t.Errorf("stdout missing marked problem count:\n%s", stdout)
	}
}

func TestCheckRejectsNonHTTPURL(t *testing.T) {
	_, _, err := runCLI(t, "check", "ftp://example.com/lib")
	if err == nil || !strings.Contains(err.Error(), "http") {
		t.Fatalf("err = %v, want http scheme error", err)
	}
}
