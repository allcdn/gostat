package redisrepo

import (
	"context"

	"github.com/redis/go-redis/v9"
)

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
