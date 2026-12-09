package httpapi

import (
	"context"
	"testing"
	"time"
)

func TestAggregationStatusReportsHotConfiguration(t *testing.T) {
	server := Server{
		RedisAggregation:   true,
		RedisDetailTTL:     72 * time.Hour,
		RedisAggregateTTL:  6 * time.Hour,
		RedisDedupeTTL:     time.Hour,
		RedisFlushInterval: time.Minute,
	}
	status := server.aggregationStatus(context.Background(), false)
	if status["enabled"] != true ||
		status["detail_ttl_seconds"] != int64(72*60*60) ||
		status["aggregate_ttl_seconds"] != int64(6*60*60) ||
		status["dedupe_ttl_seconds"] != int64(60*60) ||
		status["flush_interval_seconds"] != int64(60) {
		t.Fatalf("unexpected aggregation status: %+v", status)
	}
}
