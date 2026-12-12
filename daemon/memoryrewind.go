package main

import (
	"context"
	"fmt"
)

// THE STORE'S HALF OF REWIND (rewind.go): the chat's rows with their ids, and
// the cut.

// storedRow is a stored turn with its id, which only rewind needs: it cuts at
// one.
type storedRow struct {
	ID int64
	storedTurn
}

// turnRows is every row of one chat, oldest first, unvalidated like
// LoadAllTurns.
func (s *MemoryStore) turnRows(ctx context.Context, sc chatScope) ([]storedRow, error) {
	if err := sc.check(); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, role, content, created_at FROM turns WHERE workspace = ? AND surface = ? AND window_id = ? ORDER BY id`,
		sc.Workspace, string(sc.Surface), sc.Window)
	if err != nil {
		return nil, fmt.Errorf("loading turns: %w", err)
	}
	defer func() { _ = rows.Close() }() // read-only; rows.Err below reports failures
	var out []storedRow
	for rows.Next() {
		var r storedRow
		if err := rows.Scan(&r.ID, &r.Role, &r.Content, &r.CreatedAt); err != nil {
			return nil, fmt.Errorf("scanning turn: %w", err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("loading turns: %w", err)
	}
	return out, nil
}

// truncateFrom deletes the chat's rows from id on -- that row and every newer
// one -- and says how many went. Only this chat's: the scope is in the WHERE,
// as in every other query here.
func (s *MemoryStore) truncateFrom(ctx context.Context, sc chatScope, id int64) (int, error) {
	if err := sc.check(); err != nil {
		return 0, err
	}
	res, err := s.db.ExecContext(ctx,
		`DELETE FROM turns WHERE workspace = ? AND surface = ? AND window_id = ? AND id >= ?`,
		sc.Workspace, string(sc.Surface), sc.Window, id)
	if err != nil {
		return 0, fmt.Errorf("cutting the chat: %w", err)
	}
	n, _ := res.RowsAffected()
	return int(n), reclaimFreePages(ctx, s.db)
}
