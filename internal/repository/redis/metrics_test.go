package redisrepo

import "testing"

func TestParseRedisInfo(t *testing.T) {
	values := parseRedisInfo("# Memory\r\nused_memory:3221225472\r\nmaxmemory_policy:allkeys-lfu\r\n")
	if values["used_memory"] != "3221225472" || values["maxmemory_policy"] != "allkeys-lfu" {
		t.Fatalf("parsed Redis info = %#v", values)
	}
}
