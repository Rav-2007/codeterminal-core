// Package store keeps rows in memory, by table, and accepts only the columns
// the schema has.
package store

import (
	"fmt"

	"example.com/store/schema"
)

// Row is one row: column name to value.
type Row map[string]any

// Store is the database.
type Store struct {
	tables map[string]map[int64]Row
}

// New is an empty store.
func New() *Store { return &Store{tables: map[string]map[int64]Row{}} }

// Put writes row, keyed by its id, refusing a column the schema does not have.
func (s *Store) Put(table string, row Row) error {
	for col := range row {
		if !schema.Has(table, col) {
			return fmt.Errorf("store: %s has no column %s", table, col)
		}
	}
	id, ok := row["id"].(int64)
	if !ok {
		return fmt.Errorf("store: a %s row needs an int64 id", table)
	}
	if s.tables[table] == nil {
		s.tables[table] = map[int64]Row{}
	}
	copied := Row{}
	for k, v := range row {
		copied[k] = v
	}
	s.tables[table][id] = copied
	return nil
}

// Fetch reads the row with id.
func (s *Store) Fetch(table string, id int64) (Row, bool) {
	row, ok := s.tables[table][id]
	return row, ok
}
