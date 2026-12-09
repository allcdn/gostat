package analytics

import (
	"context"
	"strings"
	"testing"

	"gostat/internal/hotstats"
)

type evictedHotReader struct {
	hotReader
	count uint64
}

func (r evictedHotReader) EvictedKeys(context.Context) (uint64, error) {
	return r.count, nil
}

func TestMarkHotEvictionMarksPartialAndWarns(t *testing.T) {
	store := &Store{hot: evictedHotReader{count: 7}}
	report := &Report{Coverage: Coverage{State: "complete", Accuracy: "estimated"}}
	store.markHotEviction(context.Background(), report)
	if report.Coverage.State != "partial" || report.Coverage.Reason != "redis_eviction" {
		t.Fatalf("coverage = %+v, want partial redis_eviction", report.Coverage)
	}
	if len(report.Warnings) != 1 || !strings.Contains(report.Warnings[0], "7 个 Key") {
		t.Fatalf("warnings = %#v", report.Warnings)
	}
}

func TestHotSessionFiltersUseDisplayNamesAndFirstSessionFields(t *testing.T) {
	rows := []struct {
		SourceType    string
		VisitorType   string
		SearchKeyword string
	}{
		{SourceType: "direct", VisitorType: "new", SearchKeyword: ""},
		{SourceType: "search", VisitorType: "old", SearchKeyword: "统计"},
	}
	filtered := filterHotSessions([]hotstats.SessionRow{
		{SourceType: rows[0].SourceType, VisitorType: rows[0].VisitorType, SearchKeyword: rows[0].SearchKeyword},
		{SourceType: rows[1].SourceType, VisitorType: rows[1].VisitorType, SearchKeyword: rows[1].SearchKeyword},
	}, Filter{Source: "搜索引擎", VisitorType: "old", Keyword: "统"})
	if len(filtered) != 1 || filtered[0].SourceType != "search" {
		t.Fatalf("filtered rows = %+v", filtered)
	}
	if hotSourceFilter("直接访问") != "direct" || hotSourceFilter("搜索引擎") != "search" {
		t.Fatal("display source labels were not normalized")
	}
}
