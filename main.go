package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/BlenderKit/brala/cmd"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := cmd.ExecuteContext(ctx); err != nil {
		// A canceled context means we caught an interrupt/terminate signal;
		// exit quietly with the conventional 128+SIGINT status.
		if errors.Is(err, context.Canceled) {
			os.Exit(130)
		}
		// ErrReported means the command already printed its own failure summary;
		// exit non-zero without echoing a redundant error line.
		if !errors.Is(err, cmd.ErrReported) {
			fmt.Fprintln(os.Stderr, err)
		}
		os.Exit(1)
	}
}
