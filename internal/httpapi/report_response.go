package httpapi

import (
	"compress/gzip"
	"io"
	"net/http"
	"strconv"
	"sync"
)

var reportGzip = sync.Pool{New: func() any {
	w, _ := gzip.NewWriterLevel(io.Discard, gzip.BestSpeed)
	return w
}}

// 报表已经序列化过一次，Redis 命中和直接查询共用同一响应格式。
func writeReportJSON(w http.ResponseWriter, r *http.Request, data []byte) {
	w.Header().Add("Vary", "Accept-Encoding")
	encoding := assetEncoding(r.Header.Values("Accept-Encoding"), len(data) < 1024)
	if encoding == "" {
		w.WriteHeader(http.StatusNotAcceptable)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	var out io.Writer = w
	if encoding == "gzip" {
		w.Header().Set("Content-Encoding", "gzip")
		z := reportGzip.Get().(*gzip.Writer)
		z.Reset(w)
		defer func() {
			_ = z.Close()
			z.Reset(io.Discard)
			reportGzip.Put(z)
		}()
		out = z
	} else {
		w.Header().Set("Content-Length", strconv.Itoa(len(data)+1))
	}
	w.WriteHeader(http.StatusOK)
	_, _ = out.Write(data)
	_, _ = io.WriteString(out, "\n")
}
