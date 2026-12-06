package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

type assetBenchmarkWriter struct{ header http.Header }

func (w assetBenchmarkWriter) Header() http.Header          { return w.header }
func (assetBenchmarkWriter) WriteHeader(int)                {}
func (assetBenchmarkWriter) Write(data []byte) (int, error) { return len(data), nil }

func BenchmarkStaticAssets(b *testing.B) {
	handler := (&Server{}).static()
	for _, name := range []string{"tracker.js", "app.js", "app.css"} {
		b.Run(name, func(b *testing.B) {
			req := httptest.NewRequest(http.MethodGet, "/assets/"+name, nil)
			writer := assetBenchmarkWriter{header: make(http.Header)}
			b.ReportAllocs()
			for b.Loop() {
				handler.ServeHTTP(writer, req)
			}
		})
	}
}
