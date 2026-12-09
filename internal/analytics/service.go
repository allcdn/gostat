package analytics

import (
	"context"
	"database/sql"
	"math"
	"strings"
	"time"

	"gostat/internal/hotstats"
)

type Store struct {
	db      *sql.DB
	readTx  *sql.Tx
	urlBase string
	hllOnly bool
	hot     hotReader
	cutover *sql.NullTime
}

type hotReader interface {
	ReadRealtime(context.Context, int64, time.Time, time.Time) (hotstats.RealtimeSummary, error)
	ReadRealtimeSessionPage(context.Context, int64, time.Time, time.Time, int, int) (hotstats.RealtimeSessionPage, error)
	ReadSessions(context.Context, int64, time.Time, time.Time, int) ([]hotstats.SessionRow, error)
	ReadVisitsBatch(context.Context, int64, time.Time, time.Time, hotstats.VisitPosition, int, bool) (hotstats.VisitBatch, error)
	ReadRecentSearchPage(context.Context, int64, time.Time, time.Time, hotstats.VisitPosition, int, int, func([]hotstats.SessionRow) []hotstats.SessionRow) (hotstats.RecentSearchPage, error)
	ReadSpider(context.Context, int64, time.Time, time.Time) ([]hotstats.SpiderRow, error)
	ReadVisitorDays(context.Context, int64, time.Time, time.Time) (map[string]hotstats.VisitorDay, error)
	CountSessions(context.Context, int64, time.Time, time.Time) (int64, error)
	ReadHLLRange(context.Context, int64, time.Time, time.Time, string) (int64, int64, error)
	ReadSiteAggregateRange(context.Context, int64, time.Time, time.Time, string, string) (hotstats.AggregateRange, error)
	EvictedKeys(context.Context) (uint64, error)
}

type queryReader interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func (s *Store) reader() queryReader {
	if s.readTx != nil {
		return s.readTx
	}
	return s.db
}

func (s *Store) readSnapshot(ctx context.Context) (*Store, func(), error) {
	if s.readTx != nil {
		return s, func() {}, nil
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return nil, nil, err
	}
	view := *s
	view.readTx = tx
	return &view, func() { _ = tx.Rollback() }, nil
}

func NewWithBaseURL(db *sql.DB, baseURL string) *Store {
	return &Store{db: db, urlBase: strings.TrimRight(strings.TrimSpace(baseURL), "/")}
}

func (s *Store) WithBaseURL(baseURL string) *Store {
	if s == nil {
		return s
	}
	copy := *s
	copy.urlBase = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	return &copy
}

// EnableHLLOnly 用于 Redis 热聚合模式：不再读取逐访客身份事实，跨日唯一数从每日草图合并。
func (s *Store) EnableHLLOnly() *Store {
	if s != nil {
		s.hllOnly = true
	}
	return s
}

func (s *Store) WithHotReader(reader hotReader) *Store {
	if s != nil {
		s.hot = reader
	}
	return s
}

type Range struct {
	Start time.Time
	End   time.Time
}

// ReportSummary 是与控制台相同筛选周期的导出视图。
func (s *Store) ReportSummary(ctx context.Context, filter Filter) (Summary, error) {
	s, r, release, err := s.resolveReport(ctx, filter, false)
	if err != nil {
		return Summary{}, err
	}
	defer release()
	filters, err := activeDimensionFilters(filter)
	if err != nil {
		return Summary{}, err
	}
	return s.scopedSummary(ctx, r, r.StartAt, r.EndAt, filters, true)
}

func round2(v float64) float64 { return math.Round(v*100) / 100 }
func round3(v float64) float64 { return math.Round(v*1000) / 1000 }
