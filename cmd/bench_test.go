package cmd

import (
	"strings"
	"testing"
	"time"
)

func TestBenchHappyPathAllTargets(t *testing.T) {
	base := serveLibrary(t, nil)
	_, stderr, err := runCLI(t, "bench", base, "--seed=1", "-n", "all")
	if err != nil {
		t.Fatalf("bench failed: %v\nstderr:\n%s", err, stderr)
	}
	for _, want := range []string{
		"Benchmark: manifests",
		"Benchmark: thumbs",
		"Benchmark: assets",
	} {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr missing %q:\n%s", want, stderr)
		}
	}
}

func TestBenchAssetSizeAndHashVerified(t *testing.T) {
	base := serveLibrary(t, nil)
	_, _, err := runCLI(t, "bench", base, "-t", "assets", "-n", "all", "--seed=1")
	if err != nil {
		t.Fatalf("bench assets failed: %v", err)
	}
}

func TestBenchCorruptAssetFailsOnHash(t *testing.T) {
	base := serveLibrary(t, map[string]libMod{
		pathAsset: {corrupt: true},
	})
	_, stderr, err := runCLI(t, "bench", base, "-t", "assets", "-n", "all", "--seed=1")
	if err == nil {
		t.Fatalf("expected failure on corrupt asset")
	}
	if !strings.Contains(stderr, "hash mismatch") {
		t.Errorf("stderr missing hash mismatch:\n%s", stderr)
	}
}

func TestBenchCorruptAssetPassesWithChecksumDisabled(t *testing.T) {
	// Flipping one byte keeps the size identical, so with --checksum=false the
	// asset passes (no hash is computed or compared).
	base := serveLibrary(t, map[string]libMod{
		pathAsset: {corrupt: true},
	})
	_, _, err := runCLI(t, "bench", base, "-t", "assets", "-n", "all", "--seed=1", "--checksum=false")
	if err != nil {
		t.Fatalf("bench with --checksum=false should pass: %v", err)
	}
}

func TestBenchCheckFailsOnPageProblems(t *testing.T) {
	// The structure checks run during setup; the benchmark itself completes,
	// but the problems are reported and fail the exit code.
	base := serveJSONLibrary(t, brushProblemPage(t))
	_, stderr, err := runCLI(t, "bench", base, "-t", "manifests", "--seed=1")
	if err == nil {
		t.Fatalf("expected bench to fail on page with problems")
	}
	for _, want := range []string{
		"6 structure problem(s)",
		`BRUSH asset "Brush 0"`,
		"[... and 2 more similar issues]",
		"Benchmark: manifests",
		"6 problem(s) during benchmark",
	} {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr missing %q:\n%s", want, stderr)
		}
	}
}

func TestBenchCheckDisabledSkipsValidation(t *testing.T) {
	base := serveJSONLibrary(t, brushProblemPage(t))
	_, stderr, err := runCLI(t, "bench", base, "-t", "manifests", "--seed=1", "--check=false")
	if err != nil {
		t.Fatalf("bench with --check=false should pass: %v\nstderr:\n%s", err, stderr)
	}
	if strings.Contains(stderr, "brush mode property") {
		t.Errorf("stderr shows validation problems despite --check=false:\n%s", stderr)
	}
}

func TestBenchTruncatedAssetFailsOnSize(t *testing.T) {
	// A short body differs in size from the manifest even with checksum off.
	base := serveLibrary(t, map[string]libMod{
		pathAsset: {body: []byte("short")},
	})
	_, stderr, err := runCLI(t, "bench", base, "-t", "assets", "-n", "all", "--seed=1", "--checksum=false")
	if err == nil {
		t.Fatalf("expected failure on truncated asset")
	}
	if !strings.Contains(stderr, "size mismatch") {
		t.Errorf("stderr missing size mismatch:\n%s", stderr)
	}
}

func TestBenchThumbWrongContentTypeWarns(t *testing.T) {
	// A non-image Content-Type is a warning, not a failure: the bench still
	// succeeds (hash/size are fine) but emits the warning line.
	base := serveLibrary(t, map[string]libMod{
		pathThumb: {contentType: "application/octet-stream"},
	})
	_, stderr, err := runCLI(t, "bench", base, "-t", "thumbs", "-n", "all", "--seed=1")
	if err != nil {
		t.Fatalf("bench thumbs failed: %v\nstderr:\n%s", err, stderr)
	}
	if !strings.Contains(stderr, "expected image/*") {
		t.Errorf("stderr missing content-type warning:\n%s", stderr)
	}
}

func TestBenchSetupFailsOnMissingMeta(t *testing.T) {
	base := serveLibrary(t, map[string]libMod{
		pathMeta: {status: 500},
	})
	_, _, err := runCLI(t, "bench", base)
	if err == nil {
		t.Fatalf("expected setup failure when meta is unavailable")
	}
}

func TestBenchSkipWithCountZero(t *testing.T) {
	base := serveLibrary(t, nil)
	_, stderr, err := runCLI(t, "bench", base, "-t", "thumbs", "-n", "0")
	if err != nil {
		t.Fatalf("bench -n 0 failed: %v", err)
	}
	if !strings.Contains(stderr, "skipped (--count 0)") {
		t.Errorf("stderr missing skip note:\n%s", stderr)
	}
}

func TestBenchConcurrent(t *testing.T) {
	base := serveLibrary(t, nil)
	_, _, err := runCLI(t, "bench", base, "-t", "assets,thumbs", "-n", "all", "--concurrency=3", "--seed=7")
	if err != nil {
		t.Fatalf("concurrent bench failed: %v", err)
	}
}

// --- Pure-logic unit tests (no server) ---

func TestParseBenchTargets(t *testing.T) {
	tests := []struct {
		name    string
		in      []string
		want    benchTargets
		wantErr bool
	}{
		{"empty means all", nil, benchTargets{true, true, true}, false},
		{"explicit all", []string{"all"}, benchTargets{true, true, true}, false},
		{"single", []string{"thumbs"}, benchTargets{thumbs: true}, false},
		{"comma-split via cobra arrives pre-split", []string{"thumbs", "assets"}, benchTargets{thumbs: true, assets: true}, false},
		{"unknown", []string{"bogus"}, benchTargets{}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseBenchTargets(tt.in)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if err == nil && got != tt.want {
				t.Fatalf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestBenchTargetsCount(t *testing.T) {
	if n := (benchTargets{true, true, true}).count(); n != 3 {
		t.Errorf("count = %d, want 3", n)
	}
	if n := (benchTargets{thumbs: true}).count(); n != 1 {
		t.Errorf("count = %d, want 1", n)
	}
}

func TestCountValue(t *testing.T) {
	var c countValue
	if err := c.Set("all"); err != nil || c.n != countAll {
		t.Errorf("Set(all): n=%d err=%v", c.n, err)
	}
	if c.String() != "all" {
		t.Errorf("String(all) = %q", c.String())
	}
	if err := c.Set("0"); err != nil || c.n != 0 {
		t.Errorf("Set(0): n=%d err=%v", c.n, err)
	}
	if err := c.Set("25"); err != nil || c.n != 25 {
		t.Errorf("Set(25): n=%d err=%v", c.n, err)
	}
	if c.String() != "25" {
		t.Errorf("String(25) = %q", c.String())
	}
	if err := c.Set("-3"); err == nil {
		t.Errorf("Set(-3) should error")
	}
	if err := c.Set("abc"); err == nil {
		t.Errorf("Set(abc) should error")
	}
}

func TestSampleItemsDeterministic(t *testing.T) {
	items := make([]benchItem, 10)
	for i := range items {
		items[i] = benchItem{Label: string(rune('a' + i))}
	}

	a, info := sampleItems(items, 3, deriveRNG(42, "thumbs"), "thumbs", 42)
	b, _ := sampleItems(items, 3, deriveRNG(42, "thumbs"), "thumbs", 42)
	if len(a) != 3 {
		t.Fatalf("sample len = %d, want 3", len(a))
	}
	for i := range a {
		if a[i].Label != b[i].Label {
			t.Fatalf("same seed produced different samples: %v vs %v", a, b)
		}
	}
	if !strings.Contains(info, "seed=42") {
		t.Errorf("info missing seed: %q", info)
	}

	// count==all and count>=len return everything with no info line.
	all, info := sampleItems(items, countAll, deriveRNG(1, "x"), "x", 1)
	if len(all) != len(items) || info != "" {
		t.Errorf("countAll: len=%d info=%q", len(all), info)
	}

	// count==0 skips.
	none, info := sampleItems(items, 0, deriveRNG(1, "x"), "x", 1)
	if none != nil || !strings.Contains(info, "skipped") {
		t.Errorf("count 0: items=%v info=%q", none, info)
	}
}

func TestDeriveRNGStablePerTargetIndependentOfOrder(t *testing.T) {
	items := make([]benchItem, 10)
	for i := range items {
		items[i] = benchItem{Label: string(rune('a' + i))}
	}
	// The asset sample must not depend on whether thumbs were sampled first.
	assetsFirst, _ := sampleItems(items, 3, deriveRNG(99, "assets"), "assets", 99)
	_, _ = sampleItems(items, 3, deriveRNG(99, "thumbs"), "thumbs", 99)
	assetsAgain, _ := sampleItems(items, 3, deriveRNG(99, "assets"), "assets", 99)
	for i := range assetsFirst {
		if assetsFirst[i].Label != assetsAgain[i].Label {
			t.Fatalf("asset sample coupled to thumb sampling: %v vs %v", assetsFirst, assetsAgain)
		}
	}
}

func TestPercentile(t *testing.T) {
	ds := []time.Duration{10, 20, 30, 40, 50}
	if got := percentile(ds, 0); got != 10 {
		t.Errorf("p0 = %v, want 10", got)
	}
	if got := percentile(ds, 100); got != 50 {
		t.Errorf("p100 = %v, want 50", got)
	}
	if got := percentile(nil, 50); got != 0 {
		t.Errorf("empty p50 = %v, want 0", got)
	}
}

func TestRequireHTTPScheme(t *testing.T) {
	tests := []struct {
		in      string
		wantErr bool
	}{
		{"https://e.com/lib", false},
		{"http://e.com/lib", false},
		{"ftp://e.com/lib", true},
		{"e.com/lib", true},      // no scheme
		{"https://", true},       // no host
	}
	for _, tt := range tests {
		err := requireHTTPScheme(tt.in)
		if (err != nil) != tt.wantErr {
			t.Errorf("requireHTTPScheme(%q) err = %v, wantErr %v", tt.in, err, tt.wantErr)
		}
	}
}
