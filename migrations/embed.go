// Package migrations has the SQL that creates and changes the database.
package migrations

import "embed"

// Files has the migrations. A migration that was already applied is never edited: add another.
//
//go:embed *.sql
var Files embed.FS
