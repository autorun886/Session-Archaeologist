package app

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestMCPExistingConfigs(t *testing.T) {
	for _, client := range []string{"opencode", "claude", "codex"} {
		t.Run(client, func(t *testing.T) {
			raw := []byte("{\n  // comment\n  \"mcpServers\": {}\n}\n")
			if client == "codex" {
				raw = []byte("[mcp_servers]\n[mcp_servers.other]\ncommand = 'other'\n")
			}
			path := filepath.Join(t.TempDir(), "config")
			if err := os.WriteFile(path, raw, 0600); err != nil {
				t.Fatal(err)
			}
			o, err := parse([]string{"mcp", "install", "--client", client, "--config", path})
			if err != nil {
				t.Fatal(err)
			}
			for i := 0; i < 2; i++ {
				var out bytes.Buffer
				if err := configureMCP(context.Background(), o, &out); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}
