package httpapi

import (
	"strconv"
	"sync"
	"testing"
	"time"
)

// 修复前的固定窗口实现（59edb10），保留用于对比。
type scanWindow struct {
	start time.Time
	count int
}

type scanLimiter struct {
	mu      sync.Mutex
	windows map[string]scanWindow
}

func (l *scanLimiter) Allow(key string, limit int) bool {
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	current := l.windows[key]
	if current.start.IsZero() || now.Sub(current.start) >= time.Minute {
		current = scanWindow{start: now}
	}
	if current.count >= limit {
		l.windows[key] = current
		return false
	}
	current.count++
	l.windows[key] = current
	if len(l.windows) > 100_000 {
		for k, w := range l.windows {
			if now.Sub(w.start) >= time.Minute {
				delete(l.windows, k)
			}
		}
	}
	return true
}

func BenchmarkRateLimiter(b *testing.B) {
	const limit = 1 << 30
	for _, load := range []struct {
		name       string
		population int
		newKeys    bool
	}{
		{"1000-known", 1000, false},
		{"100001-known", 100001, false},
		{"100001-new", 100001, true},
	} {
		for _, version := range []string{"old", "new"} {
			b.Run(load.name+"/"+version, func(b *testing.B) {
				var allow func(string, int) bool
				if version == "old" {
					allow = (&scanLimiter{windows: make(map[string]scanWindow)}).Allow
				} else {
					allow = newRateLimiter().Allow
				}
				for i := 0; i < load.population; i++ {
					allow(strconv.Itoa(i), limit)
				}
				var keys [256]string
				for i := range keys {
					id := i
					if load.newKeys {
						id += load.population
					}
					keys[i] = strconv.Itoa(id)
				}
				allowed := 0
				b.ReportAllocs()
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					if allow(keys[i%len(keys)], limit) {
						allowed++
					}
				}
				b.StopTimer()
				b.ReportMetric(float64(allowed)/float64(b.N), "allowed/op")
			})
		}
	}
}
