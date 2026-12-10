package main

import (
	"context"
	"errors"
	"os"
	"os/signal"
	"syscall"

	"github.com/DomainCraft/DomainCraft/internal/bridge"
)

func main() {
	// run returns an exit code instead of calling os.Exit, so signal.Notify's
	// stop() defer runs before the process exits.
	os.Exit(run())
}

func run() int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// One holder for every cancellable child: git, probes and migrations.
	bridge.SetCommandContext(ctx)
	// The stdio MCP server blocks in a read, not a child process: it needs
	// the same signal context to exit promptly on SIGTERM.
	mcpContext = ctx
	defer func() { mcpContext = nil }()
	if err := Execute(); err != nil {
		if errors.Is(err, errUsage) {
			return 2
		}
		return 1
	}
	return 0
}
