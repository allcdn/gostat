package redisrepo

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"

	"gostat/internal/domain"
)

const (
	readCount = 32 // Redis 热聚合单事件为一次 Lua 调用，批量读取可摊薄调度开销。
	scanCount = 64

	// 旧版工作器会将此 PEL 所有者识别为一次已完成的失败。
	firstPageViewWaiter = "retry/1/page-view"
	pageViewRetryDelay  = 100 * time.Millisecond
)

type handler = func(context.Context, redis.XMessage) error

type pendingSweep struct {
	start, end string
}

func (q *Queue) Consume(ctx context.Context, consumer string, fn handler) error {
	var sweep pendingSweep
	var nextSweep, nextWarning time.Time
	nextDeadCleanup := time.Now()
	for ctx.Err() == nil {
		if !time.Now().Before(nextDeadCleanup) {
			now := time.Now()
			if err := q.trimDeadLetters(ctx, now); err != nil {
				slog.WarnContext(ctx, "failed to clean expired dead letters; will retry", "error", err)
				nextDeadCleanup = now.Add(deadLetterCleanupRetry)
			} else {
				nextDeadCleanup = now.Add(deadLetterCleanupInterval)
			}
		}
		block := q.poll
		more, err := q.cleanAcknowledged(ctx)
		if err == nil && (sweep.end != "" || !time.Now().Before(nextSweep)) {
			err = q.reclaim(ctx, consumer, &sweep, fn)
			if sweep.end == "" {
				nextSweep = time.Now().Add(q.poll)
			}
		}
		if more || sweep.end != "" {
			block = -1
		}
		if err == nil {
			err = q.readNew(ctx, consumer, block, fn)
		} else if ctx.Err() == nil {
			// 旧事件的死信写入失败时，仍给未读事件一次非阻塞消费机会。
			if readErr := q.readNew(ctx, consumer, -1, fn); readErr != nil && !errors.Is(readErr, redis.Nil) {
				err = errors.Join(err, readErr)
			}
		}
		if err == nil || errors.Is(err, redis.Nil) || ctx.Err() != nil {
			continue
		}
		if redis.HasErrorPrefix(err, "NOGROUP") {
			if err := q.EnsureGroup(ctx); err == nil {
				sweep, nextSweep = pendingSweep{}, time.Time{}
				continue
			}
		}
		if !time.Now().Before(nextWarning) {
			slog.WarnContext(ctx, "ingestion queue operation failed; will retry", "error", err)
			nextWarning = time.Now().Add(time.Minute)
		}
		select {
		case <-ctx.Done():
		case <-time.After(q.poll):
		}
	}
	return ctx.Err()
}

func (q *Queue) readNew(ctx context.Context, consumer string, block time.Duration, fn handler) error {
	owner := "work/0/" + consumer
	streams, err := q.client.XReadGroup(ctx, &redis.XReadGroupArgs{
		Group: GroupName, Consumer: owner, Streams: []string{q.stream, ">"},
		Count: readCount, Block: block,
	}).Result()
	if err != nil {
		return err
	}
	for _, stream := range streams {
		for _, msg := range stream.Messages {
			if deliveryErr := q.handle(ctx, owner, 1, 0, msg, fn); deliveryErr != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				err = deliveryErr
			}
		}
	}
	return err
}

// Redis 将已完成的失败次数保存在 PEL 所有者中。等待中的所有者集合和每个工作器的级别都有上限。
// 工作器崩溃后可以替换，而不会仅因重新领取任务就额外消耗一次失败次数。
func ownerState(owner string) (failures int, waiting bool) {
	kind, rest, _ := strings.Cut(owner, "/")
	if kind != "retry" && kind != "work" {
		return 0, false
	}
	level, _, _ := strings.Cut(rest, "/")
	n, _ := strconv.Atoi(level)
	return min(max(n, 0), MaxDeliveries), kind == "retry"
}

func ownerFailureReason(owner string) string {
	parts := strings.SplitN(owner, "/", 4)
	if len(parts) >= 3 {
		switch parts[2] {
		case "page_view_missing", "processing_timeout":
			return parts[2]
		}
	}
	return "processing_failed"
}

func (q *Queue) reclaim(ctx context.Context, consumer string, sweep *pendingSweep, fn handler) error {
	if sweep.end == "" {
		// 持续增长的队列尾部不能延迟下一轮对旧 ID 的处理。
		p, err := q.client.XPending(ctx, q.stream, GroupName).Result()
		if err != nil || p.Count == 0 {
			return err
		}
		sweep.start, sweep.end = "-", p.Higher
	}
	page, err := q.client.XPendingExt(ctx, &redis.XPendingExtArgs{
		Stream: q.stream, Group: GroupName, Start: sweep.start, End: sweep.end, Count: scanCount,
	}).Result()
	if err != nil {
		return err
	}
	claimed := 0
	for i, p := range page {
		sweep.start = "(" + p.ID
		failures, waiting := ownerState(p.Consumer)
		idle := q.lease
		if waiting {
			idle = q.backoff << max(failures-1, 0)
			if p.Consumer == firstPageViewWaiter {
				idle = min(idle, pageViewRetryDelay)
			}
		}
		if p.Idle < idle {
			continue
		}
		owner := "work/" + strconv.Itoa(failures) + "/" + consumer
		if failures == MaxDeliveries {
			owner = "work/" + strconv.Itoa(failures) + "/" + ownerFailureReason(p.Consumer) + "/" + consumer
		}
		fields, err := claim.Run(ctx, q.client, []string{q.stream}, GroupName, p.ID, p.Consumer, p.RetryCount, owner, idle.Milliseconds()).StringSlice()
		if err != nil {
			return err
		}
		if len(fields) != 0 {
			msg := redis.XMessage{ID: p.ID, Values: make(map[string]any, len(fields)/2)}
			for j := 0; j < len(fields); j += 2 {
				msg.Values[fields[j]] = fields[j+1]
			}
			claimed++
			if err := q.handle(ctx, owner, p.RetryCount+1, failures, msg, fn); err != nil {
				return err
			}
		}
		if claimed == readCount && i+1 < len(page) {
			return nil
		}
	}
	if len(page) < scanCount || page[len(page)-1].ID == sweep.end {
		*sweep = pendingSweep{}
	}
	return nil
}

func (q *Queue) handle(ctx context.Context, owner string, serial int64, failures int, msg redis.XMessage, fn handler) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	// 旧的处理中副本会携带失败次数。重新投递的死信从零开始计数。
	if raw, ok := msg.Values["_attempts"].(string); ok && msg.Values["_source_id"] == nil {
		n, _ := strconv.Atoi(raw)
		failures = max(failures, min(n, MaxDeliveries))
	}
	keys := []string{q.stream}
	var firstPageViewMiss bool
	failureReason := ownerFailureReason(owner)
	if failures < MaxDeliveries {
		callCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		err := fn(callCtx, msg)
		cancel()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err == nil {
			return acknowledge.Run(ctx, q.client, keys, GroupName, msg.ID, owner, serial).Err()
		}
		failures++
		failureReason = deadLetterReason(err)
		firstPageViewMiss = failures == 1 && errors.Is(err, domain.ErrPageViewPending)
	}
	waiting := "retry/" + strconv.Itoa(failures)
	if failures == MaxDeliveries {
		waiting += "/" + failureReason
	}
	if firstPageViewMiss {
		waiting = firstPageViewWaiter
	}
	parked, err := park.Run(ctx, q.client, keys, GroupName, msg.ID, owner, serial, waiting).Int()
	if err != nil || parked == 0 || failures < MaxDeliveries {
		return err
	}
	// 尝试写入死信队列前先持久化重试耗尽状态。若死信队列已满或不可用，
	// 同一个 ID 仍可恢复处理，且不会再次调用存储层。
	return deadLetter.Run(ctx, q.client, []string{q.stream, q.dead}, GroupName, msg.ID, waiting, serial, q.deadLimit, failures, failureReason).Err()
}

func deadLetterReason(err error) string {
	switch {
	case errors.Is(err, domain.ErrPageViewPending), errors.Is(err, sql.ErrNoRows):
		return "page_view_missing"
	case errors.Is(err, context.DeadlineExceeded):
		return "processing_timeout"
	default:
		return "processing_failed"
	}
}
