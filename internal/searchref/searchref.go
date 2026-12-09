// Package searchref 维护追踪脚本、采集端和报表共用的搜索来源规则。
package searchref

import (
	_ "embed"
	"encoding/json"
	"net/url"
	"regexp"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding/simplifiedchinese"
)

//go:generate node ../../scripts/sync-search-rules.cjs
//go:embed rules.json
var rulesJSON []byte

type Rule struct {
	Name    string
	Hosts   []string
	Paths   []string
	Keys    []string
	Aliases []string
}

var byHost = func() map[string]*Rule {
	var rules []Rule
	if err := json.Unmarshal(rulesJSON, &rules); err != nil {
		panic(err)
	}
	hosts := make(map[string]*Rule)
	for i := range rules {
		for _, host := range rules[i].Hosts {
			if hosts[host] != nil {
				panic("重复的搜索来源域名：" + host)
			}
			hosts[host] = &rules[i]
		}
	}
	return hosts
}()

var byAlias = func() map[string]*Rule {
	var rules []Rule
	if err := json.Unmarshal(rulesJSON, &rules); err != nil {
		panic(err)
	}
	aliases := make(map[string]*Rule)
	for i := range rules {
		aliases[strings.ToLower(strings.TrimSpace(rules[i].Name))] = &rules[i]
		for _, alias := range rules[i].Aliases {
			aliases[strings.ToLower(strings.TrimSpace(alias))] = &rules[i]
		}
	}
	return aliases
}()

func Lookup(host string) *Rule {
	return byHost[strings.TrimSuffix(strings.ToLower(host), ".")]
}

// LookupAlias 识别落地页 utm_source 中常见的搜索引擎名称或短域名。
func LookupAlias(value string) *Rule {
	value = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(value)), ".")
	return byAlias[value]
}

func (r *Rule) Keyword(u *url.URL) string {
	path := strings.TrimRight(strings.ToLower(u.EscapedPath()), "/")
	if path == "" {
		path = "/"
	}
	if r.Name == "百度" {
		if term := baiduPathTerm(u.EscapedPath()); term != "" {
			return term
		}
	}
	if u.RawQuery == "" {
		return ""
	}
	for _, route := range r.Paths {
		if path == route || (strings.HasPrefix(route, "*") && strings.HasSuffix(path, route[1:])) {
			values := u.Query()
			for _, key := range r.Keys {
				for _, raw := range values[key] {
					if strings.TrimSpace(raw) != "" {
						if !utf8.ValidString(raw) {
							raw = decodeLegacy(raw, values["ie"])
						}
						return cleanTerm(raw)
					}
				}
			}
			break
		}
	}
	return ""
}

func baiduPathTerm(path string) string {
	const marker = "/w=0_10_"
	index := strings.LastIndex(strings.ToLower(path), marker)
	if index < 0 {
		return ""
	}
	raw := path[index+len(marker):]
	if cut := strings.IndexAny(raw, "/?#"); cut >= 0 {
		raw = raw[:cut]
	}
	decoded, err := url.PathUnescape(raw)
	if err != nil {
		return ""
	}
	return cleanTerm(decoded)
}

// 只在原词不是有效 UTF-8 且来源明确声明了一种编码时使用旧字符集。
func decodeLegacy(raw string, declarations []string) string {
	if len(declarations) != 1 {
		return ""
	}
	enc := simplifiedchinese.GBK
	switch strings.ToLower(strings.TrimSpace(declarations[0])) {
	case "gb2312", "gbk":
	case "gb18030":
		enc = simplifiedchinese.GB18030
	default:
		return ""
	}
	decoded, err := enc.NewDecoder().String(raw)
	if err != nil {
		return ""
	}
	return decoded
}

var (
	escapedUTF8 = regexp.MustCompile(`(?i)%[c-f][0-9a-f]`)
	unsafeTerm  = regexp.MustCompile(`(?i)[\x00-\x1f\x7f-\x{9f}@\x{fffd}]|[0-9]{7,}|\b[0-9]{3}(?:[- .]|\) ?)[0-9]{3,4}[- .][0-9]{4}\b|%[0-9a-f]{2}|https?://|(?:^|[^a-z0-9_])(?:password|passwd|token|access_token|refresh_token|api[_-]?key|secret|session|email|phone)=`)
)

func cleanTerm(raw string) string {
	// 个别移动入口又编码了一次中文。最多多解一层，不递归解码、不把字面加号改为空格。
	if escapedUTF8.MatchString(raw) {
		var err error
		raw, err = url.PathUnescape(raw)
		if err != nil {
			return ""
		}
	}
	if !utf8.ValidString(raw) || unsafeTerm.MatchString(raw) {
		return ""
	}
	term := strings.TrimSpace(raw)
	if utf8.RuneCountInString(term) > 255 {
		return ""
	}
	return term
}

// CleanTerm 供采集端复用地过滤落地页中的搜索词。
func CleanTerm(raw string) string {
	return cleanTerm(raw)
}
