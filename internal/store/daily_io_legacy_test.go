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

func TestImportLegacyEMMCRecoversOnlyEMMCIntoBoundSeries(t *testing.T) {
	sourceDir, targetDir := t.TempDir(), t.TempDir()
	now := time.Now().Local()
	yesterday := now.AddDate(0, 0, -2).Format("2006-01-02")
	oldToday := now.Format("2006-01-02")
	previous := now.Add(-time.Hour)
	legacy := map[string][]DailyIORecord{
		"mmcblk0": {
			{Date: yesterday, WrittenBytes: 123000, TrackedSecs: 86400},
			{Date: oldToday, WrittenBytes: 999000, TrackedSecs: 86400, LastRawBytes: 123456, HasBaseline: true, LastSampleAt: &previous},
		},
		"sda":           {{Date: yesterday, WrittenBytes: 555000, TrackedSecs: 86400}},
		"mmcblk0（演示数据）": {{Date: yesterday, WrittenBytes: 1850000000, TrackedSecs: 86400}},
	}
	raw, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(sourceDir, "daily_io.json")
	if err := os.WriteFile(source, raw, 0o600); err != nil {
		t.Fatal(err)
	}

	target, err := OpenDailyIO(targetDir, 180)
	if err != nil {
		t.Fatal(err)
	}
	meta := diskstats.DiskMetadata{Identity: "emmc-id", Epoch: diskstats.CounterEpoch{Boot: "boot", DiskSequence: 9, DeviceNumber: "179:0"}}
	target.SeedDay("mmcblk0", oldToday, 500, 60)
	if err := target.Flush(); err != nil {
		t.Fatal(err)
	}
	target.RecordDisk("mmcblk0", meta, 1000, 10, now)

	n, err := target.ImportLegacyEMMC(source)
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("imported %d records, want only the missing real eMMC day", n)
	}
	got := target.Summary("mmcblk0", 30, nil)
	var foundYesterday bool
	for _, day := range got.Days {
		if day.Date == yesterday && day.WrittenBytes == 123000 && day.TrackedSecs == 86400 {
			foundYesterday = true
		}
		if day.Date == oldToday && day.WrittenBytes != 500 {
			t.Fatalf("import overwrote a date already collected in the isolated archive: %+v", day)
		}
	}
	if !foundYesterday {
		t.Fatalf("recovered eMMC history missing after binding: %+v", got.Days)
	}
	if sda := target.Summary("sda", 30, nil); sda.TodayWrittenBytes != 0 && sda.Days[len(sda.Days)-1].WrittenBytes != 0 {
		t.Fatalf("ambiguous non-eMMC legacy series leaked in: %+v", sda)
	}
	if unchanged, err := os.ReadFile(source); err != nil || !bytes.Equal(unchanged, raw) {
		t.Fatalf("legacy archive was modified, read error=%v", err)
	}

	reopened, err := OpenDailyIO(targetDir, 180)
	if err != nil {
		t.Fatal(err)
	}
	persisted := reopened.Summary("mmcblk0", 30, nil)
	if got, err := reopened.ImportLegacyEMMC(source); err != nil || got != 0 {
		t.Fatalf("second import duplicated records: n=%d err=%v", got, err)
	}
	var foundAfterReopen bool
	for _, day := range persisted.Days {
		if day.Date == yesterday && day.WrittenBytes == 123000 {
			foundAfterReopen = true
		}
	}
	if !foundAfterReopen {
		t.Fatalf("recovered record did not persist across restart: %+v", persisted.Days)
	}
}

func TestImportLegacyEMMCOnceRunsAtMostOncePerArchive(t *testing.T) {
	sourceDir, targetDir := t.TempDir(), t.TempDir()
	now := time.Now().Local()
	oldDate := now.AddDate(0, 0, -2).Format("2006-01-02")
	extraDate := now.AddDate(0, 0, -1).Format("2006-01-02")
	source := filepath.Join(sourceDir, "daily_io.json")
	write := func(records []DailyIORecord) {
		t.Helper()
		raw, err := json.Marshal(map[string][]DailyIORecord{"mmcblk0": records})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(source, raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write([]DailyIORecord{{Date: oldDate, WrittenBytes: 1000, TrackedSecs: 3600}})
	target, err := OpenDailyIO(targetDir, 180)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := target.ImportLegacyEMMCOnce(source); err != nil || n != 1 {
		t.Fatalf("first import n=%d err=%v", n, err)
	}
	// Later dates in the preserved source must not be re-imported into a
	// replaced disk or after the original retention window has pruned them.
	write([]DailyIORecord{
		{Date: oldDate, WrittenBytes: 1000, TrackedSecs: 3600},
		{Date: extraDate, WrittenBytes: 2000, TrackedSecs: 3600},
	})
	target2, err := OpenDailyIO(targetDir, 180)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := target2.ImportLegacyEMMCOnce(source); err != nil || n != 0 {
		t.Fatalf("repeat import should be skipped, n=%d err=%v", n, err)
	}
	for _, day := range target2.Summary("mmcblk0", 30, nil).Days {
		if day.Date == extraDate && day.WrittenBytes != 0 {
			t.Fatalf("repeat startup re-imported %+v", day)
		}
	}
}

func TestImportLegacyEMMCRecoversV1BoundSeriesAndSkipsConflicting(t *testing.T) {
	targetDir := t.TempDir()
	now := time.Now().Local()
	oldDate := now.AddDate(0, 0, -2).Format("2006-01-02")
	makeSource := func(conflicting bool) string {
		t.Helper()
		path := filepath.Join(t.TempDir(), "daily_io.json")
		contents := dailyIOFile{
			Version:  1,
			Series:   map[string][]DailyIORecord{"disk:emmc-id": {{Date: oldDate, WrittenBytes: 4096, TrackedSecs: 86400}}},
			Bindings: map[string]diskHistoryBinding{"mmcblk0": {Series: "disk:emmc-id"}},
		}
		if conflicting {
			contents.Conflicting = map[string]bool{"emmc-id": true}
		}
		raw, err := json.Marshal(contents)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, raw, 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	target, err := OpenDailyIO(targetDir, 180)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := target.ImportLegacyEMMC(makeSource(true)); err != nil || n != 0 {
		t.Fatalf("conflicting identity must not import: n=%d err=%v", n, err)
	}
	if n, err := target.ImportLegacyEMMC(makeSource(false)); err != nil || n != 1 {
		t.Fatalf("v1 bound series not imported: n=%d err=%v", n, err)
	}
	for _, day := range target.Summary("mmcblk0", 30, nil).Days {
		if day.Date == oldDate && day.WrittenBytes == 4096 {
			return
		}
	}
	t.Fatalf("v1 bound historical record missing: %+v", target.Summary("mmcblk0", 30, nil).Days)
}
