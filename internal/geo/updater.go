package geo

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	ipdbSource   = "https://cdn.1008.site/gh/nmgliangwei/qqwry.ipdb@main/"
	ipdbDownload = ipdbSource + "qqwry.ipdb"
	versionLimit = 512
)

var ErrUpdateRunning = errors.New("IPDB update already running")

type updateState struct {
	Path          string     `json:"path"`
	Source        string     `json:"source"`
	IntervalHours int        `json:"interval_hours"`
	NextUpdateAt  *time.Time `json:"next_update_at,omitempty"`
	LastCheckedAt *time.Time `json:"last_checked_at,omitempty"`
	LastUpdatedAt *time.Time `json:"last_updated_at,omitempty"`
	Result        string     `json:"result,omitempty"`
	Error         string     `json:"error,omitempty"`
	Version       string     `json:"version,omitempty"`
	ETag          string     `json:"etag,omitempty"`
	Checksum      string     `json:"checksum,omitempty"`
}

type UpdateStatus struct {
	updateState
	Running   bool       `json:"running"`
	BuildTime *time.Time `json:"build_time,omitempty"`
}

type Updater struct {
	resolver  *IPDBResolver
	statePath string
	client    *http.Client

	mu      sync.Mutex
	state   updateState
	running bool
	wake    chan struct{}
}

func NewUpdater(resolver *IPDBResolver, statePath string) (*Updater, error) {
	u := &Updater{
		resolver: resolver, statePath: statePath, client: &http.Client{Timeout: 90 * time.Second},
		state: updateState{Path: resolver.path, Source: ipdbDownload}, wake: make(chan struct{}, 1),
	}
	data, err := os.ReadFile(statePath)
	if errors.Is(err, os.ErrNotExist) {
		return u, nil
	}
	if err != nil {
		return u, err
	}
	var saved updateState
	if err := json.Unmarshal(data, &saved); err != nil {
		return u, err
	}
	if !ValidUpdateInterval(saved.IntervalHours) {
		return u, errors.New("invalid saved IPDB update interval")
	}
	if saved.Path != resolver.path || saved.Source != ipdbDownload {
		saved = updateState{Path: resolver.path, Source: ipdbDownload, IntervalHours: saved.IntervalHours, NextUpdateAt: saved.NextUpdateAt}
	}
	if saved.IntervalHours == 0 {
		saved.NextUpdateAt = nil
	} else if saved.NextUpdateAt == nil {
		saved.NextUpdateAt = nextUpdate(time.Now(), saved.IntervalHours)
	}
	u.state = saved
	return u, nil
}

func ValidUpdateInterval(hours int) bool {
	return slices.Contains([]int{0, 24, 72, 168}, hours)
}

func (u *Updater) Status() UpdateStatus {
	u.mu.Lock()
	defer u.mu.Unlock()
	status := UpdateStatus{updateState: u.state, Running: u.running}
	if current := u.resolver.db.Load(); current != nil {
		status.BuildTime = &current.builtAt
		if status.Checksum != current.checksum {
			status.Version, status.ETag = "", ""
		}
		status.Checksum = current.checksum
	} else {
		status.Version, status.ETag, status.Checksum = "", "", ""
	}
	return status
}

func (u *Updater) SetInterval(hours int) error {
	if !ValidUpdateInterval(hours) {
		return errors.New("invalid IPDB update interval")
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	state := u.state
	if hours != state.IntervalHours {
		state.IntervalHours = hours
		state.NextUpdateAt = nextUpdate(time.Now(), hours)
	}
	if err := u.save(state); err != nil {
		return err
	}
	u.state = state
	u.notify()
	return nil
}

func (u *Updater) Start() error {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.running {
		return ErrUpdateRunning
	}
	u.running = true
	u.notify()
	return nil
}

func (u *Updater) Run(ctx context.Context) {
	for ctx.Err() == nil {
		u.mu.Lock()
		state := u.state
		now := time.Now()
		if u.running || (state.NextUpdateAt != nil && !state.NextUpdateAt.After(now)) {
			u.running = true
			u.mu.Unlock()
			u.update(ctx, state)
			continue
		}
		u.mu.Unlock()

		var timer *time.Timer
		var due <-chan time.Time
		if state.NextUpdateAt != nil {
			timer = time.NewTimer(state.NextUpdateAt.Sub(now))
			due = timer.C
		}
		select {
		case <-ctx.Done():
		case <-u.wake:
		case <-due:
		}
		if timer != nil {
			timer.Stop()
		}
	}
}

func (u *Updater) update(ctx context.Context, previous updateState) {
	result, err := u.download(ctx, previous)
	now := time.Now().UTC()
	u.mu.Lock()
	defer u.mu.Unlock()
	u.running = false
	if ctx.Err() != nil && err != nil {
		return
	}
	u.state.LastCheckedAt = &now
	u.state.NextUpdateAt = nextUpdate(now, u.state.IntervalHours)
	if err != nil {
		u.state.Result = "failed"
		u.state.Error = err.Error()
		slog.Warn("ipdb update failed", "error", err)
	} else {
		u.state.Result, u.state.Error = result.Result, ""
		u.state.Version, u.state.ETag, u.state.Checksum = result.Version, result.ETag, result.Checksum
		if result.Result == "updated" {
			u.state.LastUpdatedAt = &now
		}
	}
	if err := u.save(u.state); err != nil {
		slog.Warn("save ipdb update status", "error", err)
	}
}

func (u *Updater) download(ctx context.Context, previous updateState) (updateState, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	r := u.resolver
	r.mu.Lock()
	defer r.mu.Unlock()
	current := r.db.Load()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ipdbDownload, nil)
	if err != nil {
		return updateState{}, err
	}
	if current != nil && current.checksum == previous.Checksum && previous.ETag != "" && current.matchesFile(r.path) {
		req.Header.Set("If-None-Match", previous.ETag)
	}
	res, err := u.client.Do(req)
	if err != nil {
		return updateState{}, fmt.Errorf("下载 IP 库失败: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotModified && req.Header.Get("If-None-Match") != "" && current.matchesFile(r.path) {
		previous.Result = "unchanged"
		if previous.Version == "" {
			previous.Version = u.remoteVersion(ctx)
		}
		return previous, nil
	}
	if res.StatusCode != http.StatusOK {
		return updateState{}, fmt.Errorf("下载 IP 库失败（HTTP %d）", res.StatusCode)
	}
	if res.ContentLength > maxIPDBBytes {
		return updateState{}, errors.New("IP 库超过下载大小限制")
	}
	if err := os.MkdirAll(filepath.Dir(r.path), 0o755); err != nil {
		return updateState{}, fmt.Errorf("无法写入 IP 库目录: %w", err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(r.path), ".qqwry-*.tmp")
	if err != nil {
		return updateState{}, fmt.Errorf("无法写入 IP 库目录: %w", err)
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	written, writeErr := io.Copy(tmp, io.LimitReader(res.Body, maxIPDBBytes+1))
	if writeErr != nil {
		return updateState{}, fmt.Errorf("保存下载文件失败: %w", writeErr)
	}
	if written > maxIPDBBytes {
		return updateState{}, errors.New("IP 库超过下载大小限制")
	}
	candidate, err := loadIPDB(tmp.Name())
	if err != nil {
		return updateState{}, fmt.Errorf("下载的 IP 库校验失败: %w", err)
	}
	if current != nil && candidate.builtAt.Before(current.builtAt) {
		return updateState{}, errors.New("下载的 IP 库早于当前版本")
	}
	result := updateState{Result: "unchanged", Checksum: candidate.checksum, ETag: res.Header.Get("ETag"), Version: u.remoteVersion(ctx)}
	if current != nil && current.checksum == candidate.checksum && current.matchesFile(r.path) {
		return result, nil
	}
	if ctx.Err() != nil {
		return updateState{}, ctx.Err()
	}
	if err := tmp.Chmod(0o644); err != nil {
		return updateState{}, fmt.Errorf("无法设置 IP 库权限: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		return updateState{}, fmt.Errorf("保存下载文件失败: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return updateState{}, fmt.Errorf("保存下载文件失败: %w", err)
	}
	if err := os.Rename(tmp.Name(), r.path); err != nil {
		return updateState{}, fmt.Errorf("替换 IP 库失败: %w", err)
	}
	r.db.Store(candidate)
	result.Result = "updated"
	return result, nil
}

func (u *Updater) remoteVersion(ctx context.Context) string {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ipdbSource+"version", nil)
	if err != nil {
		return ""
	}
	res, err := u.client.Do(req)
	if err != nil {
		return ""
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return ""
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, versionLimit+1))
	if err != nil || len(data) > versionLimit {
		return ""
	}
	return strings.TrimSpace(string(data))
}

func (u *Updater) save(state updateState) error {
	data, err := json.Marshal(state)
	if err != nil {
		return err
	}
	dir := filepath.Dir(u.statePath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, ".ipdb-update-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	if _, err := file.Write(data); err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return os.Rename(file.Name(), u.statePath)
}

func (u *Updater) notify() {
	select {
	case u.wake <- struct{}{}:
	default:
	}
}

func nextUpdate(now time.Time, hours int) *time.Time {
	if hours == 0 {
		return nil
	}
	next := now.UTC().Add(time.Duration(hours) * time.Hour)
	return &next
}
