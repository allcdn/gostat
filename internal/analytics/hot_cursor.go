package analytics

import (
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"
)

// 显式页码要求精确定位；旧游标沿用各自存储的排他边界。
type detailPage struct {
	limit, offset int
	cursor        string
	inclusive     bool
	seek          bool
}

func parseDetailPage(kind string, f Filter) (detailPage, error) {
	p := detailPage{cursor: f.Cursor, seek: f.Cursor == "" && f.Page > 0}
	if f.Cursor != "" {
		f.Page = 1
	}
	var err error
	p.limit, p.offset, err = normalizePagination(f)
	if err != nil {
		return p, err
	}
	if len(p.cursor) > 512 {
		return p, ErrInvalidFilter
	}
	if payload, ok := strings.CutPrefix(p.cursor, "at."+kind+"."); ok {
		ordinal, token, ok := strings.Cut(payload, ".")
		offset, err := strconv.Atoi(ordinal)
		if !ok || token == "" || err != nil || offset < 0 || offset > MaxReportPage*MaxPageSize {
			return p, ErrInvalidFilter
		}
		p.inclusive, p.offset, p.cursor = true, offset, token
	}
	return p, nil
}

func (p detailPage) current(kind, token string) string {
	return "at." + kind + "." + strconv.Itoa(p.offset) + "." + token
}

func (p detailPage) skip() int {
	if p.seek {
		return p.offset
	}
	return 0
}

func (p detailPage) sqlBoundary(column string) (string, []any, error) {
	if p.cursor == "" {
		return "", nil, nil
	}
	at, id, err := decodeVisitCursor(p.cursor)
	if err != nil {
		return "", nil, err
	}
	op := "<"
	if p.inclusive {
		op = "<="
	}
	return " AND (" + column + "<? OR (" + column + "=? AND s.id" + op + "?))", []any{at, at, id}, nil
}

func (p detailPage) boundSQL(query string) string {
	if p.seek {
		return query + " ROWS EXAMINED " + strconv.Itoa(hotDetailScanLimit)
	}
	return query
}

// MariaDB 超过扫描上限时可以返回部分行和警告；必须在同一连接上紧接着检查。
func (p detailPage) checkSQL(ctx context.Context, s *Store, readErr error) error {
	if !p.seek {
		return readErr
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if readErr != nil && !errors.Is(readErr, sql.ErrNoRows) {
		// 排序中断直接返回 1028，其他排序错误仍须按数据库故障处理。
		var dbErr *mysql.MySQLError
		if errors.As(readErr, &dbErr) && (dbErr.Number == 1931 || (dbErr.Number == 1028 && strings.Contains(dbErr.Message, "LIMIT ROWS EXAMINED"))) {
			return ErrPageSeekUnavailable
		}
		return readErr
	}
	var warnings int
	if err := s.readTx.QueryRowContext(ctx, "SHOW COUNT(*) WARNINGS").Scan(&warnings); err != nil {
		return err
	}
	if warnings != 0 {
		return ErrPageSeekUnavailable
	}
	return readErr
}

// 热索引按毫秒和会话键排序；类型前缀使不同报表和旧 SQL 游标不能混用。
func encodeHotCursor(kind string, at time.Time, key string) string {
	return base64.RawURLEncoding.EncodeToString([]byte("hot:" + kind + "|" + strconv.FormatInt(at.UnixMilli(), 10) + "|" + key))
}

func decodeHotCursor(kind, token string) (time.Time, string, error) {
	invalid := fmt.Errorf("%w: invalid hot cursor", ErrInvalidFilter)
	if len(token) > 512 {
		return time.Time{}, "", invalid
	}
	payload, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		return time.Time{}, "", invalid
	}
	value, ok := strings.CutPrefix(string(payload), "hot:"+kind+"|")
	stamp, key, split := strings.Cut(value, "|")
	if !ok || !split || len(key) == 0 || len(key) > 128 {
		return time.Time{}, "", invalid
	}
	for _, c := range key {
		if c < '!' || c > '~' || c == '|' {
			return time.Time{}, "", invalid
		}
	}
	ms, err := strconv.ParseInt(stamp, 10, 64)
	at := time.UnixMilli(ms).UTC()
	if err != nil || at.Year() < 1 || at.Year() > 9999 {
		return time.Time{}, "", invalid
	}
	return at, key, nil
}
