package analytics

import (
	"context"
	"time"

	"gostat/internal/hotstats"
)

// readHotCard 只接受带完整会话质量标记的 Redis 聚合快照。
// Redis 不可用、旧版热键或字段不完整时返回 unavailable，不把零值当作跳出率。
func (s *Store) readHotCard(ctx context.Context, siteID int64, start, end time.Time, granularity string) (hotstats.AggregateRange, bool) {
	if s == nil || s.hot == nil || !end.After(start) {
		return hotstats.AggregateRange{}, false
	}
	value, err := s.hot.ReadSiteAggregateRange(ctx, siteID, start, end, start.Location().String(), granularity)
	if err != nil || !value.CardAvailable || value.CardSessions <= 0 || value.CardSessions != value.Visits ||
		value.PV <= 0 || value.UV <= 0 || value.IP <= 0 || value.Visits <= 0 {
		return hotstats.AggregateRange{}, false
	}
	return value, true
}

// applyHotCohort 用 Redis 当日新老访客分组补全概况卡。分组与日 PV 不一致时保持原值，不用 0 冒充。
func (s *Store) applyHotCohort(ctx context.Context, out *Summary, siteID int64, start, end time.Time) {
	if s == nil || s.hot == nil || out == nil || !end.After(start) || end.After(start.AddDate(0, 0, 1)) {
		return
	}
	days, err := s.hot.ReadVisitorDays(ctx, siteID, start, start.AddDate(0, 0, 1))
	if err != nil {
		return
	}
	day, ok := days[start.Format(dateLayout)]
	if !ok || !day.Classified() {
		return
	}
	out.NewVisitors, out.OldVisitors = day.Groups[0].UV, day.Groups[1].UV
}

func applyHotCard(out *Summary, value hotstats.AggregateRange) {
	if out == nil || value.CardSessions <= 0 {
		return
	}
	out.Sessions = value.CardSessions
	out.BounceRateAvailable = true
	out.BounceRate = bounceRate(value.CardBounces, value.CardSessions)
	out.AvgDuration = averageDuration(value.CardDurationMS, value.CardClosed)
	out.AvgDurationAvailable = value.CardClosed > 0
}
