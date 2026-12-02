package redisrepo

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

const StreamName = "gostat:events"
const GroupName = "gostat-workers"
const DeadLetterStream = "gostat:events:dead"
const MaxDeliveries = 5

type Queue struct {
	client *redis.Client
}

func Open(ctx context.Context, addr, password string, db int) (*Queue, error) {
	client := redis.NewClient(&redis.Options{
		Addr:         addr,
		Password:     password,
		DB:           db,
		DialTimeout:  3 * time.Second,
		ReadTimeout:  3 * time.Second,
		WriteTimeout: 3 * time.Second,
		PoolSize:     40,
	})
	if err := client.Ping(ctx).Err(); err != nil {
		_ = client.Close()
		return nil, fmt.Errorf("ping redis: %w", err)
	}
	return &Queue{client: client}, nil
}

func (q *Queue) Close() error          { return q.client.Close() }
func (q *Queue) Client() *redis.Client { return q.client }

func (q *Queue) EnsureGroup(ctx context.Context) error {
	err := q.client.XGroupCreateMkStream(ctx, StreamName, GroupName, "0").Err()
	if err != nil && !strings.Contains(err.Error(), "BUSYGROUP") {
		return err
	}
	return nil
}

func (q *Queue) Publish(ctx context.Context, values map[string]any) (string, error) {
	return q.client.XAdd(ctx, &redis.XAddArgs{
		Stream: StreamName,
		MaxLen: 2_000_000,
		Approx: true,
		Values: values,
	}).Result()
}

func (q *Queue) Consume(ctx context.Context, consumer string, fn func(context.Context, redis.XMessage) error) error {
	for {
		if messages, _, err := q.client.XAutoClaim(ctx, &redis.XAutoClaimArgs{
			Stream: StreamName, Group: GroupName, Consumer: consumer,
			MinIdle: 2 * time.Minute, Start: "0-0", Count: 100,
		}).Result(); err == nil {
			for _, message := range messages {
				q.handleMessage(ctx, consumer, message, fn)
			}
		} else if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		streams, err := q.client.XReadGroup(ctx, &redis.XReadGroupArgs{
			Group:    GroupName,
			Consumer: consumer,
			Streams:  []string{StreamName, ">"},
			Count:    200,
			Block:    2 * time.Second,
		}).Result()
		if err == redis.Nil {
			continue
		}
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			time.Sleep(time.Second)
			continue
		}
		for _, stream := range streams {
			for _, message := range stream.Messages {
				q.handleMessage(ctx, consumer, message, fn)
			}
		}
	}
}

func (q *Queue) handleMessage(ctx context.Context, consumer string, message redis.XMessage, fn func(context.Context, redis.XMessage) error) {
	attempt := parseAttempt(message.Values)
	callCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	err := fn(callCtx, message)
	cancel()
	if err == nil {
		_ = q.client.XAck(ctx, StreamName, GroupName, message.ID).Err()
		return
	}
	attempt++
	if attempt >= MaxDeliveries {
		values := make(map[string]any, len(message.Values)+3)
		for key, value := range message.Values {
			values[key] = value
		}
		values["_error"] = err.Error()
		values["_attempts"] = attempt
		values["_source_id"] = message.ID
		_ = q.client.XAdd(ctx, &redis.XAddArgs{Stream: DeadLetterStream, MaxLen: 100_000, Approx: true, Values: values}).Err()
		_ = q.client.XAck(ctx, StreamName, GroupName, message.ID).Err()
		return
	}
	// Copy the delivery count back into the stream entry; otherwise XAUTOCLAIM
	// would see the original payload and retry forever.
	if err := q.client.XAdd(ctx, &redis.XAddArgs{
		Stream: StreamName, MaxLen: 2_000_000, Approx: true,
		Values: withAttempts(message.Values, attempt),
	}).Err(); err != nil {
		return
	}
	_ = q.client.XAck(ctx, StreamName, GroupName, message.ID).Err()
	// Leave the message pending so XAUTOCLAIM can retry it with backoff.
}

func withAttempts(values map[string]any, attempts int) map[string]any {
	copyValues := make(map[string]any, len(values)+1)
	for key, value := range values {
		copyValues[key] = value
	}
	copyValues["_attempts"] = strconv.Itoa(attempts)
	return copyValues
}

func parseAttempt(values map[string]any) int {
	raw, ok := values["_attempts"]
	if !ok {
		return 0
	}
	value, err := strconv.Atoi(fmt.Sprint(raw))
	if err != nil {
		return 0
	}
	return value
}
