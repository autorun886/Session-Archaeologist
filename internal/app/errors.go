package app

import (
	"encoding/json"
	"errors"
)

// errorResponse keeps CLI diagnostics and MCP failures in the same format.
func errorResponse(err error) map[string]any {
	code := "query_failed"
	if errors.Is(err, errEvidenceChanged) {
		code = "evidence_changed"
	}
	return map[string]any{
		"schema_version": schemaVersion,
		"error":          map[string]string{"code": code, "message": err.Error()},
	}
}

// FormatError returns a JSON diagnostic suitable for stderr.
func FormatError(err error) string {
	data, _ := json.Marshal(errorResponse(err))
	return string(data)
}
