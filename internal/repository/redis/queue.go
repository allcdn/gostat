package redisrepo

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/redis/go-redis/v9"
)

const (
	StreamName       = "gostat:events"
	GroupName        = "gostat-workers"
	DeadLetterStream = "{" + StreamName + "}:dead"
	MaxDeliveries    = 5
)

var ErrQueueFull = errors.New("ingestion queue full")

type Queue struct {
	client               *redis.Client
	stream, dead         string
	limit, deadLimit     int
	lease, backoff, poll time.Duration
	cleanupMu            sync.Mutex
	cleanupCursor        string
	cleanupActive        atomic.Bool
}

func Open(ctx context.Context, addr, password string, db int) (*Queue, error) {
	client := redis.NewClient(&redis.Options{
		Addr: addr, Password: password, DB: db, ClientName: "gostat",
		DialTimeout: 3 * time.Second, ReadTimeout: 3 * time.Second, WriteTimeout: 3 * time.Second,
		PoolSize: 40, MaxRetries: -1, ContextTimeoutEnabled: true,
	})
	if err := client.Ping(ctx).Err(); err != nil {
		_ = client.Close()
		return nil, fmt.Errorf("ping redis: %w", err)
	}
	return &Queue{
		client: client, stream: StreamName, dead: DeadLetterStream,
		limit: 2_000_000, deadLimit: 100_000,
		lease: 2 * time.Minute, backoff: 5 * time.Second, poll: time.Second,
	}, nil
}

func (q *Queue) Close() error          { return q.client.Close() }
func (q *Queue) Client() *redis.Client { return q.client }

func (q *Queue) EnsureGroup(ctx context.Context) error {
	// 保留原始源 Stream 及其消费组/待处理条目。旧版独立部署可将死信队列完整迁移到
	// 源 Stream 所在的哈希槽。
	oldDead := q.stream + ":dead"
	if n, err := q.client.Exists(ctx, oldDead).Result(); err != nil {
		return err
	} else if n != 0 {
		moved, err := migrateDead.Run(ctx, q.client, []string{oldDead, q.dead}).Int()
		if err != nil {
			return err
		}
		if moved == 0 {
			slog.WarnContext(ctx, "legacy dead letters remain in the original stream alongside the active dead-letter stream")
		}
	}
	err := q.client.XGroupCreateMkStream(ctx, q.stream, GroupName, "0").Err()
	if !redis.HasErrorPrefix(err, "BUSYGROUP") {
		return err
	}
	q.cleanupMu.Lock()
	q.cleanupCursor = "-"
	q.cleanupActive.Store(true)
	q.cleanupMu.Unlock()
	_, err = q.cleanAcknowledged(ctx)
	return err
}

func (q *Queue) cleanAcknowledged(ctx context.Context) (bool, error) {
	if !q.cleanupActive.Load() {
		return false, nil
	}
	q.cleanupMu.Lock()
	defer q.cleanupMu.Unlock()
	if q.cleanupCursor == "" {
		return false, nil
	}
	cursor, err := cleanAcknowledged.Run(ctx, q.client, []string{q.stream}, GroupName, q.cleanupCursor).Text()
	if err != nil {
		return false, err
	}
	q.cleanupCursor = cursor
	q.cleanupActive.Store(cursor != "")
	return cursor != "", nil
}

func (q *Queue) Publish(ctx context.Context, values map[string]any) (string, error) {
	args := make([]any, 1, 1+2*len(values))
	args[0] = q.limit
	for k, v := range values {
		args = append(args, k, v)
	}
	id, err := publish.Run(ctx, q.client, []string{q.stream}, args...).Text()
	if errors.Is(err, redis.Nil) {
		return "", ErrQueueFull
	}
	return id, err
}
