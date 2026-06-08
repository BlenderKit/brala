package cmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/spf13/cobra"

	"github.com/BlenderKit/brala/internal/client"
	"github.com/BlenderKit/brala/internal/output"
)

var benchViewCmd = &cobra.Command{
	Use:   "bench-view <file.json>",
	Short: "Display the summary of a previously recorded benchmark",
	Long: "Read a JSON file produced by `brala bench -O <dir>` and print the " +
		"same summary as a live bench run, without re-fetching anything.",
	Args: cobra.ExactArgs(1),
	RunE: runBenchView,
}

func init() {
	rootCmd.AddCommand(benchViewCmd)
}

func runBenchView(cmd *cobra.Command, args []string) error {
	path := args[0]
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	// Peek at the schema field first so a version mismatch surfaces as a clear
	// message instead of whatever field-type error the full unmarshal hits.
	var envelope struct {
		Schema string `json:"schema"`
	}
	if err := json.Unmarshal(data, &envelope); err != nil {
		return fmt.Errorf("parse %s: %w", path, err)
	}
	if envelope.Schema != benchDumpSchema {
		return fmt.Errorf("%s: unknown schema %q (expected %q)", path, envelope.Schema, benchDumpSchema)
	}
	var d benchDump
	if err := json.Unmarshal(data, &d); err != nil {
		return fmt.Errorf("parse %s: %w", path, err)
	}

	output.Result("# Remote Asset Library: %s", d.Base)
	output.Result("")

	sections := sectionsFromDump(&d)
	emitGroupedSummary(sections)

	totalErr := 0
	for _, s := range sections {
		totalErr += s.Failed
	}
	if totalErr > 0 {
		return fmt.Errorf("%d problem(s) recorded in %s", totalErr, path)
	}
	return nil
}

func sectionsFromDump(d *benchDump) []*benchSection {
	out := make([]*benchSection, 0, len(d.Sections))
	for _, ds := range d.Sections {
		sec := &benchSection{Label: ds.Label, Failed: ds.Failed}
		sec.Results = make([]benchOutcome, 0, len(ds.Items))
		for _, it := range ds.Items {
			sec.Results = append(sec.Results, outcomeFromDumpItem(it))
		}
		out = append(out, sec)
	}
	return out
}

func outcomeFromDumpItem(it benchDumpItem) benchOutcome {
	o := benchOutcome{
		Item: benchItem{Kind: it.Kind, Label: it.Item, URL: it.URL},
	}
	if !it.OK {
		msg := it.Error
		if msg == "" {
			msg = "failed (no error message in dump)"
		}
		o.Err = errors.New(msg)
	}
	// Even failures may carry timing data; synthesize a Result so the renderer
	// can include them in percentile bars. Skip only if we have nothing.
	if it.FinalURL == "" && it.Status == 0 && it.Bytes == 0 && it.TotalMs == 0 {
		return o
	}
	res := &client.Result{
		URL:           it.FinalURL,
		Status:        it.Status,
		HTTPVersion:   it.HTTPVersion,
		ContentType:   it.ContentType,
		ContentLength: it.ContentLength,
		CacheControl:  it.CacheControl,
		Age:           it.AgeS,
		Size:          it.Bytes,
		Timing: client.Timing{
			DNS:        msToDuration(it.DNSms),
			Connect:    msToDuration(it.ConnectMs),
			TLS:        msToDuration(it.TLSms),
			Redirect:   msToDuration(it.RedirectMs),
			TTFB:       msToDuration(it.TTFBms),
			Download:   msToDuration(it.DownloadMs),
			Total:      msToDuration(it.TotalMs),
			ConnReused: it.ConnReused,
		},
	}
	// HasRedirect() reports true when Hops has more than one entry. Synthesize
	// enough chain to round-trip that bit; original URLs aren't recorded.
	if it.Redirected {
		res.Hops = []client.Hop{{URL: it.URL}, {URL: it.FinalURL, Status: it.Status}}
	} else {
		res.Hops = []client.Hop{{URL: it.FinalURL, Status: it.Status}}
	}
	o.Res = res
	return o
}

func msToDuration(v float64) time.Duration {
	return time.Duration(v * float64(time.Millisecond))
}
