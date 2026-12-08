package httpapi

import (
	"bytes"
	"compress/gzip"
	"net/http"
	"strings"
)

func gzipAsset(data []byte) ([]byte, error) {
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	if _, err := w.Write(data); err != nil {
		return nil, err
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// ServeContent 在写响应头前处理条件请求并计算长度，只有传输成功才声明 gzip 编码。
type gzipAssetResponseWriter struct{ http.ResponseWriter }

func (w gzipAssetResponseWriter) WriteHeader(status int) {
	if status == http.StatusOK || status == http.StatusPartialContent {
		w.Header().Set("Content-Encoding", "gzip")
	}
	w.ResponseWriter.WriteHeader(status)
}

func assetEncoding(fields []string, preferIdentity bool) string {
	const unspecified = 1001
	gzipQ, identityQ, wildcardQ := unspecified, unspecified, unspecified
	for _, field := range fields {
		for item := range strings.SplitSeq(field, ",") {
			coding, weight, weighted := strings.Cut(item, ";")
			coding = strings.TrimSpace(coding)
			q := 1000
			if weighted {
				q = assetQuality(weight)
			}
			// 重复声明同一编码不能覆盖显式禁用。
			switch {
			case strings.EqualFold(coding, "gzip"):
				gzipQ = min(gzipQ, q)
			case strings.EqualFold(coding, "identity"):
				identityQ = min(identityQ, q)
			case coding == "*":
				wildcardQ = min(wildcardQ, q)
			}
		}
	}
	if gzipQ == unspecified {
		gzipQ = wildcardQ
	}
	if identityQ == unspecified && wildcardQ == 0 {
		identityQ = 0
	}
	// 客户端接受原始表示时，范围请求沿用原文件的字节偏移。
	if preferIdentity && identityQ != 0 {
		return "identity"
	}
	if gzipQ != unspecified && gzipQ > 0 && (identityQ == unspecified || gzipQ >= identityQ) {
		return "gzip"
	}
	if identityQ != 0 {
		return "identity"
	}
	return ""
}

// RFC 9110 的权重最多三位小数。非法权重禁用该编码，即使同一请求允许通配符。
func assetQuality(weight string) int {
	key, value, ok := strings.Cut(weight, "=")
	if !ok || !strings.EqualFold(strings.TrimSpace(key), "q") {
		return 0
	}
	whole, fraction, _ := strings.Cut(strings.TrimSpace(value), ".")
	if (whole != "0" && whole != "1") || len(fraction) > 3 {
		return 0
	}
	q := int(whole[0]-'0') * 1000
	place := 100
	for i := 0; i < len(fraction); i++ {
		digit := fraction[i]
		if digit < '0' || digit > '9' {
			return 0
		}
		q += int(digit-'0') * place
		place /= 10
	}
	if q > 1000 {
		return 0
	}
	return q
}
