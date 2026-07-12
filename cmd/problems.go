package cmd

import (
	"fmt"

	"github.com/BlenderKit/brala/internal/manifest"
)

// maxProblemExamples caps how many problems of one kind are printed in full;
// the rest collapse into a single "[... and N more similar issues]" line.
const maxProblemExamples = 3

// reportProblems prints problems grouped by kind (kinds in first-seen order),
// showing at most maxProblemExamples full messages per kind. Each line goes
// through report — output.Fail for check, output.Warn for commands that
// continue past validation problems.
func reportProblems(probs []manifest.Problem, report func(format string, args ...any)) {
	byKind := make(map[string][]string)
	var order []string
	for _, p := range probs {
		if _, seen := byKind[p.Kind]; !seen {
			order = append(order, p.Kind)
		}
		byKind[p.Kind] = append(byKind[p.Kind], p.Msg)
	}
	for _, kind := range order {
		msgs := byKind[kind]
		show := min(len(msgs), maxProblemExamples)
		for _, m := range msgs[:show] {
			report("%s", m)
		}
		if rest := len(msgs) - show; rest > 0 {
			report("[... and %d more similar issues]", rest)
		}
	}
}

// indexAggregateProblems cross-checks the asset-index's declared totals
// against sums over the fetched pages. Only valid when every page was fetched
// hash-clean — partial sums would produce misleading mismatches.
func indexAggregateProblems(idx *manifest.AssetIndex, pages []manifest.Page) []manifest.Problem {
	var totalAssets, totalFiles int
	var totalBytes int64
	for _, p := range pages {
		totalAssets += len(p.Assets)
		totalFiles += len(p.Files)
		for _, f := range p.Files {
			totalBytes += f.SizeInBytes
		}
	}
	var probs []manifest.Problem
	mismatch := func(field string, declared, got int64) {
		probs = append(probs, manifest.Problem{
			Kind: "index-aggregate",
			Msg:  fmt.Sprintf("asset-index.%s=%d but pages sum to %d", field, declared, got),
		})
	}
	if int64(totalAssets) != int64(idx.AssetCount) {
		mismatch("asset_count", int64(idx.AssetCount), int64(totalAssets))
	}
	if int64(totalFiles) != int64(idx.FileCount) {
		mismatch("file_count", int64(idx.FileCount), int64(totalFiles))
	}
	if totalBytes != idx.AssetSizeBytes {
		mismatch("asset_size_bytes", idx.AssetSizeBytes, totalBytes)
	}
	return probs
}
