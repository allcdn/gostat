package redisrepo

import "testing"

func TestValidatePersistenceInfo(t *testing.T) {
	base := map[string]string{
		"aof_enabled":               "1",
		"aof_last_write_status":     "ok",
		"aof_last_bgrewrite_status": "ok",
		"maxmemory":                 "0",
		"maxmemory_policy":          "allkeys-lfu",
	}
	if err := validatePersistenceInfo(base); err != nil {
		t.Fatalf("unlimited redis allows any policy: %v", err)
	}
	base["maxmemory"] = "3221225472"
	base["maxmemory_policy"] = "noeviction"
	if err := validatePersistenceInfo(base); err != nil {
		t.Fatalf("bounded noeviction redis rejected: %v", err)
	}
	base["maxmemory_policy"] = "allkeys-lfu"
	if err := validatePersistenceInfo(base); err == nil {
		t.Fatal("bounded allkeys-lfu redis must be rejected")
	}
	base["maxmemory_policy"] = "noeviction"
	base["aof_last_write_status"] = "err"
	base["aof_last_bgrewrite_status"] = "ok"
	if err := validatePersistenceInfo(base); err == nil {
		t.Fatal("redis with failed AOF writes must be rejected even if a rewrite succeeded")
	}
	base["maxmemory"] = "0"
	base["aof_enabled"] = "0"
	if err := validatePersistenceInfo(base); err == nil {
		t.Fatal("redis without AOF must be rejected")
	}
}
