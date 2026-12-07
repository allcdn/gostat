package domain

import (
	"errors"
	"strings"
)

const (
	DefaultAdminLoginSuffix    = ""
	MinAdminLoginSuffixLength  = 4
	MaxAdminLoginSuffixLength  = 48
	AdminLoginSuffixSettingKey = "admin_login_suffix"
)

var reservedAdminLoginSuffixes = map[string]struct{}{
	"activity": {}, "analysis": {}, "api": {}, "assets": {}, "browser": {}, "city": {},
	"compare": {}, "device": {}, "domains": {}, "engine": {}, "environment": {}, "events": {},
	"external": {}, "heat": {}, "host": {}, "internal": {}, "isp": {}, "journey": {},
	"keyword": {}, "keywords": {}, "landing": {}, "login": {}, "loyalty": {}, "metrics": {},
	"new-visitors": {}, "new_visitors": {}, "online": {}, "os": {}, "overview": {}, "page": {},
	"page_rise": {}, "pages": {}, "path": {}, "paths": {}, "recent_search": {}, "referrer": {},
	"referrer_path": {}, "region": {}, "regions": {}, "realtime": {}, "search": {}, "settings": {},
	"source": {}, "source-overview": {}, "source_rise": {}, "tracker-test": {}, "trend": {},
	"user": {}, "visitor": {}, "visits": {},
}

// NormalizeAdminLoginSuffix 校验并规范化后台登录页后缀。
func NormalizeAdminLoginSuffix(value string) (string, error) {
	suffix := strings.TrimSpace(value)
	if suffix == "" {
		return DefaultAdminLoginSuffix, nil
	}
	if len(suffix) < MinAdminLoginSuffixLength || len(suffix) > MaxAdminLoginSuffixLength {
		return "", errors.New("登录后缀需为 4 至 48 个字符")
	}
	for _, character := range suffix {
		if character >= 'a' && character <= 'z' ||
			character >= 'A' && character <= 'Z' ||
			character >= '0' && character <= '9' ||
			character == '-' || character == '_' {
			continue
		}
		return "", errors.New("登录后缀只能包含字母、数字、连字符和下划线")
	}
	if _, reserved := reservedAdminLoginSuffixes[strings.ToLower(suffix)]; reserved {
		return "", errors.New("登录后缀与系统路径冲突，请换一个")
	}
	return suffix, nil
}

// AdminLoginPath 返回后缀对应的登录页路径。
func AdminLoginPath(suffix string) string {
	if suffix == "" {
		return "/login"
	}
	return "/" + suffix
}
