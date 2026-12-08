package httpapi

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http/httptest"
	"strconv"
	"testing"
)

func TestReportWireEncoding(t *testing.T) {
	data := bytes.Repeat([]byte("1234"), 512)
	for _, tc := range []struct {
		accept string
		size   int
		status int
		gzip   bool
	}{
		{"gzip", len(data), 200, true},
		{"gzip", 10, 200, false},
		{"gzip, identity;q=0", 10, 200, true},
		{"gzip;q=0", len(data), 200, false},
		{"*;q=0", len(data), 406, false},
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.Header.Set("Accept-Encoding", tc.accept)
		w := httptest.NewRecorder()
		w.Header().Set("Cache-Control", "no-store")
		writeReportJSON(w, r, data[:tc.size])
		if w.Code != tc.status || (w.Header().Get("Content-Encoding") == "gzip") != tc.gzip ||
			w.Header().Get("Vary") != "Accept-Encoding" || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s: %d %v", tc.accept, w.Code, w.Header())
		}
		if tc.status == 406 {
			continue
		}
		var body io.Reader = w.Body
		if tc.gzip {
			z, err := gzip.NewReader(body)
			if err != nil {
				t.Fatal(err)
			}
			defer z.Close()
			body = z
		} else if w.Header().Get("Content-Length") != strconv.Itoa(tc.size+1) {
			t.Fatal("报表长度与正文不符")
		}
		got, err := io.ReadAll(body)
		if err != nil || !bytes.Equal(got, append(bytes.Clone(data[:tc.size]), '\n')) {
			t.Fatalf("报表传输内容变化：%v", err)
		}
	}
}
