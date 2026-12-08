package httpapi

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"

	webassets "gostat/web"
)

func assetRequest(h http.Handler, method, path string, headers http.Header) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	req.Header = headers
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

func TestStaticAssetEncodingNegotiation(t *testing.T) {
	h := (&Server{}).static()
	for _, tc := range []struct {
		name   string
		fields []string
		want   string // response Content-Encoding, or "406"
	}{
		{"absent", nil, ""},
		{"empty", []string{""}, ""},
		{"unsupported", []string{"br, xgzip"}, ""},
		{"browser", []string{"gzip, deflate, br"}, "gzip"},
		{"explicit veto", []string{"gzip;q=0, br"}, ""},
		{"wildcard", []string{"br, *;q=0.5"}, "gzip"},
		{"wildcard before veto", []string{"*;q=1, gzip;q=0"}, ""},
		{"veto before wildcard", []string{"gzip;q=0, *;q=1"}, ""},
		{"gzip overrides wildcard veto", []string{"*;q=0, gzip;q=0.001"}, "gzip"},
		{"identity overrides wildcard veto", []string{"identity;q=0.1, *;q=0"}, ""},
		{"identity preferred", []string{"gzip;q=0.8, identity;q=0.9"}, ""},
		{"gzip preferred", []string{" IDENTITY ; q=0.098", " GZiP ; Q=0.099 "}, "gzip"},
		{"tie", []string{"identity;q=1., gzip;q=1.000"}, "gzip"},
		{"wildcard below identity", []string{"*;q=0.1, identity;q=0.2"}, ""},
		{"wildcard above identity", []string{"identity;q=0.1, *;q=0.2"}, "gzip"},
		{"repeated veto", []string{"gzip", "gzip;q=0"}, ""},
		{"malformed weight", []string{"gzip;q=invalid, *;q=1"}, ""},
		{"out of range", []string{"gzip;q=1.01"}, ""},
		{"too precise", []string{"gzip;q=0.1234"}, ""},
		{"all excluded", []string{"gzip;q=0, identity;q=0"}, "406"},
		{"wildcard veto", []string{"br, *;q=0"}, "406"},
		{"identity veto only", []string{"br, identity;q=0"}, "406"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/assets/app.css", nil)
			for _, value := range tc.fields {
				req.Header.Add("Accept-Encoding", value)
			}
			w := httptest.NewRecorder()
			w.Header().Set("Vary", "Origin")
			h.ServeHTTP(w, req)
			if vary := w.Header().Values("Vary"); !slices.Contains(vary, "Origin") || !slices.Contains(vary, "Accept-Encoding") {
				t.Fatalf("Vary = %v", vary)
			}
			status, encoding := http.StatusOK, tc.want
			if tc.want == "406" {
				status, encoding = http.StatusNotAcceptable, ""
				if !strings.HasPrefix(w.Header().Get("Content-Type"), "text/plain") || w.Header().Get("ETag") != "" {
					t.Fatalf("406 headers = %v", w.Header())
				}
			}
			if w.Code != status || w.Header().Get("Content-Encoding") != encoding {
				t.Fatalf("got %d %q, want %d %q", w.Code, w.Header().Get("Content-Encoding"), status, encoding)
			}
		})
	}
}

func TestStaticConsoleAssetsOnWire(t *testing.T) {
	srv := httptest.NewServer((&Server{}).Handler())
	t.Cleanup(srv.Close)
	for _, name := range []string{"app.js", "app.css", "reports.css"} {
		t.Run(name, func(t *testing.T) {
			get := func(method, encoding, ifNoneMatch string) (*http.Response, []byte) {
				t.Helper()
				req, err := http.NewRequest(method, srv.URL+"/assets/"+name+"?v=test", nil)
				if err != nil {
					t.Fatal(err)
				}
				// 显式声明编码，避免 Go 客户端自动解压响应体。
				req.Header.Set("Accept-Encoding", encoding)
				if ifNoneMatch != "" {
					req.Header.Set("If-None-Match", ifNoneMatch)
				}
				resp, err := srv.Client().Do(req)
				if err != nil {
					t.Fatal(err)
				}
				defer resp.Body.Close()
				body, err := io.ReadAll(resp.Body)
				if err != nil {
					t.Fatal(err)
				}
				return resp, body
			}
			original, err := webassets.Files.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			identity, raw := get(http.MethodGet, "identity", "")
			gzipResp, encoded := get(http.MethodGet, "gzip", "")
			if !bytes.Equal(raw, original) || identity.Header.Get("Content-Encoding") != "" || gzipResp.Header.Get("Content-Encoding") != "gzip" {
				t.Fatal("incorrect identity body or representation encoding")
			}
			zr, err := gzip.NewReader(bytes.NewReader(encoded))
			if err != nil {
				t.Fatal(err)
			}
			decoded, err := io.ReadAll(zr)
			zr.Close()
			if err != nil || !bytes.Equal(decoded, original) {
				t.Fatalf("gzip round trip differs from embedded file: %v", err)
			}
			t.Logf("body bytes: identity=%d gzip=%d", len(raw), len(encoded))
			for _, variant := range []struct {
				encoding string
				resp     *http.Response
				body     []byte
				otherTag string
			}{
				{"identity", identity, raw, gzipResp.Header.Get("ETag")},
				{"gzip", gzipResp, encoded, identity.Header.Get("ETag")},
			} {
				h := variant.resp.Header
				tag := h.Get("ETag")
				if variant.resp.StatusCode != http.StatusOK || variant.resp.ContentLength != int64(len(variant.body)) ||
					tag != fmt.Sprintf(`"%x"`, sha256.Sum256(variant.body)) || tag == variant.otherTag ||
					h.Get("Vary") != "Accept-Encoding" || h.Get("Cache-Control") != "public, max-age=31536000, immutable" ||
					h.Get("Content-Type") != identity.Header.Get("Content-Type") {
					t.Fatalf("%s GET = %d, %v", variant.encoding, variant.resp.StatusCode, h)
				}
				head, body := get(http.MethodHead, variant.encoding, "")
				if head.StatusCode != http.StatusOK || len(body) != 0 {
					t.Fatalf("%s HEAD = %d, %d bytes", variant.encoding, head.StatusCode, len(body))
				}
				for _, key := range []string{"ETag", "Content-Length", "Content-Type", "Content-Encoding", "Vary", "Cache-Control", "Accept-Ranges"} {
					if head.Header.Get(key) != h.Get(key) {
						t.Fatalf("%s HEAD %s = %q, GET = %q", variant.encoding, key, head.Header.Get(key), h.Get(key))
					}
				}
				for _, method := range []string{http.MethodGet, http.MethodHead} {
					cached, body := get(method, variant.encoding, "W/"+tag)
					if cached.StatusCode != http.StatusNotModified || len(body) != 0 || cached.Header.Get("ETag") != tag ||
						cached.Header.Get("Vary") != h.Get("Vary") || cached.Header.Get("Cache-Control") != h.Get("Cache-Control") {
						t.Fatalf("%s conditional %s = %d, %v", variant.encoding, method, cached.StatusCode, cached.Header)
					}
				}
				fresh, body := get(http.MethodGet, variant.encoding, variant.otherTag)
				if fresh.StatusCode != http.StatusOK || fresh.ContentLength != int64(len(variant.body)) ||
					fresh.Header.Get("Content-Encoding") != h.Get("Content-Encoding") || !bytes.Equal(body, variant.body) {
					t.Fatalf("%s conditional GET used the other representation", variant.encoding)
				}
			}
		})
	}
}

func TestStaticAssetRangesAndPreconditions(t *testing.T) {
	h := (&Server{}).static()
	const path = "/assets/reports.css"
	for _, tc := range []struct {
		accept   string
		encoding string
	}{
		{"gzip", ""},
		{"gzip, identity;q=0", "gzip"},
	} {
		t.Run(tc.accept, func(t *testing.T) {
			wireEncoding := tc.encoding
			if wireEncoding == "" {
				wireEncoding = "identity"
			}
			full := assetRequest(h, http.MethodGet, path, http.Header{"Accept-Encoding": {wireEncoding}})
			data, tag := full.Body.Bytes(), full.Header().Get("ETag")
			headers := http.Header{"Accept-Encoding": {tc.accept}, "Range": {"bytes=4-11"}, "If-Range": {tag}}
			for _, method := range []string{http.MethodGet, http.MethodHead} {
				part := assetRequest(h, method, path, headers)
				if part.Code != http.StatusPartialContent || part.Header().Get("Content-Range") != fmt.Sprintf("bytes 4-11/%d", len(data)) ||
					part.Header().Get("Content-Length") != "8" || part.Header().Get("ETag") != tag ||
					part.Header().Get("Content-Encoding") != tc.encoding || part.Header().Get("Vary") != "Accept-Encoding" {
					t.Fatalf("ranged %s = %d, %v", method, part.Code, part.Header())
				}
				if method == http.MethodGet && !bytes.Equal(part.Body.Bytes(), data[4:12]) || method == http.MethodHead && part.Body.Len() != 0 {
					t.Fatalf("ranged %s returned incorrect bytes", method)
				}
			}
			headers.Del("If-Range")
			plainRange := assetRequest(h, http.MethodGet, path, headers)
			if plainRange.Code != http.StatusPartialContent || !bytes.Equal(plainRange.Body.Bytes(), data[4:12]) {
				t.Fatal("unconditional range used incorrect offsets")
			}
			preferred := assetRequest(h, http.MethodGet, path, http.Header{"Accept-Encoding": {tc.accept}})
			headers.Set("If-Range", preferred.Header().Get("ETag"))
			resumed := assetRequest(h, http.MethodGet, path, headers)
			if resumed.Code != http.StatusPartialContent || resumed.Header().Get("Content-Encoding") != preferred.Header().Get("Content-Encoding") ||
				!bytes.Equal(resumed.Body.Bytes(), preferred.Body.Bytes()[4:12]) {
				t.Fatal("If-Range did not resume the negotiated representation")
			}
			headers.Set("If-Range", `"stale"`)
			fresh := assetRequest(h, http.MethodGet, path, headers)
			if fresh.Code != http.StatusOK || fresh.Header().Get("Content-Encoding") != preferred.Header().Get("Content-Encoding") ||
				!bytes.Equal(fresh.Body.Bytes(), preferred.Body.Bytes()) {
				t.Fatal("stale If-Range did not return the full selected representation")
			}
			headers.Del("If-Range")
			headers.Set("Range", "bytes="+strconv.Itoa(len(data))+"-")
			invalid := assetRequest(h, http.MethodGet, path, headers)
			if invalid.Code != http.StatusRequestedRangeNotSatisfiable || invalid.Header().Get("Content-Range") != fmt.Sprintf("bytes */%d", len(data)) ||
				invalid.Header().Get("Content-Encoding") != "" || !strings.HasPrefix(invalid.Header().Get("Content-Type"), "text/plain") {
				t.Fatalf("invalid range = %d, %v", invalid.Code, invalid.Header())
			}
			headers.Set("If-Match", "W/"+tag)
			failed := assetRequest(h, http.MethodGet, path, headers)
			if failed.Code != http.StatusPreconditionFailed || failed.Header().Get("Content-Encoding") != "" ||
				failed.Header().Get("Content-Length") != "" || failed.Body.Len() != 0 {
				t.Fatalf("weak If-Match = %d, %v", failed.Code, failed.Header())
			}
			headers.Set("If-Match", tag)
			headers.Set("Range", "bytes=0-2,8-11")
			multi := assetRequest(h, http.MethodGet, path, headers)
			if tc.encoding == "gzip" {
				if multi.Code != http.StatusOK || multi.Header().Get("Content-Encoding") != "gzip" || !bytes.Equal(multi.Body.Bytes(), data) {
					t.Fatal("gzip-only multi-range did not return the full gzip representation")
				}
				return
			}
			kind, params, err := mime.ParseMediaType(multi.Header().Get("Content-Type"))
			if err != nil || kind != "multipart/byteranges" || multi.Code != http.StatusPartialContent || multi.Header().Get("Content-Encoding") != "" {
				t.Fatalf("multipart response = %d, %v", multi.Code, multi.Header())
			}
			parts := multipart.NewReader(multi.Body, params["boundary"])
			for _, span := range [][2]int{{0, 2}, {8, 11}} {
				part, err := parts.NextPart()
				if err != nil {
					t.Fatal(err)
				}
				body, err := io.ReadAll(part)
				if err != nil || !bytes.Equal(body, data[span[0]:span[1]+1]) ||
					part.Header.Get("Content-Range") != fmt.Sprintf("bytes %d-%d/%d", span[0], span[1], len(data)) {
					t.Fatalf("incorrect multipart range %v", span)
				}
			}
		})
	}
}

func TestStaticAssetCompressionScope(t *testing.T) {
	h := (&Server{}).Handler()
	for _, tc := range []struct {
		method, path, mime string
		status             int
	}{
		{http.MethodGet, "/assets/missing.js", "text/plain", http.StatusNotFound},
		{http.MethodPost, "/assets/app.js", "text/plain", http.StatusMethodNotAllowed},
		{http.MethodGet, "/assets/index.html", "text/html", http.StatusOK},
		{http.MethodGet, "/login", "text/html", http.StatusOK},
		{http.MethodGet, "/api/health", "application/json", http.StatusOK},
		{http.MethodGet, "/api/admin/bootstrap", "application/json", http.StatusUnauthorized},
	} {
		t.Run(tc.path, func(t *testing.T) {
			resp := assetRequest(h, tc.method, tc.path, http.Header{"Accept-Encoding": {"gzip"}})
			if resp.Code != tc.status || !strings.HasPrefix(resp.Header().Get("Content-Type"), tc.mime) ||
				resp.Header().Get("Content-Encoding") != "" || slices.Contains(resp.Header().Values("Vary"), "Accept-Encoding") {
				t.Fatalf("%s %s = %d, %v", tc.method, tc.path, resp.Code, resp.Header())
			}
			if tc.status == http.StatusMethodNotAllowed && resp.Header().Get("Allow") != "GET, HEAD" {
				t.Fatalf("Allow = %q", resp.Header().Get("Allow"))
			}
		})
	}
}

func TestStaticAssetConcurrentFirstGzip(t *testing.T) {
	h := (&Server{}).static()
	start := make(chan struct{})
	responses := make(chan *httptest.ResponseRecorder, 12)
	for i := range cap(responses) {
		go func() {
			<-start
			responses <- assetRequest(h, http.MethodGet, "/assets/app.js?v="+strconv.Itoa(i), http.Header{"Accept-Encoding": {"gzip"}})
		}()
	}
	close(start)
	var first *httptest.ResponseRecorder
	for range cap(responses) {
		resp := <-responses
		if resp.Code != http.StatusOK || resp.Header().Get("Content-Encoding") != "gzip" || resp.Body.Len() == 0 {
			t.Fatalf("concurrent gzip = %d, %v", resp.Code, resp.Header())
		}
		if first != nil && (first.Header().Get("ETag") != resp.Header().Get("ETag") || !bytes.Equal(first.Body.Bytes(), resp.Body.Bytes())) {
			t.Fatal("concurrent requests got different gzip representations")
		}
		first = resp
	}
}
