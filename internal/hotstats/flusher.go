package hotstats

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

const (
	defaultFlushInterval = time.Minute
	defaultFlushDelay    = 30 * time.Second
	defaultFlushBatch    = 512
)

type Flusher struct {
	client   redis.UniversalClient
	db       *sql.DB
	prefix   string
	interval time.Duration
	delay    time.Duration
	batch    int
	now      func() time.Time
}

type FlushResult struct {
	Aggregates int64
	Sketches   int64
}

func NewFlusher(client redis.UniversalClient, db *sql.DB, prefix string) *Flusher {
	prefix = strings.Trim(strings.TrimSpace(prefix), ":")
	if prefix == "" {
		prefix = "gostat"
	}
	return &Flusher{
		client: client, db: db, prefix: prefix, interval: defaultFlushInterval,
		delay: defaultFlushDelay, batch: defaultFlushBatch, now: time.Now,
	}
}

// SetTiming 调整测试或运维场景下的落库延迟和轮询间隔。
func (f *Flusher) SetTiming(delay, interval time.Duration) *Flusher {
	if f != nil {
		f.delay = max(delay, 0)
		if interval > 0 {
			f.interval = interval
		}
	}
	return f
}

func (f *Flusher) Run(ctx context.Context) {
	timer := time.NewTimer(time.Second)
	defer timer.Stop()
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		callCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
		_, err := f.FlushOnce(callCtx)
		cancel()
		if err != nil && ctx.Err() == nil {
			slog.WarnContext(ctx, "Redis 聚合落库未完成，将重试", "error", err)
			timer.Reset(5 * time.Second)
			continue
		}
		timer.Reset(f.interval)
	}
}

func (f *Flusher) FlushOnce(ctx context.Context) (FlushResult, error) {
	var result FlushResult
	if f == nil || f.client == nil || f.db == nil {
		return result, errors.New("flusher is not configured")
	}
	cutoff := f.now().UTC().Add(-f.delay).UnixMilli()
	for processed := 0; processed < 4; processed++ {
		member, err := f.client.ZRangeByScore(ctx, f.key("dirty", "index"), &redis.ZRangeBy{
			Min: "-inf", Max: strconv.FormatInt(cutoff, 10), Offset: 0, Count: 1,
		}).Result()
		if errors.Is(err, redis.Nil) || len(member) == 0 {
			return result, nil
		}
		if err != nil {
			return result, err
		}
		dirtyKey := member[0]
		processingKey := f.key("dirty", "processing", randomSuffix())
		claimed, err := claimDirty.Run(ctx, f.client, []string{dirtyKey, processingKey}).Int()
		if err != nil {
			return result, err
		}
		if claimed == 0 {
			if err := f.client.ZRem(ctx, f.key("dirty", "index"), dirtyKey).Err(); err != nil {
				return result, err
			}
			continue
		}
		n, sketches, failed, err := f.processProcessingSet(ctx, processingKey)
		result.Aggregates += n
		result.Sketches += sketches
		if err != nil || failed > 0 {
			recoverErr := recoverDirty.Run(ctx, f.client, []string{dirtyKey, processingKey, f.key("dirty", "index")}, cutoff).Err()
			return result, errors.Join(err, recoverErr)
		}
		if err := f.client.Del(ctx, processingKey).Err(); err != nil {
			return result, err
		}
		exists, err := f.client.Exists(ctx, dirtyKey).Result()
		if err != nil {
			return result, err
		}
		if exists == 0 {
			if err := f.client.ZRem(ctx, f.key("dirty", "index"), dirtyKey).Err(); err != nil {
				return result, err
			}
		}
	}
	return result, nil
}

func (f *Flusher) processProcessingSet(ctx context.Context, processingKey string) (int64, int64, int, error) {
	var aggregates, sketches int64
	var failed int
	cursor := uint64(0)
	for {
		keys, next, err := f.client.SScan(ctx, processingKey, cursor, "", int64(f.batch)).Result()
		if err != nil {
			return aggregates, sketches, failed, err
		}
		if len(keys) > 0 {
			n, s, err := f.processKeys(ctx, keys)
			aggregates += n
			sketches += s
			if err != nil {
				return aggregates, sketches, failed, err
			}
		}
		cursor = next
		if cursor == 0 {
			return aggregates, sketches, failed, nil
		}
	}
}

func (f *Flusher) processKeys(ctx context.Context, keys []string) (int64, int64, error) {
	tx, err := f.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, 0, err
	}
	defer tx.Rollback()
	var aggregates, sketches int64
	for _, key := range keys {
		if err := f.processKey(ctx, tx, key); err != nil {
			return aggregates, sketches, fmt.Errorf("%s: %w", key, err)
		}
		switch {
		case strings.HasPrefix(key, f.key("hll")):
			sketches++
		default:
			aggregates++
		}
	}
	return aggregates, sketches, tx.Commit()
}

func (f *Flusher) processKey(ctx context.Context, tx *sql.Tx, key string) error {
	prefix := f.prefix + ":"
	if !strings.HasPrefix(key, prefix) {
		return nil
	}
	parts := strings.Split(strings.TrimPrefix(key, prefix), ":")
	if len(parts) < 3 {
		return fmt.Errorf("invalid hot key")
	}
	switch parts[0] {
	case "agg":
		switch parts[1] {
		case "day":
			return f.flushDay(ctx, tx, key, parts)
		case "hour":
			return f.flushHour(ctx, tx, key, parts)
		case "dim":
			return f.flushDimension(ctx, tx, key, parts)
		case "ip":
			return f.flushIP(ctx, tx, key, parts)
		case "spider":
			return f.flushSpider(ctx, tx, key, parts)
		}
	case "hll":
		return f.flushHLL(ctx, tx, key, parts)
	case "spider":
		return f.flushSpider(ctx, tx, key, parts)
	}
	return nil
}

func (f *Flusher) flushSpider(ctx context.Context, tx *sql.Tx, key string, parts []string) error {
	if len(parts) != 4 {
		return fmt.Errorf("invalid spider key")
	}
	siteID, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || siteID <= 0 {
		return fmt.Errorf("invalid site id")
	}
	day := parts[2]
	values, err := f.client.HGetAll(ctx, key).Result()
	if err != nil {
		return err
	}
	first, err := time.Parse(time.RFC3339Nano, values["first_at"])
	if err != nil {
		return err
	}
	last, err := time.Parse(time.RFC3339Nano, values["last_at"])
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO spider_daily(site_id,bucket_date,browser,crawls,first_at,last_at)
		VALUES(?,?,?,?,?,?) ON DUPLICATE KEY UPDATE crawls=VALUES(crawls),first_at=LEAST(first_at,VALUES(first_at)),last_at=GREATEST(last_at,VALUES(last_at))`,
		siteID, day, values["browser"], intValue(values["crawls"]), first, last)
	return err
}

func (f *Flusher) flushDay(ctx context.Context, tx *sql.Tx, key string, parts []string) error {
	if len(parts) != 4 {
		return fmt.Errorf("invalid day key")
	}
	siteID, err := strconv.ParseInt(parts[2], 10, 64)
	if err != nil || siteID <= 0 {
		return fmt.Errorf("invalid site id")
	}
	day := parts[3]
	if _, err := time.Parse(time.DateOnly, day); err != nil {
		return err
	}
	values, err := f.client.HGetAll(ctx, key).Result()
	if err != nil {
		return err
	}
	uv, err := f.client.PFCount(ctx, f.key("hll", parts[2], day, "v", "site")).Result()
	if err != nil {
		return err
	}
	ip, err := f.client.PFCount(ctx, f.key("hll", parts[2], day, "i", "site")).Result()
	if err != nil {
		return err
	}
	allVisitors, err := f.client.PFCount(ctx, f.key("hll", parts[2], "all", "v", "site")).Result()
	if err != nil {
		return err
	}
	baseline, err := f.client.HGet(ctx, f.key("visitor-baseline", parts[2], day), "visitors").Int64()
	if errors.Is(err, redis.Nil) {
		baseline = allVisitors
	} else if err != nil {
		return err
	}
	newVisitors := max(int64(0), allVisitors-baseline)
	newVisitors = min(newVisitors, uv)
	oldVisitors := max(int64(0), uv-newVisitors)
	_, err = tx.ExecContext(ctx, `INSERT INTO daily_metrics
		(site_id,bucket_date,pv,uv,ip,visits,new_visitors,old_visitors,total_duration_ms,sessions_closed,updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?)
		ON DUPLICATE KEY UPDATE pv=VALUES(pv),uv=VALUES(uv),ip=VALUES(ip),visits=VALUES(visits),
		new_visitors=VALUES(new_visitors),old_visitors=VALUES(old_visitors),
		total_duration_ms=VALUES(total_duration_ms),sessions_closed=VALUES(sessions_closed),updated_at=VALUES(updated_at)`,
		siteID, day, intValue(values["pv"]), uv, ip, intValue(values["visits"]),
		newVisitors, oldVisitors, intValue(values["duration_ms"]), intValue(values["sessions_closed"]), f.now().UTC())
	return err
}

func (f *Flusher) flushHour(ctx context.Context, tx *sql.Tx, key string, parts []string) error {
	if len(parts) != 4 {
		return fmt.Errorf("invalid hour key")
	}
	siteID, err := strconv.ParseInt(parts[2], 10, 64)
	if err != nil || siteID <= 0 {
		return fmt.Errorf("invalid site id")
	}
	hour, err := time.ParseInLocation("2006010215", parts[3], time.UTC)
	if err != nil {
		return err
	}
	values, err := f.client.HGetAll(ctx, key).Result()
	if err != nil {
		return err
	}
	uv, err := f.client.PFCount(ctx, f.key("hll", parts[2], parts[3], "v", "site")).Result()
	if err != nil {
		return err
	}
	ip, err := f.client.PFCount(ctx, f.key("hll", parts[2], parts[3], "i", "site")).Result()
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO hourly_metrics(site_id,bucket_hour,pv,uv,ip,visits,updated_at)
		VALUES(?,?,?,?,?,?,?) ON DUPLICATE KEY UPDATE pv=VALUES(pv),uv=VALUES(uv),ip=VALUES(ip),visits=VALUES(visits),updated_at=VALUES(updated_at)`,
		siteID, hour.UTC(), intValue(values["pv"]), uv, ip, intValue(values["visits"]), f.now().UTC())
	return err
}

func (f *Flusher) flushDimension(ctx context.Context, tx *sql.Tx, key string, parts []string) error {
	if len(parts) != 6 {
		return fmt.Errorf("invalid dimension key")
	}
	siteID, err := strconv.ParseInt(parts[2], 10, 64)
	if err != nil || siteID <= 0 {
		return fmt.Errorf("invalid site id")
	}
	day, dimension, hash := parts[3], parts[4], parts[5]
	values, err := f.client.HGetAll(ctx, key).Result()
	if err != nil {
		return err
	}
	uvKey := f.key("hll", parts[2], day, "v", "dim", dimension, hash)
	ipKey := f.key("hll", parts[2], day, "i", "dim", dimension, hash)
	uv, err := f.client.PFCount(ctx, uvKey).Result()
	if err != nil {
		return err
	}
	ip, err := f.client.PFCount(ctx, ipKey).Result()
	if err != nil {
		return err
	}
	hashBytes, err := hex.DecodeString(hash)
	if err != nil || len(hashBytes) != 32 {
		return fmt.Errorf("invalid dimension hash")
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO dimension_daily
		(site_id,bucket_date,dimension,dimension_hash,dimension_key,label,pv,uv,ip,visits,updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?)
		ON DUPLICATE KEY UPDATE dimension_key=VALUES(dimension_key),label=VALUES(label),pv=VALUES(pv),uv=VALUES(uv),ip=VALUES(ip),visits=VALUES(visits),updated_at=VALUES(updated_at)`,
		siteID, day, dimension, hashBytes, values["dimension_key"], values["label"],
		intValue(values["pv"]), uv, ip, intValue(values["visits"]), f.now().UTC())
	return err
}

func (f *Flusher) flushIP(ctx context.Context, tx *sql.Tx, key string, parts []string) error {
	if len(parts) != 5 {
		return fmt.Errorf("invalid IP key")
	}
	siteID, err := strconv.ParseInt(parts[2], 10, 64)
	if err != nil || siteID <= 0 {
		return fmt.Errorf("invalid site id")
	}
	day, digest := parts[3], parts[4]
	values, err := f.client.HGetAll(ctx, key).Result()
	if err != nil {
		return err
	}
	uv, err := f.client.PFCount(ctx, f.key("hll", parts[2], day, "v", "ip", digest)).Result()
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO ip_daily
		(site_id,bucket_date,ip_address,country,region,city,isp,pv,uv,visits,updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?)
		ON DUPLICATE KEY UPDATE country=VALUES(country),region=VALUES(region),city=VALUES(city),isp=VALUES(isp),
		pv=VALUES(pv),uv=VALUES(uv),visits=VALUES(visits),updated_at=VALUES(updated_at)`,
		siteID, day, values["ip_address"], values["country"], values["region"], values["city"], values["isp"],
		intValue(values["pv"]), uv, intValue(values["visits"]), f.now().UTC())
	return err
}

func (f *Flusher) flushHLL(ctx context.Context, tx *sql.Tx, key string, parts []string) error {
	if len(parts) < 5 {
		return nil
	}
	siteID, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || siteID <= 0 {
		return fmt.Errorf("invalid site id")
	}
	day, kind := parts[2], parts[3]
	if !strings.Contains(day, "-") {
		return nil
	}
	if _, err := time.Parse(time.DateOnly, day); err != nil {
		return err
	}
	scope := strings.Join(parts[4:], ":")
	estimate, err := f.client.PFCount(ctx, key).Result()
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO metric_hll_days(site_id,bucket_date,kind,scope,precision_bits,estimate,updated_at)
		VALUES(?,?,?,?,?,?,?) ON DUPLICATE KEY UPDATE estimate=VALUES(estimate),precision_bits=VALUES(precision_bits),updated_at=VALUES(updated_at)`,
		siteID, day, kind, scope, hllPrecision, estimate, f.now().UTC())
	return err
}

func (f *Flusher) key(parts ...string) string {
	return f.prefix + ":" + strings.Join(parts, ":")
}

func intValue(value string) int64 {
	n, _ := strconv.ParseInt(value, 10, 64)
	return max(n, 0)
}

func randomSuffix() string {
	var data [8]byte
	if _, err := rand.Read(data[:]); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 10)
	}
	return hex.EncodeToString(data[:])
}

var claimDirty = redis.NewScript(`
if redis.call('EXISTS', KEYS[1]) == 0 then
  return 0
end
redis.call('RENAME', KEYS[1], KEYS[2])
redis.call('EXPIRE', KEYS[2], 86400)
return 1
`)

var recoverDirty = redis.NewScript(`
if redis.call('EXISTS', KEYS[2]) == 0 then
  return 1
end
if redis.call('EXISTS', KEYS[1]) == 0 then
  redis.call('RENAME', KEYS[2], KEYS[1])
else
  redis.call('SUNIONSTORE', KEYS[1], KEYS[1], KEYS[2])
  redis.call('DEL', KEYS[2])
end
redis.call('EXPIRE', KEYS[1], 86400)
redis.call('ZADD', KEYS[3], ARGV[1], KEYS[1])
return 1
`)
