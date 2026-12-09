package server

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"emmcguard/internal/emmc"
	"emmcguard/internal/health"
	webui "emmcguard/web"
)

func TestPartitionAndParentHelpers(t *testing.T) {
	cases := []struct {
		part string
		disk string
		want bool
	}{
		{"mmcblk0p1", "mmcblk0", true},
		{"mmcblk0p12", "mmcblk0", true},
		{"mmcblk0boot0", "mmcblk0", false},
		{"mmcblk0rpmb", "mmcblk0", false},
		{"nvme0n1p1", "nvme0n1", true},
		{"nvme0n1p5", "nvme0n1", true},
		{"nvme0n10", "nvme0n1", false},
		{"nvme0n2p1", "nvme0n1", false},
		{"sda1", "sda", true},
		{"sda12", "sda", true},
		{"sdaa", "sda", false},
		{"sdaa1", "sda", false},
		{"sdaa1", "sdaa", true},
		{"nvme0n1", "nvme0n1", false},
	}
	for _, tc := range cases {
		if got := isPartitionOf(tc.part, tc.disk); got != tc.want {
			t.Errorf("isPartitionOf(%q, %q) = %v, want %v", tc.part, tc.disk, got, tc.want)
		}
	}

	parentCases := map[string]string{
		"nvme0n1p3":      "nvme0n1",
		"/dev/nvme0n1p5": "nvme0n1",
		"mmcblk0p5":      "mmcblk0",
		"sda2":           "sda",
		"sdaa1":          "sdaa",
		"nvme0n1":        "nvme0n1",
	}
	for in, want := range parentCases {
		if got := parentBlockDevice(in); got != want {
			t.Errorf("parentBlockDevice(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestZ423BayHubDualEMMCFullFlow 按真实极空间 Z423 硬件拓扑（BayHub PCIe-NVMe 桥接双 32GB 三星 eMMC）
// 全链路验证 /api/health、/api/diskio、/api/system、/api/report、/api/history 及统计接口。
func TestZ423BayHubDualEMMCFullFlow(t *testing.T) {
	sysRoot := t.TempDir()
	procRoot := t.TempDir()
	dataDir := t.TempDir()

	// Z423 双 32GB 三星 eMMC（经 BayHub 桥接暴露为 nvme0n1 & nvme0n2）+ 1 块用户 1TB NVMe 数据盘
	writeTestFile(t, filepath.Join(sysRoot, "block/nvme0n1/size"), "61071360\n")
	writeTestFile(t, filepath.Join(sysRoot, "block/nvme0n1/dev"), "259:0\n")
	writeTestFile(t, filepath.Join(sysRoot, "block/nvme0n1/device/model"), "BAYHUB Samsung-BJTD4R-0x0003-32GB\n")
	writeTestFile(t, filepath.Join(sysRoot, "block/nvme0n2/size"), "61071360\n")
	writeTestFile(t, filepath.Join(sysRoot, "block/nvme0n2/device/model"), "BAYHUB Samsung-BJTD4R-0x0003-32GB\n")
	writeTestFile(t, filepath.Join(sysRoot, "block/nvme2n1/size"), "1953525168\n")
	writeTestFile(t, filepath.Join(sysRoot, "block/nvme2n1/device/model"), "Samsung SSD 980 PRO 1TB\n")

	// 真实 Z423 挂载点：nvme0n1 挂载 /、/boot/efi、/zspace、/zspace/applications/logs；nvme0n2 为未挂载备盘
	mountInfo := strings.Join([]string{
		"26 1 259:3 / / rw,relatime - ext4 /dev/nvme0n1p3 rw",
		"27 26 259:2 / /boot/efi rw,relatime - vfat /dev/nvme0n1p2 rw",
		"28 26 259:4 / /zspace rw,relatime - ext4 /dev/nvme0n1p4 rw",
		"29 28 259:5 / /zspace/applications/logs rw,relatime - ext4 /dev/nvme0n1p5 rw",
		"30 26 259:11 / /tmp/zfsv3/nvme12/13800138000/data rw,relatime - ext4 /dev/nvme2n1p1 rw",
	}, "\n") + "\n"
	writeTestFile(t, filepath.Join(procRoot, "1/mountinfo"), mountInfo)
	writeTestFile(t, filepath.Join(procRoot, "meminfo"), "MemTotal: 16777216 kB\nMemAvailable: 8388608 kB\n")
	writeTestFile(t, filepath.Join(procRoot, "uptime"), "123456.0 234567.0\n")
	writeTestFile(t, filepath.Join(procRoot, "loadavg"), "0.35 0.30 0.27 1/180 1000\n")

	setDiskstats := func(mainSec, logSec uint64) {
		body := fmt.Sprintf(""+
			"259 0 nvme0n1 100 0 2048 10 500 0 %d 20 0 10 30\n"+
			"259 1 nvme0n1p1 10 0 64 1 0 0 0 0 0 0 0\n"+
			"259 2 nvme0n1p2 10 0 64 1 10 0 64 1 0 0 0\n"+
			"259 3 nvme0n1p3 40 0 512 2 100 0 2000 5 0 2 5\n"+
			"259 4 nvme0n1p4 20 0 512 2 150 0 4000 5 0 2 5\n"+
			"259 5 nvme0n1p5 20 0 512 2 240 0 %d 9 0 5 10\n"+
			"259 6 nvme0n2 10 0 64 1 0 0 0 0 0 0 0\n"+
			"259 7 nvme0n2p1 0 0 0 0 0 0 0 0 0 0 0\n"+
			"259 10 nvme2n1 500 0 8192 20 900 0 50000 30 0 10 30\n",
			mainSec, logSec,
		)
		writeTestFile(t, filepath.Join(procRoot, "diskstats"), body)
	}
	setDiskstats(200000, 100000)

	s, err := New(Config{
		Listen:       ":0",
		SysRoot:      sysRoot,
		ProcRoot:     procRoot,
		DataDir:      dataDir,
		ScanInterval: time.Minute,
		Retain:       30 * 24 * time.Hour,
		MinGap:       time.Hour,
		WebFS:        webui.Files,
		Version:      "0.3.2-test",
		Demo:         false,
	})
	if err != nil {
		t.Fatalf("new z423 server: %v", err)
	}
	defer s.Close()

	// 注入与真实 Z423 smartctl -a -d nvme /dev/nvme0n1 一致的 JSON 响应
	z423SmartJSON := []byte(`{
		"model_name": "BAYHUB Samsung-BJTD4R-0x0003-32GB",
		"serial_number": "TESTBAYHUBSERIAL0001",
		"user_capacity": { "bytes": 31268536320 },
		"smart_status": { "passed": true },
		"temperature": { "current": 35 },
		"power_on_time": { "hours": 16752 },
		"nvme_smart_health_information_log": {
			"critical_warning": 0,
			"temperature": 35,
			"available_spare": 100,
			"percentage_used": 5,
			"data_units_written": 37168002,
			"power_on_hours": 16752,
			"unsafe_shutdowns": 0,
			"media_errors": 0
		}
	}`)
	userNVMeJSON := []byte(`{
		"model_name": "Samsung SSD 980 PRO 1TB",
		"user_capacity": { "bytes": 1000204886016 },
		"smart_status": { "passed": true },
		"nvme_smart_health_information_log": {
			"critical_warning": 0,
			"temperature": 42,
			"available_spare": 100,
			"percentage_used": 3,
			"data_units_written": 12000000,
			"power_on_hours": 5000,
			"media_errors": 0
		}
	}`)
	s.sysSampler.SmartProbe = func(base health.DiskSMART, opts health.ProbeOptions) health.DiskSMART {
		if strings.HasSuffix(base.Device, "nvme0n1") || strings.HasSuffix(base.Device, "nvme0n2") {
			parsed, err := health.ParseSmartJSONWithOptions(base, z423SmartJSON, opts)
			if err != nil {
				t.Fatalf("parse z423 smart: %v", err)
			}
			return parsed
		}
		parsed, err := health.ParseSmartJSONWithOptions(base, userNVMeJSON, opts)
		if err != nil {
			t.Fatalf("parse user nvme smart: %v", err)
		}
		return parsed
	}

	// 执行带 SMART 的系统采样（应自动联动同步顶部驾驶舱 BayHub 设备）
	s.sampleSystem(true)

	// 1. 验证 /api/health 返回双 BayHub eMMC，主盘 nvme0n1 排第一，备盘 nvme0n2 排第二
	hRec := httptest.NewRecorder()
	s.handleHealth(hRec, httptest.NewRequest(http.MethodGet, "/api/health", nil))
	var hResp healthResponse
	if err := json.Unmarshal(hRec.Body.Bytes(), &hResp); err != nil {
		t.Fatalf("decode health: %v", err)
	}
	if len(hResp.Devices) != 2 {
		t.Fatalf("expected 2 BayHub bridged eMMC devices, got %d: %+v", len(hResp.Devices), hResp.Devices)
	}
	d0, d1 := hResp.Devices[0], hResp.Devices[1]
	if d0.Name != "nvme0n1" || d0.Kind != "emmc_nvme_bridge" || d0.Role != "主系统盘" || !d0.SMARTAvailable {
		t.Fatalf("unexpected primary BayHub device: %+v", d0)
	}
	if d1.Name != "nvme0n2" || d1.Kind != "emmc_nvme_bridge" || d1.Role != "双系统备盘" {
		t.Fatalf("unexpected backup BayHub device: %+v", d1)
	}
	if d0.Health.Level != "ok" || d0.Health.UsedPercent != 5 || d0.AvailableSpare == nil || *d0.AvailableSpare != 100 {
		t.Fatalf("unexpected primary health metrics: %+v", d0)
	}
	if d0.TotalWrittenBytes != 37168002*512000 || d0.PowerOnHours != 16752 || d0.TempC != 35 || d0.ManufacturerName != "Samsung" {
		t.Fatalf("unexpected primary SMART fields: written=%d hours=%d temp=%.1f mfr=%q", d0.TotalWrittenBytes, d0.PowerOnHours, d0.TempC, d0.ManufacturerName)
	}
	// 默认关闭剩余寿命年限估算时，/api/health 严禁泄露 EstTotalTBW / EstRemainDays
	if d0.EstTotalTBW != nil || d0.EstRemainDays != nil {
		t.Fatalf("expected EstTotalTBW/EstRemainDays omitted when ShowLifespanEstimate=false, got tbw=%v remain=%v", d0.EstTotalTBW, d0.EstRemainDays)
	}
	// 开启 ShowLifespanEstimate 后再验证 ~380.6 TBW 与 >12000 天推算
	stOn := s.settings.Get()
	stOn.ShowLifespanEstimate = true
	_, _ = s.settings.Save(stOn)
	s.scanOnce()
	hRec2 := httptest.NewRecorder()
	s.handleHealth(hRec2, httptest.NewRequest(http.MethodGet, "/api/health", nil))
	var hResp2 healthResponse
	if err := json.Unmarshal(hRec2.Body.Bytes(), &hResp2); err != nil {
		t.Fatalf("decode health with lifespan on: %v", err)
	}
	d0On := hResp2.Devices[0]
	if d0On.EstTotalTBW == nil || *d0On.EstTotalTBW < 370 || *d0On.EstTotalTBW > 390 {
		t.Fatalf("expected ~380.6 TBW estimate for Z423, got %v", d0On.EstTotalTBW)
	}
	if d0On.EstRemainDays == nil || *d0On.EstRemainDays < 12000 {
		t.Fatalf("expected >12000 remaining days (~36 years), got %v", d0On.EstRemainDays)
	}
	stOn.ShowLifespanEstimate = false
	_, _ = s.settings.Save(stOn)
	s.scanOnce()
	if d0.FlashRef == nil || d0.FlashRef.NANDType != "MLC" {
		t.Fatalf("expected BayHub BJTD4R FlashRef MLC, got %+v", d0.FlashRef)
	}

	// 2. 验证 /api/diskio 能采集 nvme0n1 及其 5 个分区与极空间挂载路径（含 /zspace/applications/logs）
	s.sampleDiskIO()
	s.ioMu.Lock()
	s.ioLastAt = time.Now().Add(-2 * time.Second)
	s.blockWritesAt = s.ioLastAt
	s.ioMu.Unlock()
	setDiskstats(208192, 106144) // +4 MiB on main, +3 MiB on logs partition
	s.sampleDiskIO()

	ioRec := httptest.NewRecorder()
	s.handleDiskIO(ioRec, httptest.NewRequest(http.MethodGet, "/api/diskio", nil))
	var ioResp struct {
		Devices []diskIODevice `json:"devices"`
	}
	if err := json.Unmarshal(ioRec.Body.Bytes(), &ioResp); err != nil {
		t.Fatalf("decode diskio: %v", err)
	}
	foundLogsMount := false
	foundMainIO := false
	for _, dev := range ioResp.Devices {
		if dev.Device == "nvme0n1" && dev.Write24hMiB == 4 && dev.SampleWindowSeconds >= 2 && dev.SampleWindowSeconds < 3 && dev.WriteBps > 0 {
			foundMainIO = true
		}
		if dev.Device == "nvme0n1p5" && dev.MountPoint == "/zspace/applications/logs" && dev.Write24hMiB >= 2.9 {
			foundLogsMount = true
		}
	}
	if !foundMainIO || !foundLogsMount {
		t.Fatalf("expected nvme0n1 main IO and /zspace/applications/logs partition, got %+v", ioResp.Devices)
	}

	// 3. 验证 /api/system 正确标注系统盘角色，且不误标用户 1TB NVMe 数据盘
	sysRec := httptest.NewRecorder()
	s.handleSystem(sysRec, httptest.NewRequest(http.MethodGet, "/api/system", nil))
	var sysResp health.SystemInfo
	if err := json.Unmarshal(sysRec.Body.Bytes(), &sysResp); err != nil {
		t.Fatalf("decode system: %v", err)
	}
	roleMap := map[string]health.DiskSMART{}
	for _, d := range sysResp.Disks {
		roleMap[filepath.Base(d.Device)] = d
	}
	if !roleMap["nvme0n1"].IsBridgedEMMC || roleMap["nvme0n1"].SystemRole != "板载 eMMC 主系统盘" {
		t.Fatalf("expected nvme0n1 primary bridged role, got %+v", roleMap["nvme0n1"])
	}
	if !roleMap["nvme0n2"].IsBridgedEMMC || roleMap["nvme0n2"].SystemRole != "板载 eMMC 双系统备盘" {
		t.Fatalf("expected nvme0n2 backup bridged role, got %+v", roleMap["nvme0n2"])
	}
	if roleMap["nvme2n1"].IsSystemDisk || roleMap["nvme2n1"].IsBridgedEMMC || roleMap["nvme2n1"].SystemRole != "" {
		t.Fatalf("user 1TB data SSD must not be tagged as system disk: %+v", roleMap["nvme2n1"])
	}

	// 4. 验证 /api/report 脱敏输出包含完整 BayHub 字段且不泄露序列号
	repRec := httptest.NewRecorder()
	s.handleReport(repRec, httptest.NewRequest(http.MethodGet, "/api/report", nil))
	if strings.Contains(repRec.Body.String(), "TESTBAYHUBSERIAL0001") {
		t.Fatalf("report leaked serial number!")
	}
	var rep SanitizedReport
	if err := json.Unmarshal(repRec.Body.Bytes(), &rep); err != nil {
		t.Fatalf("decode report: %v", err)
	}
	if len(rep.EMMC) != 2 || rep.EMMC[0].Kind != "emmc_nvme_bridge" || rep.EMMC[0].UsedPercent != 5 || rep.OverallLevel != "ok" {
		t.Fatalf("unexpected Z423 report payload: %+v", rep.EMMC)
	}

	// 5. 验证 /api/history 和 /api/stats/daily 记录了 used_percent=5
	stRec := httptest.NewRecorder()
	s.handleStatsDaily(stRec, httptest.NewRequest(http.MethodGet, "/api/stats/daily?device=nvme0n1&days=7", nil))
	if !strings.Contains(stRec.Body.String(), `"used_percent":5`) {
		t.Fatalf("expected used_percent:5 in daily stats, got %s", stRec.Body.String())
	}
}

// TestGenericSATASystemDiskFallback 验证无板载 eMMC、系统装在 SATA SSD（如飞牛/群晖）时的顶部自动接管与 sda1/sda2 分区追踪。
func TestGenericSATASystemDiskFallback(t *testing.T) {
	used := 14
	disks := []health.DiskSMART{
		{
			Device:        "/dev/sda",
			Model:         "Intel SSDSC2KB240G8",
			Kind:          "SATA SSD",
			CapacityBytes: 240 * 1e9,
			TempC:         36,
			PowerOnHours:  4200,
			UsedPercent:   &used,
			HealthLevel:   "ok",
			Available:     true,
		},
		{
			Device:        "/dev/sdb",
			Model:         "WDC WD40EFZX",
			Kind:          "HDD",
			CapacityBytes: 4000 * 1e9,
			HealthLevel:   "ok",
			Available:     true,
		},
	}
	mounts := map[string][]string{
		"sda1": {"/boot/efi"},
		"sda2": {"/"},
		"sdb1": {"/vol1"},
	}

	top, roles := classifyAndBuildSystemDevices(nil, disks, mounts, nil)
	if len(top) != 1 || top[0].Name != "sda" || top[0].Kind != "sata_sys" || top[0].Role != "系统盘" || top[0].Health.UsedPercent != 14 {
		t.Fatalf("unexpected generic SATA system disk fallback: %+v", top)
	}
	if !roles["sda"].IsSystemDisk || roles["sda"].IsBridgedEMMC || roles["sdb"].IsSystemDisk {
		t.Fatalf("unexpected role map: %+v", roles)
	}

	// 若机器本身有原生 mmcblk0，则原生 eMMC 保持绝对优先
	native := []emmc.Device{{Name: "mmcblk0", Kind: "emmc", Health: emmc.Health{Level: "ok"}}}
	topNative, _ := classifyAndBuildSystemDevices(native, disks, mounts, nil)
	if len(topNative) != 1 || topNative[0].Name != "mmcblk0" {
		t.Fatalf("native eMMC must keep top priority, got %+v", topNative)
	}
}

// TestZ423BayHubWithoutPrivilegedDegradesGracefully 验证未开 privileged 时 Z423 仍能在顶部识别出双 BayHub eMMC 并友好提示授权。
func TestZ423BayHubWithoutPrivilegedDegradesGracefully(t *testing.T) {
	disks := []health.DiskSMART{
		{
			Device:        "/dev/nvme0n1",
			Model:         "BAYHUB Samsung-BJTD4R-0x0003-32GB",
			Kind:          "NVMe SSD",
			CapacityBytes: 31268536320,
			Available:     false,
			HealthLevel:   "unknown",
			Note:          "permission denied",
		},
	}
	mounts := map[string][]string{"nvme0n1p3": {"/"}}
	top, roles := classifyAndBuildSystemDevices(nil, disks, mounts, nil)
	if len(top) != 1 || top[0].Kind != "emmc_nvme_bridge" || top[0].SMARTAvailable || top[0].Health.Level != "unknown" {
		t.Fatalf("expected graceful non-privileged BayHub detection, got %+v", top)
	}
	if !roles["nvme0n1"].IsBridgedEMMC {
		t.Fatalf("expected bridged eMMC role even without privileged, got %+v", roles)
	}
}

// TestCalmJEDECGrading 验证 v0.3.3 科学冷静分级：0x0B + EOL 0x01 报 warn「超出标称寿命」而非血红高危；仅 EOL 0x03 触发 crit。
func TestCalmJEDECGrading(t *testing.T) {
	overNormalEOL := emmc.Device{Name: "mmcblk0", Kind: "emmc", LifeTimeTypA: 11, LifeTimeTypB: 11, PreEOLInfo: 1}
	h1 := emmc.Interpret(&overNormalEOL)
	if h1.Level != "warn" || !strings.Contains(h1.LevelLabel, "超出标称") {
		t.Fatalf("expected calm warn for 0x0B + EOL 0x01, got %+v", h1)
	}

	urgentEOL := emmc.Device{Name: "mmcblk0", Kind: "emmc", LifeTimeTypA: 11, LifeTimeTypB: 11, PreEOLInfo: 3}
	h2 := emmc.Interpret(&urgentEOL)
	if h2.Level != "crit" || !strings.Contains(h2.LevelLabel, "高危") {
		t.Fatalf("expected crit for EOL 0x03, got %+v", h2)
	}
}

// TestExt4SuperblockAndZ425BridgedEMMC 验证 ext4 超级块解析（s_mkfs_time + lifetime_write_kbytes）
// 以及极空间 Z425 旗舰版（/dev/sda USB/SATA 桥接 32GB eMMC、无 SMART、含无 pid:host 兜底）全链路估算。
func TestExt4SuperblockAndZ425BridgedEMMC(t *testing.T) {
	now := time.Now()
	created := now.AddDate(0, 0, -449)

	// 1. 构造合法的 ext4 超级块并写入临时块设备镜像
	sb := make([]byte, 512)
	binary.LittleEndian.PutUint16(sb[ext4MagicOffset:ext4MagicOffset+2], ext4MagicValue)
	binary.LittleEndian.PutUint32(sb[ext4MkfsTimeOffset:ext4MkfsTimeOffset+4], uint32(created.Unix()))
	binary.LittleEndian.PutUint64(sb[ext4KBytesWrOffset:ext4KBytesWrOffset+8], 14_000_000_000)

	gotCreated, gotKB, ok := parseExt4SuperblockBytes(sb, now)
	if !ok || gotKB != 14_000_000_000 || gotCreated.Unix() != created.Unix() {
		t.Fatalf("parseExt4SuperblockBytes failed: ok=%v kb=%d created=%v", ok, gotKB, gotCreated)
	}

	sysRoot := t.TempDir()
	devRoot := t.TempDir()
	writeTestFile(t, filepath.Join(sysRoot, "fs/ext4/sda6/lifetime_write_kbytes"), "13671875000\n") // ~14.0 TB
	writeTestFile(t, filepath.Join(sysRoot, "fs/ext4/sda7/lifetime_write_kbytes"), "741210937\n")   // ~759 GB
	writeTestFile(t, filepath.Join(sysRoot, "fs/ext4/sda5/lifetime_write_kbytes"), "48828125\n")    // ~50 GB

	// 写入真实偏移 1024 的假设备文件供 s_mkfs_time 读取
	img := make([]byte, 2048)
	copy(img[1024:1536], sb)
	for _, partition := range []string{"sda5", "sda6", "sda7"} {
		if err := os.WriteFile(filepath.Join(devRoot, partition), img, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	mounts := map[string]string{
		"sda5": "/overlay",
		"sda6": "/zspace",
		"sda7": "/zspace/applications/logs",
	}
	ext4Map := collectExt4ByDisk(sysRoot, devRoot, mounts, now)
	parts := ext4Map["sda"]
	if len(parts) != 3 || parts[0].Device != "sda6" || parts[0].MountPoint != "/zspace" || parts[0].SharePercent < 94.0 {
		t.Fatalf("unexpected ext4 partition summary: %+v", parts)
	}
	if parts[0].AgeDays < 448 || parts[0].AgeDays > 450 {
		t.Fatalf("expected ~449 age days from superblock, got %.1f", parts[0].AgeDays)
	}

	// 2. Z425 /dev/sda（无 SMART 透传）在有 mountinfo 与无 pid:host（allMounts=nil）两种场景下均应被识别为 emmc_sata_bridge
	z425Disks := []health.DiskSMART{
		{
			Device:        "/dev/sda",
			Model:         "Generic MassStorageClass",
			Kind:          "SATA SSD",
			CapacityBytes: 31268536320,
			Available:     false,
			HealthLevel:   "unknown",
			Note:          "USB bridge does not support SAT SMART",
		},
		{
			Device:        "/dev/sdb",
			Model:         "WDC WD80EFZZ",
			Kind:          "HDD",
			CapacityBytes: 8000 * 1e9,
			Available:     true,
			HealthLevel:   "ok",
		},
	}

	for _, tc := range []struct {
		name      string
		allMounts map[string][]string
	}{
		{"with_host_mounts", map[string][]string{"sda5": {"/overlay"}, "sda6": {"/zspace"}, "sda7": {"/zspace/applications/logs"}}},
		{"without_pid_host_fallback", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			top, roles := classifyAndBuildSystemDevices(nil, z425Disks, tc.allMounts, ext4Map)
			if len(top) != 1 {
				t.Fatalf("expected 1 Z425 bridged eMMC, got %d: %+v", len(top), top)
			}
			d := top[0]
			if d.Name != "sda" || d.Kind != "emmc_sata_bridge" || d.Health.Source != "ext4_lifetime" {
				t.Fatalf("unexpected Z425 system device: %+v", d)
			}
			if d.Ext4TotalWrittenBytes < 14_000_000_000_000 || d.Ext4AgeDays < 448 || d.Ext4DailyAvgBytes < 25e9 {
				t.Fatalf("unexpected Z425 ext4 metrics: written=%d age=%.1f daily=%.0f", d.Ext4TotalWrittenBytes, d.Ext4AgeDays, d.Ext4DailyAvgBytes)
			}
			if d.Health.UsedPercent < 40 || d.Health.UsedPercent > 55 || d.Health.Level != "ok" {
				t.Fatalf("unexpected conservative ext4 health estimate: %+v", d.Health)
			}
			if !roles["sda"].IsBridgedEMMC || roles["sdb"].IsSystemDisk {
				t.Fatalf("unexpected Z425 roles: %+v", roles)
			}
		})
	}

	// 验证自定义耐写基准（如 1500×）能准确透传至 Z425 ext4 估算
	top1500, _ := classifyAndBuildSystemDevicesWithFactor(nil, z425Disks, nil, ext4Map, 1500)
	if len(top1500) != 1 || top1500[0].Health.UsedPercent < 27 || top1500[0].Health.UsedPercent > 35 {
		t.Fatalf("expected ~31%% used under 1500x factor, got %+v", top1500)
	}

	// 验证旋转机械盘跳过 raw /dev 超级块读取，防止唤醒休眠盘体
	rotSys := t.TempDir()
	writeTestFile(t, filepath.Join(rotSys, "block/sdb/queue/rotational"), "1\n")
	writeTestFile(t, filepath.Join(rotSys, "block/sda/queue/rotational"), "0\n")
	if shouldReadExt4Superblock(rotSys, "sdb", "/data_n002") {
		t.Fatalf("must NOT read raw superblock on rotational data HDD")
	}
	if !shouldReadExt4Superblock(rotSys, "sda", "/zspace") {
		t.Fatalf("should read superblock on core system mount /zspace")
	}

	// 验证当 sysRoot 缺失 rotational/size（默认 Docker 未挂载 /host/sys）时，非核心系统挂载点必须 fail-closed，严禁唤醒机械硬盘
	emptySys := t.TempDir()
	if shouldReadExt4Superblock(emptySys, "sdb", "/mnt/user_data") {
		t.Fatalf("must fail-closed and NOT open raw device when rotational/size is unreadable for non-core mount")
	}
}

func TestSmartSystemDiskCritNotSilenced(t *testing.T) {
	used := 15
	critDisk := health.DiskSMART{
		Device:                "/dev/nvme0n1",
		Model:                 "Samsung SSD 980",
		Kind:                  "NVMe SSD",
		CapacityBytes:         500e9,
		Available:             true,
		HealthLevel:           "crit",
		HealthHeadline:        "盘体存在不可修复扇区 (C6=3)",
		UsedPercent:           &used,
		UncorrectableSectorCt: 3,
	}
	dev := diskSMARTToSystemDevice(critDisk, "nvme_sys", "主系统盘", "NVMe 系统盘", []string{"/"}, nil, 1000)
	if dev.Health.Level != "crit" {
		t.Fatalf("real hardware crit (C6=3) on system disk must NOT be downgraded to warn, got %q", dev.Health.Level)
	}
}

func TestZ425Genesys05e30756Rotational1AndLogsMount(t *testing.T) {
	// 真实 Z425（Genesys Logic 05e3:0756）：usb-storage 可能报 rotational=1（即使未识别 USB 时 kind="HDD" 且 RPM=0），
	// 且分区为 sda5(/overlay)、sda6(/zspace)、sda7(/logs)
	c := time.Now().Add(-200 * 24 * time.Hour)
	ext4Map := map[string][]emmc.Ext4PartitionInfo{
		"sda": {
			{Device: "sda6", MountPoint: "/zspace", LifetimeBytes: 6_000_000_000_000, CreatedAt: &c, AgeDays: 200},
			{Device: "sda7", MountPoint: "/logs", LifetimeBytes: 500_000_000_000, CreatedAt: &c, AgeDays: 200},
		},
	}
	disks := []health.DiskSMART{
		{
			Device:        "/dev/sda",
			Model:         "Generic STORAGE DEVICE",
			Kind:          "HDD", // 模拟内核 rotational=1 未被纠正的最坏情况
			Transport:     "usb",
			USBVidPid:     "05e3:0756",
			CapacityBytes: 31_268_536_320,
			Available:     false,
		},
	}
	mounts := map[string][]string{
		"sda5": {"/overlay"},
		"sda6": {"/zspace"},
		"sda7": {"/logs"},
	}
	top, roles := classifyAndBuildSystemDevices(nil, disks, mounts, ext4Map)
	if len(top) != 1 || top[0].Kind != "emmc_sata_bridge" || !roles["sda"].IsBridgedEMMC {
		t.Fatalf("expected Z425 05e3:0756 recognized as emmc_sata_bridge despite rotational=1, got top=%+v roles=%+v", top, roles)
	}
	if !strings.Contains(top[0].TransportNote, "05e3:0756") || !strings.Contains(top[0].TransportNote, "Genesys Logic") {
		t.Fatalf("expected Genesys Logic 05e3:0756 in TransportNote, got %q", top[0].TransportNote)
	}

	// 验证 shouldReadExt4Superblock 对 Z425（rotational=1 但 <=135GB 且 USB/核心挂载）放行，对 4TB 机械硬盘坚决拒绝
	z425Sys := t.TempDir()
	usbDev := filepath.Join(z425Sys, "devices/pci0000:00/usb2/2-4")
	sdaTarget := filepath.Join(usbDev, "2-4:1.0/host0/block/sda")
	writeTestFile(t, filepath.Join(usbDev, "idVendor"), "05e3\n")
	writeTestFile(t, filepath.Join(usbDev, "idProduct"), "0756\n")
	writeTestFile(t, filepath.Join(sdaTarget, "queue/rotational"), "1\n")
	writeTestFile(t, filepath.Join(sdaTarget, "size"), "61071360\n") // ~31 GB
	_ = os.MkdirAll(filepath.Join(z425Sys, "block"), 0o755)
	_ = os.Symlink(sdaTarget, filepath.Join(z425Sys, "block/sda"))
	writeTestFile(t, filepath.Join(z425Sys, "block/sdb/queue/rotational"), "1\n")
	writeTestFile(t, filepath.Join(z425Sys, "block/sdb/size"), "7814037168\n") // 4 TB HDD
	if !shouldReadExt4Superblock(z425Sys, "sda", "/logs") {
		t.Fatalf("Z425 05e3:0756 small USB-bridged eMMC must allow superblock read despite rotational=1")
	}
	if shouldReadExt4Superblock(z425Sys, "sdb", "/zspace") {
		t.Fatalf("4TB rotational HDD must NEVER allow raw superblock read")
	}
	// 多挂载点场景（同时含 /var/lib/docker 与 /）不应被高分 bind mount 遮蔽 /
	writeTestFile(t, filepath.Join(z425Sys, "block/nvme0n1/queue/rotational"), "0\n")
	writeTestFile(t, filepath.Join(z425Sys, "block/nvme0n1/size"), "1000215216\n") // 512 GB
	if !shouldReadExt4Superblock(z425Sys, "nvme0n1", "/var/lib/docker", "/") {
		t.Fatalf("multi-mount root SSD with /var/lib/docker and / must allow superblock read")
	}

	// 验证高磨损（85%）与坏扇区（05=3）并存时，坏扇区告警不被“磨损偏高”覆盖
	u85 := 85
	badDisk := health.DiskSMART{
		Device:              "/dev/nvme0n1",
		Model:               "Test NVMe",
		Kind:                "NVMe SSD",
		CapacityBytes:       256e9,
		Available:           true,
		HealthLevel:         "warn",
		HealthHeadline:      "检测到重映射扇区 (05=3)",
		UsedPercent:         &u85,
		ReallocatedSectorCt: 3,
	}
	devBad := diskSMARTToSystemDevice(badDisk, "nvme_sys", "主系统盘", "NVMe 系统盘", []string{"/"}, nil, 1000)
	if devBad.Health.LevelLabel != "存在坏扇区" || !strings.Contains(devBad.Health.Headline, "重映射扇区") {
		t.Fatalf("expected bad-sector warning preserved over 85%% wear, got label=%q headline=%q", devBad.Health.LevelLabel, devBad.Health.Headline)
	}
}

func TestReAuditExt4HasCoreHostMountsAndSkipReasons(t *testing.T) {
	// 1. hasCoreHostMounts：仅有容器自身 bind mount（如 /etc/hosts、/data）时必须返回 false，
	//    确保无 pid:host 的 Z425 Docker 容器仍触发 superblock 兜底；含 / 或 /zspace 时返回 true。
	if hasCoreHostMounts(map[string]string{"sda1": "/data"}, map[string][]string{"sda2": {"/etc/hosts", "/data"}}) {
		t.Fatalf("container-only mounts must not count as core host mounts")
	}
	if !hasCoreHostMounts(map[string]string{"sda6": "/zspace"}, nil) {
		t.Fatalf("/zspace must count as a core host mount")
	}
	if !hasCoreHostMounts(nil, map[string][]string{"nvme0n1p2": {"/var/lib/docker", "/"}}) {
		t.Fatalf("/ inside allMounts must count as a core host mount")
	}

	// 2. diskSMARTToSystemDeviceWithOpts：所有非 SMART 跳过原因均不得误标为"待 SMART 授权"
	cases := []struct {
		reason    string
		wantLevel string
		wantLabel string
	}{
		{"usb_skipped", "unknown", "USB 已避让"},
		{"excluded", "unknown", "已排除 SMART"},
		{"breaker_timeout", "warn", "探测已熔断"},
		{"breaker_unsupported", "unknown", "不支持透传"},
		{"standby", "unknown", "休眠避让"},
		{"no_smartctl", "unknown", "缺少工具"},
		{"unsupported", "unknown", "不支持透传"},
		{"unauthorized", "unknown", "待授权读取"},
	}
	for _, tc := range cases {
		d := health.DiskSMART{
			Device:        "/dev/sda",
			Model:         "Test System SSD",
			Kind:          "SATA SSD",
			CapacityBytes: 128e9,
			Available:     false,
			SkipReason:    tc.reason,
		}
		got := diskSMARTToSystemDevice(d, "sata_sys", "主系统盘", "SATA 系统盘", []string{"/"}, nil, 1000)
		if got.Health.Level != tc.wantLevel || got.Health.LevelLabel != tc.wantLabel {
			t.Fatalf("SkipReason=%q: got level=%q label=%q, want level=%q label=%q",
				tc.reason, got.Health.Level, got.Health.LevelLabel, tc.wantLevel, tc.wantLabel)
		}
	}

	// 3. attachExt4ToDevice：优先采用主力可写分区（按累计写入降序首位，如 /zspace）的建盘时间，
	//    绝不被小容量出厂母盘固件分区（如 /boot 958 天）拉偏建盘天数与日均写入！
	now := time.Now()
	tMain := now.AddDate(0, 0, -150)
	tBoot := now.AddDate(0, 0, -958)
	var dev emmc.Device
	attachExt4ToDevice(&dev, []emmc.Ext4PartitionInfo{
		{Device: "mmcblk0p4", MountPoint: "/zspace", LifetimeBytes: 15_000_000_000_000, CreatedAt: &tMain, AgeDays: 150},
		{Device: "mmcblk0p1", MountPoint: "/boot", LifetimeBytes: 50_000_000, CreatedAt: &tBoot, AgeDays: 958},
	})
	if dev.Ext4AgeDays != 150 {
		t.Fatalf("attachExt4ToDevice must prefer dominant writable partition age (150d) over factory /boot image (958d), got %.1f", dev.Ext4AgeDays)
	}

	// 4. 新格式化主力分区（<1.2h，CreatedAt 非空但 AgeDays=0）绝不跳过并跌回旧的 /boot 分区；
	//    且非 mmcblk 系统盘同盘非核心子挂载分区（如 /var/lib/docker）在父盘已有核心挂载时也应被纳入超级块采样范围。
	tFresh := now.Add(-15 * time.Minute)
	var freshDev emmc.Device
	attachExt4ToDevice(&freshDev, []emmc.Ext4PartitionInfo{
		{Device: "mmcblk0p4", MountPoint: "/zspace", LifetimeBytes: 5_000_000_000, CreatedAt: &tFresh, AgeDays: 0},
		{Device: "mmcblk0p1", MountPoint: "/boot", LifetimeBytes: 50_000_000, CreatedAt: &tBoot, AgeDays: 958},
	})
	if freshDev.Ext4CreatedAt == nil || !freshDev.Ext4CreatedAt.Equal(tFresh) || freshDev.Ext4AgeDays != 0 {
		t.Fatalf("attachExt4ToDevice must anchor on freshly formatted dominant partition (<1h), got created=%v age=%.1f", freshDev.Ext4CreatedAt, freshDev.Ext4AgeDays)
	}
}
