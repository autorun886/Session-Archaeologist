package app

// Compact only navigation records; original evidence remains untouched.
func compactPayload(m map[string]any, command string) {
	if command != "conversation" && command != "calls" && command != "search" {
		return
	}
	items, _ := m["items"].([]any)
	for _, raw := range items {
		item, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if item["message_id"] == item["id"] {
			delete(item, "message_id")
		}
		delete(item, "source")
		delete(item, "text_sources")
		if count, ok := item["unanswered_call_count"]; ok {
			item["calls_without_reply"] = count
			delete(item, "unanswered_call_count")
		}
		if command == "search" {
			matches, _ := item["matches"].([]any)
			if len(matches) > 0 {
				delete(item, "snippet")
			}
		}
		if item["status"] == "completed" {
			outcome := "unknown"
			if exit, ok := item["exit_code"]; ok && exit != nil {
				if intValue(exit) == 0 {
					outcome = "exit_zero"
				} else {
					outcome = "exit_nonzero"
				}
			}
			item["execution_outcome"] = outcome
		}
	}
}
