package migrations

import "embed"

// Files contains the canonical MariaDB migration scripts.
//
//go:embed *.sql
var Files embed.FS
