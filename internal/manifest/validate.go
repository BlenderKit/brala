package manifest

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
)

const sha256Prefix = "SHA256:"

// ParseSHA256 parses a "SHA256:<64-hex>" value and returns the lowercase hex.
func ParseSHA256(value, where string) (string, error) {
	if !strings.HasPrefix(value, sha256Prefix) {
		return "", fmt.Errorf("%s: hash must start with %q", where, sha256Prefix)
	}
	hexPart := value[len(sha256Prefix):]
	if len(hexPart) != 64 {
		return "", fmt.Errorf("%s: SHA256 hex must be 64 chars, got %d", where, len(hexPart))
	}
	if _, err := hex.DecodeString(hexPart); err != nil {
		return "", fmt.Errorf("%s: hash is not valid hex: %w", where, err)
	}
	return strings.ToLower(hexPart), nil
}

// VerifyHash compares a lowercase hex digest against an expected "SHA256:..." value.
func VerifyHash(actualHex, expected, where string) error {
	expectedHex, err := ParseSHA256(expected, where)
	if err != nil {
		return err
	}
	if !strings.EqualFold(actualHex, expectedHex) {
		return fmt.Errorf("%s: hash mismatch\n         expected SHA256:%s\n         got      SHA256:%s",
			where, expectedHex, actualHex)
	}
	return nil
}

// validateBlenderVersion checks that a value is in "X.Y" notation, matching
// Blender's blender_version_from_string parser.
func validateBlenderVersion(value, where string) error {
	major, minor, ok := strings.Cut(value, ".")
	if !ok {
		return fmt.Errorf("%s must be in X.Y notation, got %q", where, value)
	}
	for _, part := range [2]string{major, minor} {
		if part == "" {
			return fmt.Errorf("%s must be in X.Y notation, got %q", where, value)
		}
		for _, r := range part {
			if r < '0' || r > '9' {
				return fmt.Errorf("%s must be in X.Y notation, got %q", where, value)
			}
		}
	}
	return nil
}

// brushModeProps are the Brush ID-properties Blender's brush selectors filter
// on: the `mode_prop` values of the BrushAssetShelf subclasses in
// scripts/startup/bl_ui, plus the extra names brush_asset_metadata_ensure()
// (blenkernel/intern/brush.cc) writes. A BRUSH asset whose metadata sets none
// of them to true is hidden by every brush selector, even after download.
var brushModeProps = map[string]struct{}{
	"use_paint_image":          {},
	"use_paint_sculpt":         {},
	"use_paint_sculpt_curves":  {},
	"use_paint_uv_sculpt":      {},
	"use_paint_vertex":         {},
	"use_paint_weight":         {},
	"use_paint_grease_pencil":  {},
	"use_sculpt_grease_pencil": {},
	"use_vertex_grease_pencil": {},
	"use_weight_grease_pencil": {},
	"use_weight_gpencil":       {},
}

// isTruthy mirrors Python truthiness for the JSON value types an ID-property
// can carry, matching Blender's `metadata.get(mode_prop, False)` filter.
func isTruthy(raw json.RawMessage) bool {
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return false
	}
	switch val := v.(type) {
	case bool:
		return val
	case float64:
		return val != 0
	case string:
		return val != ""
	default:
		return false
	}
}

// validateBrushMeta checks that a BRUSH asset publishes at least one true
// brush mode flag (e.g. use_paint_sculpt) in meta.properties.
func validateBrushMeta(a *Asset, where string) error {
	if a.Meta != nil {
		for _, p := range a.Meta.Properties {
			if _, ok := brushModeProps[p.Name]; ok && isTruthy(p.Value) {
				return nil
			}
		}
	}
	return fmt.Errorf("%s: BRUSH asset %q has no true brush mode property "+
		"(e.g. use_paint_sculpt) in meta.properties; Blender's brush selectors hide such brushes",
		where, a.Name)
}

func ValidateMeta(m *Meta) error {
	if m.Name == "" {
		return fmt.Errorf("meta.name must be a non-empty string")
	}
	if m.Contact.Name == "" || m.Contact.URL == "" || m.Contact.Email == "" {
		return fmt.Errorf("meta.contact requires non-empty name, url, email")
	}
	if len(m.APIVersions) == 0 {
		return fmt.Errorf("meta.api_versions must be a non-empty object")
	}
	v1, ok := m.APIVersions["v1"]
	if !ok {
		return fmt.Errorf("meta.api_versions.v1 is required")
	}
	if v1.URL == "" {
		return fmt.Errorf("meta.api_versions.v1.url must be non-empty")
	}
	if _, err := ParseSHA256(v1.Hash, "meta.api_versions.v1.hash"); err != nil {
		return err
	}
	return nil
}

func ValidateAssetIndex(idx *AssetIndex) error {
	if idx.SchemaVersion == "" {
		return fmt.Errorf("asset-index.schema_version must be non-empty string")
	}
	if idx.AssetSizeBytes < 0 {
		return fmt.Errorf("asset-index.asset_size_bytes must be non-negative")
	}
	if idx.AssetCount < 0 {
		return fmt.Errorf("asset-index.asset_count must be non-negative")
	}
	if idx.FileCount < 0 {
		return fmt.Errorf("asset-index.file_count must be non-negative")
	}
	if len(idx.Pages) == 0 {
		return fmt.Errorf("asset-index.pages must be a non-empty list")
	}
	for i, p := range idx.Pages {
		if p.URL == "" {
			return fmt.Errorf("asset-index.pages[%d].url must be non-empty", i)
		}
		if _, err := ParseSHA256(p.Hash, fmt.Sprintf("asset-index.pages[%d].hash", i)); err != nil {
			return err
		}
	}
	return nil
}

// Problem is one non-fatal validation finding in a page. Kind is a stable
// per-check key callers can group by when summarizing repeated findings;
// Msg is the full human-readable message including the location.
type Problem struct {
	Kind string
	Msg  string
}

// ValidatePage checks a page's structure and returns every problem found
// (empty means valid). It does not fail fast: a single bad asset must not
// mask problems in the rest of the page.
func ValidatePage(p *Page, where string) []Problem {
	var probs []Problem
	add := func(kind, format string, args ...any) {
		probs = append(probs, Problem{Kind: kind, Msg: fmt.Sprintf(format, args...)})
	}
	if p.AssetCount < 0 || p.FileCount < 0 {
		add("page-counts", "%s: asset_count and file_count must be non-negative", where)
	}
	if p.AssetCount >= 0 && len(p.Assets) != p.AssetCount {
		add("page-counts", "%s: asset_count=%d but got %d assets", where, p.AssetCount, len(p.Assets))
	}
	if p.FileCount >= 0 && len(p.Files) != p.FileCount {
		add("page-counts", "%s: file_count=%d but got %d files", where, p.FileCount, len(p.Files))
	}
	filePaths := make(map[string]struct{}, len(p.Files))
	for i, f := range p.Files {
		w := fmt.Sprintf("%s.files[%d]", where, i)
		if f.Path == "" {
			add("file-path", "%s.path must be non-empty", w)
		}
		if f.SizeInBytes < 0 {
			add("file-size", "%s.size_in_bytes must be non-negative", w)
		}
		if _, err := ParseSHA256(f.Hash, w+".hash"); err != nil {
			add("file-hash", "%v", err)
		}
		if f.Path != "" {
			if _, dup := filePaths[f.Path]; dup {
				add("file-path-dup", "%s.path duplicated: %s", w, f.Path)
			}
			filePaths[f.Path] = struct{}{}
		}
	}
	for i, a := range p.Assets {
		w := fmt.Sprintf("%s.assets[%d]", where, i)
		if a.Name == "" {
			add("asset-name", "%s.name must be non-empty", w)
		}
		if a.IDType == "" {
			add("asset-id-type", "%s.id_type must be non-empty", w)
		}
		if len(a.Files) == 0 {
			add("asset-files", "%s.files must be a non-empty list", w)
		}
		for j, ref := range a.Files {
			if ref == "" {
				add("asset-files", "%s.files[%d] must be non-empty", w, j)
				continue
			}
			if _, ok := filePaths[ref]; !ok {
				add("asset-files", "%s.files[%d] references unknown path: %s", w, j, ref)
			}
		}
		switch {
		case a.BlVersions == nil:
			add("bl-versions", "%s.bl_versions is required", w)
		case a.BlVersions.Min == "":
			add("bl-versions", "%s.bl_versions.min must be non-empty", w)
		default:
			if err := validateBlenderVersion(a.BlVersions.Min, w+".bl_versions.min"); err != nil {
				add("bl-versions", "%v", err)
			}
		}
		if a.BlVersions != nil && a.BlVersions.Until != "" {
			if err := validateBlenderVersion(a.BlVersions.Until, w+".bl_versions.until"); err != nil {
				add("bl-versions", "%v", err)
			}
		}
		if a.IDType == "BRUSH" {
			if err := validateBrushMeta(&a, w); err != nil {
				add("brush-mode-property", "%v", err)
			}
		}
		if a.Thumbnail != nil {
			if a.Thumbnail.URL == "" {
				add("thumbnail", "%s.thumbnail.url must be non-empty", w)
			}
			if _, err := ParseSHA256(a.Thumbnail.Hash, w+".thumbnail.hash"); err != nil {
				add("thumbnail", "%v", err)
			}
		}
	}
	return probs
}
