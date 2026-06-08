package library

import (
	"testing"

	"github.com/BlenderKit/brala/internal/manifest"
)

func TestNormalizeBase(t *testing.T) {
	tests := []struct {
		in, want string
	}{
		{"https://e.com/lib", "https://e.com/lib/"},
		{"https://e.com/lib/", "https://e.com/lib/"},
		{"https://e.com", "https://e.com/"},
	}
	for _, tt := range tests {
		if got := NormalizeBase(tt.in); got != tt.want {
			t.Errorf("NormalizeBase(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestJoin(t *testing.T) {
	tests := []struct {
		name, base, ref, want string
		wantErr               bool
	}{
		{"relative", "https://e.com/lib/", "_v1/asset-index.json", "https://e.com/lib/_v1/asset-index.json", false},
		{"nested relative", "https://e.com/lib/", "models/cube.blend", "https://e.com/lib/models/cube.blend", false},
		{"absolute ref overrides", "https://e.com/lib/", "https://cdn.com/x.json", "https://cdn.com/x.json", false},
		{"parent traversal", "https://e.com/lib/sub/", "../a.json", "https://e.com/lib/a.json", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Join(tt.base, tt.ref)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if got != tt.want {
				t.Fatalf("Join(%q,%q) = %q, want %q", tt.base, tt.ref, got, tt.want)
			}
		})
	}
}

func TestAllFilesAndThumbnails(t *testing.T) {
	pages := []manifest.Page{
		{
			Files: []manifest.File{{Path: "a.blend"}, {Path: "b.blend"}},
			Assets: []manifest.Asset{
				{Name: "A", Thumbnail: &manifest.Thumbnail{URL: "a.webp"}},
				{Name: "B"}, // no thumbnail
			},
		},
		{
			Files:  []manifest.File{{Path: "c.blend"}},
			Assets: []manifest.Asset{{Name: "C", Thumbnail: &manifest.Thumbnail{URL: "c.webp"}}},
		},
	}

	files := AllFiles(pages)
	if len(files) != 3 {
		t.Errorf("AllFiles len = %d, want 3", len(files))
	}

	thumbs := AllThumbnails(pages)
	if len(thumbs) != 2 {
		t.Errorf("AllThumbnails len = %d, want 2 (B has none)", len(thumbs))
	}
	if thumbs[0].URL != "a.webp" || thumbs[1].URL != "c.webp" {
		t.Errorf("unexpected thumbnail order: %+v", thumbs)
	}
}
