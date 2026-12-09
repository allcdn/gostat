//go:build integration

package httpapi

import (
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"gostat/internal/analytics"
)

func TestLegacyDetailPageAPI(t *testing.T) {
	db, _ := bootstrapTestStore(t)
	handler, session := reportTestSession(t, db)
	ctx := t.Context()
	if _, err := db.DB().ExecContext(ctx, "UPDATE sites SET timezone='UTC' WHERE id=1"); err != nil {
		t.Fatal(err)
	}
	day := time.Now().UTC().Truncate(24 * time.Hour)
	at := day.Add(time.Hour)
	other, err := db.CreateSite(ctx, 1, "other", "other.test", "UTC", strings.Repeat("d", 32))
	if err != nil {
		t.Fatal(err)
	}
	ids := make(map[string]string)
	add := func(site int64, key, device string, start, last time.Time, robot bool) {
		t.Helper()
		r, err := db.DB().ExecContext(ctx, `INSERT INTO sessions(site_id,session_key,visitor_key,started_at,last_seen_at,
			entry_path,source_type,entry_source_type,entry_search_keyword,device,is_robot,ip_hash,ip_version)
			VALUES(?,?,?,?,?,'/entry','search','search','query',?,?,'ip',4)`, site, key, key, start, last, device, robot)
		if err != nil {
			t.Fatal(err)
		}
		id, err := r.LastInsertId()
		if err != nil {
			t.Fatal(err)
		}
		ids[key] = strconv.FormatInt(id, 10)
	}
	for _, key := range []string{"a", "b", "c", "d", "e", "f"} {
		device, last := "mobile", at
		if key == "b" || key == "e" {
			device = "desktop"
		}
		if key == "a" {
			last = at.Add(time.Minute)
		}
		add(1, key, device, at, last, false)
	}
	add(1, "start", "mobile", day, day, false)
	add(1, "before", "mobile", day.Add(-time.Millisecond), at, false)
	add(1, "end", "mobile", day.AddDate(0, 0, 1), day.AddDate(0, 0, 1), false)
	add(1, "robot", "mobile", at, at, true)
	add(other.ID, "foreign", "mobile", at, at, false)
	get := func(kind, device, cursor string, page int, status int) analytics.Report {
		t.Helper()
		q := url.Values{"site_id": {"1"}, "start": {day.Format(time.DateOnly)}, "end": {day.Format(time.DateOnly)}, "page_size": {"2"}, "device": {device}, "page": {strconv.Itoa(page)}}
		if cursor != "" {
			q.Set("cursor", cursor)
		}
		res := adminRequest(handler, http.MethodGet, "/api/admin/v2/report/"+kind+"?"+q.Encode(), session, "", false)
		if res.Code != status {
			t.Fatalf("%s page %d: HTTP %d, want %d; body=%s", kind, page, res.Code, status, res.Body)
		}
		var out analytics.Report
		if status == http.StatusOK {
			if err := json.Unmarshal(res.Body.Bytes(), &out); err != nil {
				t.Fatal(err)
			}
		} else {
			var body struct {
				Error string `json:"error"`
			}
			if err := json.Unmarshal(res.Body.Bytes(), &body); err != nil || body.Error != "page_seek_unavailable" {
				t.Fatalf("%s seek error: %q, %v", kind, body.Error, err)
			}
		}
		return out
	}
	check := func(r analytics.Report, keys []string) {
		t.Helper()
		var got, want []string
		for _, row := range r.Rows {
			got = append(got, row.Key)
		}
		for _, key := range keys {
			want = append(want, ids[key])
		}
		if !slices.Equal(got, want) || (len(want) == 0) != (r.CurrentCursor == "") {
			t.Fatalf("%s got %v, want %v, current=%t", r.Type, got, want, r.CurrentCursor != "")
		}
	}
	var saved []analytics.Report
	for _, tc := range []struct{ kind, device, order string }{
		{"visits", "", "a f e d c b start"}, {"recent_search", "", "f e d c b a start"},
		{"visits", "mobile", "a f d c start"}, {"recent_search", "mobile", "f d c a start"},
	} {
		keys, previous := strings.Fields(tc.order), ""
		for offset := 0; offset < len(keys); offset += 2 {
			want := keys[offset:min(offset+2, len(keys))]
			jump := get(tc.kind, tc.device, "", 1+offset/2, http.StatusOK)
			check(jump, want)
			if (jump.NextCursor != "") != (offset+2 < len(keys)) {
				t.Fatalf("%s offset %d: wrong next cursor", tc.kind, offset)
			}
			if previous != "" {
				check(get(tc.kind, tc.device, previous, 501, http.StatusOK), want)
			}
			check(get(tc.kind, tc.device, jump.CurrentCursor, 501, http.StatusOK), want)
			if offset == 2 && tc.device == "mobile" {
				saved = append(saved, jump)
			}
			previous = jump.NextCursor
		}
		check(get(tc.kind, tc.device, "", 12, http.StatusOK), nil)
	}
	add(1, "new", "mobile", at, at, false)
	for _, jump := range saved {
		again := get(jump.Type, "mobile", jump.CurrentCursor, 9, http.StatusOK)
		if again.NextCursor != jump.NextCursor || again.CurrentCursor != jump.CurrentCursor || !slices.EqualFunc(again.Rows, jump.Rows, func(a, b analytics.ReportRow) bool { return a.Key == b.Key }) {
			t.Fatalf("%s current cursor shifted after insert", jump.Type)
		}
	}
	// 大量较新记录不符合筛选条件，MariaDB 可能只给警告而不报告查询错误。
	_, err = db.DB().ExecContext(ctx, `INSERT INTO sessions(site_id,session_key,visitor_key,started_at,last_seen_at,entry_path,
		source_type,entry_source_type,entry_search_keyword,device,ip_hash,ip_version)
		SELECT 1,CONCAT('bulk-',seq),CONCAT('v-',seq),?,?,'/bulk','search','search','query','desktop','ip',4 FROM seq_1_to_10001`,
		at.Add(time.Hour), at.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"visits", "recent_search"} {
		get(kind, "mobile", "", 2, http.StatusUnprocessableEntity)
	}
}
