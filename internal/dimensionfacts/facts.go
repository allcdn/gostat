// Package dimensionfacts 统一采集写入与 Redis 热聚合使用的维度键。
package dimensionfacts

import (
	"net/url"
	"sort"
	"strings"

	"gostat/internal/domain"
)

type Event struct {
	URL             string
	Path            string
	Host            string
	Title           string
	SourceType      string
	SourcePath      string
	SourceDomain    string
	SearchEngine    string
	SearchKeyword   string
	Device          string
	OS              string
	Browser         string
	Screen          string
	Language        string
	Country         string
	Region          string
	City            string
	ISP             string
	FirstVisitToday bool
}

type Fact struct {
	Name         string
	Key          string
	Label        string
	OnlyNewVisit bool
}

// Build 返回稳定排序后的维度事实，空值不进入聚合。
func Build(e Event) []Fact {
	dimensions := map[string]string{
		"page":           e.Path,
		"host":           e.Host,
		"source_type":    e.SourceType,
		"source_path":    e.SourcePath,
		"search_engine":  e.SearchEngine,
		"device":         e.Device,
		"os":             e.OS,
		"browser":        e.Browser,
		"resolution":     e.Screen,
		"language":       e.Language,
		"region":         RegionLabel(e.Country, e.Region),
		"city":           e.City,
		"isp":            e.ISP,
		"search_keyword": e.SearchKeyword,
	}
	if e.SourceDomain != "" {
		dimensions["source_domain"] = e.SourceDomain
	}
	dimensions["visitor_type"] = "old"
	if e.FirstVisitToday {
		dimensions["visitor_type"] = "new"
	}
	facts := make([]Fact, 0, len(dimensions))
	for name, key := range dimensions {
		if strings.TrimSpace(key) == "" {
			continue
		}
		label := key
		if name == "region" {
			label = RegionLabel(e.Country, e.Region)
		}
		if name == "page" && strings.TrimSpace(e.Title) != "" {
			label = strings.TrimSpace(e.Title)
		}
		switch name {
		case "host":
			key = AbsoluteHostKey(key, e.URL)
			label = key
		case "page":
			key = StripQuery(key)
			if !strings.Contains(key, "://") {
				key = AbsoluteKey(key, e.URL)
			}
			label = strings.TrimSpace(e.Title)
			if label == "" {
				label = key
			}
		case "source_domain":
			key = AbsoluteHostKey(key, e.URL)
			label = key
		case "source_path":
			key = StripQuery(key)
		}
		facts = append(facts, Fact{Name: name, Key: domain.DimensionKey(key), Label: label})
	}
	sort.Slice(facts, func(i, j int) bool { return facts[i].Name < facts[j].Name })
	return facts
}

func AbsoluteKey(key, rawURL string) string {
	key = strings.TrimSpace(key)
	if key == "" {
		return ""
	}
	parsed, err := url.Parse(key)
	if err == nil && parsed.IsAbs() && parsed.Host != "" {
		return parsed.Scheme + "://" + parsed.Host
	}
	parsed, err = url.Parse(rawURL)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		if parsed != nil && parsed.Scheme != "" && strings.HasPrefix(key, "/") {
			return parsed.Scheme + "://" + key
		}
		return key
	}
	return parsed.Scheme + "://" + strings.Trim(key, "/")
}

// AbsoluteHostKey 将域名维度转换为协议头加主机名，拒绝把页面路径混入域名键。
func AbsoluteHostKey(key, rawURL string) string {
	host := domain.CanonicalHost(key)
	if host == "" {
		host = domain.CanonicalHost(rawURL)
	}
	if host == "" {
		return ""
	}
	scheme := "https"
	if parsed, err := url.Parse(strings.TrimSpace(rawURL)); err == nil {
		if parsed.Scheme == "http" || parsed.Scheme == "https" {
			scheme = parsed.Scheme
		}
	}
	return scheme + "://" + host
}

func StripQuery(value string) string {
	parsed, err := url.Parse(value)
	if err != nil {
		return value
	}
	parsed.RawQuery = ""
	parsed.Fragment = ""
	return parsed.String()
}

func RegionLabel(country, region string) string {
	if country == "" && region == "" {
		return "未知"
	}
	if region == "" {
		return country
	}
	if country == "" {
		return region
	}
	return country + " / " + region
}
