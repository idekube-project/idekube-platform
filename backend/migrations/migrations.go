// Package migrations holds the database schema history, applied by `idekube migrate`.
package migrations

import "embed"

//go:embed *.sql
var FS embed.FS
