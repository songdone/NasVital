package store

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"emmcguard/internal/diskstats"
)

func TestDailyIOLegacyHistoryIsPreservedAndRebased(t *testing.T) {
	dir := t.TempDir()
	local := time.Now().Local()
	now := time.Date(local.Year(), local.Month(), local.Day(), 12, 0, 0, 0, local.Location())
	yesterday, today := now.AddDate(0, 0, -1).Format("2006-01-02"), now.Format("2006-01-02")
	previous := now.Add(-time.Minute)
	legacy, err := json.Marshal(map[string][]DailyIORecord{
		"sda": {
			{Date: yesterday, WrittenBytes: 1200, TrackedSecs: 86400},
			{Date: today, WrittenBytes: 320, TrackedSecs: 120, LastRawBytes: 10000, LastSampleAt: &previous},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "daily_io.json")
	if err := os.WriteFile(path, legacy, 0o600); err != nil {
		t.Fatal(err)
	}

	s, err := OpenDailyIO(dir, 90)
	if err != nil {
		t.Fatal(err)
	}
	diskA := diskstats.DiskMetadata{Identity: "disk-a-digest", Epoch: diskstats.CounterEpoch{Boot: "boot", DiskSequence: 20, DeviceNumber: "8:0"}}
	s.RecordDisk("sda", diskA, 90000, 0, now)
	sum := s.Summary("sda", 2, nil)
	if sum.TodayWrittenBytes != 320 || sum.TodayTrackedSeconds != 120 || sum.Days[0].WrittenBytes != 1200 {
		t.Fatalf("first identified sample should preserve legacy history and only rebase: %+v", sum)
	}
	s.RecordDisk("sda", diskA, 90128, 10, now.Add(10*time.Second))
	if err := s.Flush(); err != nil {
		t.Fatal(err)
	}
	backups, err := filepath.Glob(path + ".legacy.*")
	if err != nil || len(backups) != 1 {
		t.Fatalf("want one migration snapshot, found %v (%v)", backups, err)
	}
	backup, err := os.ReadFile(backups[0])
	if err != nil || !bytes.Equal(backup, legacy) {
		t.Fatalf("legacy migration snapshot differs from original (%v)", err)
	}

	s, err = OpenDailyIO(dir, 90)
	if err != nil {
		t.Fatal(err)
	}
	diskB := diskstats.DiskMetadata{Identity: "disk-b-digest", Epoch: diskstats.CounterEpoch{Boot: "boot", DiskSequence: 21, DeviceNumber: "8:0"}}
	s.RecordDisk("sda", diskB, 200000, 10, now.Add(20*time.Second))
	if got := s.Summary("sda", 2, nil); got.TodayWrittenBytes != 0 || got.Days[0].WrittenBytes != 0 {
		t.Fatalf("replacement disk inherited predecessor's legacy history: %+v", got)
	}
	diskA.Epoch.DiskSequence, diskA.Epoch.DeviceNumber = 22, "8:16"
	s.RecordDisk("sdb", diskA, 300000, 10, now.Add(20*time.Second))
	if got := s.Summary("sdb", 2, nil); got.TodayWrittenBytes != 448 || got.Days[0].WrittenBytes != 1200 {
		t.Fatalf("legacy history did not follow original disk after migration: %+v", got)
	}
}

func TestDailyIODuplicateQuarantinesSharedRowsAndAliases(t *testing.T) {
	dir := t.TempDir()
	s, err := OpenDailyIO(dir, 90)
	if err != nil {
		t.Fatal(err)
	}
	local := time.Now().Local()
	now := time.Date(local.Year(), local.Month(), local.Day(), 12, 0, 0, 0, local.Location())
	old := diskstats.DiskMetadata{Identity: "shared-id", Epoch: diskstats.CounterEpoch{Boot: "boot-a", DiskSequence: 1, DeviceNumber: "8:16"}}
	incumbent := diskstats.DiskMetadata{Identity: old.Identity, Epoch: diskstats.CounterEpoch{Boot: "boot-b", DiskSequence: 2, DeviceNumber: "8:0"}}
	duplicate := diskstats.DiskMetadata{Identity: old.Identity, AmbiguousIdentity: true, Epoch: diskstats.CounterEpoch{Boot: "boot-b", DiskSequence: 3, DeviceNumber: "8:32"}}
	s.RecordDisk("sdb", old, 50, 0, now)
	s.RecordDisk("sdb", old, 200, 10, now.Add(10*time.Second))
	s.RecordDisk("sda", incumbent, 500, 0, now.Add(20*time.Second))
	s.RecordDisk("sda", incumbent, 600, 10, now.Add(30*time.Second))
	if got := s.summaryAt("sda", 1, now.Add(31*time.Second), nil); got.TodayWrittenBytes != 250 {
		t.Fatalf("precondition: expected stable identity to carry 250 bytes, got %+v", got)
	}

	s.RecordDisk("sdc", duplicate, 1000, 0, now.Add(40*time.Second))
	for _, name := range []string{"sda", "sdb", "disk:shared-id"} {
		if got := s.summaryAt(name, 1, now.Add(41*time.Second), nil); got.TodayWrittenBytes != 0 || got.TrackedSeconds != 0 || s.HasDevice(name) {
			t.Fatalf("%q exposed a quarantined series: %+v", name, got)
		}
	}
	incumbent.AmbiguousIdentity = true
	s.RecordDisk("sda", incumbent, 630, 10, now.Add(40*time.Second))
	s.RecordDisk("sdc", duplicate, 1020, 10, now.Add(50*time.Second))
	if err := s.Flush(); err != nil {
		t.Fatal(err)
	}
	s, err = OpenDailyIO(dir, 90)
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]uint64{"sda": 30, "sdb": 0, "sdc": 20} {
		if got := s.summaryAt(name, 1, now.Add(time.Minute), nil); got.TodayWrittenBytes != want {
			t.Errorf("%q = %d bytes after reopening, want %d", name, got.TodayWrittenBytes, want)
		}
	}
}

func TestDailyIOAnonymousHistoryDoesNotCrossHostBoot(t *testing.T) {
	for _, seq := range []uint64{0, 3} {
		s, err := OpenDailyIO(t.TempDir(), 90)
		if err != nil {
			t.Fatal(err)
		}
		local := time.Now().Local()
		now := time.Date(local.Year(), local.Month(), local.Day(), 12, 0, 0, 0, local.Location())
		disk := diskstats.DiskMetadata{Epoch: diskstats.CounterEpoch{Boot: "old-boot", DiskSequence: seq, DeviceNumber: "8:0"}}
		s.RecordDisk("sda", disk, 100, 0, now)
		s.RecordDisk("sda", disk, 180, 10, now.Add(10*time.Second))
		disk.Epoch.Boot = "new-boot"
		s.RecordDisk("sda", disk, 1000, 10, now.Add(20*time.Second))
		s.RecordDisk("sda", disk, 1050, 10, now.Add(30*time.Second))
		if got := s.summaryAt("sda", 1, now.Add(30*time.Second), nil); got.TodayWrittenBytes != 50 || got.TrackedSeconds != 10 || got.Rolling24hWrittenBytes != 50 {
			t.Errorf("diskseq %d: anonymous disk inherited a previous boot's history: %+v", seq, got)
		}
	}
}

func TestDailyIORollingAverageUsesOnlyRequestedCalendarDays(t *testing.T) {
	now := time.Date(2026, time.December, 8, 12, 0, 0, 0, time.Local)
	for _, window := range []int{7, 30} {
		byDate := make(map[string]DailyIORecord)
		for i := 0; i < 4; i++ {
			byDate[now.AddDate(0, 0, -i).Format("2006-01-02")] = DailyIORecord{WrittenBytes: 5_000_000_000, TrackedSecs: 86400}
		}
		byDate[now.AddDate(0, 0, -window).Format("2006-01-02")] = DailyIORecord{WrittenBytes: 10_000_000_000, TrackedSecs: 86400}
		if got := computeRollingDailyAvg(byDate, now, window); got != 5_000_000_000 {
			t.Errorf("last %d calendar days: got %.0f bytes per day, want 5000000000", window, got)
		}
	}
}

func TestIdentifiedDailyArchiveDoesNotAssignCrossMidnightDelta(t *testing.T) {
	archive, err := OpenDailyIO(t.TempDir(), 90)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().Local()
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	meta := diskstats.DiskMetadata{Identity: "test-disk", Epoch: diskstats.CounterEpoch{Boot: "test-boot", DiskSequence: 71, DeviceNumber: "8:0"}}
	archive.RecordDisk("sda", meta, 4096, 10, midnight.Add(-5*time.Second))
	archive.RecordDisk("sda", meta, 10240, 10, midnight.Add(5*time.Second))
	archive.RecordDisk("sda", meta, 11264, 60, midnight.Add(10*time.Second))
	report := archive.Summary("sda", 2, nil)
	if report.TodayWrittenBytes != 1024 || report.TodayTrackedSeconds != 5 || report.Days[0].WrittenBytes != 0 {
		t.Fatalf("archive assigned unallocatable writes or time to a day: %+v", report)
	}
}
