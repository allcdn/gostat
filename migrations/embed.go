package migrations

import "embed"

// Files 包含 MariaDB 的正式迁移脚本。
//
//go:embed *.sql
var Files embed.FS
