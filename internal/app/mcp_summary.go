package app

import (
	"fmt"
	"io"
)

func printConfigSummary(w io.Writer, result any) error {
	if list, ok := result.([]any); ok {
		for _, item := range list {
			if err := printConfigSummary(w, item); err != nil {
				return err
			}
		}
		_, err := fmt.Fprintf(w, "Done: %d client(s). Reload their MCP connections.\n", len(list))
		return err
	}
	item, ok := result.(map[string]any)
	if !ok {
		return fmt.Errorf("unexpected MCP configuration result")
	}
	status := "already configured"
	if item["changed"] == true {
		status = "installed"
	}
	if item["operation"] == "uninstall" {
		status = "removed"
		if item["changed"] == false {
			status = "not registered"
		}
	}
	if profiles, ok := item["profiles"].([]any); ok {
		status = "configured"
		if len(profiles) == 0 {
			status = "no profiles"
		}
	}
	if item["dry_run"] == true {
		status = "preview: " + status
	}
	_, err := fmt.Fprintf(w, "%s: %s\n", item["client"], status)
	return err
}
