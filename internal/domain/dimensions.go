package domain

import "net/url"

// DimensionKey 保持日聚合与成员哈希使用同一组字节，也适用于已有的历史记录。
func DimensionKey(value string) string {
	parsed, err := url.Parse(value)
	if err == nil {
		parsed.RawQuery, parsed.Fragment = "", ""
		value = parsed.String()
	}
	if len(value) > 2048 {
		return value[:2048]
	}
	return value
}
