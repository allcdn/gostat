package redisrepo

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/redis/go-redis/v9"

	"gostat/internal/domain"
)

const (
	StreamName              = "gostat:events"
	GroupName               = "gostat-workers"
	DeadLetterStream        = "{" + StreamName + "}:dead"
	MaxDeliveries           = 5
	DeadLetterRetentionDays = 30
)

const (
	deadLetterCleanupInterval = time.Hour
	deadLetterCleanupRetry    = time.Minute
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
	siteMu               sync.RWMutex
	sites                map[string]domain.Site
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
		sites: make(map[string]domain.Site),
	}, nil
}

func (q *Queue) Close() error          { return q.client.Close() }
func (q *Queue) Client() *redis.Client { return q.client }

// ValidatePersistence 在生产热聚合模式下要求 AOF 正常，并禁止有上限的 Redis 淘汰热数据。
func (q *Queue) ValidatePersistence(ctx context.Context) error {
	info, err := q.client.Info(ctx, "persistence", "memory").Result()
	if err != nil {
		return err
	}
	return validatePersistenceInfo(parseRedisInfo(info))
}

func validatePersistenceInfo(values map[string]string) error {
	if values["aof_enabled"] != "1" {
		return errors.New("redis 热聚合生产模式必须启用 AOF 持久化")
	}
	if values["aof_last_write_status"] != "ok" {
		return errors.New("redis AOF 最近一次写入状态异常")
	}
	maxMemory, err := strconv.ParseInt(values["maxmemory"], 10, 64)
	if err != nil {
		return errors.New("无法读取 redis maxmemory")
	}
	if maxMemory > 0 && values["maxmemory_policy"] != "noeviction" {
		return errors.New("redis 热聚合生产模式在设置 maxmemory 时必须使用 noeviction")
	}
	return nil
}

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
	if err != nil && !redis.HasErrorPrefix(err, "BUSYGROUP") {
		return err
	}
	if removed, pruneErr := q.pruneObsoleteRobotLeaves(ctx); pruneErr != nil {
		slog.WarnContext(ctx, "failed to clean obsolete robot page leaves; will retry on next startup", "error", pruneErr)
	} else if removed > 0 {
		slog.InfoContext(ctx, "removed obsolete robot page leaves from dead letters", "count", removed)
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

func (q *Queue) pruneObsoleteRobotLeaves(ctx context.Context) (int64, error) {
	const batchSize = 500
	cursor := "-"
	var removed int64
	for {
		entries, err := q.client.XRangeN(ctx, q.dead, cursor, "+", batchSize).Result()
		if err != nil {
			return removed, err
		}
		deletions := make([]string, 0, len(entries))
		for _, entry := range entries {
			if fmt.Sprint(entry.Values["event_name"]) != "page_leave" ||
				fmt.Sprint(entry.Values["_error_code"]) != "page_view_missing" {
				continue
			}
			robot := fmt.Sprint(entry.Values["is_robot"])
			if robot == "true" || robot == "1" {
				deletions = append(deletions, entry.ID)
			}
		}
		if len(deletions) > 0 {
			n, err := q.client.XDel(ctx, q.dead, deletions...).Result()
			if err != nil {
				return removed, err
			}
			removed += n
		}
		if len(entries) < batchSize {
			return removed, nil
		}
		cursor = "(" + entries[len(entries)-1].ID
	}
}

func (q *Queue) trimDeadLetters(ctx context.Context, now time.Time) error {
	cutoff := now.UTC().Add(-time.Duration(DeadLetterRetentionDays) * 24 * time.Hour)
	return q.client.XTrimMinID(ctx, q.dead, fmt.Sprintf("%d-0", cutoff.UnixMilli())).Err()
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
