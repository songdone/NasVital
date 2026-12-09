package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"emmcguard/internal/emmc"
	"emmcguard/internal/health"
	"emmcguard/internal/store"
	webui "emmcguard/web"
)

func TestLiveDiskRatesUseFreshContinuousCounters(t *testing.T) {
	cfg := Config{SysRoot: t.TempDir(), ProcRoot: t.TempDir(), DataDir: t.TempDir(), WebFS: webui.Files}
	path := filepath.Join(cfg.ProcRoot, "diskstats")
	setCounters := func(read, written uint64) {
		t.Helper()
		writeTestFile(t, path, fmt.Sprintf("8 0 sda %d 0 %d 0 %d 0 %d 0 0 0 0\n8 16 sdb %d 0 %d 0 %d 0 %d 0 0 0 0\n", read, read, written, written, read, read, written, written))
	}
	setCounters(100, 200)
	s, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.last = []emmc.Device{{Name: "sda"}}
	s.sysLast = health.SystemInfo{
		GeneratedAt: time.Now(),
		Disks: []health.DiskSMART{
			{Device: "/dev/sda", IORateAvailable: true, ReadBytesPerSec: 999},
			{Device: "/dev/sdb", IORateAvailable: true, ReadBytesPerSec: 999},
		},
	}

	readPhysical := func() []health.DiskSMART {
		t.Helper()
		r := httptest.NewRecorder()
		s.handleSystem(r, httptest.NewRequest(http.MethodGet, "/api/system", nil))
		var got health.SystemInfo
		if err := json.Unmarshal(r.Body.Bytes(), &got); r.Code != http.StatusOK || err != nil || len(got.Disks) != 2 {
			t.Fatalf("physical disks: status %d, body %s, error %v", r.Code, r.Body, err)
		}
		return got.Disks
	}
	readLegacy := func() diskIODevice {
		t.Helper()
		r := httptest.NewRecorder()
		s.handleDiskIO(r, httptest.NewRequest(http.MethodGet, "/api/disk-io", nil))
		var got struct {
			Devices []diskIODevice `json:"devices"`
		}
		if err := json.Unmarshal(r.Body.Bytes(), &got); r.Code != http.StatusOK || err != nil || len(got.Devices) != 1 {
			t.Fatalf("legacy disk IO: status %d, body %s, error %v", r.Code, r.Body, err)
		}
		return got.Devices[0]
	}
	assertUnavailable := func() {
		t.Helper()
		for _, disk := range readPhysical() {
			if disk.IORateAvailable || disk.ReadBytesPerSec != 0 || disk.WriteBytesPerSec != 0 || disk.IOPS != 0 {
				t.Fatalf("unavailable physical disk rate leaked old counters: %+v", disk)
			}
		}
		if disk := readLegacy(); disk.WriteBps != 0 || disk.IOPS != 0 || len(disk.Series) != 0 {
			t.Fatalf("unavailable legacy disk rate leaked old counters: %+v", disk)
		}
	}

	s.sampleDiskIO()
	assertUnavailable()
	s.ioLastAt = time.Now().Add(-2 * time.Second)
	setCounters(120, 210)
	s.sampleDiskIO()
	for _, disk := range readPhysical() {
		if !disk.IORateAvailable || disk.ReadBytesPerSec < 4800 || disk.ReadBytesPerSec > 5200 || disk.WriteBytesPerSec < 2400 || disk.WriteBytesPerSec > 2600 || disk.IOPS < 14 || disk.IOPS > 16 {
			t.Fatalf("unexpected physical read/write rate: %+v", disk)
		}
	}
	if disk := readLegacy(); disk.WriteBps < 2400 || disk.WriteBps > 2600 || len(disk.Series) != 1 {
		t.Fatalf("unexpected legacy live rate: %+v", disk)
	}

	for _, points := range s.ioSeries {
		points[len(points)-1].Time = time.Now().Add(-store.BlockWriteLiveFreshness - time.Second)
	}
	assertUnavailable()
	s.ioLastAt = time.Now().Add(-store.BlockWriteMaxGap - time.Second)
	setCounters(1000, 2000)
	s.sampleDiskIO()
	assertUnavailable()

	s.ioLastAt = time.Now().Add(-2 * time.Second)
	s.sampleDiskIO()
	for _, disk := range readPhysical() {
		if !disk.IORateAvailable || disk.ReadBytesPerSec != 0 || disk.WriteBytesPerSec != 0 || disk.IOPS != 0 {
			t.Fatalf("measured idle rate should be available at zero: %+v", disk)
		}
	}

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	s.sampleDiskIO()
	assertUnavailable()
	setCounters(5000, 9000)
	s.sampleDiskIO()
	assertUnavailable()
}
