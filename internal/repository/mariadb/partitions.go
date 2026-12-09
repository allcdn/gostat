package mariadb

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
)

const (
	partitionMaintenanceLock  = "gostat_partition_maintenance"
	dailyPartitionLookahead   = 32
	maxDailyPartitions        = 4096
	maxDailyPartitionsPerRun  = 366
	partitionMaintenanceLimit = 600
)

type timePartitionTable struct {
	name     string
	column   string
	datetime bool
}

var timePartitionTables = []timePartitionTable{
	{name: "daily_metrics", column: "bucket_date"},
	{name: "hourly_metrics", column: "bucket_hour", datetime: true},
	{name: "dimension_daily", column: "bucket_date"},
	{name: "metric_identity_days", column: "bucket_date"},
	{name: "metric_identity_hours", column: "bucket_date"},
	{name: "dimension_identity_days", column: "bucket_date"},
	{name: "metric_hll_days", column: "bucket_date"},
	{name: "ip_daily", column: "bucket_date"},
	{name: "ip_sketches", column: "bucket_date"},
	{name: "spider_daily", column: "bucket_date"},
	{name: "spider_words", column: "bucket_date"},
}

// @decision DEC-PART-2 时间桶使用一级日分区：日分区不再叠加站点子分区，避免分区数量按站点倍数膨胀。
// EnsureDailyPartitions 会把旧月分区重建为日分区，并只新增未来日期，不删除已有数据。
// 保存周期仍走行级删除，避免绕过身份覆盖计数和站点清空逻辑。
func EnsureDailyPartitions(ctx context.Context, db *sql.DB, now time.Time) (int, error) {
	if db == nil {
		return 0, errors.New("nil database")
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		return 0, err
	}
	defer conn.Close()

	var acquired sql.NullInt64
	if err := conn.QueryRowContext(ctx, `SELECT GET_LOCK(?,?)`, partitionMaintenanceLock, partitionMaintenanceLimit).Scan(&acquired); err != nil {
		return 0, err
	}
	if !acquired.Valid || acquired.Int64 != 1 {
		return 0, errors.New("partition maintenance lock timeout")
	}
	defer func() {
		release, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_, _ = conn.ExecContext(release, `SELECT RELEASE_LOCK(?)`, partitionMaintenanceLock)
	}()

	horizon := dailyPartitionHorizon(now)
	created := 0
	var failures []error
	for _, table := range timePartitionTables {
		n, err := ensureDailyPartitions(ctx, conn, table, horizon)
		created += n
		if err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", table.name, err))
		}
	}
	return created, errors.Join(failures...)
}

// RunDailyPartitionMaintenance 在进程运行期间每日检查一次未来日期覆盖。
func RunDailyPartitionMaintenance(ctx context.Context, db *sql.DB, interval time.Duration) {
	if interval <= 0 {
		interval = 24 * time.Hour
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			runCtx, cancel := context.WithTimeout(ctx, 10*time.Minute)
			created, err := EnsureDailyPartitions(runCtx, db, time.Now())
			cancel()
			if err != nil {
				slog.Warn("daily partition maintenance failed; pMAXVALUE still accepts writes", "error", err)
			} else if created > 0 {
				slog.Info("daily partitions created", "count", created)
			}
		}
	}
}

func ensureDailyPartitions(ctx context.Context, conn *sql.Conn, table timePartitionTable, horizon time.Time) (int, error) {
	state, err := readPartitionState(ctx, conn, table)
	if err != nil {
		return 0, err
	}
	if state.daily && state.hasMax && !state.latest.IsZero() {
		return extendDailyPartitions(ctx, conn, table, state.latest, horizon)
	}
	return rebuildDailyPartitions(ctx, conn, table, horizon)
}

func rebuildDailyPartitions(ctx context.Context, conn *sql.Conn, table timePartitionTable, horizon time.Time) (int, error) {
	earliest, err := earliestPartitionDay(ctx, conn, table)
	if err != nil {
		return 0, err
	}
	if earliest.IsZero() {
		earliest = dailyToday(horizon)
	}
	earliest = dayStart(earliest)
	horizon = dayStart(horizon)
	if !earliest.Before(horizon) {
		earliest = horizon.AddDate(0, 0, -1)
	}

	var partitions []string
	dayCount := int(horizon.Sub(earliest).Hours() / 24)
	if dayCount > maxDailyPartitions {
		boundary := horizon.AddDate(0, 0, -maxDailyPartitions)
		partitions = append(partitions, historyPartition(table, boundary))
		earliest = boundary
	}
	for day := earliest; day.Before(horizon); day = day.AddDate(0, 0, 1) {
		partitions = append(partitions, dailyPartition(table, day))
	}
	partitions = append(partitions, "PARTITION pMAXVALUE VALUES LESS THAN (MAXVALUE)")
	query := fmt.Sprintf("ALTER TABLE %s PARTITION BY RANGE COLUMNS(%s) (%s)",
		quoteIdentifier(table.name), quoteIdentifier(table.column), strings.Join(partitions, ","))
	if _, err := conn.ExecContext(ctx, query); err != nil {
		return 0, err
	}
	return len(partitions) - 1, nil
}

func extendDailyPartitions(ctx context.Context, conn *sql.Conn, table timePartitionTable, latest, horizon time.Time) (int, error) {
	latest = dayStart(latest)
	horizon = dayStart(horizon)
	if !latest.Before(horizon) {
		return 0, nil
	}
	var partitions []string
	for day := latest; day.Before(horizon) && len(partitions) < maxDailyPartitionsPerRun; day = day.AddDate(0, 0, 1) {
		partitions = append(partitions, dailyPartition(table, day))
	}
	if len(partitions) == 0 {
		return 0, nil
	}
	partitions = append(partitions, "PARTITION pMAXVALUE VALUES LESS THAN (MAXVALUE)")
	query := fmt.Sprintf("ALTER TABLE %s REORGANIZE PARTITION pMAXVALUE INTO (%s)",
		quoteIdentifier(table.name), strings.Join(partitions, ","))
	if _, err := conn.ExecContext(ctx, query); err != nil {
		return 0, err
	}
	return len(partitions) - 1, nil
}

type partitionState struct {
	latest time.Time
	hasMax bool
	daily  bool
}

func readPartitionState(ctx context.Context, conn *sql.Conn, table timePartitionTable) (partitionState, error) {
	rows, err := conn.QueryContext(ctx, `SELECT PARTITION_NAME,PARTITION_DESCRIPTION
		FROM information_schema.PARTITIONS
		WHERE TABLE_SCHEMA=DATABASE() AND TABLE_NAME=? AND PARTITION_NAME IS NOT NULL
			AND (SUBPARTITION_NAME IS NULL OR SUBPARTITION_ORDINAL_POSITION=1)
		ORDER BY PARTITION_ORDINAL_POSITION`, table.name)
	if err != nil {
		return partitionState{}, err
	}
	defer rows.Close()

	var state partitionState
	for rows.Next() {
		var name, description sql.NullString
		if err := rows.Scan(&name, &description); err != nil {
			return partitionState{}, err
		}
		if name.String == "pMAXVALUE" {
			state.hasMax = true
			continue
		}
		if isDailyPartitionName(name.String) {
			state.daily = true
		}
		if !description.Valid {
			continue
		}
		boundary, err := parsePartitionBoundary(description.String, table.datetime)
		if err != nil {
			return partitionState{}, fmt.Errorf("parse %s.%s: %w", table.name, name.String, err)
		}
		if boundary.After(state.latest) {
			state.latest = boundary
		}
	}
	if err := rows.Err(); err != nil {
		return partitionState{}, err
	}
	return state, nil
}

func earliestPartitionDay(ctx context.Context, conn *sql.Conn, table timePartitionTable) (time.Time, error) {
	query := fmt.Sprintf("SELECT MIN(%s) FROM %s", quoteIdentifier(table.column), quoteIdentifier(table.name))
	var earliest sql.NullTime
	if err := conn.QueryRowContext(ctx, query).Scan(&earliest); err != nil {
		return time.Time{}, err
	}
	if !earliest.Valid {
		return time.Time{}, nil
	}
	return dayStart(earliest.Time), nil
}

func dailyPartition(table timePartitionTable, day time.Time) string {
	boundary := dayStart(day).AddDate(0, 0, 1)
	return fmt.Sprintf("PARTITION p%s VALUES LESS THAN (%s)", day.Format("20060102"), partitionBoundary(table, boundary))
}

func historyPartition(table timePartitionTable, boundary time.Time) string {
	boundary = dayStart(boundary)
	return fmt.Sprintf("PARTITION p_before_%s VALUES LESS THAN (%s)", boundary.Format("20060102"), partitionBoundary(table, boundary))
}

func dailyPartitionHorizon(now time.Time) time.Time {
	if now.IsZero() {
		now = time.Now()
	}
	utc := now.UTC()
	today := time.Date(utc.Year(), utc.Month(), utc.Day(), 0, 0, 0, 0, time.UTC)
	return today.AddDate(0, 0, dailyPartitionLookahead+1)
}

func dailyToday(horizon time.Time) time.Time {
	return dayStart(horizon).AddDate(0, 0, -(dailyPartitionLookahead + 1))
}

func dayStart(value time.Time) time.Time {
	return time.Date(value.Year(), value.Month(), value.Day(), 0, 0, 0, 0, time.UTC)
}

func parsePartitionBoundary(value string, datetime bool) (time.Time, error) {
	value = strings.Trim(strings.TrimSpace(value), "'\"")
	layouts := []string{"2006-01-02"}
	if datetime {
		layouts = []string{"2006-01-02 15:04:05", "2006-01-02"}
	}
	for _, layout := range layouts {
		if parsed, err := time.ParseInLocation(layout, value, time.UTC); err == nil {
			return parsed, nil
		}
	}
	return time.Time{}, fmt.Errorf("unsupported partition boundary %q", value)
}

func partitionBoundary(table timePartitionTable, boundary time.Time) string {
	if table.datetime {
		return "'" + boundary.Format("2006-01-02 15:04:05") + "'"
	}
	return "'" + boundary.Format(time.DateOnly) + "'"
}

func isDailyPartitionName(value string) bool {
	if len(value) != len("p20060102") || value[0] != 'p' {
		return false
	}
	for _, char := range value[1:] {
		if char < '0' || char > '9' {
			return false
		}
	}
	return true
}

func quoteIdentifier(value string) string {
	return "`" + strings.ReplaceAll(value, "`", "``") + "`"
}
