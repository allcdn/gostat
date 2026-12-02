package analytics

// Dimension names are stable API identifiers. Keep page/domain/source and
// visitor dimensions separate so the UI never mixes different dedupe units.
var Dimensions = map[string]string{
	"overview":      "overview",
	"trend":         "trend",
	"compare":       "compare",
	"online":        "online",
	"visits":        "visits",
	"source":        "source_type",
	"engine":        "search_engine",
	"keywords":      "search_keyword",
	"recent_search": "search_keyword",
	"referrer":      "source_domain",
	"referrer_path": "source_path",
	"source_rise":   "source_domain",
	"host":          "host",
	"pages":         "page",
	"page_rise":     "page",
	"heat":          "page",
	"region":        "region",
	"city":          "city",
	"isp":           "isp",
	"device":        "device",
	"os":            "os",
	"browser":       "browser",
	"new_visitors":  "",
	"loyalty":       "",
	"activity":      "",
}

var Navigation = []struct {
	Group string
	Label string
	Slug  string
}{
	{"", "网站概况", "overview"},
	{"流量分析", "趋势分析", "trend"},
	{"流量分析", "对比分析", "compare"},
	{"流量分析", "当前在线", "online"},
	{"流量分析", "访问明细", "visits"},
	{"来源分析", "来源分类", "source"},
	{"来源分析", "搜索引擎", "engine"},
	{"来源分析", "搜索词", "keywords"},
	{"来源分析", "最近搜索", "recent_search"},
	{"来源分析", "来路域名", "referrer"},
	{"来源分析", "来路页面", "referrer_path"},
	{"来源分析", "来源升降榜", "source_rise"},
	{"受访分析", "受访域名", "host"},
	{"受访分析", "受访页面", "pages"},
	{"受访分析", "受访升降榜", "page_rise"},
	{"受访分析", "热点图", "heat"},
	{"访客分析", "地区/运营商", "region"},
	{"访客分析", "终端详情", "device"},
	{"访客分析", "新老访客", "new_visitors"},
	{"访客分析", "忠诚度", "loyalty"},
	{"访客分析", "活跃度", "activity"},
	{"站点设置", "数据保存周期", "settings"},
}
