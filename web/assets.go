package web

import "embed"

// Files contains the dashboard and tracking assets embedded into the server binary.
//go:embed *.css *.html *.js
var Files embed.FS
