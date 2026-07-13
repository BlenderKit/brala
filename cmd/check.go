package cmd

import (
	"fmt"
	"slices"

	"github.com/spf13/cobra"

	"github.com/BlenderKit/brala/internal/library"
	"github.com/BlenderKit/brala/internal/manifest"
	"github.com/BlenderKit/brala/internal/output"
)

var checkCmd = &cobra.Command{
	Use:   "check <url>",
	Short: "Validate library metadata and page structure",
	Long: "Fetch _asset-library-meta.json, asset-index.json, and all page JSONs, " +
		"verify their SHA-256 hashes, and validate structure. Does not fetch any " +
		"referenced asset files or thumbnails (use `brala bench` for that).",
	Args: cobra.ExactArgs(1),
	RunE: runCheck,
}

func init() {
	rootCmd.AddCommand(checkCmd)
}

func runCheck(cmd *cobra.Command, args []string) error {
	rawURL := args[0]
	if err := requireHTTPScheme(rawURL); err != nil {
		return err
	}
	base := library.NormalizeBase(rawURL)
	c := newClient()
	ctx := cmd.Context()
	problems := 0

	// 1) meta
	output.Step("1. Fetch and validate _asset-library-meta.json")
	meta, metaRes, _, err := library.FetchMeta(ctx, c, base)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		output.Fail("%v", err)
		return fmt.Errorf("meta validation failed")
	}
	output.OK("meta structure valid")
	if metaRes.HasRedirect() {
		output.Info("redirected to: %s", metaRes.URL)
	}
	output.Info("name: %q", meta.Name)
	output.Info("contact: %s <%s>", meta.Contact.Name, meta.Contact.Email)
	apiKeys := make([]string, 0, len(meta.APIVersions))
	for k := range meta.APIVersions {
		apiKeys = append(apiKeys, k)
	}
	slices.Sort(apiKeys) // map order is random; sort for stable output
	output.Info("api versions: %v", apiKeys)

	// 2) asset-index
	output.Step("2. Fetch and verify asset-index.json")
	idx, idxRes, _, err := library.FetchIndex(ctx, c, base, meta)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		output.Fail("%v", err)
		return fmt.Errorf("asset-index validation failed")
	}
	output.OK("hash matches (%d bytes)", idxRes.Size)
	if idxRes.HasRedirect() {
		output.Info("redirected to: %s", idxRes.URL)
	}
	output.OK("asset-index structure valid")
	output.Info("schema_version=%s assets=%d files=%d pages=%d",
		idx.SchemaVersion, idx.AssetCount, idx.FileCount, len(idx.Pages))

	// 3) pages
	output.Step("3. Fetch and verify pages")
	var totalAssets, totalFiles int
	var totalBytes int64
	var pageProblems []manifest.Problem
	pageErrors := 0
	for _, ref := range idx.Pages {
		if err := ctx.Err(); err != nil {
			return err
		}
		page, res, _, probs, err := library.FetchPage(ctx, c, base, ref)
		if err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return ctxErr
			}
			output.Fail("%v", err)
			problems++
			pageErrors++
			continue
		}
		output.OK("%s: hash matches (%d bytes)", ref.URL, res.Size)
		if res.HasRedirect() {
			output.Info("redirected to: %s", res.URL)
		}
		if len(probs) == 0 {
			output.OK("%s: structure valid (assets=%d, files=%d)",
				ref.URL, len(page.Assets), len(page.Files))
		} else {
			output.Fail("%s: %d structure problem(s)", ref.URL, len(probs))
			pageProblems = append(pageProblems, probs...)
		}
		totalAssets += len(page.Assets)
		totalFiles += len(page.Files)
		for _, f := range page.Files {
			totalBytes += f.SizeInBytes
		}
	}
	if len(pageProblems) > 0 {
		reportProblems(pageProblems, output.Fail)
		problems += len(pageProblems)
	}

	// Cross-checks are meaningful only when every page was fetched hash-clean;
	// otherwise the sums are partial and would create cascading, misleading errors.
	// Structural problems don't skip them: those pages still parsed fully.
	if pageErrors > 0 {
		output.Warn("skipping aggregate cross-checks because %d page(s) failed", pageErrors)
	} else {
		if totalAssets != idx.AssetCount {
			output.Fail("asset-index.asset_count=%d but pages sum to %d", idx.AssetCount, totalAssets)
			problems++
		} else {
			output.OK("asset_count aggregate matches (%d)", totalAssets)
		}
		if totalFiles != idx.FileCount {
			output.Fail("asset-index.file_count=%d but pages sum to %d", idx.FileCount, totalFiles)
			problems++
		} else {
			output.OK("file_count aggregate matches (%d)", totalFiles)
		}
		if totalBytes != idx.AssetSizeBytes {
			output.Fail("asset-index.asset_size_bytes=%d but pages sum to %d", idx.AssetSizeBytes, totalBytes)
			problems++
		} else {
			output.OK("asset_size_bytes aggregate matches (%d)", totalBytes)
		}
	}

	output.Step("Summary")
	output.Result("# Remote Asset Library: %s", base)
	output.Result("")
	if problems == 0 {
		output.ResultOK("library at %s is valid", base)
		return nil
	}
	output.ResultFail("%d problem(s) found at %s", problems, base)
	return ErrReported
}
