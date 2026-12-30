//go:build ageui_agent

package main

import (
	"errors"
	"flag"
	"log/slog"
	"os"
)

func main() {
	if err := serveAgent(); err != nil && !errors.Is(err, flag.ErrHelp) {
		slog.Error("agent failed", "error", err)
		os.Exit(1)
	}
}
