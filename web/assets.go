package web

import "embed"

// Files 包含嵌入服务端二进制文件的控制台和追踪资源。
//
//go:embed *.css *.html *.js
var Files embed.FS
