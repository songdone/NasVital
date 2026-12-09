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
	"time"

	"emmcguard/internal/store"
	webui "emmcguard/web"
)

type testWritePartition struct {
	parent, name   string
	minor          int
	start, sectors uint64
}

func writeWindowFixture(t *testing.T, cfg Config, disks []testDailyDisk, partitions ...testWritePartition) {
	t.Helper()
	writeDailyDiskSample(t, cfg, "block-write-test-boot", disks...)
	path := filepath.Join(cfg.ProcRoot, "diskstats")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var rows strings.Builder
	rows.Write(data)
	rows.WriteString("8 9 sda9 0 0 0 0 0 0 1000000 0 0 0 0\n") // exists only in procfs
	rows.WriteString("9 0 md0 0 0 0 0 0 0 1000000 0 0 0 0\n")  // unrelated logical disk
	for _, p := range partitions {
		root := filepath.Join(cfg.SysRoot, "block", p.parent, p.name)
		writeTestFile(t, filepath.Join(root, "partition"), "1\n")
		writeTestFile(t, filepath.Join(root, "start"), fmt.Sprintf("%d\n", p.start))
		writeTestFile(t, filepath.Join(root, "size"), "2048\n")
		writeTestFile(t, filepath.Join(root, "dev"), fmt.Sprintf("8:%d\n", p.minor))
		writeTestFile(t, filepath.Join(root, "stat"), fmt.Sprintf("0 0 0 0 0 0 %d 0 0 0 0\n", p.sectors))
		fmt.Fprintf(&rows, "8 %d %s 0 0 0 0 0 0 %d 0 0 0 0\n", p.minor, p.name, p.sectors)
	}
	writeTestFile(t, path, rows.String())
	writeTestFile(t, filepath.Join(cfg.ProcRoot, "1", "mountinfo"), "21 1 8:1 / /volume-test rw - ext4 /dev/sda1 rw\n")
}

func TestWriteWindowRouteScopesPhysicalCountersAndRejectsReplacements(t *testing.T) {
	cfg := Config{ProcRoot: t.TempDir(), SysRoot: t.TempDir(), DataDir: t.TempDir(), WebFS: webui.Files,
		InitAuthUser: "write-window-test", InitAuthPass: "Disk-window-Test123"}
	diskA := testDailyDisk{"sda", 0, 12, "naa.50012300000000ab", 2000}
	diskB := testDailyDisk{"sdb", 16, 13, "naa.50012300000000bc", 1000}
	partA := testWritePartition{"sda", "sda1", 1, 2048, 1500}
	partB := testWritePartition{"sdb", "sdb1", 17, 2048, 800}
	write := func() { writeWindowFixture(t, cfg, []testDailyDisk{diskA, diskB}, partA, partB) }
	write()
	s, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	const rolling = "/api/write-window?device=sda&period=24h"
	response := httptest.NewRecorder()
	s.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, rolling, nil))
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("route without login = %d", response.Code)
	}
	login := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(`{"username":"write-window-test","password":"Disk-window-Test123"}`))
	login.Header.Set("Content-Type", "application/json")
	response = httptest.NewRecorder()
	s.Handler().ServeHTTP(response, login)
	cookies := response.Result().Cookies()
	if response.Code != http.StatusOK || len(cookies) == 0 {
		t.Fatalf("test login failed: %d %s", response.Code, response.Body)
	}
	request := func(s *Server, path, method string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, nil)
		for _, cookie := range cookies {
			req.AddCookie(cookie)
		}
		response := httptest.NewRecorder()
		s.Handler().ServeHTTP(response, req)
		return response
	}
	report := func(s *Server, path string) store.BlockWriteReport {
		t.Helper()
		response := request(s, path, http.MethodGet)
		var payload store.BlockWriteReport
		if err := json.Unmarshal(response.Body.Bytes(), &payload); response.Code != http.StatusOK || err != nil {
			t.Fatalf("route = %d %s, decode = %v", response.Code, response.Body, err)
		}
		if strings.Contains(response.Body.String(), "naa.") || response.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("disk private identifiers or cacheable measurements in route response")
		}
		return payload
	}
	for _, invalid := range []string{"device=sda&period=1y", "device=sda1&period=live", "device=md0&period=24h"} {
		if response := request(s, "/api/write-window?"+invalid, http.MethodGet); response.Code != http.StatusBadRequest {
			t.Fatalf("invalid request %s → %d", invalid, response.Code)
		}
	}
	if response := request(s, rolling, http.MethodPost); response.Code != http.StatusMethodNotAllowed || response.Header().Get("Allow") != http.MethodGet {
		t.Fatalf("unexpected method response: %d %s", response.Code, response.Header())
	}
	s.sampleDiskIO()
	initial := report(s, rolling)
	if initial.Disk.RateAvailable || len(initial.Partitions) != 1 || initial.Partitions[0].RateAvailable || initial.Partitions[0].MountPoint != "/volume-test" {
		t.Fatalf("initial scope used an unobserved interval or wrong partition: %+v", initial)
	}
	diskA.sectors += 40
	partA.sectors += 27
	diskB.sectors += 2100
	partB.sectors += 1200
	write()
	s.sampleDiskIO()
	r := report(s, rolling)
	if r.Disk.WrittenBytes != 40*512 || r.Partitions[0].WrittenBytes != 27*512 || !r.PartitionComparable || r.Quick.Rolling24h.WrittenBytes != r.Disk.WrittenBytes {
		t.Fatalf("sda used other disk or partition counters: %+v", r)
	}
	r = report(s, "/api/write-window?device=/dev/sdb&period=live")
	if r.Disk.WrittenBytes != 2100*512 || len(r.Partitions) != 1 || r.Partitions[0].Device != "sdb1" || r.Partitions[0].WrittenBytes != 1200*512 || !r.Disk.RateAvailable {
		t.Fatalf("physical non-system disk live scope = %+v", r)
	}

	partA.start, partA.sectors = 4096, 100_000 // same name and devno, new geometry, greater counter
	diskA.sectors += 51
	write()
	s.sampleDiskIO()
	r = report(s, rolling)
	if r.Disk.WrittenBytes != 91*512 || r.Partitions[0].RateAvailable || r.PartitionComparable {
		t.Fatalf("geometry change inherited previous partition writes: %+v", r)
	}
	diskA.seq, diskA.wwid, diskA.sectors = 14, "naa.50012300000000cd", 200_000
	write()
	s.sampleDiskIO()
	r = report(s, rolling)
	if r.Disk.RateAvailable || r.Partitions[0].RateAvailable || r.Quick.Rolling24h.WrittenBytes != 0 {
		t.Fatalf("replacement inherited previous disk writes: %+v", r)
	}
	diskA.sectors += 51
	partA.sectors += 44
	write()
	s.sampleDiskIO()
	s.Close()
	reopened, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	diskA.sectors += 1_000 // app did not observe writes while offline
	partA.sectors += 800
	write()
	reopened.sampleDiskIO()
	r = report(reopened, rolling)
	if r.Disk.WrittenBytes != 51*512 || r.Partitions[0].WrittenBytes != 44*512 || !r.PartitionComparable {
		t.Fatalf("restart lost or invented disk writes: %+v", r)
	}
	if r = report(reopened, "/api/write-window?device=sda&period=live"); r.Disk.RateAvailable {
		t.Fatalf("restart provided a live rate from persisted measurements: %+v", r)
	}
}

func TestDemoWriteWindowKeepsBridgedAndPhysicalDisksDistinct(t *testing.T) {
	now := time.Date(2026, 11, 22, 10, 17, 0, 0, time.UTC)
	for _, period := range []string{"live", "today", "24h", "7d", "30d"} {
		bridge := demoWriteWindow("sda（演示·Z425桥接）", "sda", period, now)
		physical := demoWriteWindow("/dev/sda", "sda", period, now)
		if !bridge.Demo || !physical.Demo || !bridge.PartitionComparable || !physical.PartitionComparable || len(bridge.Disk.Points) < 40 ||
			bridge.Disk.WrittenBytes >= physical.Disk.WrittenBytes || bridge.Partitions[0].Device != "sda5" || physical.Partitions[0].Device != "sda1" {
			t.Fatalf("%s demo confused disk scopes or lacked measurements", period)
		}
		for _, report := range []store.BlockWriteReport{bridge, physical} {
			var bytes uint64
			for _, partition := range report.Partitions {
				bytes += partition.WrittenBytes
				if partition.TrackedSeconds != report.Disk.TrackedSeconds {
					t.Fatalf("%s demo lost common coverage: %v", period, partition)
				}
			}
			if bytes == 0 || bytes > report.Disk.WrittenBytes {
				t.Fatalf("%s demo gave inconsistent disk and partition bytes", period)
			}
		}
	}
}
