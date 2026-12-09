package hotstats

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
)

// VisitorCohortDimension 区别于不能证明首次时间的旧 visitor_type 日桶。
const VisitorCohortDimension = "visitor_type_v2"

var cohortHashes = [2]string{fmt.Sprintf("%x", sha256.Sum256([]byte("new"))), fmt.Sprintf("%x", sha256.Sum256([]byte("old")))}

type VisitorGroup struct{ PV, UV, IP, Visits int64 }

type VisitorDay struct {
	PV, UV, IP, Visits int64
	Groups             [2]VisitorGroup // 依次为本地日的新访客、老访客。
}

func (d VisitorDay) Classified() bool {
	for _, g := range d.Groups {
		if g.PV < 0 || (g.PV > 0) != (g.UV > 0) || g.Visits > g.PV {
			return false
		}
	}
	return d.PV > 0 && d.Groups[0].PV+d.Groups[1].PV == d.PV
}

// ReadVisitorDays 只为仍有热流量的日期读取分组，使用同一次 Redis 事务核对 PV 覆盖。
func (s *Store) ReadVisitorDays(ctx context.Context, id int64, start, end time.Time) (map[string]VisitorDay, error) {
	if s == nil || s.client == nil {
		return nil, errors.New("hotstats client is nil")
	}
	if end.After(start.AddDate(0, 0, 366)) {
		return nil, errors.New("visitor date range exceeds limit")
	}
	site := strconv.FormatInt(id, 10)
	pipe := s.client.Pipeline()
	hot := map[string]*redis.IntCmd{}
	for day := start; day.Before(end); day = day.AddDate(0, 0, 1) {
		date := day.Format(time.DateOnly)
		hot[date] = pipe.Exists(ctx, s.key("agg", "day", site, date))
	}
	if _, err := pipe.Exec(ctx); err != nil {
		return nil, err
	}
	out := make(map[string]VisitorDay)
	for date, exists := range hot {
		if exists.Val() == 0 {
			continue
		}
		p := s.client.TxPipeline()
		total := p.HGet(ctx, s.key("agg", "day", site, date), "pv")
		visits := p.HGet(ctx, s.key("agg", "day", site, date), "visits")
		siteIP := p.PFCount(ctx, s.key("hll", site, date, "i", "site"))
		siteUV := p.PFCount(ctx, s.key("hll", site, date, "v", "site"))
		var vals [2]*redis.SliceCmd
		var uv, ip [2]*redis.IntCmd
		for i, hash := range cohortHashes {
			vals[i] = p.HMGet(ctx, s.key("agg", "dim", site, date, VisitorCohortDimension, hash), "pv", "visits")
			uv[i] = p.PFCount(ctx, s.key("hll", site, date, "v", "dim", VisitorCohortDimension, hash))
			ip[i] = p.PFCount(ctx, s.key("hll", site, date, "i", "dim", VisitorCohortDimension, hash))
		}
		if _, err := p.Exec(ctx); err != nil && !errors.Is(err, redis.Nil) {
			return nil, err
		}
		if errors.Is(total.Err(), redis.Nil) {
			continue
		}
		pv, err := total.Int64()
		if err != nil {
			return nil, err
		}
		d := VisitorDay{PV: pv, UV: siteUV.Val(), IP: siteIP.Val()}
		if visits.Err() == nil {
			d.Visits, err = visits.Int64()
			if err != nil {
				return nil, err
			}
		}
		for i, cmd := range vals {
			g := VisitorGroup{UV: uv[i].Val(), IP: ip[i].Val()}
			for j, dst := range []*int64{&g.PV, &g.Visits} {
				if v := cmd.Val()[j]; v != nil {
					*dst, err = strconv.ParseInt(fmt.Sprint(v), 10, 64)
					if err != nil {
						return nil, err
					}
				}
			}
			d.Groups[i] = g
		}
		out[date] = d
	}
	return out, nil
}
