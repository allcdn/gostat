package domain

import (
	"net"
	"net/url"
	"strings"
)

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

// CanonicalHost 将完整 URL、协议相对地址或误带路径的主机字段统一为主机名。
// 域名维度只保存站点主机，页面路径和查询参数由独立维度保存。
func CanonicalHost(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	if strings.HasPrefix(value, "//") {
		value = "https:" + value
	}
	if strings.Contains(value, "://") {
		if parsed, err := url.Parse(value); err == nil && parsed.Hostname() != "" {
			return strings.TrimSuffix(strings.ToLower(parsed.Hostname()), ".")
		}
	}
	value = strings.TrimPrefix(value, "//")
	if index := strings.IndexAny(value, "/?#"); index >= 0 {
		value = value[:index]
	}
	if at := strings.LastIndex(value, "@"); at >= 0 {
		value = value[at+1:]
	}
	if host, _, err := net.SplitHostPort(value); err == nil {
		value = host
	} else if strings.HasPrefix(value, "[") && strings.HasSuffix(value, "]") {
		value = strings.Trim(value, "[]")
	}
	return strings.TrimSuffix(strings.ToLower(value), ".")
}
