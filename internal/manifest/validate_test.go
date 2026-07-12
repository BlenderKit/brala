package manifest

import (
	"encoding/json"
	"strings"
	"testing"
)

// A known-good 64-char hex digest reused across cases.
const goodHex = "0b169bed32cd0d28a93151c0377e0729e0f8246639828f6fe60d00db49161421"

func goodHash() string { return sha256Prefix + goodHex }

func TestParseSHA256(t *testing.T) {
	tests := []struct {
		name    string
		value   string
		want    string
		wantErr string
	}{
		{"valid", "SHA256:" + goodHex, goodHex, ""},
		{"uppercased hex normalized to lower", "SHA256:" + strings.ToUpper(goodHex), goodHex, ""},
		{"missing prefix", goodHex, "", "must start with"},
		{"wrong prefix", "MD5:" + goodHex, "", "must start with"},
		{"too short", "SHA256:abcd", "", "must be 64 chars"},
		{"too long", "SHA256:" + goodHex + "ab", "", "must be 64 chars"},
		{"not hex", "SHA256:" + strings.Repeat("g", 64), "", "not valid hex"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseSHA256(tt.value, "where")
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want containing %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected err: %v", err)
			}
			if got != tt.want {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestVerifyHash(t *testing.T) {
	t.Run("match", func(t *testing.T) {
		if err := VerifyHash(goodHex, goodHash(), "x"); err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
	})
	t.Run("case-insensitive match", func(t *testing.T) {
		if err := VerifyHash(strings.ToUpper(goodHex), goodHash(), "x"); err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
	})
	t.Run("mismatch", func(t *testing.T) {
		other := strings.Repeat("a", 64)
		err := VerifyHash(other, goodHash(), "x")
		if err == nil || !strings.Contains(err.Error(), "hash mismatch") {
			t.Fatalf("err = %v, want hash mismatch", err)
		}
	})
	t.Run("malformed expected propagates parse error", func(t *testing.T) {
		err := VerifyHash(goodHex, "SHA256:nope", "x")
		if err == nil || !strings.Contains(err.Error(), "64 chars") {
			t.Fatalf("err = %v, want parse error", err)
		}
	})
}

func TestValidateMeta(t *testing.T) {
	valid := func() *Meta {
		return &Meta{
			Name:    "Lib",
			Contact: Contact{Name: "N", URL: "https://e", Email: "e@e"},
			APIVersions: map[string]APIVersion{
				"v1": {URL: "_v1/asset-index.json", Hash: goodHash()},
			},
		}
	}

	if err := ValidateMeta(valid()); err != nil {
		t.Fatalf("valid meta rejected: %v", err)
	}

	tests := []struct {
		name    string
		mutate  func(*Meta)
		wantErr string
	}{
		{"empty name", func(m *Meta) { m.Name = "" }, "name"},
		{"missing contact name", func(m *Meta) { m.Contact.Name = "" }, "contact"},
		{"missing contact url", func(m *Meta) { m.Contact.URL = "" }, "contact"},
		{"missing contact email", func(m *Meta) { m.Contact.Email = "" }, "contact"},
		{"no api versions", func(m *Meta) { m.APIVersions = nil }, "api_versions"},
		{"missing v1", func(m *Meta) { m.APIVersions = map[string]APIVersion{"v2": {URL: "u", Hash: goodHash()}} }, "v1 is required"},
		{"empty v1 url", func(m *Meta) { v := m.APIVersions["v1"]; v.URL = ""; m.APIVersions["v1"] = v }, "url must be non-empty"},
		{"bad v1 hash", func(m *Meta) { v := m.APIVersions["v1"]; v.Hash = "nope"; m.APIVersions["v1"] = v }, "must start with"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := valid()
			tt.mutate(m)
			err := ValidateMeta(m)
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("err = %v, want containing %q", err, tt.wantErr)
			}
		})
	}
}

func TestValidateAssetIndex(t *testing.T) {
	valid := func() *AssetIndex {
		return &AssetIndex{
			SchemaVersion:  "1.0.0",
			AssetSizeBytes: 100,
			AssetCount:     1,
			FileCount:      1,
			Pages:          []PageRef{{URL: "_v1/assets-00000.json", Hash: goodHash()}},
		}
	}

	if err := ValidateAssetIndex(valid()); err != nil {
		t.Fatalf("valid index rejected: %v", err)
	}

	tests := []struct {
		name    string
		mutate  func(*AssetIndex)
		wantErr string
	}{
		{"empty schema", func(i *AssetIndex) { i.SchemaVersion = "" }, "schema_version"},
		{"negative size", func(i *AssetIndex) { i.AssetSizeBytes = -1 }, "asset_size_bytes"},
		{"negative asset count", func(i *AssetIndex) { i.AssetCount = -1 }, "asset_count"},
		{"negative file count", func(i *AssetIndex) { i.FileCount = -1 }, "file_count"},
		{"no pages", func(i *AssetIndex) { i.Pages = nil }, "pages must be a non-empty"},
		{"empty page url", func(i *AssetIndex) { i.Pages[0].URL = "" }, "pages[0].url"},
		{"bad page hash", func(i *AssetIndex) { i.Pages[0].Hash = "nope" }, "pages[0].hash"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			i := valid()
			tt.mutate(i)
			err := ValidateAssetIndex(i)
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("err = %v, want containing %q", err, tt.wantErr)
			}
		})
	}
}

func TestValidatePage(t *testing.T) {
	valid := func() *Page {
		return &Page{
			AssetCount: 1,
			FileCount:  1,
			Files: []File{
				{Path: "models/cube.blend", SizeInBytes: 10, Hash: goodHash()},
			},
			Assets: []Asset{
				{
					Name:       "Cube",
					IDType:     "OBJECT",
					Files:      []string{"models/cube.blend"},
					BlVersions: &BlVersions{Min: "5.2"},
					Thumbnail:  &Thumbnail{URL: "t.webp", Hash: goodHash()},
				},
			},
		}
	}

	if probs := ValidatePage(valid(), "page"); len(probs) != 0 {
		t.Fatalf("valid page rejected: %v", probs)
	}

	tests := []struct {
		name    string
		mutate  func(*Page)
		wantErr string
	}{
		{"asset_count mismatch", func(p *Page) { p.AssetCount = 2 }, "asset_count=2 but got 1"},
		{"file_count mismatch", func(p *Page) { p.FileCount = 2 }, "file_count=2 but got 1"},
		{"empty file path", func(p *Page) { p.Files[0].Path = "" }, "path must be non-empty"},
		{"negative file size", func(p *Page) { p.Files[0].SizeInBytes = -1 }, "size_in_bytes"},
		{"bad file hash", func(p *Page) { p.Files[0].Hash = "nope" }, "hash"},
		{"empty asset name", func(p *Page) { p.Assets[0].Name = "" }, "name must be non-empty"},
		{"empty id_type", func(p *Page) { p.Assets[0].IDType = "" }, "id_type"},
		{"asset with no files", func(p *Page) { p.Assets[0].Files = nil }, "files must be a non-empty"},
		{"asset references unknown path", func(p *Page) { p.Assets[0].Files = []string{"ghost.blend"} }, "references unknown path"},
		{"bad thumbnail hash", func(p *Page) { p.Assets[0].Thumbnail.Hash = "nope" }, "thumbnail.hash"},
		{"empty thumbnail url", func(p *Page) { p.Assets[0].Thumbnail.URL = "" }, "thumbnail.url"},
		{"missing bl_versions", func(p *Page) { p.Assets[0].BlVersions = nil }, "bl_versions is required"},
		{"empty bl_versions.min", func(p *Page) { p.Assets[0].BlVersions.Min = "" }, "bl_versions.min must be non-empty"},
		{"malformed bl_versions.min", func(p *Page) { p.Assets[0].BlVersions.Min = "5" }, "bl_versions.min must be in X.Y"},
		{"non-numeric bl_versions.min", func(p *Page) { p.Assets[0].BlVersions.Min = "5.x" }, "bl_versions.min must be in X.Y"},
		{"malformed bl_versions.until", func(p *Page) { p.Assets[0].BlVersions.Until = "six" }, "bl_versions.until must be in X.Y"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := valid()
			tt.mutate(p)
			probs := ValidatePage(p, "page")
			if !problemsContain(probs, tt.wantErr) {
				t.Fatalf("problems = %v, want one containing %q", probs, tt.wantErr)
			}
		})
	}
}

// problemsContain reports whether any problem message contains substr.
func problemsContain(probs []Problem, substr string) bool {
	for _, p := range probs {
		if strings.Contains(p.Msg, substr) {
			return true
		}
	}
	return false
}

func TestValidatePageCollectsAllProblems(t *testing.T) {
	// One page with independent defects in different assets: none may mask
	// another, and each carries its own grouping kind.
	p := &Page{
		AssetCount: 3,
		FileCount:  1,
		Files: []File{
			{Path: "a.blend", SizeInBytes: 1, Hash: goodHash()},
		},
		Assets: []Asset{
			{Name: "", IDType: "OBJECT", Files: []string{"a.blend"}, BlVersions: &BlVersions{Min: "5.2"}},
			{Name: "B", IDType: "OBJECT", Files: []string{"a.blend"}},
			{Name: "C", IDType: "BRUSH", Files: []string{"a.blend"}, BlVersions: &BlVersions{Min: "5.2"}},
		},
	}
	probs := ValidatePage(p, "page")
	if len(probs) != 3 {
		t.Fatalf("got %d problems, want 3: %v", len(probs), probs)
	}
	wantKinds := map[string]string{
		"asset-name":          "assets[0].name",
		"bl-versions":         "assets[1].bl_versions",
		"brush-mode-property": "assets[2]",
	}
	for _, prob := range probs {
		want, ok := wantKinds[prob.Kind]
		if !ok {
			t.Errorf("unexpected problem kind %q: %s", prob.Kind, prob.Msg)
			continue
		}
		if !strings.Contains(prob.Msg, want) {
			t.Errorf("kind %q message = %q, want containing %q", prob.Kind, prob.Msg, want)
		}
		delete(wantKinds, prob.Kind)
	}
	if len(wantKinds) != 0 {
		t.Errorf("missing problem kinds: %v", wantKinds)
	}
}

func TestValidatePageBrushModeProperty(t *testing.T) {
	prop := func(name, typ, value string) IDProperty {
		return IDProperty{Name: name, Type: typ, Value: json.RawMessage(value)}
	}
	brushPage := func(meta *AssetMeta) *Page {
		return &Page{
			AssetCount: 1,
			FileCount:  1,
			Files: []File{
				{Path: "brushs/x/cracks.blend", SizeInBytes: 10, Hash: goodHash()},
			},
			Assets: []Asset{
				{
					Name:       "Cracks",
					IDType:     "BRUSH",
					Files:      []string{"brushs/x/cracks.blend"},
					BlVersions: &BlVersions{Min: "5.2"},
					Meta:       meta,
				},
			},
		}
	}

	valid := []struct {
		name string
		meta *AssetMeta
	}{
		{"sculpt bool true", &AssetMeta{Properties: []IDProperty{
			prop("use_paint_sculpt", "IDP_BOOL", "true"),
		}}},
		{"mode flag among other properties", &AssetMeta{Properties: []IDProperty{
			prop("sculpt_brush_type", "IDP_INT", "8"),
			prop("use_paint_sculpt", "IDP_BOOL", "true"),
		}}},
		{"grease pencil mode flag", &AssetMeta{Properties: []IDProperty{
			prop("use_paint_grease_pencil", "IDP_BOOL", "true"),
		}}},
		// Blender's filter reads the value with Python truthiness, so a
		// non-zero IDP_INT also makes the brush visible.
		{"non-zero int is truthy", &AssetMeta{Properties: []IDProperty{
			prop("use_paint_sculpt", "IDP_INT", "1"),
		}}},
	}
	for _, tt := range valid {
		t.Run("valid/"+tt.name, func(t *testing.T) {
			if probs := ValidatePage(brushPage(tt.meta), "page"); len(probs) != 0 {
				t.Fatalf("valid brush rejected: %v", probs)
			}
		})
	}

	invalid := []struct {
		name string
		meta *AssetMeta
	}{
		{"no meta", nil},
		{"meta without properties", &AssetMeta{}},
		{"properties without mode flag", &AssetMeta{Properties: []IDProperty{
			prop("sculpt_brush_type", "IDP_INT", "8"),
		}}},
		{"mode flag false", &AssetMeta{Properties: []IDProperty{
			prop("use_paint_sculpt", "IDP_BOOL", "false"),
		}}},
		{"mode flag zero int", &AssetMeta{Properties: []IDProperty{
			prop("use_paint_sculpt", "IDP_INT", "0"),
		}}},
	}
	for _, tt := range invalid {
		t.Run("invalid/"+tt.name, func(t *testing.T) {
			probs := ValidatePage(brushPage(tt.meta), "page")
			if !problemsContain(probs, "no true brush mode property") {
				t.Fatalf("problems = %v, want brush mode property problem", probs)
			}
			for _, p := range probs {
				if p.Kind != "brush-mode-property" {
					t.Errorf("unexpected problem kind %q: %s", p.Kind, p.Msg)
				}
			}
		})
	}
}

func TestValidatePageNonBrushNeedsNoMeta(t *testing.T) {
	p := &Page{
		AssetCount: 1,
		FileCount:  1,
		Files:      []File{{Path: "a.blend", SizeInBytes: 1, Hash: goodHash()}},
		Assets:     []Asset{{Name: "A", IDType: "OBJECT", Files: []string{"a.blend"}, BlVersions: &BlVersions{Min: "5.2"}}},
	}
	if probs := ValidatePage(p, "page"); len(probs) != 0 {
		t.Fatalf("OBJECT asset without meta rejected: %v", probs)
	}
}

func TestValidatePageDuplicateFilePath(t *testing.T) {
	p := &Page{
		AssetCount: 0,
		FileCount:  2,
		Files: []File{
			{Path: "dup.blend", SizeInBytes: 1, Hash: goodHash()},
			{Path: "dup.blend", SizeInBytes: 1, Hash: goodHash()},
		},
	}
	probs := ValidatePage(p, "page")
	if !problemsContain(probs, "duplicated") {
		t.Fatalf("problems = %v, want duplicated path problem", probs)
	}
}

func TestValidatePageNilThumbnailAllowed(t *testing.T) {
	p := &Page{
		AssetCount: 1,
		FileCount:  1,
		Files:      []File{{Path: "a.blend", SizeInBytes: 1, Hash: goodHash()}},
		Assets:     []Asset{{Name: "A", IDType: "OBJECT", Files: []string{"a.blend"}, BlVersions: &BlVersions{Min: "5.2"}}},
	}
	if probs := ValidatePage(p, "page"); len(probs) != 0 {
		t.Fatalf("page with no thumbnail rejected: %v", probs)
	}
}
