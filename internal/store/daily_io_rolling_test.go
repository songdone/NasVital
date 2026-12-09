package store

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"emmcguard/internal/diskstats"
)

func TestDailyIORolling24hUsesOnlyObservedIntervals(t *testing.T) {
	s, err := OpenDailyIO(t.TempDir(), 90)
	if err != nil {
		t.Fatal(err)
	}
	local := time.Now().Local()
	midnight := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, time.Local)
	now := midnight.Add(40 * time.Second)
	cutoff := now.Add(-24 * time.Hour)
	disk := diskstats.DiskMetadata{Identity: "disk-a", Epoch: diskstats.CounterEpoch{Boot: "boot", DiskSequence: 1}}

	s.RecordDisk("sda", disk, 900, 10, cutoff.Add(-10*time.Second))
	s.RecordDisk("sda", disk, 1000, 10, cutoff.Add(5*time.Second))
	s.RecordDisk("sda", disk, 1100, 10, cutoff.Add(15*time.Second))
	s.RecordDisk("sda", disk, 1250, 10, cutoff.Add(25*time.Second))
	s.RecordDisk("sda", disk, 50_000, 10, midnight.Add(-5*time.Second))
	s.RecordDisk("sda", disk, 50_300, 10, midnight.Add(5*time.Second))
	s.RecordDisk("sda", disk, 50_300, 10, midnight.Add(15*time.Second))
	s.RecordDisk("sda", disk, 50_500, 40, midnight.Add(35*time.Second))

	got := s.summaryAt("sda", 1, now, nil)
	if got.TodayWrittenBytes != 200 || got.TodayTrackedSeconds != 30 {
		t.Fatalf("calendar day must exclude the midnight-crossing delta and use actual elapsed time: %+v", got)
	}
	if got.Rolling24hWrittenBytes != 650 || got.Rolling24hTrackedSeconds != 50 {
		t.Fatalf("want 650 bytes over 50 observed seconds, got %+v", got)
	}
}

func TestDailyIORolling24hStartsWithNewSamples(t *testing.T) {
	dir := t.TempDir()
	local := time.Now().Local()
	now := time.Date(local.Year(), local.Month(), local.Day(), 12, 0, 0, 0, time.Local)
	beforeUpgrade := now.Add(-10 * time.Second)
	disk := diskstats.DiskMetadata{Identity: "disk-a", Epoch: diskstats.CounterEpoch{Boot: "boot", DiskSequence: 1}}
	legacy, err := json.Marshal(dailyIOFile{
		Version: 1,
		Series: map[string][]DailyIORecord{"disk:disk-a": {{
			Date: now.Format(time.DateOnly), WrittenBytes: 700, TrackedSecs: 100,
			HasBaseline: true, LastRawBytes: 1000, LastSampleAt: &beforeUpgrade, CounterEpoch: &disk.Epoch,
		}}},
		Bindings: map[string]diskHistoryBinding{"sda": {Series: "disk:disk-a"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "daily_io.json"), legacy, 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := OpenDailyIO(dir, 90)
	if err != nil {
		t.Fatal(err)
	}
	s.RecordDisk("sda", disk, 1100, 10, now)
	if got := s.summaryAt("sda", 2, now, nil); got.TodayWrittenBytes != 800 || got.Rolling24hWrittenBytes != 0 || got.Rolling24hTrackedSeconds != 0 {
		t.Fatalf("upgrade must keep the daily delta without backfilling rolling history: %+v", got)
	}
	s.RecordDisk("sda", disk, 1200, 10, now.Add(10*time.Second))
	if got := s.summaryAt("sda", 2, now.Add(10*time.Second), nil); got.Rolling24hWrittenBytes != 100 || got.Rolling24hTrackedSeconds != 10 {
		t.Fatalf("rolling history must begin with the first pair of new samples: %+v", got)
	}
}

func TestDailyIORolling24hPersistsAndFollowsTheDisk(t *testing.T) {
	dir := t.TempDir()
	s, err := OpenDailyIO(dir, 90)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().Truncate(time.Second).Add(-time.Minute)
	diskA := diskstats.DiskMetadata{Identity: "disk-a", Epoch: diskstats.CounterEpoch{Boot: "boot", DiskSequence: 1, DeviceNumber: "8:0"}}
	diskB := diskstats.DiskMetadata{Identity: "disk-b", Epoch: diskstats.CounterEpoch{Boot: "boot", DiskSequence: 2, DeviceNumber: "8:0"}}
	s.RecordDisk("sda", diskA, 1000, 5, now)
	s.RecordDisk("sda", diskA, 1100, 5, now.Add(5*time.Second))
	if err := s.Flush(); err != nil {
		t.Fatal(err)
	}
	s, err = OpenDailyIO(dir, 90)
	if err != nil {
		t.Fatal(err)
	}

	s.RecordDisk("sda", diskA, 1250, 5, now.Add(10*time.Second))
	s.RecordDisk("sda", diskB, 14_000, 5, now.Add(15*time.Second))
	diskA.Epoch.DiskSequence, diskA.Epoch.DeviceNumber = 3, "8:16"
	s.RecordDisk("sdb", diskA, 18_000, 5, now.Add(15*time.Second))
	if got := s.summaryAt("sda", 2, now.Add(15*time.Second), nil); got.Rolling24hWrittenBytes != 0 || got.Rolling24hTrackedSeconds != 0 {
		t.Fatalf("replacement disk acquired predecessor's stats: %+v", got)
	}
	if got := s.summaryAt("sdb", 2, now.Add(15*time.Second), nil); got.Rolling24hWrittenBytes != 250 || got.Rolling24hTrackedSeconds != 10 {
		t.Fatalf("history should survive restart and follow the disk: %+v", got)
	}

	s.RecordDisk("sdb", diskA, 30, 5, now.Add(20*time.Second)) // Reset with an unchanged epoch.
	s.RecordDisk("sdb", diskA, 45, 5, now.Add(25*time.Second))
	diskA.Reappeared = true
	s.RecordDisk("sdb", diskA, 100, 5, now.Add(30*time.Second))
	diskA.Reappeared = false
	s.RecordDisk("sdb", diskA, 110, 5, now.Add(35*time.Second))
	if got := s.summaryAt("sdb", 2, now.Add(35*time.Second), nil); got.Rolling24hWrittenBytes != 275 || got.Rolling24hTrackedSeconds != 20 {
		t.Fatalf("reset and observed absence must not count as rolling coverage: %+v", got)
	}
}

func TestDailyIORolling24hBoundsOldAndOverlappingBuckets(t *testing.T) {
	var history rollingIOHistory
	end := time.Now().Truncate(time.Minute)
	for start := end.Add(-25 * time.Hour); start.Before(end); start = start.Add(time.Minute) {
		history.recordInterval(start, start.Add(time.Minute), 1)
	}
	if got := len(history.Buckets); got != maxRollingIOBuckets {
		t.Fatalf("want %d buckets, got %d", maxRollingIOBuckets, got)
	}
	history.recordInterval(end.Add(-10*time.Second), end.Add(5*time.Second), 1000)
	if bytes, seconds := history.totals(end); bytes != 1440 || seconds != 86400 {
		t.Fatalf("want one complete day after rejecting overlap, got %d bytes / %d seconds", bytes, seconds)
	}
	if bytes, seconds := history.totals(end.Add(30 * time.Second)); bytes != 1439 || seconds != 86340 {
		t.Fatalf("want one fewer bucket at the cutoff, got %d bytes / %d seconds", bytes, seconds)
	}
	if got := pruneRollingIO(map[string]*rollingIOHistory{"disk-a": &history}, end.Add(24*time.Hour)); len(got) != 0 {
		t.Fatalf("expected no persisted buckets after expiration, got %v", got)
	}
}
