// Package migrations is the database's schema history. A migration that has
// shipped is never edited: a change is a new migration.
package migrations

import "embed"

// Files is every migration.
//
//go:embed *.sql
var Files embed.FS
