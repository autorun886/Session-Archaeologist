package app

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"session-archaeologist/internal/history"
)

// runSetup keeps selection separate from configuration writes: no changes occur
// until the complete selection has been validated.
func runSetup(ctx context.Context, args []string, in io.Reader, out io.Writer) error {
	if len(args) != 0 {
		return fmt.Errorf("usage: sa setup (for automation use sa mcp install --client CLIENT)")
	}
	if f, ok := in.(*os.File); ok {
		info, err := f.Stat()
		if err != nil || info.Mode()&os.ModeCharDevice == 0 {
			return fmt.Errorf("setup requires an interactive terminal; use sa mcp install --client CLIENT")
		}
	}
	fmt.Fprintln(out, "Select clients to connect to Session Archaeologist (user scope).")
	fmt.Fprintln(out, "Existing configurations are backed up before changes.")
	fmt.Fprintln(out, "MCP will start via npx -y session-archaeologist@latest mcp (Node.js/npm required).")
	clients := []string{}
	for _, client := range history.Providers() {
		if client == "openclaw" {
			continue
		}
		o, err := parse([]string{"mcp", "install", "--client", client})
		if err != nil {
			return err
		}
		path, err := configTarget(o)
		if err != nil {
			continue
		}
		marker := ""
		if _, err := os.Stat(path); err == nil {
			marker = " [existing config]"
		}
		clients = append(clients, client)
		fmt.Fprintf(out, "  %d. %s%s\n", len(clients), client, marker)
	}
	fmt.Fprint(out, "Enter numbers separated by spaces (for example 1 3), or Enter to skip: ")
	line, err := bufio.NewReader(in).ReadString('\n')
	if err != nil && err != io.EOF {
		return err
	}
	selected := []string{}
	seen := map[int]bool{}
	for _, field := range strings.Fields(strings.ReplaceAll(line, ",", " ")) {
		n, err := strconv.Atoi(field)
		if err != nil || n < 1 || n > len(clients) {
			return fmt.Errorf("invalid selection %q; no configuration changed", field)
		}
		if !seen[n] {
			selected = append(selected, clients[n-1])
			seen[n] = true
		}
	}
	if len(selected) == 0 {
		fmt.Fprintln(out, "Skipped. No configuration changed.")
		return nil
	}
	failed := false
	for _, client := range selected {
		if err := ctx.Err(); err != nil {
			return err
		}
		o, err := parse([]string{"mcp", "install", "--client", client})
		if err == nil {
			o.SetupNPX = true
			err = configureMCP(ctx, o, out)
		}
		if err != nil {
			failed = true
			fmt.Fprintf(out, "%s: %v\n", client, err)
		}
	}
	if failed {
		return fmt.Errorf("some clients could not be configured; see results above")
	}
	fmt.Fprintln(out, "Setup complete. Reload your clients' MCP connections.")
	return nil
}
