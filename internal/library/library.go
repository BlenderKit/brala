// Package library composes client + manifest to fetch and validate the
// full chain (_asset-library-meta.json → asset-index.json → page JSONs).
package library

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"

	"github.com/BlenderKit/brala/internal/client"
	"github.com/BlenderKit/brala/internal/manifest"
)

const MetaPath = "_asset-library-meta.json"

// NormalizeBase ensures the base URL ends with "/" so url.ResolveReference works as expected.
func NormalizeBase(u string) string {
	if strings.HasSuffix(u, "/") {
		return u
	}
	return u + "/"
}

// Join resolves a (possibly relative) reference against a base URL.
func Join(base, ref string) (string, error) {
	bu, err := url.Parse(base)
	if err != nil {
		return "", fmt.Errorf("invalid base url %q: %w", base, err)
	}
	rf, err := url.Parse(ref)
	if err != nil {
		return "", fmt.Errorf("invalid ref url %q: %w", ref, err)
	}
	return bu.ResolveReference(rf).String(), nil
}

// FetchMeta fetches _asset-library-meta.json, parses, and validates it.
// The returned *client.Result carries timings even when validation fails.
func FetchMeta(ctx context.Context, c *client.Client, baseURL string) (*manifest.Meta, *client.Result, string, error) {
	metaURL, err := Join(baseURL, MetaPath)
	if err != nil {
		return nil, nil, "", err
	}
	res, err := c.Fetch(ctx, metaURL, client.Options{WantBody: true})
	if err != nil {
		return nil, res, metaURL, err
	}
	var m manifest.Meta
	if err := json.Unmarshal(res.Bytes, &m); err != nil {
		return nil, res, metaURL, fmt.Errorf("%s: invalid JSON: %w", MetaPath, err)
	}
	if err := manifest.ValidateMeta(&m); err != nil {
		return &m, res, metaURL, err
	}
	return &m, res, metaURL, nil
}

// FetchIndex fetches the asset-index referenced by meta.api_versions.v1,
// verifies its SHA-256 against meta, parses, and validates it.
func FetchIndex(ctx context.Context, c *client.Client, baseURL string, m *manifest.Meta) (*manifest.AssetIndex, *client.Result, string, error) {
	v1 := m.APIVersions["v1"]
	indexURL, err := Join(baseURL, v1.URL)
	if err != nil {
		return nil, nil, "", err
	}
	res, err := c.Fetch(ctx, indexURL, client.Options{WantBody: true, WantHash: true})
	if err != nil {
		return nil, res, indexURL, err
	}
	if err := manifest.VerifyHash(res.Digest, v1.Hash, "asset-index.json"); err != nil {
		return nil, res, indexURL, err
	}
	var idx manifest.AssetIndex
	if err := json.Unmarshal(res.Bytes, &idx); err != nil {
		return nil, res, indexURL, fmt.Errorf("asset-index.json: invalid JSON: %w", err)
	}
	if err := manifest.ValidateAssetIndex(&idx); err != nil {
		return &idx, res, indexURL, err
	}
	return &idx, res, indexURL, nil
}

// FetchPage fetches one page JSON, verifies its hash against the index, and
// parses it. Fetch, hash-mismatch, and JSON failures are fatal (returned as
// err); structural findings from manifest.ValidatePage come back as problems
// so each caller decides whether they abort or just get reported.
func FetchPage(ctx context.Context, c *client.Client, baseURL string, ref manifest.PageRef) (*manifest.Page, *client.Result, string, []manifest.Problem, error) {
	pageURL, err := Join(baseURL, ref.URL)
	if err != nil {
		return nil, nil, "", nil, err
	}
	res, err := c.Fetch(ctx, pageURL, client.Options{WantBody: true, WantHash: true})
	if err != nil {
		return nil, res, pageURL, nil, err
	}
	where := fmt.Sprintf("pages (%s)", ref.URL)
	if err := manifest.VerifyHash(res.Digest, ref.Hash, where); err != nil {
		return nil, res, pageURL, nil, err
	}
	var page manifest.Page
	if err := json.Unmarshal(res.Bytes, &page); err != nil {
		return nil, res, pageURL, nil, fmt.Errorf("%s: invalid JSON: %w", where, err)
	}
	return &page, res, pageURL, manifest.ValidatePage(&page, where), nil
}

// AllFiles returns every file across the given pages.
func AllFiles(pages []manifest.Page) []manifest.File {
	var out []manifest.File
	for _, p := range pages {
		out = append(out, p.Files...)
	}
	return out
}

// AllThumbnails returns every thumbnail across the given pages.
func AllThumbnails(pages []manifest.Page) []manifest.Thumbnail {
	var out []manifest.Thumbnail
	for _, p := range pages {
		for _, a := range p.Assets {
			if a.Thumbnail != nil {
				out = append(out, *a.Thumbnail)
			}
		}
	}
	return out
}
