package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"emmcguard/internal/emmc"
	"emmcguard/internal/health"
	"emmcguard/internal/iotop"
	"emmcguard/internal/store"
	webui "emmcguard/web"
)

func newTestServer(t *testing.T) *Server {
	t.Helper()
	s, err := New(Config{
		Listen:       ":0",
		DataDir:      t.TempDir(),
		ScanInterval: time.Minute,
		Retain:       180 * 24 * time.Hour,
		MinGap:       time.Hour,
		WebFS:        webui.Files,
		Version:      "test",
		Demo:         true,
	})
	if err != nil {
		t.Fatalf("new server: %v", err)
	}
	return s
}

func TestHandleEventsRecentAllAndScan(t *testing.T) {
	s := newTestServer(t)

	req := httptest.NewRequest(http.MethodGet, "/api/events/recent?device=all&limit=10", nil)
	rec := httptest.NewRecorder()
	s.handleEventsRecent(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("events status = %d", rec.Code)
	}
	var payload struct {
		Device string        `json:"device"`
		Events []recentEvent `json:"events"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode events: %v", err)
	}
	if payload.Device != "all" || len(payload.Events) == 0 {
		t.Fatalf("unexpected events payload: %+v", payload)
	}

	scanReq := httptest.NewRequest(http.MethodPost, "/api/scan", nil)
	scanRec := httptest.NewRecorder()
	s.handleScan(scanRec, scanReq)
	if scanRec.Code != http.StatusOK {
		t.Fatalf("scan status = %d", scanRec.Code)
	}
	var hResp healthResponse
	if err := json.Unmarshal(scanRec.Body.Bytes(), &hResp); err != nil {
		t.Fatalf("decode health: %v", err)
	}
	if len(hResp.Devices) != 3 || hResp.Overall != "warn" {
		t.Fatalf("unexpected health response: len=%d overall=%q %+v", len(hResp.Devices), hResp.Overall, hResp)
	}

	histReq := httptest.NewRequest(http.MethodGet, "/api/history?device="+url.QueryEscape("mmcblk1（演示·超标称）")+"&days=7", nil)
	histRec := httptest.NewRecorder()
	s.handleHistory(histRec, histReq)
	if histRec.Code != http.StatusOK {
		t.Fatalf("history status = %d", histRec.Code)
	}
	var histPayload struct {
		Samples []json.RawMessage `json:"samples"`
	}
	if err := json.Unmarshal(histRec.Body.Bytes(), &histPayload); err != nil {
		t.Fatalf("decode history: %v", err)
	}
	if len(histPayload.Samples) < 6 {
		t.Fatalf("expected >= 6 daily samples for days=7, got %d", len(histPayload.Samples))
	}
}

func TestHandleConsentPersistence(t *testing.T) {
	s := newTestServer(t)

	get1 := httptest.NewRequest(http.MethodGet, "/api/consent", nil)
	rec1 := httptest.NewRecorder()
	s.handleConsent(rec1, get1)
	if rec1.Code != http.StatusOK {
		t.Fatalf("get1 status = %d", rec1.Code)
	}
	var st1 consentState
	if err := json.Unmarshal(rec1.Body.Bytes(), &st1); err != nil {
		t.Fatalf("decode st1: %v", err)
	}
	if st1.Accepted {
		t.Fatalf("expected initial consent accepted=false")
	}

	postReq := httptest.NewRequest(http.MethodPost, "/api/consent", nil)
	postRec := httptest.NewRecorder()
	s.handleConsent(postRec, postReq)
	if postRec.Code != http.StatusOK {
		t.Fatalf("post status = %d", postRec.Code)
	}

	get2 := httptest.NewRequest(http.MethodGet, "/api/consent", nil)
	rec2 := httptest.NewRecorder()
	s.handleConsent(rec2, get2)
	var st2 consentState
	if err := json.Unmarshal(rec2.Body.Bytes(), &st2); err != nil {
		t.Fatalf("decode st2: %v", err)
	}
	if !st2.Accepted || st2.AcceptedAt == "" {
		t.Fatalf("expected persisted consent accepted=true, got %+v", st2)
	}
}

func TestHandleSystemDemoPayload(t *testing.T) {
	s := newTestServer(t)

	req := httptest.NewRequest(http.MethodGet, "/api/system", nil)
	rec := httptest.NewRecorder()
	s.handleSystem(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("system status = %d", rec.Code)
	}

	var payload struct {
		UptimeSeconds int64 `json:"uptime_seconds"`
		CPU           struct {
			Cores         int     `json:"cores"`
			IOWaitPercent float64 `json:"iowait_percent"`
			Load1         float64 `json:"load_1"`
			Available     bool    `json:"available"`
		} `json:"cpu"`
		Network struct {
			Available bool `json:"available"`
		} `json:"network"`
		Disks  []json.RawMessage `json:"disks"`
		Series []json.RawMessage `json:"series"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode system payload: %v", err)
	}
	if !payload.CPU.Available || payload.CPU.Cores <= 0 || payload.UptimeSeconds <= 0 {
		t.Fatalf("unexpected CPU/uptime payload: %+v", payload)
	}
	if !payload.Network.Available || len(payload.Disks) < 3 || len(payload.Series) < 60 {
		t.Fatalf("expected network, >=3 disks, >=60 series points, got disks=%d series=%d", len(payload.Disks), len(payload.Series))
	}
}

func TestV030EndpointsDailyIOWritersSettingsReport(t *testing.T) {
	s := newTestServer(t)

	// 1. /api/daily-io
	dioReq := httptest.NewRequest(http.MethodGet, "/api/daily-io?device="+url.QueryEscape("mmcblk0（演示数据）")+"&days=30", nil)
	dioRec := httptest.NewRecorder()
	s.handleDailyIO(dioRec, dioReq)
	if dioRec.Code != http.StatusOK {
		t.Fatalf("daily-io status = %d", dioRec.Code)
	}
	var dioResp struct {
		TrackedDays      int     `json:"tracked_days"`
		StableDailyBytes float64 `json:"stable_daily_bytes"`
		Confidence       string  `json:"confidence"`
		Days             []any   `json:"days"`
	}
	if err := json.Unmarshal(dioRec.Body.Bytes(), &dioResp); err != nil {
		t.Fatalf("decode daily-io: %v", err)
	}
	if dioResp.TrackedDays < 20 || dioResp.StableDailyBytes <= 0 || dioResp.Confidence != "high" || len(dioResp.Days) != 30 {
		t.Fatalf("unexpected daily-io summary: %+v", dioResp)
	}

	// 2. /api/writers
	wReq := httptest.NewRequest(http.MethodGet, "/api/writers", nil)
	wRec := httptest.NewRecorder()
	s.handleWriters(wRec, wReq)
	if wRec.Code != http.StatusOK {
		t.Fatalf("writers status = %d", wRec.Code)
	}
	var wResp struct {
		Available bool `json:"available"`
		Writers   []struct {
			Name        string   `json:"name"`
			ActiveFiles []string `json:"active_files"`
		} `json:"writers"`
	}
	if err := json.Unmarshal(wRec.Body.Bytes(), &wResp); err != nil {
		t.Fatalf("decode writers: %v", err)
	}
	if !wResp.Available || len(wResp.Writers) < 3 || len(wResp.Writers[0].ActiveFiles) == 0 {
		t.Fatalf("unexpected writers payload: %+v", wResp)
	}

	// 3. /api/settings GET & POST
	postBody := strings.NewReader(`{"endurance_factor":3000,"temp_warn_hdd":50,"respect_standby":false}`)
	stPost := httptest.NewRequest(http.MethodPost, "/api/settings", postBody)
	stPost.Header.Set("Content-Type", "application/json")
	stRec := httptest.NewRecorder()
	s.handleSettings(stRec, stPost)
	if stRec.Code != http.StatusOK {
		t.Fatalf("settings POST status = %d", stRec.Code)
	}
	stGet := httptest.NewRequest(http.MethodGet, "/api/settings", nil)
	stRec2 := httptest.NewRecorder()
	s.handleSettings(stRec2, stGet)
	if !strings.Contains(stRec2.Body.String(), `"endurance_factor":3000`) {
		t.Fatalf("expected persisted endurance_factor=3000, got %s", stRec2.Body.String())
	}

	// 4. /api/report & sanitization
	repReq := httptest.NewRequest(http.MethodGet, "/api/report?mask_model=1", nil)
	repRec := httptest.NewRecorder()
	s.handleReport(repRec, repReq)
	if repRec.Code != http.StatusOK {
		t.Fatalf("report status = %d", repRec.Code)
	}
	var rep SanitizedReport
	if err := json.Unmarshal(repRec.Body.Bytes(), &rep); err != nil {
		t.Fatalf("decode report: %v", err)
	}
	if len(rep.EMMC) == 0 || len(rep.Disks) == 0 || len(rep.TopWriters) == 0 || rep.DailyIO.TrackedDays < 20 {
		t.Fatalf("incomplete report: emmc=%d disks=%d writers=%d tracked=%d", len(rep.EMMC), len(rep.Disks), len(rep.TopWriters), rep.DailyIO.TrackedDays)
	}
	if !rep.Demo || !rep.DailyIO.Demo || rep.DailyIO.Rolling24hTrackedSeconds <= 0 {
		t.Fatalf("demo report daily summary missing demo/24h decoration: %+v", rep.DailyIO)
	}
	if sanitized := sanitizeText("IP 192.168.1.20 /tmp/zfsv3/nvme12/13800138000/data Z999000012345"); strings.Contains(sanitized, "13800138000") || strings.Contains(sanitized, "192.168.1.20") || strings.Contains(sanitized, "Z999000012345") {
		t.Fatalf("sanitizeText leaked PII: %q", sanitized)
	}

	// 5. Physical disk multi-month daily-io (/dev/nvme0n1 & days=180)
	nvmeReq := httptest.NewRequest(http.MethodGet, "/api/daily-io?device=/dev/nvme0n1&days=180", nil)
	nvmeRec := httptest.NewRecorder()
	s.handleDailyIO(nvmeRec, nvmeReq)
	if nvmeRec.Code != http.StatusOK {
		t.Fatalf("nvme daily-io status = %d", nvmeRec.Code)
	}
	var nvmeDio struct {
		TrackedDays int   `json:"tracked_days"`
		Days        []any `json:"days"`
	}
	if err := json.Unmarshal(nvmeRec.Body.Bytes(), &nvmeDio); err != nil {
		t.Fatalf("decode nvme daily-io: %v", err)
	}
	if nvmeDio.TrackedDays < 150 || len(nvmeDio.Days) != 180 {
		t.Fatalf("expected 180-day seeded nvme daily-io, got tracked=%d len=%d", nvmeDio.TrackedDays, len(nvmeDio.Days))
	}

	// 6. /api/runtime & /api/maintenance/prune & retention shrink + enable_process_io=false
	rtReq := httptest.NewRequest(http.MethodGet, "/api/runtime", nil)
	rtRec := httptest.NewRecorder()
	s.handleRuntime(rtRec, rtReq)
	if rtRec.Code != http.StatusOK || !strings.Contains(rtRec.Body.String(), `"heap_alloc_bytes"`) {
		t.Fatalf("unexpected runtime response: code=%d body=%s", rtRec.Code, rtRec.Body.String())
	}

	pruneReq := httptest.NewRequest(http.MethodPost, "/api/maintenance/prune", nil)
	pruneRec := httptest.NewRecorder()
	s.handleMaintenancePrune(pruneRec, pruneReq)
	if pruneRec.Code != http.StatusOK {
		t.Fatalf("prune status = %d", pruneRec.Code)
	}

	offBody := strings.NewReader(`{"retention_days":90,"flush_interval_min":15,"enable_process_io":false,"idle_power_save":true,"quiet_access_log":true}`)
	offPost := httptest.NewRequest(http.MethodPost, "/api/settings", offBody)
	offPost.Header.Set("Content-Type", "application/json")
	offRec := httptest.NewRecorder()
	s.handleSettings(offRec, offPost)
	if offRec.Code != http.StatusOK || !strings.Contains(offRec.Body.String(), `"retention_days":90`) {
		t.Fatalf("settings retention save failed: %s", offRec.Body.String())
	}
	wOffRec := httptest.NewRecorder()
	s.handleWriters(wOffRec, httptest.NewRequest(http.MethodGet, "/api/writers", nil))
	if !strings.Contains(wOffRec.Body.String(), `"available":false`) {
		t.Fatalf("expected writers disabled when enable_process_io=false, got %s", wOffRec.Body.String())
	}
}

func TestDiffUint64NoUnderflow(t *testing.T) {
	if got := diffUint64(100, 200); got != 0 {
		t.Fatalf("expected 0 on counter wrap/reboot, got %d", got)
	}
	if got := diffUint64(500, 120); got != 380 {
		t.Fatalf("expected 380, got %d", got)
	}
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// Whole-disk measurements survive an app restart and exclude sampling gaps.
func TestRealModeSampleDiskIORolling24h(t *testing.T) {
	sysRoot := t.TempDir()
	procRoot := t.TempDir()
	dataDir := t.TempDir()

	// 构造真实 32GB eMMC sysfs（62500000 扇区 = 32,000,000,000 字节）
	writeTestFile(t, filepath.Join(sysRoot, "block/mmcblk0/size"), "62500000\n")
	writeTestFile(t, filepath.Join(sysRoot, "block/mmcblk0/dev"), "179:0\n")
	writeTestFile(t, filepath.Join(sysRoot, "block/mmcblk0/device/name"), "EMMC32G\n")
	writeTestFile(t, filepath.Join(sysRoot, "block/mmcblk0/device/cid"), "150100454d4d43333247002020123456\n")
	writeTestFile(t, filepath.Join(sysRoot, "block/mmcblk0/device/life_time"), "0x08 0x08\n")
	writeTestFile(t, filepath.Join(sysRoot, "block/mmcblk0/device/pre_eol_info"), "0x01\n")

	setDiskstats := func(mainSectors, partSectors uint64) {
		body := fmt.Sprintf(
			"179 0 mmcblk0 100 0 2048 10 500 0 %d 20 0 10 30\n"+
				"179 1 mmcblk0p1 50 0 1024 5 250 0 %d 10 0 5 15\n",
			mainSectors, partSectors,
		)
		writeTestFile(t, filepath.Join(procRoot, "diskstats"), body)
	}
	setDiskstats(100000, 50000)

	s, err := New(Config{
		Listen:       ":0",
		SysRoot:      sysRoot,
		ProcRoot:     procRoot,
		DataDir:      dataDir,
		ScanInterval: time.Minute,
		Retain:       180 * 24 * time.Hour,
		MinGap:       time.Hour,
		WebFS:        webui.Files,
		Version:      "test-real",
		Demo:         false,
	})
	if err != nil {
		t.Fatalf("new real server: %v", err)
	}
	defer s.Close()

	// Tick 1：建立起点锚点
	s.sampleDiskIO()

	// Tick 2：模拟 2 秒后写入 +4096 扇区（2 MiB）
	s.ioMu.Lock()
	s.ioLastAt = time.Now().Add(-2 * time.Second)
	s.blockWritesAt = s.ioLastAt
	s.ioCum["mmcblk0p1"][0].Time = s.ioLastAt
	s.ioMu.Unlock()
	setDiskstats(104096, 52048)
	s.sampleDiskIO()

	// Tick 3：再过 2 秒写入 +4096 扇区（共 4 MiB），仍在同一分钟内，验证锚点未被覆盖
	s.ioMu.Lock()
	s.ioLastAt = time.Now().Add(-2 * time.Second)
	s.ioMu.Unlock()
	setDiskstats(108192, 54096)
	s.sampleDiskIO()

	// Tick 4 spans a 65-second sampling gap. Only the legacy partition
	// counter window includes the additional 4 MiB of disk writes.
	s.ioMu.Lock()
	s.ioLastAt = time.Now().Add(-65 * time.Second)
	s.blockWritesAt = s.ioLastAt
	s.ioCum["mmcblk0p1"][0].Time = time.Now().Add(-70 * time.Second)
	s.ioMu.Unlock()
	setDiskstats(116384, 58192)
	s.sampleDiskIO()

	rec := httptest.NewRecorder()
	s.handleDiskIO(rec, httptest.NewRequest(http.MethodGet, "/api/diskio", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("diskio status = %d", rec.Code)
	}
	var resp struct {
		Devices []diskIODevice `json:"devices"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode diskio: %v", err)
	}
	if len(resp.Devices) < 2 {
		t.Fatalf("expected main disk + partition, got %+v", resp.Devices)
	}
	mainDev := resp.Devices[0]
	partDev := resp.Devices[1]
	if mainDev.Write24hMiB != 4 || mainDev.SampleWindowSeconds < 2 || mainDev.SampleWindowSeconds > 5 {
		t.Fatalf("expected 4 MiB from observed whole-disk intervals, got %+v", mainDev)
	}
	if partDev.Write24hMiB < 3.9 || partDev.Write24hMiB > 4.1 {
		t.Fatalf("expected partition Write24hMiB ~4.0 MiB, got %.3f MiB", partDev.Write24hMiB)
	}
	window := httptest.NewRecorder()
	s.handleWriteWindow(window, httptest.NewRequest(http.MethodGet, "/api/write-window?device=mmcblk0&period=24h", nil))
	var report store.BlockWriteReport
	if err := json.Unmarshal(window.Body.Bytes(), &report); window.Code != http.StatusOK || err != nil ||
		float64(report.Disk.WrittenBytes)/(1024*1024) != mainDev.Write24hMiB || report.Disk.TrackedSeconds != mainDev.SampleWindowSeconds {
		t.Fatalf("24-hour response disagrees with disk history: status %d, report %+v, error %v", window.Code, report.Disk, err)
	}

	// The same persisted whole-disk measurements remain after restart.
	s.Close()
	s2, err := New(Config{
		Listen:       ":0",
		SysRoot:      sysRoot,
		ProcRoot:     procRoot,
		DataDir:      dataDir,
		ScanInterval: time.Minute,
		Retain:       180 * 24 * time.Hour,
		MinGap:       time.Hour,
		WebFS:        webui.Files,
		Version:      "test-real",
		Demo:         false,
	})
	if err != nil {
		t.Fatalf("reopen real server: %v", err)
	}
	defer s2.Close()
	s2.sampleDiskIO()
	rec2 := httptest.NewRecorder()
	s2.handleDiskIO(rec2, httptest.NewRequest(http.MethodGet, "/api/diskio", nil))
	var resp2 struct {
		Devices []diskIODevice `json:"devices"`
	}
	_ = json.Unmarshal(rec2.Body.Bytes(), &resp2)
	if len(resp2.Devices) == 0 || resp2.Devices[0].Write24hMiB != mainDev.Write24hMiB || resp2.Devices[0].SampleWindowSeconds != mainDev.SampleWindowSeconds {
		t.Fatalf("expected the same rolling bytes and coverage after restart, got %+v", resp2.Devices)
	}
}

// TestRealModeWritersMultiPeriod 验证真实 /proc/<pid>/io 采样下实时/今日/本月/总累计排行。
func TestRealModeWritersMultiPeriod(t *testing.T) {
	sysRoot := t.TempDir()
	procRoot := t.TempDir()
	dataDir := t.TempDir()

	writeTestFile(t, filepath.Join(procRoot, "1/comm"), "init\n")
	writeTestFile(t, filepath.Join(procRoot, "200/comm"), "zfsv3\n")
	writeTestFile(t, filepath.Join(procRoot, "200/cmdline"), "/usr/bin/zfsv3\x00")
	writeTestFile(t, filepath.Join(procRoot, "200/cgroup"), "0::/system.slice/nas-service.service\n")
	writeTestFile(t, filepath.Join(procRoot, "200/io"), "write_bytes: 500000000000\ncancelled_write_bytes: 0\n")

	s, err := New(Config{
		Listen:       ":0",
		SysRoot:      sysRoot,
		ProcRoot:     procRoot,
		DataDir:      dataDir,
		ScanInterval: time.Minute,
		Retain:       180 * 24 * time.Hour,
		MinGap:       time.Hour,
		WebFS:        webui.Files,
		Version:      "test-real",
		Demo:         false,
	})
	if err != nil {
		t.Fatalf("new real server: %v", err)
	}
	defer s.Close()

	// 第 1 次采样：建立 500GB 基线，不污染「今日」
	s.sampleWritersAndRecord(false)
	time.Sleep(150 * time.Millisecond)

	// 第 2 次采样：+10MB 真实增量
	writeTestFile(t, filepath.Join(procRoot, "200/io"), "write_bytes: 500010000000\ncancelled_write_bytes: 0\n")
	s.sampleWritersAndRecord(true)

	for _, period := range []string{"live", "day", "month", "total"} {
		rec := httptest.NewRecorder()
		s.handleWriters(rec, httptest.NewRequest(http.MethodGet, "/api/writers?period="+period, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("writers period=%s status=%d", period, rec.Code)
		}
		var snap struct {
			Available bool   `json:"available"`
			Period    string `json:"period"`
			Writers   []struct {
				Name             string  `json:"name"`
				WriteBytesPerSec float64 `json:"write_bytes_per_sec"`
				PeriodWriteBytes uint64  `json:"period_write_bytes"`
				TotalWriteBytes  uint64  `json:"total_write_bytes"`
			} `json:"writers"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &snap); err != nil {
			t.Fatalf("decode writers period=%s: %v", period, err)
		}
		if !snap.Available || len(snap.Writers) == 0 || snap.Writers[0].Name != "zfsv3" {
			t.Fatalf("unexpected writers period=%s: %+v", period, snap)
		}
		switch period {
		case "live":
			if snap.Writers[0].WriteBytesPerSec <= 0 {
				t.Fatalf("expected live bps > 0, got %+v", snap.Writers[0])
			}
		case "day", "month":
			if snap.Writers[0].PeriodWriteBytes != 10_000_000 {
				t.Fatalf("period=%s expected exact 10MB delta (not 500GB boot total), got %d", period, snap.Writers[0].PeriodWriteBytes)
			}
		case "total":
			if snap.Writers[0].PeriodWriteBytes < 500_010_000_000 {
				t.Fatalf("period=total expected >= 500.01GB, got %d", snap.Writers[0].PeriodWriteBytes)
			}
		}
	}
}

func TestWritersDateUsesSavedDailyRecords(t *testing.T) {
	const testPassword = "date-ranking-test-2026"
	dataDir := t.TempDir()
	procRoot := t.TempDir()
	writeTestFile(t, filepath.Join(procRoot, "1/comm"), "init\n")
	s, err := New(Config{
		SysRoot:      t.TempDir(),
		ProcRoot:     procRoot,
		DataDir:      dataDir,
		WebFS:        webui.Files,
		InitAuthUser: "writer-test",
		InitAuthPass: testPassword,
	})
	if err != nil {
		t.Fatalf("new server: %v", err)
	}
	defer s.Close()

	now := time.Now().Local()
	selected := now.AddDate(0, 0, -2)
	s.writersDaily.RecordDeltas(selected, []store.WriterDelta{
		{Key: "syncd|backup", Name: "syncd", Container: "backup", Category: "app", Target: "sysdisk", Command: "syncd --old", ActiveFiles: []string{"/var/lib/backup.db"}, HasFileEvidence: true, DeltaBytes: 300},
		{Key: "jbd2/md1-8|", Name: "jbd2/md1-8", Category: "system", Target: "datadisk", DeltaBytes: 100},
		{Key: "archiver|", Name: "archiver", Category: "app", Target: "other", DeltaBytes: 100},
	})
	s.writersDaily.RecordDeltas(now, []store.WriterDelta{
		{Key: "syncd|backup", Name: "syncd", Container: "backup", Category: "docker", Target: "datadisk", Command: "syncd --new", ActiveFiles: []string{"/data/backup.db"}, HasFileEvidence: true, DeltaBytes: 800, BootTotal: 12000},
		{Key: "jbd2/md1-8|", Name: "jbd2/md1-8", Category: "system", Target: "sysdisk", ActiveFiles: []string{"/var/log/journal"}, DeltaBytes: 900},
		{Key: "new-writer|", Name: "new-writer", Category: "app", Target: "sysdisk", DeltaBytes: 1000},
	})
	if err := s.writersDaily.Flush(); err != nil {
		t.Fatalf("flush writer records: %v", err)
	}
	reopened, err := store.OpenWritersDaily(dataDir, 180)
	if err != nil {
		t.Fatalf("reopen writer records: %v", err)
	}
	s.writersDaily = reopened

	handler := s.Handler()
	endpoint := "/api/writers?period=date"
	selectedDate := selected.Format(time.DateOnly)
	unauth := httptest.NewRecorder()
	handler.ServeHTTP(unauth, httptest.NewRequest(http.MethodGet, endpoint+"&date="+selectedDate, nil))
	if unauth.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated date ranking status = %d, want 401", unauth.Code)
	}

	login := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(fmt.Sprintf(`{"username":"writer-test","password":%q}`, testPassword)))
	login.Header.Set("Content-Type", "application/json")
	loggedIn := httptest.NewRecorder()
	handler.ServeHTTP(loggedIn, login)
	cookies := loggedIn.Result().Cookies()
	if loggedIn.Code != http.StatusOK || len(cookies) == 0 {
		t.Fatalf("login status = %d: %s", loggedIn.Code, loggedIn.Body.String())
	}
	get := func(query string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, endpoint+query, nil)
		for _, cookie := range cookies {
			req.AddCookie(cookie)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	getSnapshot := func(date string) iotop.Snapshot {
		t.Helper()
		rec := get("&date=" + date)
		var snap iotop.Snapshot
		if err := json.Unmarshal(rec.Body.Bytes(), &snap); rec.Code != http.StatusOK || err != nil {
			t.Fatalf("date %s status = %d, decode error = %v: %s", date, rec.Code, err, rec.Body.String())
		}
		if snap.Period != "date" || !strings.Contains(snap.PeriodLabel, date) || snap.Writers == nil {
			t.Fatalf("invalid date snapshot: %+v", snap)
		}
		return snap
	}

	snap := getSnapshot(selectedDate)
	if !snap.Available || snap.TrackedDays != 1 || len(snap.Writers) != 3 || !strings.Contains(snap.Note, "部分") {
		t.Fatalf("unexpected date snapshot: %+v", snap)
	}
	for i, name := range []string{"syncd", "archiver", "jbd2/md1-8"} {
		writer := snap.Writers[i]
		if writer.Name != name || writer.PID != 0 || writer.WriteBytesPerSec != 0 || writer.TotalWriteBytes != 0 {
			t.Fatalf("unexpected writer at position %d: %+v", i, writer)
		}
	}
	if first := snap.Writers[0]; first.PeriodWriteBytes != 300 || first.Target != "sysdisk" || first.Category != "app" || first.Container != "backup" || first.Command != "syncd --old" || len(first.ActiveFiles) != 1 || first.ActiveFiles[0] != "/var/lib/backup.db" {
		t.Fatalf("incorrect saved writer metadata: %+v", first)
	}
	if journal := snap.Writers[2]; journal.PeriodWriteBytes != 100 || journal.Target != "datadisk" || len(journal.ActiveFiles) != 0 {
		t.Fatalf("journal writer contains metadata from a different date: %+v", journal)
	}
	if len(snap.Mounts) != 0 || len(snap.AllMounts) != 0 {
		t.Fatalf("unexpected current mount data: %+v", snap)
	}
	if today := getSnapshot(now.Format(time.DateOnly)); !today.Available || len(today.Writers) != 3 || today.Writers[0].Name != "new-writer" {
		t.Fatalf("unexpected current date snapshot: %+v", today)
	}

	invalidQueries := []string{
		"", "&date=", "&date=2024-2-09", "&date=2024-02-30", "&date=2024-02-09%20", "&date=0000-01-01",
		"&date=" + selectedDate + "&date=" + selectedDate,
		"&date=" + selectedDate + "&date=%GG",
		"&date=" + now.AddDate(0, 0, 2).Format(time.DateOnly),
	}
	for _, query := range invalidQueries {
		rec := get(query)
		var payload map[string]string
		if err := json.Unmarshal(rec.Body.Bytes(), &payload); rec.Code != http.StatusBadRequest || err != nil || payload["error"] == "" {
			t.Errorf("invalid date query %q: status %d, body %s", query, rec.Code, rec.Body.String())
		}
	}

	emptyDate := now.AddDate(0, 0, -3).Format(time.DateOnly)
	if empty := getSnapshot(emptyDate); !empty.Available || len(empty.Writers) != 0 || !strings.Contains(empty.Note, "暂无") {
		t.Fatalf("unexpected empty date snapshot: %+v", empty)
	}
	settings := s.settings.Get()
	settings.EnableProcessIO = false
	if _, err := s.settings.Save(settings); err != nil {
		t.Fatalf("disable tracking: %v", err)
	}
	if saved := getSnapshot(selectedDate); !saved.Available || len(saved.Writers) != 3 || !strings.Contains(saved.Note, "已关闭") {
		t.Fatalf("saved date should remain available with tracking disabled: %+v", saved)
	}
	if empty := getSnapshot(emptyDate); empty.Available || len(empty.Writers) != 0 || !strings.Contains(empty.Note, "已关闭") {
		t.Fatalf("unexpected empty date snapshot with tracking disabled: %+v", empty)
	}
	if s.lastWritersHit.Load() != 0 || !s.iotopSampler.Last().GeneratedAt.IsZero() {
		t.Fatal("date requests activated live process sampling")
	}
}

func TestWritersDateRetainsDiskLeadersAfterRestart(t *testing.T) {
	const journalName = "jbd2/md1-8"
	procRoot := t.TempDir()
	writeTestFile(t, filepath.Join(procRoot, "1/comm"), "init\n")
	mountInfo := filepath.Join(procRoot, "1/mountinfo")
	writeTestFile(t, mountInfo, "31 20 9:1 / / rw - ext4 /dev/md1 rw\n")
	cfg := Config{SysRoot: t.TempDir(), ProcRoot: procRoot, DataDir: t.TempDir(), WebFS: webui.Files}
	before, err := New(cfg)
	if err != nil {
		t.Fatalf("new server: %v", err)
	}
	t.Cleanup(before.Close)

	makeWriters := func(dominantTarget string) []store.WriterDelta {
		writers := []store.WriterDelta{
			{Key: journalName + "|", Name: journalName, Target: "sysdisk", DeltaBytes: 500,
				Command: "journal --host=192.0.2.1", ActiveFiles: []string{"/run/journal.sock", "/data/journal"}},
			{Key: "mixed|", Name: "mixed", Target: "mixed", DeltaBytes: 400},
		}
		for i := range 285 {
			name := fmt.Sprintf("dominant-%03d", i)
			writers = append(writers, store.WriterDelta{
				Key: name + "|", Name: name, Target: dominantTarget, DeltaBytes: 2000 - uint64(i),
			})
		}
		for i := range 12 {
			for _, target := range []string{"sysdisk", "datadisk"} {
				name := fmt.Sprintf("%s-%02d", target, i)
				writers = append(writers, store.WriterDelta{
					Key: name + "|", Name: name, Target: target, DeltaBytes: 300 - uint64(i),
				})
			}
		}
		return writers
	}

	now := time.Now().Local()
	archive := now.AddDate(0, 0, -2)
	before.writersDaily.RecordDeltas(archive, makeWriters("other"))
	before.writersDaily.RecordDeltas(now, makeWriters("datadisk"))
	if err := before.writersDaily.Flush(); err != nil {
		t.Fatalf("flush writer records: %v", err)
	}

	check := func(s *Server, date time.Time, wantRows, wantData int, sanitized bool) {
		t.Helper()
		rec := httptest.NewRecorder()
		s.handleWriters(rec, httptest.NewRequest(http.MethodGet, "/api/writers?period=date&date="+date.Format(time.DateOnly), nil))
		var snap iotop.Snapshot
		if err := json.Unmarshal(rec.Body.Bytes(), &snap); rec.Code != http.StatusOK || err != nil || !snap.Available {
			t.Fatalf("date %s status %d, decode error %v: %s", date.Format(time.DateOnly), rec.Code, err, rec.Body.String())
		}
		if len(snap.Writers) != wantRows || snap.Writers[0].Name != "dominant-000" {
			t.Fatalf("date %s has %d rows, want %d with the largest writer first", date.Format(time.DateOnly), len(snap.Writers), wantRows)
		}
		systemCount, dataCount, mixedCount := 0, 0, 0
		var journal iotop.WriterProc
		for i, writer := range snap.Writers {
			if i > 0 && writer.PeriodWriteBytes > snap.Writers[i-1].PeriodWriteBytes {
				t.Fatalf("date %s ranking is out of order at %s", date.Format(time.DateOnly), writer.Name)
			}
			switch writer.ScopeHint {
			case "sysdisk":
				systemCount++
			case "datadisk":
				dataCount++
			case "mixed":
				mixedCount++
			}
			if writer.Name == journalName {
				journal = writer
			}
		}
		if systemCount != 10 || dataCount != wantData || mixedCount != 1 {
			t.Fatalf("date %s has %d system, %d data, %d mixed matches, want 10, %d, 1", date.Format(time.DateOnly), systemCount, dataCount, mixedCount, wantData)
		}
		if journal.Target != "sysdisk" || journal.PeriodWriteBytes != 500 {
			t.Fatalf("date %s lost recorded journal attribution: %+v", date.Format(time.DateOnly), journal)
		}
		if sanitized && (strings.Contains(journal.Command, "192.0.2.1") || journal.Command == "" || len(journal.ActiveFiles) != 1 || journal.ActiveFiles[0] != "/data/journal") {
			t.Fatalf("restart failed to sanitize legacy metadata: %+v", journal)
		}
	}
	check(before, now, 75, 64, false)
	if got := len(before.writersDaily.TopDate(now.Format(time.DateOnly), 1000)); got != 267 {
		t.Fatalf("today's memory cache retains %d rows, want 256 overall, 10 system leaders and 1 mixed leader", got)
	}
	check(before, archive, 61, 10, false)
	before.Close()

	writeTestFile(t, mountInfo, "31 20 9:2 / / rw - ext4 /dev/md2 rw\n")
	mounts := iotop.ResolveAllMounts(procRoot)
	if target, evidence := iotop.ClassifyWriterTargetForReconcile(journalName, "", "", nil, mounts); target != "datadisk" || !evidence {
		t.Fatalf("changed mount fixture did not change current attribution: %q, evidence %t", target, evidence)
	}
	after, err := New(cfg)
	if err != nil {
		t.Fatalf("restart server: %v", err)
	}
	t.Cleanup(after.Close)
	check(after, now, 51, 40, true)
	check(after, archive, 61, 10, true)
}

func TestDefaultMaskModelTailAndSecurityGuards(t *testing.T) {
	if got := maskModelTail("BJTD4R"); got != "BJTD**" {
		t.Fatalf("expected 6-char eMMC PNM BJTD4R -> BJTD**, got %q", got)
	}
	if got := maskModelTail("DEMO-IRONWOLF-4T"); got != "DEMO-IRONWOL****" {
		t.Fatalf("expected long model tail masked, got %q", got)
	}

	s, err := New(Config{
		Listen:       ":0",
		DataDir:      t.TempDir(),
		ScanInterval: time.Minute,
		Retain:       180 * 24 * time.Hour,
		MinGap:       time.Hour,
		WebFS:        webui.Files,
		Version:      "test-v040",
		Demo:         true,
	})
	if err != nil {
		t.Fatalf("new demo server: %v", err)
	}
	defer s.Close()

	// 默认不传 mask_model 时也应隐藏型号尾段编号与颗粒料号尾段
	rec := httptest.NewRecorder()
	s.handleReport(rec, httptest.NewRequest(http.MethodGet, "/api/report", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("report status=%d", rec.Code)
	}
	var rep SanitizedReport
	if err := json.Unmarshal(rec.Body.Bytes(), &rep); err != nil {
		t.Fatalf("decode report: %v", err)
	}
	if len(rep.EMMC) == 0 || !strings.HasSuffix(rep.EMMC[0].Model, "****") {
		t.Fatalf("expected default report to mask EMMC model tail, got %+v", rep.EMMC)
	}
	if rep.EMMC[0].FlashRef != nil && !strings.HasSuffix(rep.EMMC[0].FlashRef.PartNumber, "****") {
		t.Fatalf("expected default report to mask FlashRef.PartNumber tail, got %+v", rep.EMMC[0].FlashRef)
	}
	if len(rep.Disks) == 0 || !strings.HasSuffix(rep.Disks[0].Model, "****") {
		t.Fatalf("expected default report to mask physical disk model tail, got %+v", rep.Disks)
	}

	// 非法 HTTP Method 应返回 405
	delRec := httptest.NewRecorder()
	s.handleSettings(delRec, httptest.NewRequest(http.MethodDelete, "/api/settings", nil))
	if delRec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405 on DELETE /api/settings, got %d", delRec.Code)
	}
}

func TestRound1ServerRegressions(t *testing.T) {
	s, err := New(Config{
		Listen:       ":0",
		DataDir:      t.TempDir(),
		ScanInterval: time.Minute,
		Retain:       180 * 24 * time.Hour,
		MinGap:       time.Hour,
		WebFS:        webui.Files,
		Version:      "test-r1",
		Demo:         true,
	})
	if err != nil {
		t.Fatalf("new demo server: %v", err)
	}
	defer s.Close()

	// 1. CSRF 防护：跨站 Sec-Fetch-Site 与非 JSON Content-Type 必须被拦截
	crossReq := httptest.NewRequest(http.MethodPost, "/api/settings", strings.NewReader(`{"endurance_factor":3000}`))
	crossReq.Header.Set("Content-Type", "application/json")
	crossReq.Header.Set("Sec-Fetch-Site", "cross-site")
	crossRec := httptest.NewRecorder()
	s.handleSettings(crossRec, crossReq)
	if crossRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on cross-site POST /api/settings, got %d", crossRec.Code)
	}

	plainReq := httptest.NewRequest(http.MethodPost, "/api/settings", strings.NewReader(`{"endurance_factor":3000}`))
	plainReq.Header.Set("Content-Type", "text/plain")
	plainRec := httptest.NewRecorder()
	s.handleSettings(plainRec, plainReq)
	if plainRec.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("expected 415 on text/plain POST /api/settings, got %d", plainRec.Code)
	}

	okReq := httptest.NewRequest(http.MethodPost, "/api/settings", strings.NewReader(`{"endurance_factor":3000}`))
	okReq.Header.Set("Content-Type", "application/json")
	okReq.Header.Set("Sec-Fetch-Site", "same-origin")
	okRec := httptest.NewRecorder()
	s.handleSettings(okRec, okReq)
	if okRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on same-origin JSON POST /api/settings, got %d: %s", okRec.Code, okRec.Body.String())
	}

	// 2. /api/health 绝不序列化暴露硬件序列号 serial 字段
	hRec := httptest.NewRecorder()
	s.handleHealth(hRec, httptest.NewRequest(http.MethodGet, "/api/health", nil))
	if strings.Contains(hRec.Body.String(), `"serial"`) {
		t.Fatalf("/api/health must not expose hardware serial field: %s", hRec.Body.String())
	}

	// 3. diskSMARTToSystemDeviceWithOpts 遵循自定义 TempWarnNVMe，且坏道告警不得误报"严重过热"
	opts := health.ProbeOptions{TempWarnHDD: 52, TempWarnNVMe: 75}
	nvmeCool := health.DiskSMART{
		Device:      "/dev/nvme0n1",
		Kind:        "NVMe SSD",
		Available:   true,
		TempC:       70,
		HealthLevel: "ok",
	}
	sysDev := diskSMARTToSystemDeviceWithOpts(nvmeCool, "nvme_sys", "主系统盘", "NVMe", nil, nil, 1000, opts)
	if sysDev.Health.Level != "ok" {
		t.Fatalf("expected 70C NVMe under 75C warn threshold to remain ok, got %+v", sysDev.Health)
	}
	badDisk := health.DiskSMART{
		Device:             "/dev/sda",
		Kind:               "SATA SSD",
		Available:          true,
		TempC:              40,
		ReallocatedDelta7d: 5,
		HealthLevel:        "crit",
	}
	badSys := diskSMARTToSystemDeviceWithOpts(badDisk, "sata_sys", "主系统盘", "SATA", nil, nil, 1000, opts)
	if strings.Contains(badSys.Health.Headline, "过热") {
		t.Fatalf("bad-sector crit must not be mislabeled as overheating: %q", badSys.Health.Headline)
	}

	// 4. /api/report 的 ReportEMMC 暴露 health_source 字段
	repRec := httptest.NewRecorder()
	s.handleReport(repRec, httptest.NewRequest(http.MethodGet, "/api/report", nil))
	if !strings.Contains(repRec.Body.String(), `"health_source"`) {
		t.Fatalf("expected health_source in /api/report JSON")
	}
}

func TestRound2ServerRegressions(t *testing.T) {
	s, err := New(Config{
		Listen:       ":0",
		DataDir:      t.TempDir(),
		ScanInterval: time.Minute,
		Retain:       180 * 24 * time.Hour,
		MinGap:       time.Hour,
		WebFS:        webui.Files,
		Version:      "test-r2",
		Demo:         true,
	})
	if err != nil {
		t.Fatalf("new demo server: %v", err)
	}
	defer s.Close()

	// 1. CSRF 反向代理兼容性：浏览器强校验的 Sec-Fetch-Site: same-origin 即使经反代重写了 Host 也应放行；
	//    但 Sec-Fetch-Site: cross-site 或无 Fetch Metadata 且 Origin 与 Host 不一致时必须拒绝 403。
	proxyReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:15688/api/settings", strings.NewReader(`{"endurance_factor":1500}`))
	proxyReq.Host = "127.0.0.1:15688"
	proxyReq.Header.Set("Content-Type", "application/json")
	proxyReq.Header.Set("Origin", "https://nas.example.com")
	proxyReq.Header.Set("Sec-Fetch-Site", "same-origin")
	proxyRec := httptest.NewRecorder()
	s.handleSettings(proxyRec, proxyReq)
	if proxyRec.Code != http.StatusOK {
		t.Fatalf("expected reverse-proxy same-origin POST to succeed, got %d: %s", proxyRec.Code, proxyRec.Body.String())
	}

	evilOriginReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:15688/api/settings", strings.NewReader(`{"endurance_factor":500}`))
	evilOriginReq.Host = "127.0.0.1:15688"
	evilOriginReq.Header.Set("Content-Type", "application/json")
	evilOriginReq.Header.Set("Origin", "https://evil.example.com")
	evilRec := httptest.NewRecorder()
	s.handleSettings(evilRec, evilOriginReq)
	if evilRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for mismatched Origin without same-origin Sec-Fetch-Site, got %d", evilRec.Code)
	}

	// 2. /api/report 暴露 level_label：寿命估算默认关闭时不按 <180 天升 warn；开启后必须升级 overall_level 为 warn 并体现系统盘原因
	s.mu.Lock()
	if len(s.last) > 0 {
		s.last = s.last[:1]
		s.last[0].Name = "mmcblk9-shortlife"
		s.last[0].Health.Level = "ok"
		s.last[0].Health.LevelLabel = "状态正常"
		s.last[0].Health.UsedPercent = 70
		s.last[0].SizeBytes = 32_000_000_000
		s.last[0].LifeTimeTypA = 7
		s.last[0].LifeTimeTypB = 7
		s.last[0].PreEOLInfo = 1
	}
	devName := s.last[0].Name
	s.mu.Unlock()
	// 清空演示物理盘告警，确保本段断言严格验证 eMMC 寿命估算开关对 OverallLevel / OverallReason 的控制
	s.sysMu.Lock()
	s.sysLast.Disks = nil
	s.sysMu.Unlock()
	// 注入高强度 20 天历史日均写入（200 GB/天，覆盖 30 天稳健中位数），使 32GB * 1500x * 30% = 14.4 TB 在 72 天内耗尽（< 180 天）
	now := time.Now().Local()
	for d := 1; d <= 20; d++ {
		s.dailyIO.SeedDay(devName, now.AddDate(0, 0, -d).Format("2006-01-02"), 200_000_000_000, 86400)
	}
	repOffRec := httptest.NewRecorder()
	s.handleReport(repOffRec, httptest.NewRequest(http.MethodGet, "/api/report", nil))
	if repOffRec.Code != http.StatusOK {
		t.Fatalf("report off status=%d", repOffRec.Code)
	}
	var repOff SanitizedReport
	if err := json.Unmarshal(repOffRec.Body.Bytes(), &repOff); err != nil {
		t.Fatalf("decode report off: %v", err)
	}
	if strings.Contains(repOff.OverallReason, "系统盘") || strings.Contains(repOff.OverallReason, "剩余时长") {
		t.Fatalf("expected report overall_reason not to blame sysdisk lifespan when show_lifespan_estimate=false, got %q (%s)", repOff.OverallLevel, repOff.OverallReason)
	}

	onEstReq := httptest.NewRequest(http.MethodPost, "/api/settings", strings.NewReader(`{"show_lifespan_estimate":true}`))
	onEstReq.Header.Set("Content-Type", "application/json")
	onEstRec := httptest.NewRecorder()
	s.handleSettings(onEstRec, onEstReq)
	if onEstRec.Code != http.StatusOK {
		t.Fatalf("enable lifespan estimate status=%d", onEstRec.Code)
	}
	repRec := httptest.NewRecorder()
	s.handleReport(repRec, httptest.NewRequest(http.MethodGet, "/api/report", nil))
	if repRec.Code != http.StatusOK {
		t.Fatalf("report status=%d", repRec.Code)
	}
	var rep SanitizedReport
	if err := json.Unmarshal(repRec.Body.Bytes(), &rep); err != nil {
		t.Fatalf("decode report: %v", err)
	}
	if rep.OverallLevel != "warn" || !strings.Contains(rep.OverallReason, "系统盘") {
		t.Fatalf("expected report overall_level=warn citing sysdisk when show_lifespan_estimate=true, got %q (%s)", rep.OverallLevel, rep.OverallReason)
	}
	if len(rep.EMMC) == 0 || rep.EMMC[0].LevelLabel == "" || rep.EMMC[0].Level != "warn" {
		t.Fatalf("expected short-lifespan EMMC level/label upgraded to warn, got %+v", rep.EMMC)
	}

	// 3. The daily endurance summary and legacy counter window cannot fill
	// the 24-hour field when the current disk has no observed intervals.
	realSrv, err := New(Config{
		Listen:       ":0",
		SysRoot:      t.TempDir(),
		ProcRoot:     t.TempDir(),
		DataDir:      t.TempDir(),
		ScanInterval: time.Minute,
		Retain:       180 * 24 * time.Hour,
		MinGap:       time.Hour,
		WebFS:        webui.Files,
		Version:      "test-r2-real",
		Demo:         false,
	})
	if err != nil {
		t.Fatalf("new real server: %v", err)
	}
	defer realSrv.Close()
	realSrv.mu.Lock()
	realSrv.last = []emmc.Device{{Name: "mmcblk0", SizeBytes: 32_000_000_000}}
	realSrv.mu.Unlock()
	realSrv.ioMu.Lock()
	realSrv.ioCum["mmcblk0"] = []cumPoint{
		{Time: now.Add(-60 * time.Second), Bytes: 1000},
		{Time: now, Bytes: 1000},
	}
	realSrv.ioMu.Unlock()
	realSrv.dailyIO.SeedDay("mmcblk0", now.Format("2006-01-02"), 0, 7200)
	ioRec := httptest.NewRecorder()
	realSrv.handleDiskIO(ioRec, httptest.NewRequest(http.MethodGet, "/api/disk-io", nil))
	if ioRec.Code != http.StatusOK {
		t.Fatalf("disk-io status=%d", ioRec.Code)
	}
	var ioResp struct {
		Devices []diskIODevice `json:"devices"`
	}
	if err := json.Unmarshal(ioRec.Body.Bytes(), &ioResp); err != nil {
		t.Fatalf("decode disk-io: %v", err)
	}
	if len(ioResp.Devices) == 0 || ioResp.Devices[0].SampleWindowSeconds != 0 || ioResp.Devices[0].Write24hMiB != 0 {
		t.Fatalf("unobserved rolling window used legacy measurements: %+v", ioResp.Devices)
	}

	const diskKey = "disk:test-idle"
	realSrv.ioMu.Lock()
	realSrv.blockWriteDisks = map[string]blockWriteDiskSample{"mmcblk0": {key: diskKey}}
	realSrv.ioMu.Unlock()
	var idle uint64
	for _, end := range []time.Time{now.Add(-4 * time.Minute), now.Add(-time.Minute)} {
		realSrv.blockWrites.Record(diskKey, store.BlockWriteInterval{StartedAt: end.Add(-30 * time.Second), EndedAt: end, DiskBytes: &idle})
	}
	ioRec = httptest.NewRecorder()
	realSrv.handleDiskIO(ioRec, httptest.NewRequest(http.MethodGet, "/api/disk-io", nil))
	if err := json.Unmarshal(ioRec.Body.Bytes(), &ioResp); ioRec.Code != http.StatusOK || err != nil || len(ioResp.Devices) == 0 {
		t.Fatalf("disk-io status %d: %s (decode: %v)", ioRec.Code, ioRec.Body, err)
	}
	if d := ioResp.Devices[0]; d.SampleWindowSeconds != 60 || d.Write24hMiB != 0 || d.DWPD24h == nil || *d.DWPD24h != 0 {
		t.Fatalf("idle disk should report 60 measured seconds and zero writes: %+v", d)
	}

	// 4. /api/report 中 ext4_lifetime 设备：默认关闭寿命估算时保持 unknown / ext4 实测追踪；开启估算并切 500× 后同步为 warn
	demoS := newTestServer(t)
	defer demoS.Close()
	extOffRec := httptest.NewRecorder()
	demoS.handleReport(extOffRec, httptest.NewRequest(http.MethodGet, "/api/report?device="+url.QueryEscape("sda（演示·Z425桥接）"), nil))
	if extOffRec.Code != http.StatusOK {
		t.Fatalf("ext4 default-off report status=%d", extOffRec.Code)
	}
	var extOffRep SanitizedReport
	if err := json.Unmarshal(extOffRec.Body.Bytes(), &extOffRep); err != nil {
		t.Fatalf("decode ext4 off report: %v", err)
	}
	for _, item := range extOffRep.EMMC {
		if item.HealthSource == "ext4_lifetime" {
			if item.Level != "unknown" || item.LevelLabel != "ext4 实测追踪" || item.EstRemainDays != nil {
				t.Fatalf("ext4_lifetime with lifespan off should stay unknown/ext4 实测追踪 without estimates, got %+v", item)
			}
		}
	}

	setReq := httptest.NewRequest(http.MethodPost, "/api/settings", strings.NewReader(`{"show_lifespan_estimate":true,"endurance_factor":500}`))
	setReq.Header.Set("Content-Type", "application/json")
	setRec := httptest.NewRecorder()
	demoS.handleSettings(setRec, setReq)
	if setRec.Code != http.StatusOK {
		t.Fatalf("settings status=%d", setRec.Code)
	}
	extRepRec := httptest.NewRecorder()
	demoS.handleReport(extRepRec, httptest.NewRequest(http.MethodGet, "/api/report?device="+url.QueryEscape("sda（演示·Z425桥接）"), nil))
	if extRepRec.Code != http.StatusOK {
		t.Fatalf("ext4 report status=%d", extRepRec.Code)
	}
	var extRep SanitizedReport
	if err := json.Unmarshal(extRepRec.Body.Bytes(), &extRep); err != nil {
		t.Fatalf("decode ext4 report: %v", err)
	}
	var extDev *ReportEMMC
	for i := range extRep.EMMC {
		if extRep.EMMC[i].HealthSource == "ext4_lifetime" {
			extDev = &extRep.EMMC[i]
			break
		}
	}
	if extDev == nil {
		t.Fatalf("missing ext4_lifetime device in demo report")
	}
	if extDev.Level != "warn" || extDev.UsedPercent < 80 || extDev.LevelLabel == "状态正常（估算）" || !strings.Contains(extDev.Headline, "500×") {
		t.Fatalf("ext4_lifetime report fields out of sync after switching to 500x: %+v", extDev)
	}
}

func TestShowLifespanEstimateDefaultOffAndToggle(t *testing.T) {
	s := newTestServer(t)
	defer s.Close()

	// 1. 默认设置与默认报告均关闭寿命年限估算
	getRec := httptest.NewRecorder()
	s.handleSettings(getRec, httptest.NewRequest(http.MethodGet, "/api/settings", nil))
	if getRec.Code != http.StatusOK {
		t.Fatalf("GET /api/settings status=%d", getRec.Code)
	}
	var defSt store.Settings
	if err := json.Unmarshal(getRec.Body.Bytes(), &defSt); err != nil {
		t.Fatalf("decode default settings: %v", err)
	}
	if defSt.ShowLifespanEstimate {
		t.Fatalf("expected ShowLifespanEstimate default false, got true")
	}

	repRec := httptest.NewRecorder()
	s.handleReport(repRec, httptest.NewRequest(http.MethodGet, "/api/report", nil))
	if repRec.Code != http.StatusOK {
		t.Fatalf("GET /api/report status=%d", repRec.Code)
	}
	var defRep SanitizedReport
	if err := json.Unmarshal(repRec.Body.Bytes(), &defRep); err != nil {
		t.Fatalf("decode default report: %v", err)
	}
	if defRep.ShowLifespanEstimate {
		t.Fatalf("expected report ShowLifespanEstimate default false, got true")
	}

	// 2. 开启开关后可持久化并在 /api/settings 与 /api/report 同步返回
	postReq := httptest.NewRequest(http.MethodPost, "/api/settings", strings.NewReader(`{"show_lifespan_estimate":true}`))
	postReq.Header.Set("Content-Type", "application/json")
	postRec := httptest.NewRecorder()
	s.handleSettings(postRec, postReq)
	if postRec.Code != http.StatusOK {
		t.Fatalf("POST /api/settings status=%d", postRec.Code)
	}
	var savedSt store.Settings
	if err := json.Unmarshal(postRec.Body.Bytes(), &savedSt); err != nil {
		t.Fatalf("decode saved settings: %v", err)
	}
	if !savedSt.ShowLifespanEstimate {
		t.Fatalf("expected ShowLifespanEstimate true after POST")
	}

	repRec2 := httptest.NewRecorder()
	s.handleReport(repRec2, httptest.NewRequest(http.MethodGet, "/api/report", nil))
	var onRep SanitizedReport
	if err := json.Unmarshal(repRec2.Body.Bytes(), &onRep); err != nil {
		t.Fatalf("decode enabled report: %v", err)
	}
	if !onRep.ShowLifespanEstimate {
		t.Fatalf("expected report ShowLifespanEstimate true after enabling")
	}
}

func TestReAuditReportIPv6AndLifespan(t *testing.T) {
	// 1. redactIPv6Tokens 必须完整脱敏所有压缩/带区/IPv4映射/带后缀/带前缀/裸端口/MAC重叠 IPv6（零后缀泄露），
	//    同时不误伤时间戳、PCI 地址、代码作用域符，并正常脱敏真实 MAC 地址。
	raw := "conn [240e:390:4a12:5b6c::abcd]:15688 peer 240e:390::a1b2:c3d4 cidr 2001:db8::/32 short ::1234:5678 ll fe80::1%eth0 v4m ::ffff:192.168.1.5.bak " +
		"v4multi ::ffff:192.168.1.5.db.bak u1 backup_240e:390:4a12:5b6c:1:2:3:4.tar.gz u2 log_fe80::1.txt u3 backup_240e:390::1.db u4 240e:390::1_backup.db u5 240e:390::1:timeout u6 240e:390::1:error u7 240e:390::1:failed u8 240e:390::1:auth u9 240e:390::1:8080ms " +
		"f1 /data/cache/240e:390:4a12:5b6c::abcd.db f2 /etc/240e:390::1.conf p1 ipv6:240e:390:4a12:5b6c:1111:2222:3333:4444 " +
		"p2 deadbeef:240e:390::abcd p3 listen:::240e:390:1:2 bare 240e:390:4a12:5b6c:1:2:3:4:8080 macov 240e:390:12:34:56:78:9a:bc " +
		"realmac AA:BB:CC:DD:EE:FF cpp std::vector rust app::db file backup_12:34:56.tar.gz pci 0000:01:00.0"
	clean := sanitizeText(raw)
	for _, leaked := range []string{"240e", "4a12", "5b6c", "abcd", "a1b2", "c3d4", "2001", "db8", "1234:5678", "fe80", "192.168", "168.1.5", "1111:2222", "AA:BB"} {
		if strings.Contains(clean, leaked) {
			t.Fatalf("sanitizeText leaked sensitive fragment %q in %q", leaked, clean)
		}
	}
	for _, preserved := range []string{"backup_12:34:56.tar.gz", "0000:01:00.0", "std::vector", "app::db", "xx:xx:xx:xx:xx:xx", ".db.bak", "_backup.db", ":timeout", ":error", ":failed", ":auth", ":8080ms"} {
		if !strings.Contains(clean, preserved) {
			t.Fatalf("sanitizeText corrupted expected token %q in %q", preserved, clean)
		}
	}

	// 2. isShortRemainLifespan：若 EstRemainDays >= 180 必须直接返回 false，不得被高 ext4Daily 误判为 <180 天；
	//    若 EstRemainDays < 180 则返回 true；且 0x0a 0xff 混合档位能正常取到有效档位 10 参与实测校准。
	days365 := 365.0
	dSafe := ReportEMMC{
		Name:              "sda",
		Kind:              "emmc_sata_bridge",
		HealthSource:      "ext4_lifetime",
		SizeBytes:         32_000_000_000,
		EstRemainDays:     &days365,
		Ext4AgeDays:       400,
		Ext4DailyAvgBytes: 300_000_000_000, // 若走错回退分支会被误算成 <180 天
	}
	if isShortRemainLifespan(dSafe, store.DailyIOSummary{}, "sda", 1000) {
		t.Fatalf("EstRemainDays=365 must NOT trigger isShortRemainLifespan")
	}
	days90 := 90.0
	dShort := ReportEMMC{Name: "mmcblk0", Kind: "emmc", EstRemainDays: &days90}
	if !isShortRemainLifespan(dShort, store.DailyIOSummary{}, "mmcblk0", 1000) {
		t.Fatalf("EstRemainDays=90 must trigger isShortRemainLifespan")
	}
	dMixedReserved := ReportEMMC{
		Name:         "mmcblk0",
		Kind:         "emmc",
		SizeBytes:    32_000_000_000,
		LifeTimeTypA: 10,
		LifeTimeTypB: 255, // 保留值，绝不能遮蔽合法的 A=10
		UsedPercent:  95,
	}
	sumMixed := store.DailyIOSummary{
		CalibratedTierBytes: 1_000_000_000_000, // 剩余 1 档 = 1 TB
		StableDailyBytes:    10_000_000_000,    // 10 GB/天 -> 100 天 (<180天)
		TrackedDays:         14,
	}
	if !isShortRemainLifespan(dMixedReserved, sumMixed, "mmcblk0", 1000) {
		t.Fatalf("0x0a/0xff mixed JEDEC tier should use valid tier 10 -> 100d < 180d")
	}

	// 3. sanitizeDevicesForLifespan 关闭寿命估算时：
	//    a) breaker_timeout 熔断盘必须保留 warn + 探测已熔断，不得被降为 ok；
	//    b) unauthorized 带括号内逗号的前缀必须完整保留，不得在括号内截断。
	extDevs := []emmc.Device{
		{
			Name:                  "sda",
			Kind:                  "emmc_sata_bridge",
			Ext4TotalWrittenBytes: 5_000_000_000_000,
			Health: emmc.Health{
				Source:      "ext4_lifetime",
				Level:       "warn",
				LevelLabel:  "探测已熔断",
				UsedPercent: 85,
				Headline:    "板载 eMMC（USB/SATA 桥接）（单次 SMART 探测超时已自动熔断），已基于 ext4 超级块建盘累计写入估算损耗。",
			},
		},
		{
			Name:                  "sdb",
			Kind:                  "sata_sys",
			Ext4TotalWrittenBytes: 2_000_000_000_000,
			Health: emmc.Health{
				Source:      "ext4_lifetime",
				Level:       "warn",
				UsedPercent: 85,
				Headline:    "SATA 系统盘（未授权读取 SMART，请确认已开启 privileged: true），已基于 ext4 超级块建盘累计写入估算损耗。",
			},
		},
	}
	masked := sanitizeDevicesForLifespan(extDevs, false)
	if len(masked) != 2 || masked[0].Health.Level != "warn" || masked[0].Health.LevelLabel != "探测已熔断" || masked[0].Health.UsedPercent >= 0 {
		t.Fatalf("breaker_timeout ext4 device must keep warn/探测已熔断 when lifespan off, got %+v", masked[0].Health)
	}
	if masked[1].Health.Level != "ok" || !strings.Contains(masked[1].Health.Headline, "请确认已开启 privileged: true）") {
		t.Fatalf("unauthorized ext4 prefix must not be truncated mid-parenthesis, got %+v", masked[1].Health)
	}

	// 4. SMART SSD 仅有 UsedPercent（无 TotalWrittenBytes）时 isShortRemainLifespan 与前端保持一致
	dSmartNoTBW := ReportEMMC{
		Name:           "sda",
		Kind:           "sata_sys",
		SMARTAvailable: true,
		SizeBytes:      128_000_000_000,
		UsedPercent:    50,
	}
	sumHigh := store.DailyIOSummary{
		StableDailyBytes: 500_000_000_000, // 500 GB/天 -> 剩余 64 TB / 0.5 TB/天 = 128 天 < 180 天
		TrackedDays:      14,
	}
	if !isShortRemainLifespan(dSmartNoTBW, sumHigh, "sda", 1000) {
		t.Fatalf("SMART SSD with UsedPercent=50 and TotalWrittenBytes=0 should trigger isShortRemainLifespan (<180d)")
	}
}

func TestDemoWritersRankingKeepsDemoFlagForAllPeriods(t *testing.T) {
	s := newTestServer(t)
	defer s.Close()
	for _, period := range []string{"live", "day", "month", "total", "today", "24h", "7d", "30d"} {
		rec := httptest.NewRecorder()
		s.handleWriters(rec, httptest.NewRequest(http.MethodGet, "/api/writers?period="+period, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("period=%s status=%d", period, rec.Code)
		}
		var snap struct {
			Demo    bool  `json:"demo"`
			Writers []any `json:"writers"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &snap); err != nil {
			t.Fatal(err)
		}
		if !snap.Demo || len(snap.Writers) == 0 {
			t.Fatalf("period=%s demo flag or rows missing: %s", period, rec.Body.String())
		}
	}
}
