package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"emmcguard/internal/diskstats"
	"emmcguard/internal/store"
)

func newDailyDiskTestServer(t *testing.T, cfg Config) *Server {
	t.Helper()
	dailyIO, err := store.OpenDailyIO(cfg.DataDir, 90)
	if err != nil {
		t.Fatal(err)
	}
	return &Server{
		cfg:       cfg,
		dailyIO:   dailyIO,
		ioLastRaw: make(map[string]diskstats.RawStat),
		ioSeries:  make(map[string][]ioPoint),
		ioCum:     make(map[string][]cumPoint),
	}
}

type testDailyDisk struct {
	name    string
	minor   int
	seq     int
	wwid    string
	sectors uint64
}

func writeDailyDiskSample(t *testing.T, cfg Config, boot string, disks ...testDailyDisk) {
	t.Helper()
	writeTestFile(t, filepath.Join(cfg.ProcRoot, "sys/kernel/random/boot_id"), boot+"\n")
	var diskstats strings.Builder
	for _, d := range disks {
		fmt.Fprintf(&diskstats, "8 %d %s 0 0 0 0 0 0 %d 0 0 0 0\n", d.minor, d.name, d.sectors)
		root := filepath.Join(cfg.SysRoot, "block", d.name)
		writeTestFile(t, filepath.Join(root, "dev"), fmt.Sprintf("8:%d\n", d.minor))
		if d.seq > 0 {
			writeTestFile(t, filepath.Join(root, "diskseq"), fmt.Sprintf("%d\n", d.seq))
			writeTestFile(t, filepath.Join(root, "stat"), fmt.Sprintf("0 0 0 0 0 0 %d 0 0 0 0\n", d.sectors))
		}
		writeTestFile(t, filepath.Join(root, "device/wwid"), d.wwid+"\n")
	}
	writeTestFile(t, filepath.Join(cfg.ProcRoot, "diskstats"), diskstats.String())
}

func assertDailyDiskBytes(t *testing.T, s *Server, name string, written uint64) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/daily-io?device=/dev/"+name, nil)
	res := httptest.NewRecorder()
	s.handleDailyIO(res, req)
	if res.Code != http.StatusOK {
		t.Fatalf("daily I/O status = %d, body %s", res.Code, res.Body.String())
	}
	var summary store.DailyIOSummary
	if err := json.Unmarshal(res.Body.Bytes(), &summary); err != nil {
		t.Fatal(err)
	}
	if summary.Device != name || summary.TodayWrittenBytes != written {
		t.Fatalf("daily I/O for %s = %q, %d bytes, want %d", name, summary.Device, summary.TodayWrittenBytes, written)
	}
	if strings.Contains(res.Body.String(), "naa.") || strings.Contains(res.Body.String(), "counter_epoch") {
		t.Fatalf("private metadata in API response: %s", res.Body.String())
	}
}

func TestDailyDiskIdentityFollowsDiskAcrossNamesAndRestarts(t *testing.T) {
	cfg := Config{ProcRoot: t.TempDir(), SysRoot: t.TempDir(), DataDir: t.TempDir()}
	s := newDailyDiskTestServer(t, cfg)
	diskA := testDailyDisk{"sda", 0, 21, "naa.50012300000000ab", 1_000_000}
	writeDailyDiskSample(t, cfg, "boot-a", diskA)
	s.sampleDiskIO()
	diskA.sectors += 80
	writeDailyDiskSample(t, cfg, "boot-a", diskA)
	s.sampleDiskIO()
	assertDailyDiskBytes(t, s, "sda", 80*512)

	// The replacement's counter is larger than the old counter, so a
	// counter regression check by itself would report a huge write.
	diskB := testDailyDisk{"sda", 0, 23, "naa.50012300000000cd", 9_000_000}
	diskA.name, diskA.minor, diskA.seq, diskA.sectors = "sdb", 16, 24, 5_000_000
	writeDailyDiskSample(t, cfg, "boot-a", diskB, diskA)
	s.sampleDiskIO()
	assertDailyDiskBytes(t, s, "sda", 0)
	assertDailyDiskBytes(t, s, "sdb", 80*512)

	diskA.sectors += 40
	diskB.sectors += 10
	writeDailyDiskSample(t, cfg, "boot-a", diskB, diskA)
	s.sampleDiskIO()
	assertDailyDiskBytes(t, s, "sda", 10*512)
	assertDailyDiskBytes(t, s, "sdb", 120*512)
	if err := s.dailyIO.Flush(); err != nil {
		t.Fatal(err)
	}
	persisted, err := os.ReadFile(filepath.Join(cfg.DataDir, "daily_io.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(persisted), diskA.wwid) || strings.Contains(string(persisted), diskB.wwid) || strings.Contains(string(persisted), "boot-a") {
		t.Fatal("raw hardware or boot identifier written to store")
	}

	// An app-only restart preserves the physical disk's current baseline.
	s = newDailyDiskTestServer(t, cfg)
	diskA.sectors += 30
	writeDailyDiskSample(t, cfg, "boot-a", diskB, diskA)
	s.sampleDiskIO()
	assertDailyDiskBytes(t, s, "sdb", 150*512)

	// A host reboot can reuse diskseq and the new counter can exceed the
	// previous count by the time the app sees it.
	diskA.sectors = 10_000_000
	writeDailyDiskSample(t, cfg, "boot-b", diskB, diskA)
	s.sampleDiskIO()
	assertDailyDiskBytes(t, s, "sdb", 150*512)
	diskA.sectors += 20
	writeDailyDiskSample(t, cfg, "boot-b", diskB, diskA)
	s.sampleDiskIO()
	assertDailyDiskBytes(t, s, "sdb", 170*512)
}

func TestDailyDiskDuplicateWWIDRemainsQuarantined(t *testing.T) {
	cfg := Config{ProcRoot: t.TempDir(), SysRoot: t.TempDir(), DataDir: t.TempDir()}
	s := newDailyDiskTestServer(t, cfg)
	diskA := testDailyDisk{"sda", 0, 21, "naa.50012300000000ab", 1000}
	diskB := testDailyDisk{"sdb", 16, 22, diskA.wwid, 1_000_000}
	writeDailyDiskSample(t, cfg, "boot-a", diskA)
	s.sampleDiskIO()
	diskA.sectors += 80
	writeDailyDiskSample(t, cfg, "boot-a", diskA, diskB)
	s.sampleDiskIO()
	assertDailyDiskBytes(t, s, "sda", 80*512)
	assertDailyDiskBytes(t, s, "sdb", 0)

	diskA.sectors += 10
	diskB.sectors += 20
	writeDailyDiskSample(t, cfg, "boot-a", diskA, diskB)
	s.sampleDiskIO()
	assertDailyDiskBytes(t, s, "sda", 90*512)
	assertDailyDiskBytes(t, s, "sdb", 20*512)

	diskB.sectors += 30
	writeDailyDiskSample(t, cfg, "boot-a", diskB)
	s.sampleDiskIO()
	assertDailyDiskBytes(t, s, "sdb", 50*512)
	if err := s.dailyIO.Flush(); err != nil {
		t.Fatal(err)
	}
	s = newDailyDiskTestServer(t, cfg)
	diskB.sectors += 40
	writeDailyDiskSample(t, cfg, "boot-a", diskB)
	s.sampleDiskIO()
	assertDailyDiskBytes(t, s, "sdb", 90*512)
	assertDailyDiskBytes(t, s, "sda", 90*512)
}

func TestDailyDiskWithoutIdentityRebasesAfterObservedAbsence(t *testing.T) {
	cfg := Config{ProcRoot: t.TempDir(), SysRoot: t.TempDir(), DataDir: t.TempDir()}
	s := newDailyDiskTestServer(t, cfg)
	disk := testDailyDisk{"sda", 0, 0, "", 1000}
	writeDailyDiskSample(t, cfg, "boot-a", disk)
	s.sampleDiskIO()
	disk.sectors += 80
	writeDailyDiskSample(t, cfg, "boot-a", disk)
	s.sampleDiskIO()
	assertDailyDiskBytes(t, s, "sda", 80*512)

	writeDailyDiskSample(t, cfg, "boot-a")
	s.sampleDiskIO()
	disk.sectors = 1_000_000
	writeDailyDiskSample(t, cfg, "boot-a", disk)
	s.sampleDiskIO()
	assertDailyDiskBytes(t, s, "sda", 0)
	disk.sectors += 30
	writeDailyDiskSample(t, cfg, "boot-a", disk)
	s.sampleDiskIO()
	assertDailyDiskBytes(t, s, "sda", 30*512)
}
