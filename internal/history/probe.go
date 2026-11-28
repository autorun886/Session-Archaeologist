package history

import "context"

func ProbeCursor(ctx context.Context, path string) error {
	s, e := Open(path)
	if e != nil {
		return e
	}
	defer s.Close()
	rows, e := s.db.QueryContext(ctx, `SELECT key,value FROM cursorDiskKV LIMIT 0`)
	if e != nil {
		return e
	}
	return rows.Close()
}

// ProbeOpenCode checks the reader's required schema without decoding messages.
func ProbeOpenCode(ctx context.Context, path string) error {
	s, e := Open(path)
	if e != nil {
		return e
	}
	defer s.Close()
	for _, query := range []string{
		`SELECT id,title,directory,parent_id,fork_session_id,fork_boundary FROM session_v2 LIMIT 0`,
		`SELECT id,session_id,type,seq,time_created,data FROM session_message LIMIT 0`,
	} {
		rows, e := s.db.QueryContext(ctx, query)
		if e != nil {
			return e
		}
		rows.Close()
	}
	return nil
}
