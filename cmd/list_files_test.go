package cmd

import (
	"strings"
	"testing"
)

func TestListFilesHappyPath(t *testing.T) {
	base := serveLibrary(t, nil)
	stdout, stderr, err := runCLI(t, "list-files", base)
	if err != nil {
		t.Fatalf("list-files failed: %v\nstderr:\n%s", err, stderr)
	}
	// Paths are emitted to stdout, one per line, exactly as declared in the
	// manifest and in manifest order.
	want := "models/cube.blend\nmodels/donut.blend\nmodels/sphere.blend\n"
	if stdout != want {
		t.Errorf("stdout = %q, want %q", stdout, want)
	}
}

func TestListFilesWarnsOnPageProblemsAndContinues(t *testing.T) {
	base := serveJSONLibrary(t, brushProblemPage(t))
	stdout, stderr, err := runCLI(t, "list-files", base)
	if err != nil {
		t.Fatalf("list-files should succeed despite validation problems: %v\nstderr:\n%s", err, stderr)
	}
	if stdout != "brushs/x/b.blend\n" {
		t.Errorf("stdout = %q, want the file path", stdout)
	}
	if !strings.Contains(stderr, "6 validation problem(s); listing anyway") {
		t.Errorf("stderr missing validation warning:\n%s", stderr)
	}
	if !strings.Contains(stderr, "[... and 2 more similar issues]") {
		t.Errorf("stderr missing elision line:\n%s", stderr)
	}
}

func TestListFilesURLFormat(t *testing.T) {
	base := serveLibrary(t, nil)
	stdout, stderr, err := runCLI(t, "list-files", base, "-f", "url")
	if err != nil {
		t.Fatalf("list-files -f url failed: %v\nstderr:\n%s", err, stderr)
	}
	want := base + "models/cube.blend\n" +
		base + "models/donut.blend\n" +
		base + "models/sphere.blend\n"
	if stdout != want {
		t.Errorf("stdout = %q, want %q", stdout, want)
	}
}

func TestListFilesOneline(t *testing.T) {
	base := serveLibrary(t, nil)
	stdout, stderr, err := runCLI(t, "list-files", base, "--oneline")
	if err != nil {
		t.Fatalf("list-files --oneline failed: %v\nstderr:\n%s", err, stderr)
	}
	want := "models/cube.blend,models/donut.blend,models/sphere.blend\n"
	if stdout != want {
		t.Errorf("stdout = %q, want %q", stdout, want)
	}
}

// The minimal fixture uses non-BlenderKit paths (no UUID segment), so the
// bk_asset_uuid format must fail cleanly without emitting a partial list.
func TestListFilesUUIDFormatErrorsOnNonBlenderKitPaths(t *testing.T) {
	base := serveLibrary(t, nil)
	stdout, _, err := runCLI(t, "list-files", base, "-f", "bk_asset_uuid")
	if err == nil {
		t.Fatalf("expected error for paths without a UUID")
	}
	if !strings.Contains(err.Error(), "no BlenderKit asset UUID") {
		t.Errorf("err = %v, want UUID format error", err)
	}
	if stdout != "" {
		t.Errorf("expected no paths on stdout, got %q", stdout)
	}
}

func TestListFilesRejectsUnknownFormat(t *testing.T) {
	base := serveLibrary(t, nil)
	_, _, err := runCLI(t, "list-files", base, "-f", "bogus")
	if err == nil || !strings.Contains(err.Error(), "unknown format") {
		t.Fatalf("err = %v, want unknown format error", err)
	}
}

func TestListFilesCorruptIndexHashMismatch(t *testing.T) {
	base := serveLibrary(t, map[string]libMod{
		pathIndex: {corrupt: true},
	})
	stdout, stderr, err := runCLI(t, "list-files", base)
	if err == nil {
		t.Fatalf("expected error on corrupt asset-index")
	}
	if stdout != "" {
		t.Errorf("expected no paths on stdout, got %q", stdout)
	}
	if !strings.Contains(stderr, "hash mismatch") {
		t.Errorf("stderr missing hash mismatch:\n%s", stderr)
	}
}

func TestListFilesMetaNotFound(t *testing.T) {
	base := serveLibrary(t, map[string]libMod{
		pathMeta: {status: 404},
	})
	_, stderr, err := runCLI(t, "list-files", base)
	if err == nil {
		t.Fatalf("expected error on missing meta")
	}
	if !strings.Contains(stderr, "HTTP 404") {
		t.Errorf("stderr missing HTTP 404:\n%s", stderr)
	}
}

func TestListFilesRejectsNonHTTPURL(t *testing.T) {
	_, _, err := runCLI(t, "list-files", "ftp://example.com/lib")
	if err == nil || !strings.Contains(err.Error(), "http") {
		t.Fatalf("err = %v, want http scheme error", err)
	}
}

func TestBkAssetUUID(t *testing.T) {
	cases := []struct {
		path    string
		want    string
		wantErr bool
	}{
		{"models/c2faf2bc-9645-4b5c-8c45-fd7160743178/afghan_4df24643.blend", "c2faf2bc-9645-4b5c-8c45-fd7160743178", false},
		{"materials/1c5a3fe8-f3b3-4dcb-b67b-42b4c61725e6/wallpaper_6c0e9dd1.blend", "1c5a3fe8-f3b3-4dcb-b67b-42b4c61725e6", false},
		{"models/cube.blend", "", true},                    // second segment is a filename, not a UUID
		{"c2faf2bc-9645-4b5c-8c45-fd7160743178", "", true}, // no category prefix / single segment
		{"models/not-a-uuid/file.blend", "", true},
	}
	for _, tc := range cases {
		got, err := bkAssetUUID(tc.path)
		if tc.wantErr {
			if err == nil {
				t.Errorf("bkAssetUUID(%q) = %q, want error", tc.path, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("bkAssetUUID(%q) unexpected error: %v", tc.path, err)
		}
		if got != tc.want {
			t.Errorf("bkAssetUUID(%q) = %q, want %q", tc.path, got, tc.want)
		}
	}
}

// A BlenderKit asset can declare several files (e.g. per Blender version), all
// under the same UUID directory; the uuid format collapses them to one entry,
// keeping first-seen order.
func TestFormatFilePathsUUIDDedup(t *testing.T) {
	paths := []string{
		"models/c2faf2bc-9645-4b5c-8c45-fd7160743178/asset_a.blend",
		"models/c2faf2bc-9645-4b5c-8c45-fd7160743178/asset_a_44.blend",
		"materials/1c5a3fe8-f3b3-4dcb-b67b-42b4c61725e6/asset_b.blend",
	}
	got, err := formatFilePaths("https://example.com/lib/", paths, formatUUID)
	if err != nil {
		t.Fatalf("formatFilePaths: %v", err)
	}
	want := []string{
		"c2faf2bc-9645-4b5c-8c45-fd7160743178",
		"1c5a3fe8-f3b3-4dcb-b67b-42b4c61725e6",
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("got %v, want %v", got, want)
	}
}
