// Package cmd wires the brala CLI together with cobra.
package cmd

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"time"

	"github.com/spf13/cobra"

	"github.com/BlenderKit/brala/internal/client"
	"github.com/BlenderKit/brala/internal/output"
)

const version = "0.1.0"

// ErrReported signals that a command has already printed a complete, user-facing
// failure summary. main treats it as a non-zero exit without printing it again,
// so the summary line isn't duplicated by a redundant error message.
var ErrReported = errors.New("brala: failures reported above")

var (
	flagTimeout   time.Duration
	flagInsecure  bool
	flagUserAgent string
	flagVerbose   int // -v count: 1=verbose (extra headers), 2=debug
	flagQuiet     int // -q count: 1=quiet (no gray detail), 2=silent (warnings/errors only)
)

var rootCmd = &cobra.Command{
	Use:           "brala",
	Short:         "Validate and benchmark a Blender Remote Asset Library",
	Long:          "brala validates and benchmarks a Blender Remote Asset Library served over HTTP(S).",
	Version:       version,
	SilenceUsage:  true,
	SilenceErrors: true,
	PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
		level := int(output.LevelInfo) + flagVerbose - flagQuiet
		output.Level = output.Verbosity(min(max(level, int(output.LevelSilent)), int(output.LevelDebug)))
		output.Debug("brala %s DEBUG", version)
		return nil
	},
}

func init() {
	pf := rootCmd.PersistentFlags()
	pf.DurationVar(&flagTimeout, "timeout", 60*time.Second, "per-request timeout")
	pf.BoolVar(&flagInsecure, "insecure", false, "skip TLS certificate verification")
	pf.StringVar(&flagUserAgent, "user-agent", "brala/"+version, "User-Agent header for requests")
	pf.CountVarP(&flagVerbose, "verbose", "v", "increase log verbosity (-v adds per-item response header block, -vv enables debug tracing)")
	pf.CountVarP(&flagQuiet, "quiet", "q", "decrease log verbosity (-q hides gray detail, -qq shows only warnings/errors)")
}

// Execute runs the brala CLI with a background context.
func Execute() error {
	return ExecuteContext(context.Background())
}

// ExecuteContext runs the brala CLI with the supplied context.
func ExecuteContext(ctx context.Context) error {
	return rootCmd.ExecuteContext(ctx)
}

func newClient() *client.Client {
	return client.New(flagTimeout, flagInsecure, flagUserAgent)
}

// requireHTTPScheme rejects URLs that aren't http(s) or lack a host, before any
// command attempts to fetch them. Shared by check and bench.
func requireHTTPScheme(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("invalid URL %q: %w", raw, err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("URL must start with http:// or https://: %s", raw)
	}
	if u.Host == "" {
		return fmt.Errorf("URL must include a host: %s", raw)
	}
	return nil
}

// countValue implements pflag.Value for "N|all". 0 means skip; -1 means all.
type countValue struct{ n int }

const countAll = -1

func (c *countValue) String() string {
	if c.n == countAll {
		return "all"
	}
	return strconv.Itoa(c.n)
}

func (c *countValue) Set(s string) error {
	if s == "all" {
		c.n = countAll
		return nil
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 {
		return fmt.Errorf("expected non-negative integer or 'all', got %q", s)
	}
	c.n = n
	return nil
}

func (c *countValue) Type() string { return "N|all" }
