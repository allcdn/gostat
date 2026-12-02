package geo

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestUpdateReplacesValidatedDatabaseAndKeepsItOnFailure(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "qqwry.ipdb")
	r := New(path)
	u, err := NewUpdater(r, filepath.Join(dir, "schedule.json"))
	if err != nil {
		t.Fatal(err)
	}
	fixture := ipdbFixture(t)
	u.client.Transport = transportFunc(func(req *http.Request) (*http.Response, error) {
		if strings.HasSuffix(req.URL.Path, "/version") {
			return testResponse(http.StatusOK, []byte("2026-12-02\n")), nil
		}
		if req.Header.Get("If-None-Match") != "fixture" {
			return testResponse(http.StatusOK, fixture), nil
		}
		return testResponse(http.StatusNotModified, nil), nil
	})
	if err := u.SetInterval(24); err != nil {
		t.Fatal(err)
	}
	if err := u.Start(); err != nil {
		t.Fatal(err)
	}
	if err := u.Start(); !errors.Is(err, ErrUpdateRunning) {
		t.Fatalf("parallel update error = %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		u.Run(ctx)
	}()
	t.Cleanup(func() { cancel(); <-done })
	status := waitForUpdate(t, u, "updated")
	if status.Version != "2026-12-02" || status.Checksum == "" || status.NextUpdateAt == nil {
		t.Fatalf("incomplete update status: %+v", status)
	}
	for _, address := range []string{"114.114.114.114", "2400:3200::1"} {
		if got := r.Lookup(netip.MustParseAddr(address)); got.Country != "Fixture" {
			t.Fatalf("%s did not use the updated database: %+v", address, got)
		}
	}
	if err := u.Start(); err != nil {
		t.Fatal(err)
	}
	waitForUpdate(t, u, "unchanged")
	cancel()
	<-done

	// A restart must preserve the schedule and run an update that became due while offline.
	u.state.NextUpdateAt = nextUpdate(time.Now().Add(-25*time.Hour), 24)
	if err := u.save(u.state); err != nil {
		t.Fatal(err)
	}
	restarted, err := NewUpdater(r, u.statePath)
	if err != nil || restarted.Status().IntervalHours != 24 {
		t.Fatalf("restart lost the update schedule: %v", err)
	}
	restarted.client.Transport = transportFunc(func(*http.Request) (*http.Response, error) {
		return testResponse(http.StatusOK, []byte("invalid IPDB")), nil
	})
	restartCtx, stop := context.WithCancel(context.Background())
	restartDone := make(chan struct{})
	go func() {
		defer close(restartDone)
		restarted.Run(restartCtx)
	}()
	t.Cleanup(func() { stop(); <-restartDone })
	failed := waitForUpdate(t, restarted, "failed")
	if failed.Error == "" || failed.Checksum != status.Checksum || failed.LastUpdatedAt == nil || failed.NextUpdateAt == nil {
		t.Fatalf("invalid failure status: %+v", failed)
	}
	disk, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(disk, fixture) {
		t.Fatalf("failed update changed the active file: %v", err)
	}
	if err := restarted.SetInterval(0); err != nil || restarted.Status().NextUpdateAt != nil {
		t.Fatalf("failed to disable automatic updates: %v", err)
	}
}

func waitForUpdate(t *testing.T, u *Updater, result string) UpdateStatus {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		status := u.Status()
		if !status.Running && status.Result == result {
			return status
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %q, last status %+v", result, u.Status())
	return UpdateStatus{}
}

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func testResponse(status int, body []byte) *http.Response {
	return &http.Response{StatusCode: status, Body: io.NopCloser(bytes.NewReader(body)), Header: http.Header{"Etag": {"fixture"}}}
}

func ipdbFixture(t *testing.T) []byte {
	t.Helper()
	record := []byte("Fixture\tRegion\tCity\tDistrict\towner\tisp\tCN\tAS")
	fields := []string{"country_name", "region_name", "city_name", "district_name", "owner_domain", "isp_domain", "country_code", "continent_code"}
	meta, err := json.Marshal(map[string]any{
		"build": 1796140800, "ip_version": 3, "languages": map[string]int{"CN": 0},
		"node_count": 1, "total_size": 11 + len(record), "fields": fields,
	})
	if err != nil {
		t.Fatal(err)
	}
	data := binary.BigEndian.AppendUint32(nil, uint32(len(meta)))
	data = append(data, meta...)
	// The single trie node routes both branches to the same dual-stack record.
	data = binary.BigEndian.AppendUint32(data, 2)
	data = binary.BigEndian.AppendUint32(data, 2)
	data = append(data, 0)
	data = binary.BigEndian.AppendUint16(data, uint16(len(record)))
	return append(data, record...)
}
