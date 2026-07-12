package cmd

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/spf13/cobra"

	"github.com/BlenderKit/brala/internal/client"
	"github.com/BlenderKit/brala/internal/library"
	"github.com/BlenderKit/brala/internal/output"
)

// Output formats for list-files. The bk_asset_uuid format is specific to the
// BlenderKit library layout (<category>/<uuid>/<file>); the others are generic.
const (
	formatPath = "path"
	formatURL  = "url"
	formatUUID = "bk_asset_uuid"
)

var (
	flagListFormat  formatValue
	flagListOneline bool
)

var listFilesCmd = &cobra.Command{
	Use:   "list-files <url>",
	Short: "List asset file paths declared in the library manifests",
	Long: "Fetch the manifest chain (_asset-library-meta.json → asset-index.json → " +
		"page JSONs) and print one entry per declared asset file, in manifest order.\n\n" +
		"Use -f to choose what to print:\n" +
		"  path           relative path exactly as declared (default)\n" +
		"  url            absolute URL (path resolved against <url>)\n" +
		"  bk_asset_uuid  the BlenderKit asset UUID parsed from the path, de-duplicated\n\n" +
		"With --oneline, all entries are joined with commas onto a single line — handy " +
		"for feeding a CI job (e.g. `-f bk_asset_uuid --oneline`).\n\n" +
		"Entries are written to stdout while progress and errors go to stderr, so the " +
		"list can be piped or redirected on its own.",
	Args: cobra.ExactArgs(1),
	RunE: runListFiles,
}

func init() {
	flagListFormat.v = formatPath
	pf := listFilesCmd.Flags()
	pf.SortFlags = false
	pf.VarP(&flagListFormat, "format", "f",
		"what to print per file: path, url, bk_asset_uuid")
	pf.BoolVar(&flagListOneline, "oneline", false,
		"join all entries with commas onto a single line")
	rootCmd.AddCommand(listFilesCmd)
}

func runListFiles(cmd *cobra.Command, args []string) error {
	rawURL := args[0]
	if err := requireHTTPScheme(rawURL); err != nil {
		return err
	}
	base := library.NormalizeBase(rawURL)
	c := newClient()
	ctx := cmd.Context()

	// Collect every declared path (in manifest order) before emitting anything:
	// formatting can fail partway (e.g. a path with no UUID), and we don't want a
	// truncated list on stdout when it does.
	paths, err := collectFilePaths(ctx, c, base)
	if err != nil {
		return err
	}

	entries, err := formatFilePaths(base, paths, flagListFormat.String())
	if err != nil {
		// A formatting failure is a clean, single-line error; let main print it.
		return err
	}

	if flagListOneline {
		output.Result("%s", strings.Join(entries, ","))
	} else {
		for _, e := range entries {
			output.Result("%s", e)
		}
	}
	return nil
}

// collectFilePaths walks the manifest chain and returns every file path in
// manifest order. Fetch/validation failures are printed to the log channel and
// reported as a terse error; a cancelled context is returned verbatim.
func collectFilePaths(ctx context.Context, c *client.Client, base string) ([]string, error) {
	meta, _, _, err := library.FetchMeta(ctx, c, base)
	if err != nil {
		return nil, reportManifestErr(ctx, err)
	}
	idx, _, _, err := library.FetchIndex(ctx, c, base, meta)
	if err != nil {
		return nil, reportManifestErr(ctx, err)
	}

	var paths []string
	for _, ref := range idx.Pages {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		page, _, _, probs, err := library.FetchPage(ctx, c, base, ref)
		if err != nil {
			return nil, reportManifestErr(ctx, err)
		}
		if len(probs) > 0 {
			output.Warn("%s: %d validation problem(s); listing anyway (see `brala check`)", ref.URL, len(probs))
			reportProblems(probs, output.Warn)
		}
		for _, f := range page.Files {
			paths = append(paths, f.Path)
		}
	}
	return paths, nil
}

// formatFilePaths maps each manifest path to its output entry for the chosen
// format. The path/url formats stay 1:1 with the input; bk_asset_uuid yields one
// UUID per asset (de-duplicated, first-seen order) and errors on any path that
// doesn't carry a UUID.
func formatFilePaths(base string, paths []string, format string) ([]string, error) {
	switch format {
	case formatPath:
		return paths, nil
	case formatURL:
		out := make([]string, 0, len(paths))
		for _, p := range paths {
			u, err := library.Join(base, p)
			if err != nil {
				return nil, fmt.Errorf("resolve %q: %w", p, err)
			}
			out = append(out, u)
		}
		return out, nil
	case formatUUID:
		out := make([]string, 0, len(paths))
		seen := make(map[string]struct{}, len(paths))
		for _, p := range paths {
			id, err := bkAssetUUID(p)
			if err != nil {
				return nil, err
			}
			if _, dup := seen[id]; dup {
				continue
			}
			seen[id] = struct{}{}
			out = append(out, id)
		}
		return out, nil
	}
	// Unreachable: formatValue.Set rejects unknown formats before we get here.
	return nil, fmt.Errorf("unknown format %q", format)
}

// uuidSegment matches a canonical 8-4-4-4-12 hex UUID occupying a whole path segment.
var uuidSegment = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// bkAssetUUID extracts the BlenderKit asset UUID from a manifest path. BlenderKit
// libraries lay assets out as "<category>/<uuid>/<file>", so the UUID is the
// second path segment. Paths that don't match return an error naming the path,
// so the command fails cleanly rather than emitting garbage.
func bkAssetUUID(path string) (string, error) {
	parts := strings.Split(path, "/")
	if len(parts) < 2 || !uuidSegment.MatchString(parts[1]) {
		return "", fmt.Errorf("path %q has no BlenderKit asset UUID "+
			"(expected <category>/<uuid>/<file>); bk_asset_uuid only applies to BlenderKit libraries", path)
	}
	return parts[1], nil
}

// reportManifestErr distinguishes a cancelled context (return its error
// verbatim, unprinted) from a real fetch or validation failure (print it to the
// log channel and return a terse error for a non-zero exit).
func reportManifestErr(ctx context.Context, err error) error {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	output.Fail("%v", err)
	return fmt.Errorf("failed to load manifests")
}

// formatValue is a pflag.Value constrained to the supported list-files formats,
// mirroring countValue's pattern in root.go.
type formatValue struct{ v string }

func (f *formatValue) String() string {
	if f.v == "" {
		return formatPath
	}
	return f.v
}

func (f *formatValue) Set(s string) error {
	switch s {
	case formatPath, formatURL, formatUUID:
		f.v = s
		return nil
	default:
		return fmt.Errorf("unknown format %q (want: %s, %s, %s)", s, formatPath, formatURL, formatUUID)
	}
}

func (f *formatValue) Type() string { return "format" }
