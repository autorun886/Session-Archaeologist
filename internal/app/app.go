package app

import (
	"context"
	"io"
)

// Run executes the CLI or serves stdio MCP using the supplied context.
func Run(ctx context.Context, args []string, w io.Writer) error {
	return run(ctx, args, w)
}
