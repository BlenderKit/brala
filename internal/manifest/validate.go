package manifest

import (
	"encoding/hex"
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

func ValidatePage(p *Page, where string) error {
	if p.AssetCount < 0 || p.FileCount < 0 {
		return fmt.Errorf("%s: asset_count and file_count must be non-negative", where)
	}
	if len(p.Assets) != p.AssetCount {
		return fmt.Errorf("%s: asset_count=%d but got %d assets", where, p.AssetCount, len(p.Assets))
	}
	if len(p.Files) != p.FileCount {
		return fmt.Errorf("%s: file_count=%d but got %d files", where, p.FileCount, len(p.Files))
	}
	filePaths := make(map[string]struct{}, len(p.Files))
	for i, f := range p.Files {
		w := fmt.Sprintf("%s.files[%d]", where, i)
		if f.Path == "" {
			return fmt.Errorf("%s.path must be non-empty", w)
		}
		if f.SizeInBytes < 0 {
			return fmt.Errorf("%s.size_in_bytes must be non-negative", w)
		}
		if _, err := ParseSHA256(f.Hash, w+".hash"); err != nil {
			return err
		}
		if _, dup := filePaths[f.Path]; dup {
			return fmt.Errorf("%s.path duplicated: %s", w, f.Path)
		}
		filePaths[f.Path] = struct{}{}
	}
	for i, a := range p.Assets {
		w := fmt.Sprintf("%s.assets[%d]", where, i)
		if a.Name == "" {
			return fmt.Errorf("%s.name must be non-empty", w)
		}
		if a.IDType == "" {
			return fmt.Errorf("%s.id_type must be non-empty", w)
		}
		if len(a.Files) == 0 {
			return fmt.Errorf("%s.files must be a non-empty list", w)
		}
		for j, ref := range a.Files {
			if ref == "" {
				return fmt.Errorf("%s.files[%d] must be non-empty", w, j)
			}
			if _, ok := filePaths[ref]; !ok {
				return fmt.Errorf("%s.files[%d] references unknown path: %s", w, j, ref)
			}
		}
		if a.BlVersions == nil {
			return fmt.Errorf("%s.bl_versions is required", w)
		}
		if a.BlVersions.Min == "" {
			return fmt.Errorf("%s.bl_versions.min must be non-empty", w)
		}
		if err := validateBlenderVersion(a.BlVersions.Min, w+".bl_versions.min"); err != nil {
			return err
		}
		if a.BlVersions.Until != "" {
			if err := validateBlenderVersion(a.BlVersions.Until, w+".bl_versions.until"); err != nil {
				return err
			}
		}
		if a.Thumbnail != nil {
			if a.Thumbnail.URL == "" {
				return fmt.Errorf("%s.thumbnail.url must be non-empty", w)
			}
			if _, err := ParseSHA256(a.Thumbnail.Hash, w+".thumbnail.hash"); err != nil {
				return err
			}
		}
	}
	return nil
}
