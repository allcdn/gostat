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
	for _, name := range []string{"tracker.js", "app.js", "app.css", "reports.css"} {
		for _, encoding := range []string{"identity", "gzip"} {
			b.Run(name+"/"+encoding, func(b *testing.B) {
				req := httptest.NewRequest(http.MethodGet, "/assets/"+name+"?v=bench", nil)
				if encoding == "gzip" {
					req.Header.Set("Accept-Encoding", "gzip, deflate, br")
				}
				warm := httptest.NewRecorder()
				handler.ServeHTTP(warm, req)
				if warm.Code != http.StatusOK || warm.Body.Len() == 0 {
					b.Fatalf("warming %s: status %d, body length %d", name, warm.Code, warm.Body.Len())
				}
				if got := warm.Header().Get("Content-Encoding"); (encoding == "gzip" && got != "gzip") || (encoding == "identity" && got != "") {
					b.Fatalf("warming %s: unexpected Content-Encoding %q for %s", name, got, encoding)
				}
				writer := assetBenchmarkWriter{header: make(http.Header)}
				b.ReportAllocs()
				for b.Loop() {
					clear(writer.header)
					handler.ServeHTTP(writer, req)
				}
				b.ReportMetric(float64(warm.Body.Len()), "body-B/op")
			})
		}
	}
}
