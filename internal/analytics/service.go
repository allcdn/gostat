package analytics

import (
	"context"
	"database/sql"
	"math"
	"strings"
	"time"
)

type Store struct {
	db      *sql.DB
	readTx  *sql.Tx
	urlBase string
	cutover *sql.NullTime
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
