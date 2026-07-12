package cmd

import (
	"context"
	"fmt"
	"hash/fnv"
	"math/rand"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/spf13/cobra"

	"github.com/BlenderKit/brala/internal/client"
	"github.com/BlenderKit/brala/internal/library"
	"github.com/BlenderKit/brala/internal/manifest"
	"github.com/BlenderKit/brala/internal/output"
)

var (
	flagBenchCount       countValue
	flagBenchConcurrency int
	flagBenchSeed        int64
	flagBenchChecksum    bool
	flagBenchCheck       bool
	flagBenchTargets     []string
	flagBenchResultDir   string
)

var benchCmd = &cobra.Command{
	Use:   "bench <url>",
	Short: "Benchmark download performance for parts of a library",
	Long: "Benchmark the time it takes to fetch manifests, asset files, or thumbnails. " +
		"Per-request timings include DNS, connect, TLS, redirect, TTFB, and download phases.\n\n" +
		"Use -t to pick targets (repeatable or comma-separated): manifests, thumbs, assets, all. " +
		"Defaults to all when -t is not given.\n\n" +
		"The -n sample limit applies to thumbs and assets; manifests are always fetched " +
		"in full because the whole chain must be validated.",
	Args: cobra.ExactArgs(1),
	RunE: runBench,
}

func init() {
	flagBenchCount.n = 20
	pf := benchCmd.Flags()
	pf.SortFlags = false
	pf.StringSliceVarP(&flagBenchTargets, "target", "t", nil,
		"what to benchmark: manifests, thumbs, assets, all (repeatable or comma-separated; default: all)")
	pf.VarP(&flagBenchCount, "count", "n",
		"number of thumbs/assets to sample (integer, 'all', or 0 to skip); does not apply to manifests, which are always fetched in full")
	pf.IntVar(&flagBenchConcurrency, "concurrency", 1, "parallel workers (1 = sequential, recommended for clean per-item timing)")
	pf.Int64Var(&flagBenchSeed, "seed", 0, "random seed for sampling (0 = use current time)")
	pf.BoolVar(&flagBenchChecksum, "checksum", true, "verify SHA-256 against declared hashes (use --checksum=false to skip)")
	pf.BoolVar(&flagBenchCheck, "check", true, "validate library structure like `brala check` (use --check=false to skip)")
	pf.StringVarP(&flagBenchResultDir, "result-dir", "O", "",
		"if set, write a self-contained JSON dump of the run into this directory ('.' for current dir; created if missing)")

	rootCmd.AddCommand(benchCmd)
}

// benchConfig captures everything a bench run needs, decoupled from the
// package-level cobra flag variables. runBench populates it once from the flags;
// the rest of the run logic (sampling, execution, dumping) takes it as a
// parameter so it can be exercised without mutating globals.
type benchConfig struct {
	targets     benchTargets
	count       int   // resolved countValue.n: -1 = all, 0 = skip, else sample size
	concurrency int   // parallel workers (effective minimum 1)
	seed        int64 // resolved sampling seed (never 0; runBench fills in a time-based one)
	checksum    bool  // verify SHA-256 against declared hashes
	check       bool  // validate library structure like `brala check`

	// Recorded into the JSON dump so a run is self-describing.
	resultDir string
	timeout   time.Duration
	insecure  bool
	userAgent string
}

// benchItem is one URL to be benchmarked along with what we expect from it.
type benchItem struct {
	Kind         string // "manifest" | "asset" | "thumb"
	Label        string // user-facing identifier (relative path or "meta", "asset-index", etc.)
	URL          string // absolute URL to fetch
	ExpectedHash string // empty when no hash verification expected
	ExpectedSize int64  // 0 when size is unknown
	CheckImage   bool   // require image/* content-type (thumbs only)
}

type benchTargets struct {
	manifests bool
	thumbs    bool
	assets    bool
}

func (t benchTargets) count() int {
	n := 0
	if t.manifests {
		n++
	}
	if t.thumbs {
		n++
	}
	if t.assets {
		n++
	}
	return n
}

// parseBenchTargets resolves the -t flag. Empty input means "all".
func parseBenchTargets(raw []string) (benchTargets, error) {
	if len(raw) == 0 {
		return benchTargets{manifests: true, thumbs: true, assets: true}, nil
	}
	var t benchTargets
	for _, v := range raw {
		switch v {
		case "all":
			t.manifests, t.thumbs, t.assets = true, true, true
		case "manifests":
			t.manifests = true
		case "thumbs":
			t.thumbs = true
		case "assets":
			t.assets = true
		default:
			return t, fmt.Errorf("unknown -t target %q (want: manifests, thumbs, assets, all)", v)
		}
	}
	return t, nil
}

func runBench(cmd *cobra.Command, args []string) error {
	targets, err := parseBenchTargets(flagBenchTargets)
	if err != nil {
		return err
	}
	rawURL := args[0]
	if err := requireHTTPScheme(rawURL); err != nil {
		return err
	}
	base := library.NormalizeBase(rawURL)
	c := newClient()
	ctx := cmd.Context()
	started := time.Now()

	seed := flagBenchSeed
	if seed == 0 {
		seed = time.Now().UnixNano()
	}
	cfg := benchConfig{
		targets:     targets,
		count:       flagBenchCount.n,
		concurrency: flagBenchConcurrency,
		seed:        seed,
		checksum:    flagBenchChecksum,
		check:       flagBenchCheck,
		resultDir:   flagBenchResultDir,
		timeout:     flagTimeout,
		insecure:    flagInsecure,
		userAgent:   flagUserAgent,
	}

	if cfg.resultDir != "" {
		if err := os.MkdirAll(cfg.resultDir, 0o755); err != nil {
			return fmt.Errorf("--result-dir %q: %w", cfg.resultDir, err)
		}
	}

	// Load + validate the full chain (untimed, always verifies hashes). This
	// yields the manifest benchItems plus the parsed pages every target needs;
	// manifestItems is only benchmarked when "manifests" is a target.
	manifestItems, pages, checkProblems, err := collectManifestItems(ctx, c, base, cfg.check)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		output.Fail("%v", err)
		return fmt.Errorf("benchmark setup failed")
	}

	var thumbItems, assetItems []benchItem
	if targets.thumbs {
		thumbItems = buildThumbItems(base, pages)
	}
	if targets.assets {
		assetItems = buildAssetItems(base, pages)
	}

	var sections []*benchSection
	deferSummary := targets.count() > 1

	runSection := func(label string, items []benchItem, info string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		output.Step("Benchmark: " + label)
		if info != "" {
			output.Info("%s", info)
		}
		sec, err := executeBench(ctx, c, items, label, cfg)
		sections = append(sections, sec)
		// Single-section: emit inline. Multi-section: defer until all sections
		// are done so the percentile bars share a scale. Both paths render through
		// emitGroupedSummary so live output matches what bench-view reproduces.
		if !deferSummary {
			output.LogBlank()
			output.Result("# Remote Asset Library: %s", base)
			output.Result("")
			emitGroupedSummary([]*benchSection{sec})
		}
		return err
	}

	if targets.manifests {
		if err := runSection("manifests", manifestItems, ""); err != nil {
			return err
		}
	}
	if targets.thumbs {
		sampled, info := sampleItems(thumbItems, cfg.count, deriveRNG(seed, "thumbs"), "thumbs", seed)
		if err := runSection("thumbs", sampled, info); err != nil {
			return err
		}
	}
	if targets.assets {
		sampled, info := sampleItems(assetItems, cfg.count, deriveRNG(seed, "assets"), "assets", seed)
		if err := runSection("assets", sampled, info); err != nil {
			return err
		}
	}

	if deferSummary {
		output.LogBlank()
		output.Result("# Remote Asset Library: %s", base)
		output.Result("")
		emitGroupedSummary(sections)
	}

	if cfg.resultDir != "" {
		path, err := writeBenchDump(cfg, rawURL, base, started, sections)
		output.LogBlank()
		if err != nil {
			output.Fail("write result dump: %v", err)
		} else {
			output.OK("wrote %s", path)
		}
	}

	totalErr := checkProblems
	for _, s := range sections {
		totalErr += s.Failed
	}
	if totalErr > 0 {
		// Blank separator plus a red ✗ line so the verdict doesn't drown in the
		// summary block; ErrReported keeps main from echoing a plain duplicate.
		output.LogBlank()
		output.Fail("%d problem(s) during benchmark", totalErr)
		return ErrReported
	}
	return nil
}

// collectManifestItems loads and validates the full chain (meta → index → all
// pages, untimed, always verifying hashes) via the shared library helpers, and
// returns the manifest benchItems — each carrying its declared hash so the timed
// bench run can re-verify — plus the parsed pages so callers can build
// asset/thumb items. With check enabled it also reports structure problems and
// index aggregate mismatches (the `brala check` rules) and returns their count;
// they don't abort the run but do fail the exit code.
func collectManifestItems(ctx context.Context, c *client.Client, base string, check bool) ([]benchItem, []manifest.Page, int, error) {
	meta, _, metaURL, err := library.FetchMeta(ctx, c, base)
	if err != nil {
		return nil, nil, 0, fmt.Errorf("setup: %w", err)
	}
	idx, _, indexURL, err := library.FetchIndex(ctx, c, base, meta)
	if err != nil {
		return nil, nil, 0, fmt.Errorf("setup: %w", err)
	}

	v1 := meta.APIVersions["v1"]
	items := []benchItem{
		{Kind: "manifest", Label: library.MetaPath, URL: metaURL},
		{Kind: "manifest", Label: v1.URL, URL: indexURL, ExpectedHash: v1.Hash},
	}

	var pageProblems []manifest.Problem
	pages := make([]manifest.Page, 0, len(idx.Pages))
	for _, ref := range idx.Pages {
		if err := ctx.Err(); err != nil {
			return nil, nil, 0, err
		}
		page, _, pageURL, probs, err := library.FetchPage(ctx, c, base, ref)
		if err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return nil, nil, 0, ctxErr
			}
			return nil, nil, 0, fmt.Errorf("setup page %s: %w", ref.URL, err)
		}
		if check && len(probs) > 0 {
			output.Fail("%s: %d structure problem(s)", ref.URL, len(probs))
			pageProblems = append(pageProblems, probs...)
		}
		items = append(items, benchItem{
			Kind: "manifest", Label: ref.URL, URL: pageURL, ExpectedHash: ref.Hash,
		})
		pages = append(pages, *page)
	}
	if !check {
		return items, pages, 0, nil
	}
	reportProblems(pageProblems, output.Fail)
	aggProblems := indexAggregateProblems(idx, pages)
	reportProblems(aggProblems, output.Fail)
	return items, pages, len(pageProblems) + len(aggProblems), nil
}

func buildThumbItems(base string, pages []manifest.Page) []benchItem {
	thumbs := library.AllThumbnails(pages)
	out := make([]benchItem, 0, len(thumbs))
	for _, t := range thumbs {
		u, err := library.Join(base, t.URL)
		if err != nil {
			// Keep the unresolved ref so the bad URL surfaces as a counted
			// fetch failure during the run, rather than vanishing silently.
			u = t.URL
		}
		out = append(out, benchItem{
			Kind:         "thumb",
			Label:        t.URL,
			URL:          u,
			ExpectedHash: t.Hash,
			CheckImage:   true,
		})
	}
	return out
}

func buildAssetItems(base string, pages []manifest.Page) []benchItem {
	files := library.AllFiles(pages)
	out := make([]benchItem, 0, len(files))
	for _, f := range files {
		u, err := library.Join(base, f.Path)
		if err != nil {
			// Keep the unresolved ref so the bad URL surfaces as a counted
			// fetch failure during the run, rather than vanishing silently.
			u = f.Path
		}
		out = append(out, benchItem{
			Kind:         "asset",
			Label:        f.Path,
			URL:          u,
			ExpectedHash: f.Hash,
			ExpectedSize: f.SizeInBytes,
		})
	}
	return out
}

// deriveRNG returns a target-specific RNG so each target's random sample is
// reproducible from --seed regardless of which other targets ran in the same
// invocation. A single shared RNG would couple the samples: e.g. the asset
// sample would differ depending on whether thumbs were sampled (and advanced
// the RNG) first.
func deriveRNG(seed int64, target string) *rand.Rand {
	h := fnv.New64a()
	_, _ = h.Write([]byte(target))
	return rand.New(rand.NewSource(seed ^ int64(h.Sum64())))
}

// sampleItems applies the --count limit: countAll = take everything, 0 = skip,
// otherwise random sample of N (when N < len(items)). The returned info string
// (when non-empty) is meant for the caller to print after the section header.
func sampleItems(items []benchItem, n int, rng *rand.Rand, label string, seed int64) ([]benchItem, string) {
	if n == 0 {
		return nil, "skipped (--count 0)"
	}
	// countAll, or N at/above the population, takes everything. This also
	// covers the empty-population case (n >= 0 >= len), since countValue.Set
	// rejects negative N.
	if n == countAll || n >= len(items) {
		return items, ""
	}
	shuffled := make([]benchItem, len(items))
	copy(shuffled, items)
	rng.Shuffle(len(shuffled), func(i, j int) { shuffled[i], shuffled[j] = shuffled[j], shuffled[i] })
	out := shuffled[:n]
	return out, fmt.Sprintf("checking %d of %d %s (random sample, seed=%d)", len(out), len(items), label, seed)
}

// benchSection holds the per-section outcome so the caller can decide when
// (and how) to render the summary.
type benchSection struct {
	Label   string
	Results []benchOutcome
	Failed  int
}

// executeBench runs the work, emits per-item lines as they happen, and
// returns the section data. Summary rendering is the caller's job.
func executeBench(ctx context.Context, c *client.Client, items []benchItem, label string, cfg benchConfig) (*benchSection, error) {
	sec := &benchSection{Label: label}
	if len(items) == 0 {
		return sec, ctx.Err()
	}

	concurrency := max(cfg.concurrency, 1)

	if concurrency == 1 {
		sec.Results = make([]benchOutcome, 0, len(items))
		for _, it := range items {
			if err := ctx.Err(); err != nil {
				countFailures(sec)
				return sec, err
			}
			r := runOne(ctx, c, it, cfg.checksum)
			sec.Results = append(sec.Results, r)
			emitItem(r)
			if err := ctx.Err(); err != nil {
				countFailures(sec)
				return sec, err
			}
		}
	} else {
		sec.Results = make([]benchOutcome, len(items))
		var wg sync.WaitGroup
		var emitMu sync.Mutex
		sem := make(chan struct{}, concurrency)
		scheduled := 0
		for i, it := range items {
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				wg.Wait()
				sec.Results = sec.Results[:scheduled]
				countFailures(sec)
				return sec, ctx.Err()
			}
			scheduled++
			wg.Add(1)
			go func(i int, it benchItem) {
				defer wg.Done()
				defer func() { <-sem }()
				r := runOne(ctx, c, it, cfg.checksum)
				emitMu.Lock()
				sec.Results[i] = r
				emitItem(r)
				emitMu.Unlock()
			}(i, it)
		}
		wg.Wait()
		sec.Results = sec.Results[:scheduled]
	}

	countFailures(sec)
	if err := ctx.Err(); err != nil {
		return sec, err
	}
	return sec, nil
}

func countFailures(sec *benchSection) {
	sec.Failed = 0
	for _, r := range sec.Results {
		if r.Err != nil {
			sec.Failed++
		}
	}
}

type benchOutcome struct {
	Item        benchItem
	Res         *client.Result
	Err         error
	HashChecked bool // whether this item's body was SHA-256-verified during the run
}

func runOne(ctx context.Context, c *client.Client, it benchItem, checksum bool) benchOutcome {
	wantHash := checksum && it.ExpectedHash != ""
	opts := client.Options{WantHash: wantHash}
	res, err := c.Fetch(ctx, it.URL, opts)
	if err != nil {
		return benchOutcome{Item: it, Res: res, Err: err, HashChecked: wantHash}
	}
	if wantHash {
		if hashErr := manifest.VerifyHash(res.Digest, it.ExpectedHash, it.Label); hashErr != nil {
			return benchOutcome{Item: it, Res: res, Err: hashErr, HashChecked: wantHash}
		}
	}
	if it.ExpectedSize > 0 && res.Size != it.ExpectedSize {
		return benchOutcome{Item: it, Res: res, HashChecked: wantHash,
			Err: fmt.Errorf("%s: size mismatch expected=%d got=%d", it.Label, it.ExpectedSize, res.Size)}
	}
	return benchOutcome{Item: it, Res: res, HashChecked: wantHash}
}

func emitItem(o benchOutcome) {
	if o.Err != nil {
		output.Fail("%s  %v", o.Item.Label, o.Err)
	} else {
		output.OK("%s", o.Item.Label)
	}
	// A transport-level failure carries no response; nothing more to show.
	if o.Res == nil {
		return
	}
	output.Info("%s", itemMetrics(o.Res))
	emitImageContentTypeWarning(o.Item, o.Res)
	emitVerboseHeaders(o.Res)
	emitRedirect(o.Res)
}

func emitImageContentTypeWarning(it benchItem, r *client.Result) {
	if !it.CheckImage || r == nil || strings.HasPrefix(strings.ToLower(r.ContentType), "image/") {
		return
	}
	if r.ContentType == "" {
		output.Warn("%s: expected image/* Content-Type, got none", it.Label)
		return
	}
	output.Warn("%s: expected image/* Content-Type, got %q", it.Label, r.ContentType)
}

// emitVerboseHeaders prints the captured response-header fields, one per line,
// using canonical HTTP header names. Each Verbose call self-gates on level, so
// nothing prints below -v. Lines for absent headers are skipped.
func emitVerboseHeaders(r *client.Result) {
	if r == nil {
		return
	}
	if r.HTTPVersion != "" {
		output.Verbose("Protocol: %s", r.HTTPVersion)
	}
	if r.ContentType != "" {
		output.Verbose("Content-Type: %s", r.ContentType)
	}
	if r.ContentLength >= 0 {
		output.Verbose("Content-Length: %d", r.ContentLength)
	}
	if r.CacheControl != "" {
		output.Verbose("Cache-Control: %s", r.CacheControl)
	}
	if r.Age != nil {
		output.Verbose("Age: %d", *r.Age)
	}
}

// itemMetrics renders a result's timing, size, and download rate for the
// indented detail line under a per-item OK/FAIL header, e.g.
// "492 ms (redir: 459 ms, ttfb: 29 ms, dl: 4.1 ms) · 23.5 KB @ 5.6 MB/s".
// The "@ rate" portion is omitted when the download produced no bytes/time.
func itemMetrics(r *client.Result) string {
	t := r.Timing
	timing := output.FormatTiming(t.Redirect, t.TTFB, t.Download, r.HasRedirect(), false)
	size := output.HumanBytes(r.Size)
	rate := output.MBps(r.Size, t.Download)
	if rate == 0 {
		return fmt.Sprintf("%s · %s", timing, size)
	}
	return fmt.Sprintf("%s · %s @ %.1f MB/s", timing, size, rate)
}

func emitRedirect(r *client.Result) {
	if r == nil || !r.HasRedirect() {
		return
	}
	// Verbose prefixes its own Indent; add one more so ←/→ nest under "Redirected".
	nest := output.Indent + output.Indent
	output.Verbose("Redirected (%s):\n%s← %s\n%s→ %s",
		output.HumanMs(r.Timing.Redirect), nest, r.OriginalURL(), nest, r.URL)
}

// Bar geometry. The download segment is capped at dlBudget cells (~30%) so a
// slow download can't swallow the scale; the remaining rtWidth cells carry
// redir+ttfb, the phases we actually compare across sections.
const (
	barWidth = 50
	dlBudget = 15
	rtWidth  = barWidth - dlBudget
)

// sectionStats are the aggregate numbers we need for both the bars and the
// trailing total/redirects line.
type sectionStats struct {
	Redirects     []time.Duration
	TTFBs         []time.Duration
	Downloads     []time.Duration
	SumTotal      time.Duration
	TotalBytes    int64
	NumRedirected int
}

func computeStats(sec *benchSection) sectionStats {
	var s sectionStats
	for _, r := range sec.Results {
		if r.Res == nil {
			continue
		}
		s.TotalBytes += r.Res.Size
		s.SumTotal += r.Res.Timing.Total
		s.Redirects = append(s.Redirects, r.Res.Timing.Redirect)
		s.TTFBs = append(s.TTFBs, r.Res.Timing.TTFB)
		s.Downloads = append(s.Downloads, r.Res.Timing.Download)
		if r.Res.HasRedirect() {
			s.NumRedirected++
		}
	}
	return s
}

// rtP95Total is the scale anchor: p95(redirect) + p95(ttfb). Download is
// deliberately excluded — it's clipped to dlBudget cells in the bar (with a
// trailing "..." when cut) and would otherwise dwarf the phases we compare. For
// a single section this makes the p95 redir+ttfb fill rtWidth; for grouped
// output the max across sections is used so bars are directly comparable.
func rtP95Total(sec *benchSection) time.Duration {
	st := computeStats(sec)
	return percentile(st.Redirects, 95) + percentile(st.TTFBs, 95)
}

func renderBars(st sectionStats, maxRT time.Duration) {
	if len(st.TTFBs) == 0 || maxRT <= 0 {
		return
	}
	type timingRow struct {
		label        string
		rd, ttfb, dl time.Duration
	}
	rdP50 := percentile(st.Redirects, 50)
	ttfbP50 := percentile(st.TTFBs, 50)
	dlP50 := percentile(st.Downloads, 50)
	rows := []timingRow{{"p50", rdP50, ttfbP50, dlP50}}
	// p95 only becomes meaningful once the sample is large enough that the tail
	// represents more than a handful of observations.
	if len(st.TTFBs) >= 20 {
		rdP95 := percentile(st.Redirects, 95)
		ttfbP95 := percentile(st.TTFBs, 95)
		dlP95 := percentile(st.Downloads, 95)
		rows = append(rows, timingRow{"p95", rdP95, ttfbP95, dlP95})
	}
	// Scale so the redir+ttfb anchor fills rtWidth cells, leaving dlBudget cells
	// for the (clipped) download segment.
	scaleMax := ms(maxRT) * float64(barWidth) / float64(rtWidth)
	showRedirect := st.NumRedirected > 0

	for _, row := range rows {
		bar := output.StackedBar(barWidth, scaleMax,
			output.BarSegment{Value: ms(row.rd), Color: output.ColorRedirect},
			output.BarSegment{Value: ms(row.ttfb), Color: output.ColorTTFB},
			output.BarSegment{Value: ms(row.dl), Color: output.ColorDownload, MaxCells: dlBudget, Overflow: "..."},
		)
		output.Result("  %s: %s", row.label,
			output.FormatTiming(row.rd, row.ttfb, row.dl, showRedirect, true))
		output.Result("       %s", bar)
	}
}

// renderSectionBody prints the bars and trailing total/redirects/failed
// lines for one section. The caller is responsible for the header line.
func renderSectionBody(sec *benchSection, maxRT time.Duration) {
	st := computeStats(sec)
	n := len(sec.Results)
	renderBars(st, maxRT)
	rate := output.MBps(st.TotalBytes, st.SumTotal)
	if rate == 0 {
		output.Result("  busy: %s · %s",
			output.HumanMs(st.SumTotal), output.HumanBytes(st.TotalBytes))
	} else {
		output.Result("  busy: %s · %s @ %.1f MB/s",
			output.HumanMs(st.SumTotal), output.HumanBytes(st.TotalBytes), rate)
	}
	if st.NumRedirected > 0 {
		output.Result("  redirects: %d/%d", st.NumRedirected, n)
	}
	if sec.Failed > 0 {
		output.Fail("%d / %d failed", sec.Failed, n)
	}
}

func emitGroupedSummary(sections []*benchSection) {
	// maxRT is the shared bar scale across sections. It can legitimately be 0
	// (e.g. every item failed at the transport level, so no timings exist) —
	// in that case renderBars draws nothing, but we still print each section's
	// label and its failed count so a fully-failed run isn't a blank summary.
	var maxRT time.Duration
	for _, sec := range sections {
		if t := rtP95Total(sec); t > maxRT {
			maxRT = t
		}
	}
	for i, sec := range sections {
		if i > 0 {
			output.Result("")
		}
		if len(sec.Results) == 0 {
			output.Result("%s: (empty)", output.Bold(sec.Label))
			continue
		}
		output.Result("%s (n=%d):", output.Bold(sec.Label), len(sec.Results))
		renderSectionBody(sec, maxRT)
	}
}

func percentile(ds []time.Duration, p int) time.Duration {
	if len(ds) == 0 {
		return 0
	}
	sorted := append([]time.Duration(nil), ds...)
	slices.Sort(sorted)
	idx := (p * (len(sorted) - 1)) / 100
	return sorted[idx]
}

func ms(d time.Duration) float64 { return float64(d) / float64(time.Millisecond) }
