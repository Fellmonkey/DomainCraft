package main

import (
	"context"
	"errors"
	"strings"

	domaincraft "github.com/DomainCraft/DomainCraft"
	"github.com/DomainCraft/DomainCraft/internal/mcp"

	"github.com/spf13/cobra"
)

// newMCPCmd serves the domain tools over MCP (stdio). stdout carries only
// JSON-RPC messages; every diagnostic goes to stderr, so an agent harness
// can launch this as a subprocess without corrupting the channel.
func newMCPCmd(opts *cliOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "mcp",
		Short: "Serve domain tools over MCP (stdio)",
		Long: "Run a Model Context Protocol server on stdio.\n" +
			"Tools: validate_domain, explain_entity, generate_preview, plan_migration —\n" +
			"the same parser, validator, IR, renderer and snapshot diff the CLI uses.\n" +
			"generate_preview renders bundled bridges in memory only; nothing is written to disk.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := mcpContext
			if ctx == nil {
				ctx = context.Background()
			}
			err := mcp.ServeContext(ctx, cmd.InOrStdin(), cmd.OutOrStdout(), mcp.Options{
				Version:       version,
				BridgesFS:     domaincraft.Bridges,
				DomainFile:    opts.domainFile,
				OutputDir:     opts.outputDir,
				DefaultAddons: splitCommaList(opts.addons),
			})
			// A harness stopping the server (SIGTERM) is a clean shutdown,
			// not a failure: exit 0 and print nothing.
			if errors.Is(err, context.Canceled) {
				return nil
			}
			return err
		},
	}
}

// splitCommaList parses the --addons launch value ("dapr, observability")
// into preview defaults; empty input yields no defaults.
func splitCommaList(v string) []string {
	if strings.TrimSpace(v) == "" {
		return nil
	}
	parts := strings.SplitSeq(v, ",")
	out := make([]string, 0, 4)
	for p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
