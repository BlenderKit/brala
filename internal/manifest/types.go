package manifest

import "encoding/json"

type Meta struct {
	APIVersions map[string]APIVersion `json:"api_versions"`
	Name        string                `json:"name"`
	Contact     Contact               `json:"contact"`
}

type APIVersion struct {
	URL  string `json:"url"`
	Hash string `json:"hash"`
}

type Contact struct {
	Name  string `json:"name"`
	URL   string `json:"url"`
	Email string `json:"email"`
}

type AssetIndex struct {
	SchemaVersion  string            `json:"schema_version"`
	AssetSizeBytes int64             `json:"asset_size_bytes"`
	AssetCount     int               `json:"asset_count"`
	FileCount      int               `json:"file_count"`
	Pages          []PageRef         `json:"pages"`
	Catalogs       []json.RawMessage `json:"catalogs"`
}

type PageRef struct {
	URL  string `json:"url"`
	Hash string `json:"hash"`
}

type Page struct {
	AssetCount int     `json:"asset_count"`
	FileCount  int     `json:"file_count"`
	Assets     []Asset `json:"assets"`
	Files      []File  `json:"files"`
}

type Asset struct {
	Name       string      `json:"name"`
	IDType     string      `json:"id_type"`
	Files      []string    `json:"files"`
	BlVersions *BlVersions `json:"bl_versions"`
	Meta       *AssetMeta  `json:"meta,omitempty"`
	Thumbnail  *Thumbnail  `json:"thumbnail,omitempty"`
}

// AssetMeta is the subset of the per-asset "meta" dictionary that brala
// validates. Blender copies "properties" into the asset's ID-properties,
// which asset-shelf filters read (e.g. the brush selectors' mode flags).
type AssetMeta struct {
	Properties []IDProperty `json:"properties,omitempty"`
}

// IDProperty is one serialized ID-property from meta.properties. Value stays
// raw because its JSON type depends on Type (IDP_BOOL, IDP_INT, ...).
type IDProperty struct {
	Name  string          `json:"name"`
	Type  string          `json:"type"`
	Value json.RawMessage `json:"value"`
}

// BlVersions is the half-open range of Blender versions an asset is shown in:
// Blender displays it when min <= blender < until. Both are "X.Y" strings.
type BlVersions struct {
	Min   string `json:"min"`
	Until string `json:"until,omitempty"`
}

type Thumbnail struct {
	URL  string `json:"url"`
	Hash string `json:"hash"`
}

type File struct {
	Path           string `json:"path"`
	SizeInBytes    int64  `json:"size_in_bytes"`
	Hash           string `json:"hash"`
	BlenderVersion string `json:"blender_version"`
}
