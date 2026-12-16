package hotstats

import (
	"context"
	"crypto/rand"
	"database/sql"
	"database/sql/driver"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/redis/go-redis/v9"
	"gostat/internal/spiderstats"
)

const (
	defaultFlushInterval = time.Minute
	defaultFlushDelay    = 30 * time.Second
	defaultFlushBatch    = 512
)

var errHotKeyMissing = errors.New("redis 热 Key 已被淘汰或过期")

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

// 必需的站点草图不能缺失；新老两种草图中，没有成员的一种允许不存在。
func (f *Flusher) readSnapshot(ctx context.Context, key string, required int, sketches ...string) (map[string]string, []int64, error) {
	pipe := f.client.TxPipeline()
	values := pipe.HGetAll(ctx, key)
	exists := pipe.Exists(ctx, sketches[:required]...)
	counts := make([]*redis.IntCmd, len(sketches))
	for i, sketch := range sketches {
		counts[i] = pipe.PFCount(ctx, sketch)
	}
	_, err := pipe.Exec(ctx)
	if err != nil && !errors.Is(err, redis.Nil) {
		return nil, nil, err
	}
	if len(values.Val()) == 0 || exists.Val() != int64(required) {
		return nil, nil, errHotKeyMissing
	}
	result := make([]int64, len(counts))
	for i, count := range counts {
		result[i] = count.Val()
	}
	return values.Val(), result, nil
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
	index := f.key("dirty", "index")
	conn, err := f.db.Conn(ctx)
	if err != nil {
		return result, err
	}
	defer conn.Close()
	// 跨进程串行提交累计快照，锁随同一条 SQL 连接释放。
	var lock string
	var acquired int
	if err := conn.QueryRowContext(ctx, `SELECT CONCAT('gostat_flush_',MD5(CONCAT(DATABASE(),':',?)))`, f.prefix).Scan(&lock); err != nil {
		return result, err
	}
	if err := conn.QueryRowContext(ctx, `SELECT GET_LOCK(?,0)`, lock).Scan(&acquired); err != nil || acquired != 1 {
		return result, err
	}
	defer func() {
		release, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if _, err := conn.ExecContext(release, `SELECT RELEASE_LOCK(?)`, lock); err != nil {
			_ = conn.Raw(func(any) error { return driver.ErrBadConn })
		}
	}()
	for processed := 0; processed < 4; processed++ {
		prefix := f.key("dirty", "processing") + ":"
		processingKey, err := claimDirty.Run(ctx, f.client, []string{index}, cutoff, prefix, prefix+randomSuffix()).Text()
		if errors.Is(err, redis.Nil) {
			return result, nil
		}
		if err != nil {
			return result, err
		}
		if processingKey == "" {
			continue
		}
		n, sketches, err := f.processProcessingSet(ctx, conn, processingKey)
		result.Aggregates += n
		result.Sketches += sketches
		if err != nil {
			return result, err
		}
		if err := f.client.ZRem(ctx, index, processingKey).Err(); err != nil {
			return result, err
		}
	}
	return result, nil
}

func (f *Flusher) processProcessingSet(ctx context.Context, conn *sql.Conn, processingKey string) (int64, int64, error) {
	var aggregates, sketches int64
	cursor := uint64(0)
	for {
		keys, next, err := f.client.SScan(ctx, processingKey, cursor, "", int64(f.batch)).Result()
		if err != nil {
			return aggregates, sketches, err
		}
		for len(keys) > 0 {
			batch := keys[:min(len(keys), f.batch)] // SSCAN 的 COUNT 只是提示值。
			// 蜘蛛桶带两组身份位图，每事务只落一个，不与其他脏键叠加写入量。
			for i, k := range batch {
				if strings.HasPrefix(k, f.key("spider")+":") || strings.HasPrefix(k, f.key("agg", "spider")+":") {
					batch = batch[:max(1, i)]
					break
				}
			}
			n, s, err := f.processKeys(ctx, conn, batch)
			if err != nil {
				return aggregates, sketches, err
			}
			aggregates += n
			sketches += s
			if err := f.client.SRem(ctx, processingKey, batch).Err(); err != nil {
				return aggregates, sketches, err
			}
			keys = keys[len(batch):]
		}
		cursor = next
		if cursor == 0 {
			return aggregates, sketches, nil
		}
	}
}

func (f *Flusher) processKeys(ctx context.Context, conn *sql.Conn, keys []string) (int64, int64, error) {
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return 0, 0, err
	}
	defer tx.Rollback()
	var aggregates, sketches int64
	writableSites := make(map[int64]bool)
	for _, key := range keys {
		// 每事务每站只锁一次，清空调度或删除站点与最后一批落库互斥。
		siteID, ok := f.snapshotSite(key)
		if !ok {
			continue
		}
		writable, checked := writableSites[siteID]
		if !checked {
			err := tx.QueryRowContext(ctx, `SELECT clearing_at IS NULL FROM sites WHERE id=? LOCK IN SHARE MODE`, siteID).Scan(&writable)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return 0, 0, snapshotError(err)
			}
			writableSites[siteID] = writable
		}
		if !writable {
			continue
		}
		if err := f.processKey(ctx, tx, key); errors.Is(err, errHotKeyMissing) {
			continue
		} else if err != nil {
			return 0, 0, snapshotError(err)
		}
		switch {
		case strings.HasPrefix(key, f.key("hll")):
			sketches++
		default:
			aggregates++
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, 0, err
	}
	return aggregates, sketches, nil
}

func (f *Flusher) snapshotSite(key string) (int64, bool) {
	rest, ok := strings.CutPrefix(key, f.prefix+":")
	if !ok {
		return 0, false
	}
	kind, rest, _ := strings.Cut(rest, ":")
	switch kind {
	case "agg":
		_, rest, _ = strings.Cut(rest, ":")
	case "hll", "spider":
	default:
		return 0, false
	}
	id, suffix, _ := strings.Cut(rest, ":")
	if kind == "hll" {
		bucket, _, _ := strings.Cut(suffix, ":")
		if !strings.Contains(bucket, "-") {
			return 0, false
		}
	}
	site, err := strconv.ParseInt(id, 10, 64)
	return site, err == nil && site > 0
}

// 驱动错误可能包含原始值或键名，只把错误码放入运行日志。
func snapshotError(err error) error {
	var sqlErr *mysql.MySQLError
	switch {
	case errors.Is(err, context.Canceled):
		return context.Canceled
	case errors.Is(err, context.DeadlineExceeded):
		return context.DeadlineExceeded
	case errors.As(err, &sqlErr):
		return fmt.Errorf("mariadb 聚合写入失败（错误码 %d）", sqlErr.Number)
	case redis.HasErrorPrefix(err, "WRONGTYPE"):
		return errors.New("redis 聚合键类型错误")
	default:
		return errors.New("读取或写入聚合快照失败")
	}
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
			return f.flushSpider(ctx, tx, key, parts[1:])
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
	snapshot, err := spiderMetadata(ctx, f.client, key)
	if err != nil {
		return err
	}
	return spiderstats.SaveSnapshot(ctx, tx, siteID, snapshot, f.now(), func(p, i int, keepIP bool) ([]string, []string, error) {
		return spiderMembers(ctx, f.client, key, snapshot, p, i, keepIP)
	})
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
	uvKey, ipKey := f.key("hll", parts[2], day, "v", "site"), f.key("hll", parts[2], day, "i", "site")
	values, counts, err := f.readSnapshot(ctx, key, 2, uvKey, ipKey,
		f.key("hll", parts[2], day, "v", "dim", VisitorCohortDimension, cohortHashes[0]),
		f.key("hll", parts[2], day, "v", "dim", VisitorCohortDimension, cohortHashes[1]))
	if err != nil {
		return err
	}
	uv, ip := counts[0], counts[1]
	classified := intValue(values["cohort_pv"]) == intValue(values["pv"])
	_, err = tx.ExecContext(ctx, `INSERT INTO daily_metrics
		(site_id,bucket_date,pv,uv,ip,visits,new_visitors,old_visitors,total_duration_ms,sessions_closed,updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?)
		ON DUPLICATE KEY UPDATE
		new_visitors=IF(? AND VALUES(pv)>=pv,VALUES(new_visitors),new_visitors),
		old_visitors=IF(? AND VALUES(pv)>=pv,VALUES(old_visitors),old_visitors),
		pv=GREATEST(pv,VALUES(pv)),uv=GREATEST(uv,VALUES(uv)),ip=GREATEST(ip,VALUES(ip)),visits=GREATEST(visits,VALUES(visits)),
		total_duration_ms=GREATEST(total_duration_ms,VALUES(total_duration_ms)),sessions_closed=GREATEST(sessions_closed,VALUES(sessions_closed)),updated_at=VALUES(updated_at)`,
		siteID, day, intValue(values["pv"]), uv, ip, intValue(values["visits"]),
		counts[2], counts[3], intValue(values["duration_ms"]), intValue(values["sessions_closed"]), f.now().UTC(), classified, classified)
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
	uvKey, ipKey := f.key("hll", parts[2], parts[3], "v", "site"), f.key("hll", parts[2], parts[3], "i", "site")
	values, counts, err := f.readSnapshot(ctx, key, 2, uvKey, ipKey)
	if err != nil {
		return err
	}
	uv, ip := counts[0], counts[1]
	if card, ok := readCardSnapshot(values); ok {
		// card_multi_sessions 只增不减；同会话第二页到来时，跳出数随之下降。
		// 旧快照晚到时不能覆盖较新的会话数或跳出修正。
		_, err = tx.ExecContext(ctx, `INSERT INTO hourly_metrics
			(site_id,bucket_hour,pv,uv,ip,visits,updated_at,card_sessions,card_bounces,card_closed,card_duration_ms)
			VALUES(?,?,?,?,?,?,?,?,?,?,?) ON DUPLICATE KEY UPDATE
			pv=GREATEST(pv,VALUES(pv)),uv=GREATEST(uv,VALUES(uv)),ip=GREATEST(ip,VALUES(ip)),visits=GREATEST(visits,VALUES(visits)),
			card_bounces=IF(VALUES(card_sessions)>COALESCE(card_sessions,0),VALUES(card_bounces),
				IF(VALUES(card_sessions)=COALESCE(card_sessions,0),LEAST(COALESCE(card_bounces,0),VALUES(card_bounces)),
				COALESCE(card_bounces,0))),
			card_sessions=GREATEST(COALESCE(card_sessions,0),VALUES(card_sessions)),
			card_closed=GREATEST(card_closed,VALUES(card_closed)),
			card_duration_ms=GREATEST(card_duration_ms,VALUES(card_duration_ms)),
			updated_at=VALUES(updated_at)`,
			siteID, hour.UTC(), intValue(values["pv"]), uv, ip, intValue(values["visits"]), f.now().UTC(),
			card.sessions, card.bounces, card.closed, card.durationMS)
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO hourly_metrics(site_id,bucket_hour,pv,uv,ip,visits,updated_at)
		VALUES(?,?,?,?,?,?,?) ON DUPLICATE KEY UPDATE pv=GREATEST(pv,VALUES(pv)),uv=GREATEST(uv,VALUES(uv)),ip=GREATEST(ip,VALUES(ip)),visits=GREATEST(visits,VALUES(visits)),updated_at=VALUES(updated_at)`,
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
	uvKey := f.key("hll", parts[2], day, "v", "dim", dimension, hash)
	ipKey := f.key("hll", parts[2], day, "i", "dim", dimension, hash)
	values, counts, err := f.readSnapshot(ctx, key, 2, uvKey, ipKey)
	if err != nil {
		return err
	}
	uv, ip := counts[0], counts[1]
	hashBytes, err := hex.DecodeString(hash)
	if err != nil || len(hashBytes) != 32 {
		return fmt.Errorf("invalid dimension hash")
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO dimension_daily
		(site_id,bucket_date,dimension,dimension_hash,dimension_key,label,pv,uv,ip,visits,updated_at)
		VALUES(?,?,?,?,?,LEFT(?,512),?,?,?,?,?)
		ON DUPLICATE KEY UPDATE dimension_key=VALUES(dimension_key),label=VALUES(label),
		pv=GREATEST(pv,VALUES(pv)),uv=GREATEST(uv,VALUES(uv)),ip=GREATEST(ip,VALUES(ip)),visits=GREATEST(visits,VALUES(visits)),updated_at=VALUES(updated_at)`,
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
	uvKey := f.key("hll", parts[2], day, "v", "ip", digest)
	values, counts, err := f.readSnapshot(ctx, key, 1, uvKey)
	if err != nil {
		return err
	}
	uv := counts[0]
	_, err = tx.ExecContext(ctx, `INSERT INTO ip_daily
		(site_id,bucket_date,ip_address,country,region,city,isp,pv,uv,visits,updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?)
		ON DUPLICATE KEY UPDATE country=VALUES(country),region=VALUES(region),city=VALUES(city),isp=VALUES(isp),
		pv=GREATEST(pv,VALUES(pv)),uv=GREATEST(uv,VALUES(uv)),visits=GREATEST(visits,VALUES(visits)),updated_at=VALUES(updated_at)`,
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
	pipe := f.client.TxPipeline()
	exists := pipe.Exists(ctx, key)
	count := pipe.PFCount(ctx, key)
	if _, err := pipe.Exec(ctx); err != nil {
		return err
	}
	if exists.Val() == 0 {
		return errHotKeyMissing
	}
	estimate := count.Val()
	_, err = tx.ExecContext(ctx, `INSERT INTO metric_hll_days(site_id,bucket_date,kind,scope,precision_bits,estimate,updated_at)
		VALUES(?,?,?,?,?,?,?) ON DUPLICATE KEY UPDATE estimate=GREATEST(estimate,VALUES(estimate)),precision_bits=VALUES(precision_bits),updated_at=VALUES(updated_at)`,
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
local head = redis.call('ZRANGEBYSCORE', KEYS[1], '-inf', ARGV[1], 'WITHSCORES', 'LIMIT', 0, 1)
if #head == 0 then return false end
local key = head[1]
if redis.call('EXISTS', key) == 0 then
  redis.call('ZREM', KEYS[1], key)
  return ''
end
if string.sub(key, 1, #ARGV[2]) == ARGV[2] then return key end
redis.call('RENAME', key, ARGV[3])
redis.call('ZADD', KEYS[1], head[2], ARGV[3])
redis.call('ZREM', KEYS[1], key)
return ARGV[3]
`)
