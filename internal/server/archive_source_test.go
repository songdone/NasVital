package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"emmcguard/internal/store"
)

func TestDemoAndRealArchivesStaySeparate(t *testing.T) {
	dir := t.TempDir()
	proc, sys := t.TempDir(), t.TempDir()
	if err := os.Mkdir(filepath.Join(sys, "block"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := Config{DataDir: dir, ProcRoot: proc, SysRoot: sys}
	today := time.Now().Local().Format("2006-01-02")
	archive, err := store.OpenDailyIO(dir, 180)
	if err != nil {
		t.Fatal(err)
	}
	archive.SeedDay("sdb", today, 901, 60)
	if err := archive.Flush(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "daily_io.json")
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	cfg.Demo = true
	demo, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	readDaily := func(s *Server) store.DailyIOSummary {
		t.Helper()
		resp := httptest.NewRecorder()
		s.handleDailyIO(resp, httptest.NewRequest(http.MethodGet, "/api/daily-io?device=sdb&days=1", nil))
		var body store.DailyIOSummary
		if err := json.Unmarshal(resp.Body.Bytes(), &body); resp.Code != http.StatusOK || err != nil {
			t.Fatalf("daily response status=%d error=%v", resp.Code, err)
		}
		return body
	}
	simulated := readDaily(demo)
	demo.Close()
	if !simulated.Demo || len(simulated.Days) != 1 || simulated.Days[0].WrittenBytes == 901 {
		t.Fatalf("demo archive read real disk history: %+v", simulated)
	}
	unchanged, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(original, unchanged) {
		t.Fatalf("demo modified real archive, read error=%v", err)
	}

	cfg.Demo = false
	real, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer real.Close()
	collected := readDaily(real)
	if collected.Demo || real.archiveIsolated || len(collected.Days) != 1 || collected.Days[0].WrittenBytes != 901 {
		t.Fatalf("real archive read demo data: %+v", collected)
	}
	if rows := real.writersDaily.TopDate(today, 10); len(rows) != 0 {
		t.Fatalf("real archive read demo writer history: %+v", rows)
	}
}

func TestLegacyDemoArchiveIsPreservedButExcluded(t *testing.T) {
	dir, sys, proc := t.TempDir(), t.TempDir(), t.TempDir()
	if err := os.Mkdir(filepath.Join(sys, "block"), 0o755); err != nil {
		t.Fatal(err)
	}
	archive, err := store.OpenDailyIO(dir, 180)
	if err != nil {
		t.Fatal(err)
	}
	today := time.Now().Local().Format("2006-01-02")
	archive.SeedDay("sda（演示·Z425桥接）", today, 4000, 60)
	archive.SeedDay("sdb", today, 8000, 60)
	if err := archive.Flush(); err != nil {
		t.Fatal(err)
	}
	writers, err := store.OpenWritersDaily(dir, 180)
	if err != nil {
		t.Fatal(err)
	}
	writers.SeedDemo(time.Now())
	s, err := New(Config{DataDir: dir, SysRoot: sys, ProcRoot: proc})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if !s.archiveIsolated || s.dailyIO.HasDevice("sdb") || len(s.writersDaily.TopDate(today, 10)) > 0 {
		t.Fatal("legacy demo archives were admitted into production statistics")
	}
	if !archive.HasDevice("sdb") || len(writers.TopDate(today, 10)) == 0 {
		t.Fatal("test needs legacy demo rows")
	}
	for _, name := range []string{"daily_io.json", "writers_daily.json"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Fatalf("legacy archive was not preserved: %v", err)
		}
	}
}

func TestLegacyMixedDemoArchiveRecoversEMMCDailyHistory(t *testing.T) {
	dir, sys, proc := t.TempDir(), t.TempDir(), t.TempDir()
	if err := os.Mkdir(filepath.Join(sys, "block"), 0o755); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Local()
	oldDate := now.AddDate(0, 0, -3).Format("2006-01-02")
	legacy, err := json.Marshal(map[string][]store.DailyIORecord{
		"mmcblk0（演示数据）": {{Date: oldDate, WrittenBytes: 1850000000, TrackedSecs: 86400}},
		"sda":           {{Date: oldDate, WrittenBytes: 42000000000, TrackedSecs: 86400}},
		"mmcblk0":       {{Date: oldDate, WrittenBytes: 777777, TrackedSecs: 86400}},
	})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "daily_io.json")
	if err := os.WriteFile(path, legacy, 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := Config{DataDir: dir, ProcRoot: proc, SysRoot: sys}
	s, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if !s.archiveIsolated {
		t.Fatal("mixed legacy archive should remain isolated from real collection")
	}
	res := httptest.NewRecorder()
	s.handleDailyIO(res, httptest.NewRequest(http.MethodGet, "/api/daily-io?device=mmcblk0&days=30", nil))
	if res.Code != http.StatusOK {
		t.Fatalf("daily response status=%d", res.Code)
	}
	var summary store.DailyIOSummary
	if err := json.Unmarshal(res.Body.Bytes(), &summary); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, day := range summary.Days {
		if day.Date == oldDate && day.WrittenBytes == 777777 {
			found = true
		}
	}
	if !found {
		t.Fatalf("old real eMMC history was not recovered: %s", res.Body.String())
	}
	if unchanged, err := os.ReadFile(path); err != nil || !bytes.Equal(unchanged, legacy) {
		t.Fatalf("original mixed archive changed, read error=%v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "collected-history", "daily_io.json")); err != nil {
		t.Fatalf("recovered archive was not persisted: %v", err)
	}
}
