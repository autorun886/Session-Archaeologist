package app

// Describe common navigation fields without constraining original provider records.
func mcpOutputSchema(command string) map[string]any {
	properties := map[string]any{
		"schema_version": map[string]any{"type": "string"},
		"continuation":   map[string]any{"type": "object", "description": "Next call: invoke tool with arguments unchanged. Absent when no further page is available.", "properties": map[string]any{"tool": map[string]any{"type": "string"}, "arguments": map[string]any{"type": "object"}, "reason": map[string]any{"type": "string"}}},
		"budget":         map[string]any{"type": "object", "description": "Response character budget and truncation status."},
		"notice":         map[string]any{"type": "string"},
		"source_limits":  map[string]any{"type": "object", "description": "Nonzero limitations in original histories; inspect sa_coverage if relevant."},
	}
	switch command {
	case "result", "message":
		properties["text"] = map[string]any{"type": "string", "description": "Original text for the requested range."}
		properties["partial"] = map[string]any{"type": "boolean"}
		properties["total_characters"] = map[string]any{"type": "integer"}
	default:
		properties["items"] = map[string]any{"type": "array", "items": map[string]any{"type": "object"}, "description": "Records for this page. Follow continuation for additional records."}
		properties["next_offset"] = map[string]any{"type": []string{"integer", "null"}}
		properties["total"] = map[string]any{"type": "integer"}
	}
	return map[string]any{"type": "object", "properties": properties}
}
