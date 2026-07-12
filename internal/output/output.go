// Package output centralizes human-readable output for brala.
//
// Output is split across two channels:
//
//   - log (stderr): progress messages — Step, OK, Fail, Warn, Info.
//     What gets written depends on the current Verbosity Level.
//   - result (stdout): the summary output you'd pipe to a file (Result lines).
//
// This split means `brala ... > out.txt` captures just the summary,
// while progress remains visible (or can be silenced with `2>/dev/null`).
//
// Color is suppressed per-channel when that channel is not a TTY, and
// globally when NO_COLOR is set.
package output

import (
	"fmt"
	"io"
	"math"
	"os"
	"strings"
	"time"
)

const (
	codeReset   = "\033[0m"
	codeBold    = "\033[1m"
	codeDim     = "\033[2m"
	codeGreen   = "\033[32m"
	codeYellow  = "\033[33m"
	codeRed     = "\033[31m"
	codeMagenta = "\033[35m"
	codeCyan    = "\033[36m"
)

// Verbosity gates the log (stderr) channel. The result (stdout) channel
// is always written.
type Verbosity int

const (
	// LevelSilent shows only Warn and Fail on stderr.
	LevelSilent Verbosity = iota
	// LevelQuiet adds Step and OK; gray detail (Info) stays hidden.
	LevelQuiet
	// LevelInfo (the default) also shows Info — the gray secondary detail
	// line under each item.
	LevelInfo
	// LevelVerbose adds per-item extra detail like response header blocks.
	LevelVerbose
	// LevelDebug enables debug-level tracing.
	LevelDebug
)

var (
	// Level controls what reaches the log channel. Default is LevelInfo.
	Level = LevelInfo

	logW io.Writer = os.Stderr
	outW io.Writer = os.Stdout

	colorLog = detectColor(os.Stderr)
	colorOut = detectColor(os.Stdout)
)

// SetWriters redirects the log (stderr) and result (stdout) channels to the
// given writers and disables color (test buffers are not TTYs). It returns a
// function that restores the previous writers, color state, and Level. Intended
// for tests that need to capture and assert on emitted output.
func SetWriters(log, out io.Writer) func() {
	prevLog, prevOut := logW, outW
	prevColorLog, prevColorOut := colorLog, colorOut
	prevLevel := Level
	logW, outW = log, out
	colorLog, colorOut = false, false
	return func() {
		logW, outW = prevLog, prevOut
		colorLog, colorOut = prevColorLog, prevColorOut
		Level = prevLevel
	}
}

func detectColor(f *os.File) bool {
	if os.Getenv("NO_COLOR") != "" {
		return false
	}
	fi, err := f.Stat()
	if err != nil {
		return false
	}
	return (fi.Mode() & os.ModeCharDevice) != 0
}

func paint(use bool, code, s string) string {
	if !use {
		return s
	}
	return code + s + codeReset
}

// Bold returns s wrapped in bold for the result (stdout) channel, or s
// unchanged when stdout is not a TTY / NO_COLOR is set.
func Bold(s string) string {
	return paint(colorOut, codeBold, s)
}

// Indent is one level of structural indent shared across log output.
// Continuation lines that want to nest one extra step deep (e.g. URL hops
// under a "Redirected" line) should prepend it again themselves.
const Indent = "  "

// Marker glyphs prefix OK/Fail/Warn lines. Single-cell text-presentation
// glyphs (no variation selectors) so terminals render them at exactly one
// column — putting the following content at col 2, flush with Indent.
const (
	markerOK   = "✓"
	markerFail = "✗"
	markerWarn = "!"
)

// Step prints a section header like "== Benchmark: thumbs" at column 0.
// Shown at Quiet and above.
func Step(title string) {
	if Level < LevelQuiet {
		return
	}
	fmt.Fprintf(logW, "\n%s %s\n", paint(colorLog, codeBold, "=="), paint(colorLog, codeBold, title))
}

// OK prints a success line at column 0. Shown at Quiet and above.
func OK(format string, args ...any) {
	if Level < LevelQuiet {
		return
	}
	fmt.Fprintf(logW, "%s %s\n", paint(colorLog, codeGreen, markerOK), fmt.Sprintf(format, args...))
}

// Fail prints a failure line at column 0. Shown at all levels (errors are important).
func Fail(format string, args ...any) {
	fmt.Fprintf(logW, "%s %s\n", paint(colorLog, codeRed, markerFail), fmt.Sprintf(format, args...))
}

// Warn prints a warning line at column 0. Shown at all levels.
func Warn(format string, args ...any) {
	fmt.Fprintf(logW, "%s %s\n", paint(colorLog, codeYellow, markerWarn), fmt.Sprintf(format, args...))
}

// Info prints a dim secondary line indented by Indent. Shown at Info (default) and above.
func Info(format string, args ...any) {
	if Level < LevelInfo {
		return
	}
	fmt.Fprintf(logW, "%s%s\n", Indent, paint(colorLog, codeDim, fmt.Sprintf(format, args...)))
}

// Verbose prints a dim extra-detail line at the same Indent as Info.
// Used for per-item response header blocks at -v.
func Verbose(format string, args ...any) {
	if Level < LevelVerbose {
		return
	}
	fmt.Fprintf(logW, "%s%s\n", Indent, paint(colorLog, codeDim, fmt.Sprintf(format, args...)))
}

// Debug prints a dim trace line at column 0. Shown only at -vv.
// Prepend Indent in the format string to nest debug output under other lines.
func Debug(format string, args ...any) {
	if Level < LevelDebug {
		return
	}
	fmt.Fprintf(logW, "%s\n", paint(colorLog, codeDim, fmt.Sprintf(format, args...)))
}

// Result prints a line of the summary output to stdout.
func Result(format string, args ...any) {
	fmt.Fprintf(outW, format+"\n", args...)
}

// ResultOK prints a green ✓ verdict line to the result (stdout) channel,
// matching the look of OK on the log channel.
func ResultOK(format string, args ...any) {
	fmt.Fprintf(outW, "%s %s\n", paint(colorOut, codeGreen, markerOK), fmt.Sprintf(format, args...))
}

// ResultFail prints a red ✗ verdict line to the result (stdout) channel,
// matching the look of Fail on the log channel.
func ResultFail(format string, args ...any) {
	fmt.Fprintf(outW, "%s %s\n", paint(colorOut, codeRed, markerFail), fmt.Sprintf(format, args...))
}

// LogBlank writes a single blank line to the log (stderr) channel,
// unconditional of verbosity. Useful to visually separate progress
// from the stdout summary that follows.
func LogBlank() {
	fmt.Fprintln(logW)
}

// HumanBytes formats a byte count in IEC units with a space before the unit,
// e.g. "500 B" or "15.1 KB".
func HumanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for v := n / unit; v >= unit; v /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "KMGTPE"[exp])
}

// HumanMs renders a duration with a space before the unit, e.g. "42 ms" or "1.20 s".
func HumanMs(d time.Duration) string {
	num, unit := humanMsParts(d)
	return num + " " + unit
}

// humanMsParts splits the formatted duration into its number and unit so callers
// can paint just the number while keeping the unit plain.
func humanMsParts(d time.Duration) (string, string) {
	if d == 0 {
		return "0", "ms"
	}
	ms := float64(d) / float64(time.Millisecond)
	if ms < 10 {
		return fmt.Sprintf("%.1f", ms), "ms"
	}
	if ms < 1000 {
		return fmt.Sprintf("%.0f", ms), "ms"
	}
	return fmt.Sprintf("%.2f", ms/1000), "s"
}

func paintedMs(d time.Duration, code string) string {
	num, unit := humanMsParts(d)
	if code == "" {
		return num + " " + unit
	}
	return paint(colorOut, code, num) + " " + unit
}

// FormatTiming renders a request's timing breakdown as
// "<total> (redir: <rd>, ttfb: <ttfb>, dl: <dl>)". The redir slot is included only
// when showRedirect is true. When colorize is true, the total is bold and the
// phase labels (redir/ttfb/dl) are painted to match the stacked bar's segment
// colors, acting as a legend. Callers wrapping the result in another color
// (e.g. Info's dim) should pass false to avoid nested resets breaking the
// outer style.
func FormatTiming(rd, ttfb, dl time.Duration, showRedirect, colorize bool) string {
	total := HumanMs(rd + ttfb + dl)
	rdLbl, ttfbLbl, dlLbl := "redir", "ttfb", "dl"
	if colorize {
		total = paintedMs(rd+ttfb+dl, codeBold)
		rdLbl = paint(colorOut, ColorRedirect, rdLbl)
		ttfbLbl = paint(colorOut, ColorTTFB, ttfbLbl)
		dlLbl = paint(colorOut, ColorDownload, dlLbl)
	}
	if showRedirect {
		return fmt.Sprintf("%s (%s: %s, %s: %s, %s: %s)",
			total, rdLbl, HumanMs(rd), ttfbLbl, HumanMs(ttfb), dlLbl, HumanMs(dl))
	}
	return fmt.Sprintf("%s (%s: %s, %s: %s)",
		total, ttfbLbl, HumanMs(ttfb), dlLbl, HumanMs(dl))
}

// MBps computes throughput in megabytes-per-second for a given byte count and duration.
// Returns 0 when duration is zero.
func MBps(bytes int64, d time.Duration) float64 {
	if d <= 0 {
		return 0
	}
	return (float64(bytes) / (1024 * 1024)) / d.Seconds()
}

// BarSegment is one colored portion of a stacked bar.
type BarSegment struct {
	Value float64
	Color string // one of the Color* constants
	// MaxCells caps how many cells this segment may occupy (0 = uncapped). A
	// runaway phase (e.g. a slow download) is clipped to this budget instead of
	// dominating the bar and squashing the scale for every other bar.
	MaxCells int
	// Overflow, when non-empty, is drawn (in the segment's color) at the tail of
	// a segment that was clipped by MaxCells, signalling the bar is truncated.
	Overflow string
}

// Color constants for bar segments. Use these in BarSegment.Color so that
// monochrome fallback can substitute distinct fill characters.
const (
	ColorRedirect = codeMagenta
	ColorTTFB     = codeCyan
	ColorDownload = codeGreen
)

// monoFills maps each segment color to a distinct fill character so that
// stacked bars stay readable when color is disabled.
var monoFills = map[string]rune{
	ColorRedirect: '░',
	ColorTTFB:     '▓',
	ColorDownload: '█',
}

// eighth-block characters for sub-cell precision (index = eighths filled).
var eighthBlocks = []rune{' ', '▏', '▎', '▍', '▌', '▋', '▊', '▉', '█'}

// StackedBar renders a horizontal stacked bar of the given total cell width.
// Segments are laid out left-to-right; each one occupies value/max of the width.
// Non-last segments snap to whole cells; the last non-zero segment uses
// eighth-block precision on its trailing cell so very small segments stay
// visible. Remaining width is padded with spaces.
//
// In monochrome mode, segments are distinguished by fill character (see
// monoFills) instead of color so they stay readable. The bar is consumed by
// Result-channel output, so color is gated on the stdout TTY.
func StackedBar(width int, max float64, segments ...BarSegment) string {
	if width <= 0 || max <= 0 {
		return strings.Repeat(" ", width)
	}
	lastNonZero := -1
	for i, s := range segments {
		if s.Value > 0 {
			lastNonZero = i
		}
	}
	var b strings.Builder
	used := 0
	for i, seg := range segments {
		if seg.Value <= 0 {
			continue
		}
		scaled := seg.Value / max * float64(width)
		// full whole cells; partial is an eighth-block remainder (0-7) used only
		// on the last segment so a sub-cell phase stays visible.
		var full, partial int
		if i == lastNonZero {
			eighths := int(math.Round(scaled * 8))
			if eighths < 1 {
				eighths = 1
			}
			full = eighths / 8
			partial = eighths % 8
		} else {
			full = int(math.Round(scaled))
			if full < 1 {
				full = 1
			}
		}
		// Clip to the segment's own budget before clamping to the remaining
		// width, so the Overflow marker (rather than the bar edge) signals the cut.
		trimmed := false
		if seg.MaxCells > 0 && full+min(partial, 1) > seg.MaxCells {
			full = seg.MaxCells
			partial = 0
			trimmed = true
		}
		if used+full > width {
			full = width - used
			partial = 0
		}
		if trimmed && seg.Overflow != "" {
			mark := []rune(seg.Overflow)
			if len(mark) > full {
				mark = mark[:full]
			}
			if fill := full - len(mark); fill > 0 {
				b.WriteString(segmentFill(seg.Color, fill))
				used += fill
			}
			b.WriteString(paint(colorOut, seg.Color, string(mark)))
			used += len(mark)
			continue
		}
		if full > 0 {
			b.WriteString(segmentFill(seg.Color, full))
			used += full
		}
		if partial > 0 && used < width {
			b.WriteString(paint(colorOut, seg.Color, string(eighthBlocks[partial])))
			used++
		}
	}
	if used < width {
		b.WriteString(strings.Repeat(" ", width-used))
	}
	return b.String()
}

// segmentFill returns n full cells in the given color. In monochrome mode,
// the fill character is looked up in monoFills so distinct segments stay
// visually distinguishable.
func segmentFill(color string, n int) string {
	if !colorOut {
		ch, ok := monoFills[color]
		if !ok {
			ch = '█'
		}
		return strings.Repeat(string(ch), n)
	}
	return paint(colorOut, color, strings.Repeat("█", n))
}
