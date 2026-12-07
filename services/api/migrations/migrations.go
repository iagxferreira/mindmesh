// Package migrations embeds the ordered SQL schema migrations.
package migrations

import "embed"

// Files holds migrations named NNNN_description.sql. Applied files are immutable.
//
//go:embed *.sql
var Files embed.FS
