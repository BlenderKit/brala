package output

import (
	"strings"
	"testing"
	"time"
)

func TestHumanBytes(t *testing.T) {
	tests := map[int64]string{
		0:                "0 B",
		500:              "500 B",
		1023:             "1023 B",
		1024:             "1.0 KB",
		15462:            "15.1 KB",
		1024 * 1024:      "1.0 MB",
		1024 * 1024 * 5:  "5.0 MB",
		1024*1024*1024*3: "3.0 GB",
	}
	for in, want := range tests {
		if got := HumanBytes(in); got != want {
			t.Errorf("HumanBytes(%d) = %q, want %q", in, got, want)
		}
	}
}

func TestHumanMs(t *testing.T) {
	tests := []struct {
		in   time.Duration
		want string
	}{
		{0, "0 ms"},
		{500 * time.Microsecond, "0.5 ms"},
		{5 * time.Millisecond, "5.0 ms"},
		{42 * time.Millisecond, "42 ms"},
		{1500 * time.Millisecond, "1.50 s"},
	}
	for _, tt := range tests {
		if got := HumanMs(tt.in); got != tt.want {
			t.Errorf("HumanMs(%v) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestMBps(t *testing.T) {
	if got := MBps(0, 0); got != 0 {
		t.Errorf("MBps(0,0) = %v, want 0", got)
	}
	// 1 MiB in 1s ≈ 1 MB/s.
	if got := MBps(1024*1024, time.Second); got < 0.99 || got > 1.01 {
		t.Errorf("MBps(1MiB,1s) = %v, want ~1", got)
	}
}

func TestFormatTimingShowRedirect(t *testing.T) {
	withRedir := FormatTiming(10*time.Millisecond, 20*time.Millisecond, 5*time.Millisecond, true, false)
	if !strings.Contains(withRedir, "redir:") {
		t.Errorf("expected redir slot in %q", withRedir)
	}
	noRedir := FormatTiming(0, 20*time.Millisecond, 5*time.Millisecond, false, false)
	if strings.Contains(noRedir, "redir:") {
		t.Errorf("did not expect redir slot in %q", noRedir)
	}
}

func TestStackedBarWidth(t *testing.T) {
	// With color disabled (default in tests) the bar is exactly width runes wide
	// and uses the mono fill characters.
	colorOut = false
	bar := StackedBar(20, 100,
		BarSegment{Value: 30, Color: ColorRedirect},
		BarSegment{Value: 50, Color: ColorTTFB},
		BarSegment{Value: 20, Color: ColorDownload},
	)
	if n := len([]rune(bar)); n != 20 {
		t.Errorf("bar width = %d runes, want 20: %q", n, bar)
	}
}

func TestStackedBarDegenerate(t *testing.T) {
	if got := StackedBar(0, 100); got != "" {
		t.Errorf("width 0 => %q, want empty", got)
	}
	if got := StackedBar(5, 0); got != strings.Repeat(" ", 5) {
		t.Errorf("max 0 => %q, want 5 spaces", got)
	}
}
