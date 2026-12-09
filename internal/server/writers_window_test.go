package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"emmcguard/internal/iotop"
	"emmcguard/internal/store"
)

func TestWritersWindowHistoryUsesOnlyMeasuredIntervals(t *testing.T) {
	dir := t.TempDir()
	window, err := store.OpenWriterWindow(dir)
	if err != nil {
		t.Fatal(err)
	}
	daily, err := store.OpenWritersDaily(dir, 180)
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{writersDaily: daily, writersWindow: window, iotopSampler: iotop.NewSampler()}
	now := time.Now()
	s.writersDaily.RecordDeltas(now.Add(-24*time.Hour), []store.WriterDelta{{
		Key: "writer|", Name: "writer", Target: "sysdisk", Command: "saved legacy command", BootTotal: 100_000, DeltaBytes: 21,
	}})
	s.recordWriterWindow(iotop.Snapshot{GeneratedAt: now.Add(-30 * time.Second), MeasuredSince: now.Add(-90 * time.Second)}, []iotop.ProcDelta{{
		Key: "writer|", Name: "writer", Category: "app", Target: "sysdisk", Command: "live command", ActiveFiles: []string{"/var/log/live"}, BootTotal: 100_000, DeltaBytes: 40, MeasuredBytes: 78, ScopeHint: "datadisk", ScopeUnknown: true,
	}, {Name: "legacy-only", BootTotal: 100_000, DeltaBytes: 80}})
	get := func(query string) *httptest.ResponseRecorder {
		t.Helper()
		rec := httptest.NewRecorder()
		s.handleWriters(rec, httptest.NewRequest(http.MethodGet, "/api/writers?"+query, nil))
		return rec
	}
	for _, period := range []string{"today", "24h", "7d", "30d"} {
		rec := get("period=" + period)
		var snap iotop.Snapshot
		if err := json.Unmarshal(rec.Body.Bytes(), &snap); err != nil || rec.Code != http.StatusOK || snap.Period != period || snap.PeriodLabel == "" {
			t.Fatalf("period %s status = %d, err = %v, payload = %s", period, rec.Code, err, rec.Body)
		}
		if period == "today" && now.Add(-90*time.Second).Local().Format(time.DateOnly) != now.Local().Format(time.DateOnly) {
			continue // the store test verifies windows at an explicit midnight
		}
		if !snap.Available || snap.TrackedSeconds == nil || *snap.TrackedSeconds != 60 || len(snap.Writers) != 1 || len(snap.Mounts) != 0 || len(snap.AllMounts) != 0 {
			t.Fatalf("snapshot = %+v", snap)
		}
		writer := snap.Writers[0]
		if writer.Name != "writer" || writer.PeriodWriteBytes != 78 || writer.ScopeHint != "datadisk" || !writer.ScopeUnknown || writer.Command != "" || len(writer.ActiveFiles) != 0 || writer.TotalWriteBytes != 0 || writer.PID != 0 || writer.WriteBytesPerSec != 0 {
			t.Fatalf("writer = %+v", writer)
		}
	}
	if s.lastWritersHit.Load() != 0 || !s.iotopSampler.Last().GeneratedAt.IsZero() {
		t.Fatal("historical request started a live scan")
	}
	date := now.Add(-24 * time.Hour).Local().Format(time.DateOnly)
	for _, query := range []string{"period=24h&date=" + date, "period=live&date=" + date, "date=" + date, "period=24h&period=date"} {
		if rec := get(query); rec.Code != http.StatusBadRequest {
			t.Fatalf("ambiguous period query %s returned %d", query, rec.Code)
		}
	}
	if rec := get("period=date&date=" + date); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "saved legacy command") {
		t.Fatalf("saved date = %d %s", rec.Code, rec.Body)
	}
}

func TestWriterScopeLeadersSurviveCrowdingAndRestart(t *testing.T) {
	for _, dominant := range []struct {
		name, hint, group string
		partial           bool
	}{
		{"mixed", "mixed", "mixed", false},
		{"partial", "sysdisk", "unknown", true},
	} {
		t.Run(dominant.name, func(t *testing.T) {
			dir := t.TempDir()
			openStores := func() *Server {
				t.Helper()
				window, err := store.OpenWriterWindow(dir)
				if err != nil {
					t.Fatal(err)
				}
				daily, err := store.OpenWritersDaily(dir, 30)
				if err != nil {
					t.Fatal(err)
				}
				return &Server{writersDaily: daily, writersWindow: window}
			}
			s := openStores()
			var windowRows []iotop.ProcDelta
			var dailyRows []store.WriterDelta
			add := func(name, hint string, partial bool, bytes uint64) {
				windowRows = append(windowRows, iotop.ProcDelta{Name: name, ScopeHint: hint, ScopeUnknown: partial, MeasuredBytes: bytes})
				dailyRows = append(dailyRows, store.WriterDelta{Key: name + "|", Name: name, DateTarget: hint, DateUnknown: partial, DeltaBytes: bytes})
			}
			for i := range 140 {
				add(fmt.Sprintf("dominant-%03d", i), dominant.hint, dominant.partial, 1000-uint64(i))
			}
			for i := range 10 {
				add(fmt.Sprintf("system-%03d", i), "sysdisk", false, 100-uint64(i))
				add(fmt.Sprintf("data-%03d", i), "datadisk", false, 100-uint64(i))
				add(fmt.Sprintf("mixed-%03d", i), "mixed", false, 100-uint64(i))
				add(fmt.Sprintf("unknown-%03d", i), "datadisk", true, 100-uint64(i))
			}
			now := time.Now()
			start := now.Add(-time.Hour).Truncate(5 * time.Minute)
			s.recordWriterWindow(iotop.Snapshot{MeasuredSince: start, GeneratedAt: start.Add(time.Minute)}, windowRows)
			date := now.AddDate(0, 0, -1)
			s.writersDaily.RecordDeltas(date, dailyRows)
			if err := s.writersWindow.Flush(now); err != nil {
				t.Fatal(err)
			}
			if err := s.writersDaily.Flush(); err != nil {
				t.Fatal(err)
			}
			s = openStores()
			for _, query := range []string{"period=24h", "period=date&date=" + date.Local().Format(time.DateOnly)} {
				rec := httptest.NewRecorder()
				s.handleWriters(rec, httptest.NewRequest(http.MethodGet, "/api/writers?"+query, nil))
				var snap iotop.Snapshot
				if err := json.Unmarshal(rec.Body.Bytes(), &snap); err != nil || rec.Code != http.StatusOK || !snap.Available {
					t.Fatalf("%s: status %d, error %v, body %s", query, rec.Code, err, rec.Body)
				}
				if query == "period=24h" && !snap.RankingTruncated {
					t.Fatal("window did not exercise bucket truncation")
				}
				if len(snap.Writers) == 0 || snap.Writers[0].Name != "dominant-000" {
					t.Fatalf("%s: overall ranking lost the largest writer", query)
				}
				groups := make(map[string][]string)
				for _, w := range snap.Writers {
					group := w.ScopeHint
					if w.ScopeUnknown {
						group = "unknown"
					}
					groups[group] = append(groups[group], w.Name)
				}
				for group, prefix := range map[string]string{"sysdisk": "system", "datadisk": "data", "mixed": "mixed", "unknown": "unknown"} {
					if group == dominant.group {
						prefix = "dominant"
					}
					rows := groups[group]
					if len(rows) < 10 || rows[0] != prefix+"-000" || rows[9] != prefix+"-009" {
						t.Fatalf("%s: %s filter lost its leaders: %v", query, group, rows)
					}
				}
			}
		})
	}
}

func TestWriterWindowsDemoIsDeterministic(t *testing.T) {
	s := &Server{cfg: Config{Demo: true}}
	now := time.Date(2026, 12, 5, 12, 30, 0, 0, time.Local)
	get := func(period string) iotop.Snapshot {
		t.Helper()
		rec := httptest.NewRecorder()
		s.handleWritersWindow(rec, period, now)
		var snap iotop.Snapshot
		if err := json.Unmarshal(rec.Body.Bytes(), &snap); err != nil || rec.Code != http.StatusOK || !snap.Demo || len(snap.Writers) == 0 {
			t.Fatalf("demo response = %d %+v (%v)", rec.Code, snap, err)
		}
		return snap
	}
	day, week := get("24h"), get("7d")
	if day.Writers[0].PeriodWriteBytes*7 != week.Writers[0].PeriodWriteBytes || day.Writers[0].PeriodWriteBytes != get("24h").Writers[0].PeriodWriteBytes {
		t.Fatalf("demo values do not follow period: %+v %+v", day, week)
	}
}
