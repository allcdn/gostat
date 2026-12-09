package searchref

import "testing"

func TestLookupAliasAndNewSearchRules(t *testing.T) {
	for _, test := range []struct {
		value, engine string
	}{
		{"baidu", "百度"},
		{"头条", "今日头条"},
		{"xiaohongshu", "小红书"},
		{"yahoo", "Yahoo"},
	} {
		rule := LookupAlias(test.value)
		if rule == nil || rule.Name != test.engine {
			t.Fatalf("LookupAlias(%q) = %+v, want %s", test.value, rule, test.engine)
		}
	}
	if rule := Lookup("so.toutiao.com"); rule == nil || rule.Name != "今日头条" {
		t.Fatalf("toutiao rule = %+v", rule)
	}
}
