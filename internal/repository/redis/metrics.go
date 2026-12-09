package redisrepo

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

type StreamStatus struct {
	Length    int64
	Pending   int64
	Dead      int64
	OldestAge time.Duration
}

// RuntimeStats 描述 Redis 内存策略和淘汰情况，用于 allkeys-lfu 等缓存模式的运行提示。
type RuntimeStats struct {
	MaxMemoryPolicy string
	MaxMemory       int64
	UsedMemory      int64
	EvictedKeys     uint64
}

func (q *Queue) Status(ctx context.Context) (StreamStatus, error) {
	pipe := q.client.Pipeline()
	length := pipe.XLen(ctx, q.stream)
	pending := pipe.XPending(ctx, q.stream, GroupName)
	dead := pipe.XLen(ctx, q.dead)
	oldest := q.PipeOldestAgeMillis(ctx, pipe)
	if _, err := pipe.Exec(ctx); err != nil {
		return StreamStatus{}, err
	}
	if pending.Val() == nil {
		return StreamStatus{}, redis.Nil
	}
	ageMillis, err := oldest.Int64()
	if err != nil {
		return StreamStatus{}, err
	}
	return StreamStatus{
		Length: length.Val(), Pending: pending.Val().Count, Dead: dead.Val(),
		OldestAge: time.Duration(ageMillis) * time.Millisecond,
	}, nil
}

// PipeOldestAgeMillis 使用 Redis 时钟计算时间区间的起止。
// 即使最早的队列记录包含 IP 地址，离开 Redis 的也只有数值。
func (q *Queue) PipeOldestAgeMillis(ctx context.Context, pipe redis.Pipeliner) *redis.Cmd {
	return pipe.EvalRO(ctx, `
local head = redis.call('XRANGE', KEYS[1], '-', '+', 'COUNT', 1)
if #head == 0 then return 0 end
local received = tonumber(string.match(head[1][1], '^(%d+)%-'))
local now = redis.call('TIME')
return math.max(0, now[1] * 1000 + math.floor(now[2] / 1000) - received)`, []string{q.stream})
}

func (q *Queue) RuntimeStats(ctx context.Context) (RuntimeStats, error) {
	memoryInfo, err := q.client.Info(ctx, "memory").Result()
	if err != nil {
		return RuntimeStats{}, err
	}
	statsInfo, err := q.client.Info(ctx, "stats").Result()
	if err != nil {
		return RuntimeStats{}, err
	}
	memory := parseRedisInfo(memoryInfo)
	stats := parseRedisInfo(statsInfo)
	maxMemory, _ := strconv.ParseInt(memory["maxmemory"], 10, 64)
	usedMemory, _ := strconv.ParseInt(memory["used_memory"], 10, 64)
	evictedKeys, _ := strconv.ParseUint(stats["evicted_keys"], 10, 64)
	return RuntimeStats{
		MaxMemoryPolicy: strings.TrimSpace(memory["maxmemory_policy"]),
		MaxMemory:       maxMemory,
		UsedMemory:      usedMemory,
		EvictedKeys:     evictedKeys,
	}, nil
}

func parseRedisInfo(raw string) map[string]string {
	values := make(map[string]string)
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, ":")
		if ok {
			values[key] = strings.TrimSpace(value)
		}
	}
	return values
}
