package history

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

type CoverageSummary struct {
	SessionID                 string `json:"session_id"`
	Records                   int    `json:"records"`
	FirstSeq                  *int64 `json:"first_seq"`
	LastSeq                   *int64 `json:"last_seq"`
	Compactions               int    `json:"compactions"`
	TruncatedResults          int    `json:"truncated_results"`
	UnansweredCalls           int    `json:"unanswered_calls"`
	RelatedSessions           int    `json:"related_sessions"`
	UnselectedRelatedSessions int    `json:"unselected_related_sessions"`
	ExternalOutputs           int    `json:"external_outputs"`
	NonTextBlocks             int    `json:"nontext_blocks"`
	UserAttachments           int    `json:"user_attachments"`
	BlobReferences            int    `json:"blob_references"`
	HistoricalCompleteness    string `json:"historical_completeness"`
	ReadTracking              string `json:"read_tracking"`
}
type CoverageItem struct {
	SessionID string  `json:"session_id"`
	Kind      string  `json:"kind"`
	ID        string  `json:"id,omitempty"`
	Relation  string  `json:"relation,omitempty"`
	Selected  bool    `json:"selected,omitempty"`
	Exists    *bool   `json:"exists,omitempty"`
	Path      string  `json:"path,omitempty"`
	Source    *Source `json:"source,omitempty"`
	Detail    string  `json:"detail"`
}
type Coverage struct {
	Summary CoverageSummary `json:"summary"`
	Items   []CoverageItem  `json:"items"`
}

func tableExists(ctx context.Context, tx *sql.Tx, name string) (bool, error) {
	var n int
	err := tx.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE type='table' AND name=?`, name).Scan(&n)
	return n > 0, err
}

func loadCoverage(ctx context.Context, tx *sql.Tx, s *Session, selected []string) error {
	s.Coverage = Coverage{Summary: CoverageSummary{SessionID: s.ID, Records: len(s.Messages), HistoricalCompleteness: "unknown; no historical deletion audit is available", ReadTracking: "not_tracked"}, Items: []CoverageItem{}}
	summary := &s.Coverage.Summary
	if len(s.Messages) > 0 {
		first, last := s.Messages[0].Seq, s.Messages[len(s.Messages)-1].Seq
		summary.FirstSeq = &first
		summary.LastSeq = &last
	}
	selectedSet := map[string]bool{}
	for _, id := range selected {
		selectedSet[id] = true
	}
	related := map[string]string{}
	if s.ParentID != "" {
		related[s.ParentID] = "parent"
	}
	if s.ForkSessionID != "" {
		related[s.ForkSessionID] = "fork_source"
	}
	r, e := tx.QueryContext(ctx, `SELECT id,parent_id,fork_session_id FROM session_v2 WHERE parent_id=? OR fork_session_id=?`, s.ID, s.ID)
	if e != nil {
		return e
	}
	for r.Next() {
		var id string
		var parent, fork sql.NullString
		if e = r.Scan(&id, &parent, &fork); e != nil {
			r.Close()
			return e
		}
		relation := "fork_child"
		if parent.String == s.ID {
			relation = "child"
		}
		related[id] = relation
	}
	e = r.Err()
	r.Close()
	if e != nil {
		return e
	}
	for _, m := range s.Messages {
		if m.Type == "compaction" {
			summary.Compactions++
		}
		if m.Type == "user" {
			var obj struct {
				Files []json.RawMessage `json:"files"`
			}
			_ = json.Unmarshal(m.Raw, &obj)
			count := len(obj.Files)
			if len(m.Raw) == 0 {
				count = m.Attachments
			}
			summary.UserAttachments += count
			if count > 0 {
				src := m.Source
				s.Coverage.Items = append(s.Coverage.Items, CoverageItem{SessionID: s.ID, Kind: "user_attachments", ID: m.ID, Source: &src, Detail: fmt.Sprintf("%d attachment references; content not opened", count)})
			}
		}
	}
	for _, c := range s.Calls {
		src := c.Source
		if c.ReplyID == "" {
			summary.UnansweredCalls++
		}
		if c.ResultTruncated != nil && *c.ResultTruncated {
			summary.TruncatedResults++
			s.Coverage.Items = append(s.Coverage.Items, CoverageItem{SessionID: s.ID, Kind: "truncated_result", ID: c.ID, Source: &src, Detail: "source reports truncation; this tool does not reconstruct removed output"})
		}
		var obj struct {
			State struct {
				Metadata map[string]json.RawMessage `json:"metadata"`
				Content  []struct {
					Type string `json:"type"`
				} `json:"content"`
			} `json:"state"`
		}
		raw := c.RawPart()
		if len(raw) == 0 {
			raw = c.Inventory
		}
		_ = json.Unmarshal(raw, &obj)
		nontext := 0
		for _, block := range obj.State.Content {
			if block.Type != "text" {
				summary.NonTextBlocks++
				nontext++
			}
		}
		if nontext > 0 {
			s.Coverage.Items = append(s.Coverage.Items, CoverageItem{SessionID: s.ID, Kind: "nontext_content", ID: c.ID, Source: &src, Detail: fmt.Sprintf("%d non-text result blocks retained in raw view; excluded from output text view", nontext)})
		}
		keys := []string{}
		for k := range obj.State.Metadata {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			var value string
			if json.Unmarshal(obj.State.Metadata[k], &value) != nil || value == "" {
				continue
			}
			switch k {
			case "sessionId", "sessionID", "session_id", "childSessionID", "child_session_id":
				if strings.HasPrefix(value, "ses_") {
					if _, ok := related[value]; !ok {
						related[value] = "tool_reference"
					}
				}
			case "outputPath", "output_path", "outputFile", "output_file":
				summary.ExternalOutputs++
				s.Coverage.Items = append(s.Coverage.Items, CoverageItem{SessionID: s.ID, Kind: "external_output", ID: c.ID, Path: value, Source: &src, Detail: "structured output-file reference; file existence and content not inspected"})
			}
		}
	}
	if ok, err := tableExists(ctx, tx, "job"); err != nil {
		return err
	} else if ok {
		rows, err := tx.QueryContext(ctx, `SELECT child_session_id FROM job WHERE session_id=? AND child_session_id IS NOT NULL`, s.ID)
		if err != nil {
			return err
		}
		for rows.Next() {
			var id string
			if err = rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			if id != "" {
				if _, exists := related[id]; !exists {
					related[id] = "job_child"
				}
			}
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
	}
	keys := []string{}
	for id := range related {
		if id != s.ID {
			keys = append(keys, id)
		}
	}
	sort.Strings(keys)
	for _, id := range keys {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM session_v2 WHERE id=?`, id).Scan(&n); err != nil {
			return err
		}
		exists := n > 0
		summary.RelatedSessions++
		if !selectedSet[id] {
			summary.UnselectedRelatedSessions++
		}
		s.Coverage.Items = append(s.Coverage.Items, CoverageItem{SessionID: s.ID, Kind: "related_session", ID: id, Relation: related[id], Selected: selectedSet[id], Exists: &exists, Detail: "selection describes loaded sources, not which records the agent has read"})
	}
	if ok, err := tableExists(ctx, tx, "blob_ref"); err != nil {
		return err
	} else if ok {
		if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM blob_ref WHERE session_id=?`, s.ID).Scan(&summary.BlobReferences); err != nil {
			return err
		}
		if summary.BlobReferences > 0 {
			s.Coverage.Items = append(s.Coverage.Items, CoverageItem{SessionID: s.ID, Kind: "blob_references", Detail: fmt.Sprintf("%d database blob references; blob content not opened", summary.BlobReferences)})
		}
	}
	s.CoverageLoaded = true
	return nil
}
