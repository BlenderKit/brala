package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestBenchDumpFilename(t *testing.T) {
	ts := time.Date(2026, 5, 27, 14, 30, 52, 0, time.UTC)
	tests := []struct {
		name  string
		url   string
		count int
		want  string
	}{
		{"host and path", "https://example.com/blender-library/", 20, "brala_bench_example.com_blender-library_n20_2026-05-27_143052.json"},
		{"no path slug", "https://example.com/", 5, "brala_bench_example.com_n5_2026-05-27_143052.json"},
		{"count all", "https://example.com/lib/", countAll, "brala_bench_example.com_lib_nall_2026-05-27_143052.json"},
		{"unsafe chars sanitized", "https://h:8080/a/b c/", 1, "brala_bench_h_8080_a_b_c_n1_2026-05-27_143052.json"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := benchDumpFilename(tt.url, tt.count, ts); got != tt.want {
				t.Errorf("benchDumpFilename = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestNextFreeBenchFile(t *testing.T) {
	dir := t.TempDir()
	name := "run.json"

	first, err := nextFreeBenchFile(dir, name)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(first) != "run.json" {
		t.Errorf("first = %q, want run.json", filepath.Base(first))
	}
	if err := os.WriteFile(first, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}

	second, err := nextFreeBenchFile(dir, name)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(second) != "run_1.json" {
		t.Errorf("second = %q, want run_1.json", filepath.Base(second))
	}
}

func TestSanitizeForFilename(t *testing.T) {
	tests := map[string]string{
		"example.com":   "example.com",
		"a/b c":         "a_b_c",
		"__leading__":   "leading",
		"weird!@#chars": "weird_chars",
	}
	for in, want := range tests {
		if got := sanitizeForFilename(in); got != want {
			t.Errorf("sanitizeForFilename(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestBenchDumpAndViewRoundTrip(t *testing.T) {
	// Run a real bench into a temp dir, then replay it with bench-view: the
	// summary must reproduce without re-fetching, and exit status must match.
	dir := t.TempDir()
	base := serveLibrary(t, nil)

	_, _, err := runCLI(t, "bench", base, "-t", "assets", "-n", "all", "--seed=3", "-O", dir)
	if err != nil {
		t.Fatalf("bench -O failed: %v", err)
	}

	dumps, _ := filepath.Glob(filepath.Join(dir, "*.json"))
	if len(dumps) != 1 {
		t.Fatalf("expected exactly one dump file, got %d: %v", len(dumps), dumps)
	}

	// The dump is self-describing and valid JSON with the expected schema.
	data, err := os.ReadFile(dumps[0])
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"schema": "`+benchDumpSchema+`"`) {
		t.Errorf("dump missing schema field:\n%s", data)
	}

	stdout, _, err := runCLI(t, "bench-view", dumps[0])
	if err != nil {
		t.Fatalf("bench-view failed: %v", err)
	}
	if !strings.Contains(stdout, "Remote Asset Library") {
		t.Errorf("bench-view stdout missing summary header:\n%s", stdout)
	}
	if !strings.Contains(stdout, "assets") {
		t.Errorf("bench-view stdout missing assets section:\n%s", stdout)
	}
}

func TestBenchViewRejectsUnknownSchema(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(path, []byte(`{"schema":"not-brala"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	_, _, err := runCLI(t, "bench-view", path)
	if err == nil || !strings.Contains(err.Error(), "unknown schema") {
		t.Fatalf("err = %v, want unknown schema", err)
	}
}

func TestBenchViewReportsRecordedFailures(t *testing.T) {
	// A dump whose section records a failure must make bench-view exit non-zero.
	dir := t.TempDir()
	base := serveLibrary(t, map[string]libMod{
		pathAsset: {corrupt: true},
	})
	// Bench fails (hash mismatch) but still writes the dump recording the failure.
	_, _, _ = runCLI(t, "bench", base, "-t", "assets", "-n", "all", "--seed=3", "-O", dir)

	dumps, _ := filepath.Glob(filepath.Join(dir, "*.json"))
	if len(dumps) != 1 {
		t.Fatalf("expected one dump, got %v", dumps)
	}
	_, _, err := runCLI(t, "bench-view", dumps[0])
	if err == nil || !strings.Contains(err.Error(), "problem(s) recorded") {
		t.Fatalf("err = %v, want recorded problems", err)
	}
}
