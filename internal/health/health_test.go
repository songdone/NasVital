package health

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeFixture(t *testing.T, root, rel, content string) {
	t.Helper()
	p := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
}

func TestSamplerWithCustomProcAndSysRoots(t *testing.T) {
	sysRoot := t.TempDir()
	procRoot := t.TempDir()

	writeFixture(t, procRoot, "stat", ""+
		"cpu  1000 100 300 4000 200 10 20 0 0 0\n"+
		"cpu0 250 25 75 1000 50 2 5 0 0 0\n"+
		"cpu1 250 25 75 1000 50 2 5 0 0 0\n"+
		"cpu2 250 25 75 1000 50 3 5 0 0 0\n"+
		"cpu3 250 25 75 1000 50 3 5 0 0 0\n")
	writeFixture(t, procRoot, "loadavg", "0.75 0.62 0.48 2/184 4321\n")
	writeFixture(t, procRoot, "uptime", "123456.78 234567.89\n")
	writeFixture(t, procRoot, "1/root/sys/class/net/eth0/ifindex", "2\n")
	writeFixture(t, procRoot, "meminfo", ""+
		"MemTotal:        8388608 kB\n"+
		"MemFree:         2097152 kB\n"+
		"MemAvailable:    4194304 kB\n"+
		"Buffers:          262144 kB\n"+
		"Cached:          1572864 kB\n"+
		"SwapTotal:       2097152 kB\n"+
		"SwapFree:        1966080 kB\n"+
		"SReclaimable:     262144 kB\n")
	writeFixture(t, procRoot, "1/net/dev", ""+
		"Inter-|   Receive                                                |  Transmit\n"+
		" face |bytes    packets errs drop fifo frame compressed multicast|bytes    packets\n"+
		"    lo: 100000 10 0 0 0 0 0 0 100000 10\n"+
		"  eth0: 10485760 100 0 0 0 0 0 0 20971520 200\n"+
		"veth12: 99999999 50 0 0 0 0 0 0 99999999 50\n")
	writeFixture(t, procRoot, "diskstats", ""+
		"   8       0 sda 100 0 2048 10 200 0 4096 20 0 10 30\n")

	writeFixture(t, sysRoot, "class/thermal/thermal_zone0/type", "x86_pkg_temp\n")
	writeFixture(t, sysRoot, "class/thermal/thermal_zone0/temp", "51200\n")
	writeFixture(t, sysRoot, "class/hwmon/hwmon0/name", "nct6775\n")
	writeFixture(t, sysRoot, "class/hwmon/hwmon0/temp1_label", "SYSTIN\n")
	writeFixture(t, sysRoot, "class/hwmon/hwmon0/temp1_input", "39500\n")
	writeFixture(t, sysRoot, "class/hwmon/hwmon0/fan1_label", "SYSFAN1\n")
	writeFixture(t, sysRoot, "class/hwmon/hwmon0/fan1_input", "1380\n")
	writeFixture(t, sysRoot, "class/hwmon/hwmon0/fan2_input", "0\n")
	writeFixture(t, sysRoot, "block/sda/size", "7814037168\n")
	writeFixture(t, sysRoot, "block/sda/queue/rotational", "1\n")
	writeFixture(t, sysRoot, "block/sda/device/model", "ST4000VN008\n")

	smp := NewSampler()
	probes := 0
	smp.SmartProbe = func(base DiskSMART, opts ProbeOptions) DiskSMART {
		probes++
		raw := `{"smart_status":{"passed":true},"temperature":{"current":41}}`
		disk, ok := runSmartctlOnce(nil, "/bin/echo", []string{raw}, base, opts)
		if !ok {
			t.Fatalf("failed to parse SMART fixture: %+v", disk)
		}
		return disk
	}
	info1 := smp.Sample(sysRoot, procRoot, false)
	if info1.CPU.Available || !info1.CPU.LoadAvailable || info1.CPU.Cores != 4 || info1.CPU.Load1 != 0.75 {
		t.Fatalf("unexpected CPU info: %+v", info1.CPU)
	}
	if info1.UptimeSeconds != 123456 {
		t.Fatalf("expected uptime 123456, got %d", info1.UptimeSeconds)
	}
	if !info1.Memory.Available || info1.Memory.TotalMB != 8192 || info1.Memory.UsedMB != 4096 || info1.Memory.CachedMB != 2048 || info1.Memory.SwapUsedMB != 128 {
		t.Fatalf("unexpected memory info: %+v", info1.Memory)
	}
	if !info1.Thermal.Available || len(info1.Thermal.Zones) != 2 || len(info1.Thermal.Fans) != 1 || info1.Thermal.Fans[0].RPM != 1380 {
		t.Fatalf("unexpected thermal info: %+v", info1.Thermal)
	}
	if th := info1.Thermal; th.SampledAt == nil || th.SampledAt.After(info1.GeneratedAt) ||
		th.Zones[0].Channel != "thermal_zone0/temp" || th.Zones[1].Label != "SYSTIN" || th.Zones[1].Chip != "nct6775" ||
		th.Fans[0].Channel != "hwmon0/fan1_input" || th.Fans[0].Label != "SYSFAN1" ||
		len(th.StoppedFans) != 1 || th.StoppedFans[0].Channel != "hwmon0/fan2_input" || th.StoppedFans[0].HasPWM {
		t.Fatalf("expected original sensor metadata and unfiltered raw fan channel: %+v", th)
	}
	if info1.Network.Available {
		t.Fatalf("first network counter frame is not a rate: %+v", info1.Network)
	}

	if len(info1.Disks) != 1 || info1.Disks[0].Device != "/dev/sda" || info1.Disks[0].TempC != 41 ||
		info1.Disks[0].TempSampledAt == nil || info1.Disks[0].TempSampledAt.After(info1.GeneratedAt) {
		t.Fatalf("expected a timestamp on the measured SMART temperature: %+v", info1.Disks)
	}

	// 模拟下一次增量写入和 CPU 变化
	writeFixture(t, procRoot, "stat", ""+
		"cpu  1200 100 350 4500 250 10 20 0 0 0\n"+
		"cpu0 300 25 87 1125 62 2 5 0 0 0\n"+
		"cpu1 300 25 87 1125 62 2 5 0 0 0\n"+
		"cpu2 300 25 88 1125 63 3 5 0 0 0\n"+
		"cpu3 300 25 88 1125 63 3 5 0 0 0\n")
	writeFixture(t, procRoot, "1/net/dev", ""+
		"    lo: 200000 20 0 0 0 0 0 0 200000 20\n"+
		"  eth0: 11534336 110 0 0 0 0 0 0 23068672 220\n")

	time.Sleep(60 * time.Millisecond)
	info2 := smp.Sample(sysRoot, procRoot, false)
	if probes != 1 || len(info2.Disks) != 1 || info2.Disks[0].TempSampledAt == nil ||
		!info2.Disks[0].TempSampledAt.Equal(*info1.Disks[0].TempSampledAt) || !info2.GeneratedAt.After(*info2.Disks[0].TempSampledAt) {
		t.Fatalf("live refresh must preserve the original SMART temperature sample time: %+v", info2.Disks)
	}
	if info2.CPU.UserPercent <= 0 || info2.CPU.IOWaitPercent <= 0 {
		t.Fatalf("expected non-zero user/iowait percentages on delta sample, got %+v", info2.CPU)
	}
	if !info2.Network.Available || len(info2.Network.Interfaces) != 1 || info2.Network.Interfaces[0].Name != "eth0" ||
		info2.Network.RxBytesPerSec <= 0 || info2.Network.TxBytesPerSec <= 0 {
		t.Fatalf("expected positive network throughput on delta sample, got %+v", info2.Network)
	}
}

func TestParseSmartJSON_NVMeAndSATA(t *testing.T) {
	nvmeRaw := []byte(`{
		"model_name": "Samsung SSD 980 PRO 1TB",
		"user_capacity": { "bytes": 1000204886016 },
		"smart_status": { "passed": true },
		"nvme_smart_health_information_log": {
			"critical_warning": 0,
			"temperature": 44,
			"available_spare": 100,
			"percentage_used": 12,
			"data_units_written": 42000000,
			"power_cycles": 48,
			"power_on_hours": 3210,
			"unsafe_shutdowns": 7,
			"media_errors": 0
		}
	}`)
	nvme, err := ParseSmartJSON(DiskSMART{Device: "/dev/nvme0n1"}, nvmeRaw)
	if err != nil {
		t.Fatalf("ParseSmartJSON nvme error: %v", err)
	}
	if !nvme.Available || nvme.Kind != "NVMe SSD" || nvme.HealthLevel != "ok" {
		t.Fatalf("unexpected nvme parsed: %+v", nvme)
	}
	if nvme.UsedPercent == nil || *nvme.UsedPercent != 12 || nvme.AvailableSpare == nil || *nvme.AvailableSpare != 100 {
		t.Fatalf("unexpected nvme wear fields: %+v", nvme)
	}
	if nvme.PowerCycleCount != 48 || nvme.UnsafeShutdowns != 7 {
		t.Fatalf("expected NVMe power_cycles=48 and unsafe_shutdowns=7, got %+v", nvme)
	}
	if nvme.EstRemainDays == nil || *nvme.EstRemainDays <= 0 || nvme.EstTotalTBW == nil || *nvme.EstTotalTBW <= 0 {
		t.Fatalf("expected NVMe lifespan estimate and TBW, got remain=%v tbw=%v", nvme.EstRemainDays, nvme.EstTotalTBW)
	}

	sataWarnRaw := []byte(`{
		"model_name": "WDC WD40EFZX-68AWUN0",
		"rotation_rate": 5400,
		"user_capacity": { "bytes": 4000787030016 },
		"smart_status": { "passed": true },
		"temperature": { "current": 41 },
		"power_on_time": { "hours": 15000 },
		"ata_smart_attributes": {
			"table": [
				{ "id": 4, "name": "Start_Stop_Count", "value": 100, "raw": { "value": 520 } },
				{ "id": 5, "name": "Reallocated_Sector_Ct", "value": 100, "raw": { "value": 3 } },
				{ "id": 12, "name": "Power_Cycle_Count", "value": 100, "raw": { "value": 98 } },
				{ "id": 193, "name": "Load_Cycle_Count", "value": 100, "raw": { "value": 12800 } },
				{ "id": 197, "name": "Current_Pending_Sector", "value": 100, "raw": { "value": 1 } },
				{ "id": 199, "name": "UDMA_CRC_Error_Count", "value": 200, "raw": { "value": 2 } }
			]
		}
	}`)
	hdd, err := ParseSmartJSON(DiskSMART{Device: "/dev/sdb"}, sataWarnRaw)
	if err != nil {
		t.Fatalf("ParseSmartJSON sata error: %v", err)
	}
	if hdd.Kind != "HDD" || hdd.RPM != 5400 || hdd.HealthLevel != "warn" || hdd.ReallocatedSectorCt != 3 || hdd.PendingSectorCt != 1 {
		t.Fatalf("unexpected sata hdd warn fields: %+v", hdd)
	}
	if hdd.StartStopCount != 520 || hdd.PowerCycleCount != 98 || hdd.LoadCycleCount != 12800 || hdd.UDMACRCErrorCt != 2 {
		t.Fatalf("expected HDD spin/load/CRC counters, got %+v", hdd)
	}
	if hdd.EstRemainDays != nil || hdd.LifespanSummary == "" {
		t.Fatalf("HDD must not fabricate EstRemainDays and should expose service age summary, got %+v", hdd)
	}

	standbyRaw := []byte(`{
		"smartctl": { "exit_status": 2, "messages": [{ "string": "Device is in STANDBY mode, exit(2)" }] }
	}`)
	standby, err := ParseSmartJSON(DiskSMART{Device: "/dev/sdc", Kind: "HDD", CapacityBytes: 8000000000000}, standbyRaw)
	if err != nil {
		t.Fatalf("ParseSmartJSON standby error: %v", err)
	}
	if standby.Available || standby.HealthLevel != "unknown" {
		t.Fatalf("expected standby disk to be skipped gently, got %+v", standby)
	}

	// 不支持 SAT 透传的 USB 硬盘盒不应误报绿色 ok
	usbUnsupported := []byte(`{
		"smartctl": { "exit_status": 2, "messages": [{ "string": "Unknown USB bridge [0x1234:0x5678]" }] }
	}`)
	usbDisk, err := ParseSmartJSON(DiskSMART{Device: "/dev/sdd", Kind: "HDD"}, usbUnsupported)
	if err != nil {
		t.Fatalf("ParseSmartJSON usb error: %v", err)
	}
	if usbDisk.Available || usbDisk.HealthLevel != "unknown" {
		t.Fatalf("unsupported USB bridge must degrade to available=false/unknown, got %+v", usbDisk)
	}

	// SATA SSD ID 241 Host_Writes_32MiB + ID 9 + ID 194 回退解析
	sataSSDRaw := []byte(`{
		"model_name": "Intel SSDSC2KB480G8",
		"user_capacity": { "bytes": 480103981056 },
		"smart_status": { "passed": true },
		"ata_smart_attributes": {
			"table": [
				{ "id": 9, "name": "Power_On_Hours", "value": 100, "raw": { "value": 9120 } },
				{ "id": 194, "name": "Temperature_Celsius", "value": 64, "raw": { "value": 180388626468 } },
				{ "id": 233, "name": "Media_Wearout_Indicator", "value": 92, "raw": { "value": 0 } },
				{ "id": 241, "name": "Host_Writes_32MiB", "value": 100, "raw": { "value": 1000000 } }
			]
		}
	}`)
	sataSSD, err := ParseSmartJSON(DiskSMART{Device: "/dev/sde", Kind: "SATA SSD"}, sataSSDRaw)
	if err != nil {
		t.Fatalf("ParseSmartJSON sata ssd error: %v", err)
	}
	// 180388626468 & 0xFF == 36 °C, 1,000,000 * 32MiB == 33,554,432,000,000 bytes (~33.55 TB)
	if sataSSD.PowerOnHours != 9120 || sataSSD.TempC != 36 || sataSSD.TotalWrittenBytes != 1000000*32*1024*1024 {
		t.Fatalf("unexpected SATA SSD fallback attrs: hours=%d temp=%.1f written=%d", sataSSD.PowerOnHours, sataSSD.TempC, sataSSD.TotalWrittenBytes)
	}
	if sataSSD.UsedPercent == nil || *sataSSD.UsedPercent != 8 {
		t.Fatalf("expected SATA SSD used=8%%, got %v", sataSSD.UsedPercent)
	}

	// NVMe 盘名正则：接受 nvme10n1，拒绝多路径子设备 nvme0c0n1 与分区 nvme0n1p1
	if !isPhysicalDiskName("nvme10n1") || isPhysicalDiskName("nvme0c0n1") || isPhysicalDiskName("nvme0n1p1") {
		t.Fatalf("isPhysicalDiskName NVMe matching failed")
	}
	if !isVirtualOrLoopbackNIC("vnet0") || !isVirtualOrLoopbackNIC("tailscale0") || isVirtualOrLoopbackNIC("enp2s0") || isVirtualOrLoopbackNIC("bond0") {
		t.Fatalf("isVirtualOrLoopbackNIC filtering failed")
	}

	// 验证 v0.4.0 冷静分级统一：SSD 已用 98% 但备用块 100% 且无告警应为 warn 而非 crit；HDD 满 8760h 为黄金服役期
	used98, spare100 := 98, 100
	ssdCalm := DiskSMART{Device: "/dev/nvme1n1", Kind: "NVMe SSD", Available: true, UsedPercent: &used98, AvailableSpare: &spare100, TempC: 42}
	EnrichDiskAssessment(&ssdCalm, DefaultProbeOptions())
	if ssdCalm.HealthLevel != "warn" {
		t.Fatalf("expected calm warn for 98%% used SSD with 100%% spare, got %q (%s)", ssdCalm.HealthLevel, ssdCalm.HealthHeadline)
	}
	hdd1y := DiskSMART{Device: "/dev/sdf", Kind: "HDD", Available: true, PowerOnHours: 8760, TempC: 36}
	EnrichDiskAssessment(&hdd1y, DefaultProbeOptions())
	if !strings.Contains(hdd1y.LifespanSummary, "黄金服役期") {
		t.Fatalf("expected 8760h HDD in 黄金服役期, got %q", hdd1y.LifespanSummary)
	}

	// 验证 ATA Total_Writes_GB 按 GB(1e9) 而非 512B 扇区计算，且 ID 231 温度属性不会覆盖 ID 177 磨损
	gbAndTempRaw := []byte(`{
		"model_name": "Crucial CT500MX500SSD1",
		"user_capacity": { "bytes": 500107862016 },
		"smart_status": { "passed": true },
		"ata_smart_attributes": {
			"table": [
				{ "id": 9, "name": "Power_On_Hours", "value": 100, "raw": { "value": 5000 } },
				{ "id": 177, "name": "Wear_Leveling_Count", "value": 85, "raw": { "value": 15 } },
				{ "id": 231, "name": "Temperature_Celsius", "value": 62, "raw": { "value": 38 } },
				{ "id": 241, "name": "Total_Writes_GB", "value": 100, "raw": { "value": 12000 } }
			]
		}
	}`)
	gbSSD, err := ParseSmartJSON(DiskSMART{Device: "/dev/sdg", Kind: "SATA SSD"}, gbAndTempRaw)
	if err != nil {
		t.Fatalf("ParseSmartJSON gb/temp error: %v", err)
	}
	if gbSSD.UsedPercent == nil || *gbSSD.UsedPercent != 15 {
		t.Fatalf("expected ID 177 wear=15%% not overwritten by ID 231 temperature, got %v", gbSSD.UsedPercent)
	}
	if gbSSD.TotalWrittenBytes != 12000*1_000_000_000 {
		t.Fatalf("expected Total_Writes_GB=12TB (12000*1e9), got %d", gbSSD.TotalWrittenBytes)
	}

	// SLEEP 模式也必须像 STANDBY 一样静默跳过
	sleepRaw := []byte(`{
		"smartctl": { "exit_status": 2, "messages": [{ "string": "Device is in SLEEP mode, exit(2)" }] }
	}`)
	sleepDisk, err := ParseSmartJSON(DiskSMART{Device: "/dev/sdh", Kind: "HDD"}, sleepRaw)
	if err != nil || sleepDisk.Available || !strings.Contains(sleepDisk.HealthHeadline, "休眠") {
		t.Fatalf("expected SLEEP mode to be skipped gently, got %+v err=%v", sleepDisk, err)
	}
}

func TestRound1HealthRegressions(t *testing.T) {
	// 1. drivetemp 在 respectStandby=true 时必须跳过，避免唤醒休眠机械盘；
	//    在 respectStandby=false 时仅对可确认的真实非 USB 非排除 SATA 块设备采集（fail-closed）
	sysRoot := t.TempDir()
	hwDrive := filepath.Join(sysRoot, "class/hwmon/hwmon0")
	hwCPU := filepath.Join(sysRoot, "class/hwmon/hwmon1")
	sataDev := filepath.Join(sysRoot, "devices/pci0000:00/ata1/host0/target0:0:0/0:0:0:0")
	if err := os.MkdirAll(filepath.Join(sataDev, "block/sda"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(hwDrive, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(hwCPU, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(sataDev, filepath.Join(hwDrive, "device")); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(hwDrive, "name"), []byte("drivetemp\n"), 0o644)
	_ = os.WriteFile(filepath.Join(hwDrive, "temp1_input"), []byte("38000\n"), 0o644)
	_ = os.WriteFile(filepath.Join(hwCPU, "name"), []byte("coretemp\n"), 0o644)
	_ = os.WriteFile(filepath.Join(hwCPU, "temp1_input"), []byte("45000\n"), 0o644)

	thStandby := collectThermalAndFans(sysRoot, true)
	for _, z := range thStandby.Zones {
		if strings.Contains(strings.ToLower(z.Name), "drivetemp") {
			t.Fatalf("drivetemp must be skipped when respectStandby=true, got %+v", thStandby.Zones)
		}
	}
	thActive := collectThermalAndFans(sysRoot, false)
	foundDriveTemp := false
	for _, z := range thActive.Zones {
		if strings.Contains(strings.ToLower(z.Name), "drivetemp") {
			foundDriveTemp = true
			if z.Device != "/dev/sda" || z.Channel != "hwmon0/temp1_input" {
				t.Fatalf("expected drivetemp to identify its sole block device: %+v", z)
			}
		}
	}
	if !foundDriveTemp {
		t.Fatalf("expected drivetemp included when respectStandby=false, got %+v", thActive.Zones)
	}

	// 2. Crucial/Micron ID 202 Percent_Lifetime_Used + 越界温度过滤 + HasSMARTAttrs
	crucialRaw := []byte(`{
		"model_name": "Crucial CT1000MX500SSD1",
		"user_capacity": { "bytes": 1000204886016 },
		"temperature": { "current": 255 },
		"smart_status": { "passed": true },
		"ata_smart_attributes": {
			"table": [
				{ "id": 9, "name": "Power_On_Hours", "value": 100, "raw": { "value": 3000 } },
				{ "id": 202, "name": "Percent_Lifetime_Used", "value": 88, "raw": { "value": 12 } }
			]
		}
	}`)
	crucial, err := ParseSmartJSON(DiskSMART{Device: "/dev/sdi", Kind: "SATA SSD"}, crucialRaw)
	if err != nil {
		t.Fatalf("ParseSmartJSON crucial error: %v", err)
	}
	if !crucial.HasSMARTAttrs || crucial.UsedPercent == nil || *crucial.UsedPercent != 12 {
		t.Fatalf("expected ID 202 used=12%% and HasSMARTAttrs=true, got %+v", crucial)
	}
	if crucial.TempC != 0 {
		t.Fatalf("expected bogus 255C temperature clamped to 0, got %.1f", crucial.TempC)
	}

	// 3. isBondOrTeamMember：保留 vmbr0 桥接物理口，排除 bond0 聚合子口
	netRoot := t.TempDir()
	vmbrDir := filepath.Join(netRoot, "class/net/vmbr0/bridge")
	bondDir := filepath.Join(netRoot, "class/net/bond0/bonding")
	nicBr := filepath.Join(netRoot, "class/net/eno1")
	nicBond := filepath.Join(netRoot, "class/net/eth0")
	for _, p := range []string{vmbrDir, bondDir, nicBr, nicBond} {
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(netRoot, "class/net/vmbr0"), filepath.Join(nicBr, "master")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(netRoot, "class/net/bond0"), filepath.Join(nicBond, "master")); err != nil {
		t.Fatal(err)
	}
	if isBondOrTeamMember(netRoot, "eno1") {
		t.Fatalf("bridge member eno1 (under vmbr0) must NOT be treated as bond slave")
	}
	if !isBondOrTeamMember(netRoot, "eth0") {
		t.Fatalf("bonding slave eth0 (under bond0) must be excluded to prevent double counting")
	}
}

func TestZ4ProVirtualNICFilterAndZ425USBBridgeDetect(t *testing.T) {
	// 1. 排除 ifb0 / kvmbr0，避免极空间 Z4Pro 网卡流量 3 倍重复计数
	for _, nic := range []string{"ifb0", "kvmbr0", "kvmbr1", "veth123", "docker0"} {
		if !isVirtualOrLoopbackNIC(nic) {
			t.Fatalf("expected virtual/bridge NIC %q to be excluded from physical sum", nic)
		}
	}
	if isVirtualOrLoopbackNIC("eth0") {
		t.Fatalf("physical NIC eth0 must not be excluded")
	}

	// 2. 模拟极空间 Z425 Genesys Logic 05e3:0756 USB 桥接 eMMC（内核 queue/rotational=1）
	sysRoot := t.TempDir()
	usbDev := filepath.Join(sysRoot, "devices/pci0000:00/0000:00:14.0/usb2/2-4")
	blockTarget := filepath.Join(usbDev, "2-4:1.0/host0/target0:0:0/0:0:0:0/block/sda")
	if err := os.MkdirAll(filepath.Join(blockTarget, "queue"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(sysRoot, "block"), 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(usbDev, "idVendor"), []byte("05e3\n"), 0o644)
	_ = os.WriteFile(filepath.Join(usbDev, "idProduct"), []byte("0756\n"), 0o644)
	_ = os.WriteFile(filepath.Join(usbDev, "product"), []byte("USB Storage\n"), 0o644)
	// 32 GB in 512B sectors
	_ = os.WriteFile(filepath.Join(blockTarget, "size"), []byte("61071360\n"), 0o644)
	_ = os.WriteFile(filepath.Join(blockTarget, "queue/rotational"), []byte("1\n"), 0o644)
	if err := os.Symlink(blockTarget, filepath.Join(sysRoot, "block/sda")); err != nil {
		t.Fatal(err)
	}

	descs := discoverPhysicalDisks(sysRoot)
	var found *diskDesc
	for i := range descs {
		if descs[i].name == "sda" {
			found = &descs[i]
			break
		}
	}
	if found == nil {
		t.Fatalf("expected sda discovered in %+v", descs)
	}
	if found.transport != "usb" || found.usbVidPid != "05e3:0756" || found.kind != "USB Disk" {
		t.Fatalf("expected Genesys 05e3:0756 USB Disk (not HDD despite rotational=1), got %+v", *found)
	}

	// 3. /proc/1/net/bonding 解析 bond 从口，杜绝 bridge+pid:host 下 bond0+eth0 双倍计费
	procBond := t.TempDir()
	_ = os.MkdirAll(filepath.Join(procBond, "1/net/bonding"), 0o755)
	_ = os.WriteFile(filepath.Join(procBond, "1/net/bonding/bond0"), []byte("Bonding Mode: IEEE 802.3ad\nSlave Interface: eth0\nSlave Interface: eth1\n"), 0o644)
	slaves := readHostBondSlaves(procBond)
	if !slaves["eth0"] || !slaves["eth1"] || slaves["bond0"] {
		t.Fatalf("expected eth0 & eth1 detected as bond slaves, got %+v", slaves)
	}

	// 4. CONFIG_THERMAL_HWMON 重复温区去重（acpitz 仅出现一次）
	thSys := t.TempDir()
	_ = os.MkdirAll(filepath.Join(thSys, "class/thermal/thermal_zone0"), 0o755)
	_ = os.WriteFile(filepath.Join(thSys, "class/thermal/thermal_zone0/type"), []byte("acpitz\n"), 0o644)
	_ = os.WriteFile(filepath.Join(thSys, "class/thermal/thermal_zone0/temp"), []byte("27800\n"), 0o644)
	_ = os.MkdirAll(filepath.Join(thSys, "class/hwmon/hwmon0"), 0o755)
	_ = os.WriteFile(filepath.Join(thSys, "class/hwmon/hwmon0/name"), []byte("acpitz\n"), 0o644)
	_ = os.WriteFile(filepath.Join(thSys, "class/hwmon/hwmon0/temp1_input"), []byte("27800\n"), 0o644)
	th := collectThermalAndFans(thSys, true)
	if len(th.Zones) != 1 || th.Zones[0].Name != "acpitz" {
		t.Fatalf("expected duplicate thermal_hwmon acpitz collapsed to 1 zone, got %+v", th.Zones)
	}

	// 5. >135GB USB-SATA SSD（内核 rotational=1 误标为 HDD，但 smartctl 返回 rotation_rate: 0）应升格为 SATA SSD 并解析磨损度
	usbSSDRaw := []byte(`{
		"model_name": "Samsung SSD 870 EVO 1TB",
		"rotation_rate": 0,
		"user_capacity": {"bytes": 1000204886016},
		"smart_status": {"passed": true},
		"power_on_time": {"hours": 1000},
		"ata_smart_attributes": {"table": [
			{"id": 177, "name": "Wear_Leveling_Count", "value": 92, "raw": {"value": 8}}
		]}
	}`)
	ssd, err := ParseSmartJSON(DiskSMART{Device: "/dev/sdc", Kind: "HDD", CapacityBytes: 1000204886016}, usbSSDRaw)
	if err != nil {
		t.Fatalf("ParseSmartJSON usb ssd: %v", err)
	}
	if ssd.Kind != "SATA SSD" || ssd.UsedPercent == nil || *ssd.UsedPercent != 8 {
		t.Fatalf("expected rotation_rate=0 USB-SATA SSD promoted to SATA SSD with 8%% wear, got %+v", ssd)
	}
}

func TestV042USBSkipExcludeBreakerAndFanPWM(t *testing.T) {
	// 1. 构建带 USB 外接盘（SanDisk Extreme 55AE，0781:55ae）和普通 SATA 盘的假 sysfs
	sysRoot := t.TempDir()
	usbDevDir := filepath.Join(sysRoot, "devices/pci0000:00/0000:00:14.0/usb1/1-2")
	usbBlkDir := filepath.Join(usbDevDir, "1-2:1.0/host0/target0:0:0/0:0:0:0/block/sda")
	_ = os.MkdirAll(filepath.Join(usbBlkDir, "queue"), 0o755)
	_ = os.MkdirAll(filepath.Join(usbBlkDir, "device"), 0o755)
	_ = os.WriteFile(filepath.Join(usbDevDir, "idVendor"), []byte("0781\n"), 0o644)
	_ = os.WriteFile(filepath.Join(usbDevDir, "idProduct"), []byte("55ae\n"), 0o644)
	_ = os.WriteFile(filepath.Join(usbDevDir, "product"), []byte("Extreme 55AE\n"), 0o644)
	_ = os.WriteFile(filepath.Join(usbBlkDir, "size"), []byte("1953525168\n"), 0o644)
	_ = os.WriteFile(filepath.Join(usbBlkDir, "queue/rotational"), []byte("0\n"), 0o644)
	_ = os.WriteFile(filepath.Join(usbBlkDir, "device/model"), []byte("Extreme 55AE\n"), 0o644)

	sataBlkDir := filepath.Join(sysRoot, "devices/pci0000:00/0000:00:17.0/ata1/host1/target1:0:0/1:0:0:0/block/sdb")
	_ = os.MkdirAll(filepath.Join(sataBlkDir, "queue"), 0o755)
	_ = os.MkdirAll(filepath.Join(sataBlkDir, "device"), 0o755)
	_ = os.WriteFile(filepath.Join(sataBlkDir, "size"), []byte("7814037168\n"), 0o644)
	_ = os.WriteFile(filepath.Join(sataBlkDir, "queue/rotational"), []byte("1\n"), 0o644)
	_ = os.WriteFile(filepath.Join(sataBlkDir, "device/model"), []byte("WDC WD40PURX\n"), 0o644)

	_ = os.MkdirAll(filepath.Join(sysRoot, "block"), 0o755)
	_ = os.Symlink(usbBlkDir, filepath.Join(sysRoot, "block/sda"))
	_ = os.Symlink(sataBlkDir, filepath.Join(sysRoot, "block/sdb"))

	// 1a. 默认 SkipUSBSmart=true：USB 外接盘绝不调用 SmartProbe，普通 SATA 盘正常探测
	probed := make(map[string]int)
	sampler := NewSampler()
	sampler.SmartProbe = func(base DiskSMART, opts ProbeOptions) DiskSMART {
		probed[base.Device]++
		base.Available = true
		base.HealthLevel = "ok"
		return base
	}
	res1 := sampler.collectSMART(sysRoot, DefaultProbeOptions())
	if probed["/dev/sda"] != 0 {
		t.Fatalf("expected USB disk /dev/sda skipped by default, got probe count=%d", probed["/dev/sda"])
	}
	if probed["/dev/sdb"] != 1 {
		t.Fatalf("expected SATA disk /dev/sdb probed once, got %d", probed["/dev/sdb"])
	}
	var usbDisk *DiskSMART
	for i := range res1 {
		if res1[i].Device == "/dev/sda" {
			usbDisk = &res1[i]
		}
	}
	if usbDisk == nil || usbDisk.Available || !strings.Contains(usbDisk.HealthHeadline, "USB 外接盘已避让") {
		t.Fatalf("expected USB skip headline, got %+v", usbDisk)
	}

	// 1b. 关闭 SkipUSBSmart 但配置按型号关键词排除 "Extreme 55AE" -> 仍绝不探测 sda
	probed = make(map[string]int)
	optsEx := DefaultProbeOptions()
	optsEx.SkipUSBSmart = false
	optsEx.SmartExcludeDisks = []string{"Extreme 55AE"}
	resEx := sampler.collectSMART(sysRoot, optsEx)
	if probed["/dev/sda"] != 0 {
		t.Fatalf("expected excluded USB disk /dev/sda not probed, got %d", probed["/dev/sda"])
	}
	for _, d := range resEx {
		if d.Device == "/dev/sda" && !strings.Contains(d.HealthHeadline, "已手动排除") {
			t.Fatalf("expected manual exclude headline, got %+v", d)
		}
	}

	// 1c. 关闭 SkipUSBSmart 且无排除，但首次探测超时 -> 立即熔断 24h，第二轮绝不再次调用 SmartProbe
	probed = make(map[string]int)
	sampler2 := NewSampler()
	sampler2.SmartProbe = func(base DiskSMART, opts ProbeOptions) DiskSMART {
		probed[base.Device]++
		if base.Device == "/dev/sda" {
			base.Available = false
			base.HealthHeadline = "SMART 探测超时（已跳过）"
			return base
		}
		base.Available = true
		base.HealthLevel = "ok"
		return base
	}
	optsOpen := DefaultProbeOptions()
	optsOpen.SkipUSBSmart = false
	rFirst := sampler2.collectSMART(sysRoot, optsOpen)
	rSecond := sampler2.collectSMART(sysRoot, optsOpen)
	if probed["/dev/sda"] != 1 {
		t.Fatalf("timeout breaker failed: expected /dev/sda probed only once, got %d", probed["/dev/sda"])
	}
	for _, d := range rFirst {
		if d.Device == "/dev/sda" && !strings.Contains(d.HealthHeadline, "已自动熔断") {
			t.Fatalf("first timeout should report circuit breaker tripped, got %+v", d)
		}
	}
	for _, d := range rSecond {
		if d.Device == "/dev/sda" && !strings.Contains(d.HealthHeadline, "已自动熔断") {
			t.Fatalf("second scan during cooldown should stay tripped, got %+v", d)
		}
	}
	// ResetSMARTBreaker 后允许重新探测
	sampler2.ResetSMARTBreaker()
	_ = sampler2.collectSMART(sysRoot, optsOpen)
	if probed["/dev/sda"] != 2 {
		t.Fatalf("expected /dev/sda re-probed after ResetSMARTBreaker, got %d", probed["/dev/sda"])
	}

	// 2. hwmon 真实 PWM 占空比读取（复现极空间 Z4Pro it8613：fan2=617/pwm2=102, fan3=2606/pwm3=102, fan4=1800 无 pwm4, fan5=3000/pwm5_enable=0）
	fanSys := t.TempDir()
	hm := filepath.Join(fanSys, "class/hwmon/hwmon2")
	_ = os.MkdirAll(hm, 0o755)
	_ = os.WriteFile(filepath.Join(hm, "name"), []byte("it8613\n"), 0o644)
	_ = os.WriteFile(filepath.Join(hm, "fan2_input"), []byte("617\n"), 0o644)
	_ = os.WriteFile(filepath.Join(hm, "pwm2"), []byte("102\n"), 0o644)
	_ = os.WriteFile(filepath.Join(hm, "pwm2_enable"), []byte("2\n"), 0o644)
	_ = os.WriteFile(filepath.Join(hm, "fan3_input"), []byte("2606\n"), 0o644)
	_ = os.WriteFile(filepath.Join(hm, "pwm3"), []byte("102\n"), 0o644)
	_ = os.WriteFile(filepath.Join(hm, "pwm3_enable"), []byte("2\n"), 0o644)
	_ = os.WriteFile(filepath.Join(hm, "fan4_input"), []byte("1800\n"), 0o644)
	_ = os.WriteFile(filepath.Join(hm, "fan5_input"), []byte("3000\n"), 0o644)
	_ = os.WriteFile(filepath.Join(hm, "pwm5"), []byte("80\n"), 0o644)
	_ = os.WriteFile(filepath.Join(hm, "pwm5_enable"), []byte("0\n"), 0o644)

	th := collectThermalAndFans(fanSys, true)
	byName := make(map[string]FanSensor)
	for _, f := range th.Fans {
		byName[f.Name] = f
	}
	f2 := byName["it8613 · fan2"]
	f3 := byName["it8613 · fan3"]
	f4 := byName["it8613 · fan4"]
	f5 := byName["it8613 · fan5"]
	if !f2.HasPWM || f2.PWMRaw != 102 || f2.PWMPercent != 40 || f2.RPM != 617 {
		t.Fatalf("unexpected fan2 PWM: %+v", f2)
	}
	if !f3.HasPWM || f3.PWMRaw != 102 || f3.PWMPercent != 40 || f3.RPM != 2606 {
		t.Fatalf("unexpected fan3 PWM (same 40%% duty despite 2606 RPM): %+v", f3)
	}
	if f4.HasPWM || f4.RPM != 1800 {
		t.Fatalf("fan4 without pwm4 must report HasPWM=false, got %+v", f4)
	}
	if !f5.HasPWM || f5.PWMPercent != 31 || f5.PWMRaw != 80 || f5.PWMEnable == nil || *f5.PWMEnable != 0 {
		t.Fatalf("fan5 should report raw PWM and disabled control separately, got %+v", f5)
	}
}

func TestV043HardwareBreakerSmartParsersVirtualNICAndZeroRPMFan(t *testing.T) {
	// 1. USB 复位后盘符漂移（sda -> sdb，相同 VID:PID 与型号）必须仍命中 24h 熔断器
	sysRoot := t.TempDir()
	usbDevA := filepath.Join(sysRoot, "devices/pci0000:00/0000:00:14.0/usb2/2-1")
	blkA := filepath.Join(usbDevA, "2-1:1.0/host0/target0:0:0/0:0:0:0/block/sda")
	_ = os.MkdirAll(filepath.Join(blkA, "queue"), 0o755)
	_ = os.MkdirAll(filepath.Join(blkA, "device"), 0o755)
	_ = os.MkdirAll(filepath.Join(sysRoot, "block"), 0o755)
	_ = os.WriteFile(filepath.Join(usbDevA, "idVendor"), []byte("0781\n"), 0o644)
	_ = os.WriteFile(filepath.Join(usbDevA, "idProduct"), []byte("55ae\n"), 0o644)
	_ = os.WriteFile(filepath.Join(usbDevA, "product"), []byte("Extreme 55AE\n"), 0o644)
	_ = os.WriteFile(filepath.Join(blkA, "size"), []byte("1953525168\n"), 0o644)
	_ = os.WriteFile(filepath.Join(blkA, "queue/rotational"), []byte("0\n"), 0o644)
	_ = os.WriteFile(filepath.Join(blkA, "device/model"), []byte("Extreme 55AE\n"), 0o644)
	_ = os.Symlink(blkA, filepath.Join(sysRoot, "block/sda"))

	probed := 0
	sampler := NewSampler()
	sampler.SmartProbe = func(base DiskSMART, opts ProbeOptions) DiskSMART {
		probed++
		base.Available = false
		base.HealthHeadline = "SMART 探测超时（已跳过）"
		base.SkipReason = "breaker_timeout"
		return base
	}
	optsOpen := DefaultProbeOptions()
	optsOpen.SkipUSBSmart = false
	_ = sampler.collectSMART(sysRoot, optsOpen)
	if probed != 1 {
		t.Fatalf("expected initial probe count 1, got %d", probed)
	}
	// 模拟 USB 总线重置后从 sda 漂移为 sdb（相同 0781:55ae + Extreme 55AE）
	_ = os.Remove(filepath.Join(sysRoot, "block/sda"))
	blkB := filepath.Join(usbDevA, "2-1:1.0/host1/target1:0:0/1:0:0:0/block/sdb")
	_ = os.MkdirAll(filepath.Join(blkB, "queue"), 0o755)
	_ = os.MkdirAll(filepath.Join(blkB, "device"), 0o755)
	_ = os.WriteFile(filepath.Join(blkB, "size"), []byte("1953525168\n"), 0o644)
	_ = os.WriteFile(filepath.Join(blkB, "queue/rotational"), []byte("0\n"), 0o644)
	_ = os.WriteFile(filepath.Join(blkB, "device/model"), []byte("Extreme 55AE\n"), 0o644)
	_ = os.Symlink(blkB, filepath.Join(sysRoot, "block/sdb"))

	afterDrift := sampler.collectSMART(sysRoot, optsOpen)
	if probed != 1 {
		t.Fatalf("USB re-enumeration sda->sdb must still hit 24h breaker without re-probing, got probed=%d", probed)
	}
	if len(afterDrift) != 1 || afterDrift[0].SkipReason != "breaker_timeout" {
		t.Fatalf("expected breaker_timeout skip_reason on drifted sdb, got %+v", afterDrift)
	}

	// 2. USB 盘处于 standby 休眠跳过时绝不能误触发 6h usb_unsupported 熔断
	standbyProbes := 0
	samplerStandby := NewSampler()
	samplerStandby.SmartProbe = func(base DiskSMART, opts ProbeOptions) DiskSMART {
		standbyProbes++
		base.Available = false
		base.SkipReason = "standby"
		base.HealthHeadline = "磁盘休眠中（已避让）"
		return base
	}
	_ = samplerStandby.collectSMART(sysRoot, optsOpen)
	_ = samplerStandby.collectSMART(sysRoot, optsOpen)
	if standbyProbes != 2 {
		t.Fatalf("standby USB disk must not trip 6h unsupported breaker, got probes=%d", standbyProbes)
	}

	// 3. 48-bit 打包 ATA raw.string("0 (0/1)") + Crucial ID 202 >100 clamp + Unknown_Attribute 不误猜磨损
	packedRaw := []byte(`{
		"model_name": "Crucial CT500MX500SSD1",
		"user_capacity": { "bytes": 500107862016 },
		"smart_status": { "passed": true },
		"ata_smart_attributes": {
			"table": [
				{ "id": 5, "name": "Reallocated_Sector_Ct", "value": 100, "raw": { "value": 281474976710656, "string": "0 (0/1)" } },
				{ "id": 202, "name": "Percent_Lifetime_Used", "value": 1, "raw": { "value": 115 } }
			]
		}
	}`)
	packedDisk, err := ParseSmartJSON(DiskSMART{Device: "/dev/sdc", Kind: "SATA SSD"}, packedRaw)
	if err != nil {
		t.Fatalf("ParseSmartJSON packed failed: %v", err)
	}
	if packedDisk.ReallocatedSectorCt != 0 {
		t.Fatalf("packed raw.string '0 (0/1)' must parse as 0, got %d", packedDisk.ReallocatedSectorCt)
	}
	if packedDisk.UsedPercent == nil || *packedDisk.UsedPercent != 100 {
		t.Fatalf("Crucial ID 202 raw=115 must clamp to UsedPercent=100, got %v", packedDisk.UsedPercent)
	}

	unkAttrRaw := []byte(`{
		"model_name": "Generic HDD 4TB",
		"rotation_rate": 5400,
		"smart_status": { "passed": true },
		"ata_smart_attributes": {
			"table": [
				{ "id": 231, "name": "Unknown_Attribute", "value": 36, "raw": { "value": 36 } },
				{ "id": 233, "name": "Unknown_Attribute", "value": 42, "raw": { "value": 42 } }
			]
		}
	}`)
	unkDisk, err := ParseSmartJSON(DiskSMART{Device: "/dev/sdd", Kind: "HDD"}, unkAttrRaw)
	if err != nil {
		t.Fatalf("ParseSmartJSON unkAttr failed: %v", err)
	}
	if unkDisk.UsedPercent != nil {
		t.Fatalf("Unknown_Attribute ID 231/233 must not fabricate UsedPercent, got %d", *unkDisk.UsedPercent)
	}

	// 4. 常见虚拟网桥/容器/VLAN 网卡过滤
	for _, nic := range []string{"br0", "br1", "macvlan0", "ipvlan0", "vlan10", "podman0", "virbr0"} {
		if !isVirtualOrLoopbackNIC(nic) {
			t.Fatalf("expected virtual NIC %q to be filtered", nic)
		}
	}

	// 5. 停转风扇（0 RPM）不虚报 BIOS 残余 PWM 占空比
	zeroFanSys := t.TempDir()
	hm := filepath.Join(zeroFanSys, "class/hwmon/hwmon0")
	_ = os.MkdirAll(hm, 0o755)
	_ = os.WriteFile(filepath.Join(hm, "name"), []byte("it8613\n"), 0o644)
	_ = os.WriteFile(filepath.Join(hm, "fan1_input"), []byte("0\n"), 0o644)
	_ = os.WriteFile(filepath.Join(hm, "pwm1"), []byte("128\n"), 0o644)
	_ = os.WriteFile(filepath.Join(hm, "pwm1_enable"), []byte("2\n"), 0o644)
	thZero := collectThermalAndFans(zeroFanSys, true)
	if len(thZero.Fans) != 1 || thZero.Fans[0].RPM != 0 || thZero.Fans[0].HasPWM {
		t.Fatalf("0 RPM fan must not report phantom BIOS PWM, got %+v", thZero.Fans)
	}
}

func TestReAuditHealthRegressions(t *testing.T) {
	// 1. drivetemp fail-closed：缺失 device symlink、USB 总线盘、以及匹配 vendor+model 排除规则的盘必须全部跳过
	sysRoot := t.TempDir()
	// hwmon0: 缺失 device symlink
	hwMissing := filepath.Join(sysRoot, "class/hwmon/hwmon0")
	_ = os.MkdirAll(hwMissing, 0o755)
	_ = os.WriteFile(filepath.Join(hwMissing, "name"), []byte("drivetemp\n"), 0o644)
	_ = os.WriteFile(filepath.Join(hwMissing, "temp1_input"), []byte("39000\n"), 0o644)
	// hwmon1: 指向 USB 总线
	usbTarget := filepath.Join(sysRoot, "devices/pci0000:00/usb2/2-1/2-1:1.0/host1/target1:0:0/1:0:0:0")
	_ = os.MkdirAll(filepath.Join(usbTarget, "block/sdb"), 0o755)
	hwUSB := filepath.Join(sysRoot, "class/hwmon/hwmon1")
	_ = os.MkdirAll(hwUSB, 0o755)
	_ = os.Symlink(usbTarget, filepath.Join(hwUSB, "device"))
	_ = os.WriteFile(filepath.Join(hwUSB, "name"), []byte("drivetemp\n"), 0o644)
	_ = os.WriteFile(filepath.Join(hwUSB, "temp1_input"), []byte("40000\n"), 0o644)
	// hwmon2: 非 USB SATA 但命中 vendor+model 排除规则
	exTarget := filepath.Join(sysRoot, "devices/pci0000:00/ata2/host2/target2:0:0/2:0:0:0")
	_ = os.MkdirAll(filepath.Join(exTarget, "block/sdc"), 0o755)
	_ = os.WriteFile(filepath.Join(exTarget, "vendor"), []byte("Seagate\n"), 0o644)
	_ = os.WriteFile(filepath.Join(exTarget, "model"), []byte("ST4000VN008\n"), 0o644)
	hwEx := filepath.Join(sysRoot, "class/hwmon/hwmon2")
	_ = os.MkdirAll(hwEx, 0o755)
	_ = os.Symlink(exTarget, filepath.Join(hwEx, "device"))
	_ = os.WriteFile(filepath.Join(hwEx, "name"), []byte("drivetemp\n"), 0o644)
	_ = os.WriteFile(filepath.Join(hwEx, "temp1_input"), []byte("41000\n"), 0o644)

	opts := ProbeOptions{RespectStandby: false, SmartExcludeDisks: []string{"Seagate ST4000"}}
	th := collectThermalAndFansWithOpts(sysRoot, opts, NewSampler())
	if len(th.Zones) != 0 {
		t.Fatalf("missing/USB/excluded drivetemp must all fail-closed, got %+v", th.Zones)
	}

	// 2. 同款双 USB 硬盘盒（同容量、同型号、无序列号）位于不同 USB 端口（2-1 vs 2-2）互不连坐熔断；
	//    同一 USB 端口（2-1）盘符从 sda 重排为 sdb 仍正确命中已有熔断。
	usbSys := t.TempDir()
	mkUSBDisk := func(port, devName string) {
		pDir := filepath.Join(usbSys, "devices/pci0000:00/usb2", port)
		dDir := filepath.Join(pDir, port+":1.0/host0/block", devName)
		_ = os.MkdirAll(filepath.Join(dDir, "device"), 0o755)
		_ = os.WriteFile(filepath.Join(pDir, "idVendor"), []byte("152d\n"), 0o644)
		_ = os.WriteFile(filepath.Join(pDir, "idProduct"), []byte("0578\n"), 0o644)
		_ = os.WriteFile(filepath.Join(dDir, "size"), []byte("7814037168\n"), 0o644)
		_ = os.WriteFile(filepath.Join(dDir, "device/model"), []byte("JMicron Tech\n"), 0o644)
		_ = os.MkdirAll(filepath.Join(usbSys, "block"), 0o755)
		_ = os.Symlink(dDir, filepath.Join(usbSys, "block", devName))
	}
	mkUSBDisk("2-1", "sda")
	mkUSBDisk("2-2", "sdb")

	smp := NewSampler()
	probed := map[string]int{}
	smp.SmartProbe = func(base DiskSMART, _ ProbeOptions) DiskSMART {
		probed[base.Device]++
		if base.Device == "/dev/sda" {
			base.Available = false
			base.SkipReason = "timeout"
			base.HealthHeadline = "SMART 超时"
			return base
		}
		base.Available = true
		base.HealthLevel = "ok"
		return base
	}
	optsOpen := ProbeOptions{RespectStandby: true, SkipUSBSmart: false}
	res1 := smp.collectSMART(usbSys, optsOpen)
	if probed["/dev/sda"] != 1 || probed["/dev/sdb"] != 1 {
		t.Fatalf("expected both distinct USB ports probed once, got %+v", probed)
	}
	// 第二次采集：sda (2-1) 命中熔断不再探测，但同款不同端口的 sdb (2-2) 必须继续正常探测
	res2 := smp.collectSMART(usbSys, optsOpen)
	if probed["/dev/sda"] != 1 || probed["/dev/sdb"] != 2 {
		t.Fatalf("identical USB enclosure on port 2-2 must not be cross-tripped by port 2-1, got probes=%+v res1=%+v res2=%+v", probed, res1, res2)
	}

	// 模拟 port 2-1 复位重排为 /dev/sdc：同一端口仍应命中熔断，不再重复触发超时
	_ = os.Remove(filepath.Join(usbSys, "block/sda"))
	mkUSBDisk("2-1", "sdc")
	_ = smp.collectSMART(usbSys, optsOpen)
	if probed["/dev/sdc"] != 0 {
		t.Fatalf("reordered sda->sdc on same USB port 2-1 must hit existing breaker, got probes=%+v", probed)
	}

	// 3. 多盘位单桥接 USB 硬盘柜（共享 VID:PID、port 2-5、enclosure serial，仅 SCSI LUN 0:0:0 vs 0:0:1 不同）：
	//    盘位 0 超时绝不连坐盘位 1，而盘位 0 复位后 host 号自增（7->8）且盘符漂移仍命中熔断。
	jbodSys := t.TempDir()
	mkJBODBay := func(hostNum, lun int, devName string) {
		pDir := filepath.Join(jbodSys, "devices/pci0000:00/usb2/2-5")
		hctl := fmt.Sprintf("%d:0:0:%d", hostNum, lun)
		dDir := filepath.Join(pDir, fmt.Sprintf("2-5:1.0/host%d/target%d:0:0/%s/block/%s", hostNum, hostNum, hctl, devName))
		_ = os.MkdirAll(filepath.Join(dDir, "device"), 0o755)
		_ = os.WriteFile(filepath.Join(pDir, "idVendor"), []byte("152d\n"), 0o644)
		_ = os.WriteFile(filepath.Join(pDir, "idProduct"), []byte("0567\n"), 0o644)
		_ = os.WriteFile(filepath.Join(pDir, "serial"), []byte("0123456789AB\n"), 0o644)
		_ = os.WriteFile(filepath.Join(dDir, "size"), []byte("7814037168\n"), 0o644)
		_ = os.WriteFile(filepath.Join(dDir, "device/model"), []byte("WDC WD40EFZX\n"), 0o644)
		_ = os.MkdirAll(filepath.Join(jbodSys, "block"), 0o755)
		_ = os.Symlink(dDir, filepath.Join(jbodSys, "block", devName))
	}
	mkJBODBay(7, 0, "sda")
	mkJBODBay(7, 1, "sdb")
	jbodSmp := NewSampler()
	jbodProbed := map[string]int{}
	jbodSmp.SmartProbe = func(base DiskSMART, _ ProbeOptions) DiskSMART {
		jbodProbed[base.Device]++
		if base.Device == "/dev/sda" {
			base.Available = false
			base.SkipReason = "timeout"
			base.HealthHeadline = "SMART 超时"
			return base
		}
		base.Available = true
		base.HealthLevel = "ok"
		return base
	}
	_ = jbodSmp.collectSMART(jbodSys, optsOpen)
	_ = jbodSmp.collectSMART(jbodSys, optsOpen)
	if jbodProbed["/dev/sda"] != 1 || jbodProbed["/dev/sdb"] != 2 {
		t.Fatalf("multi-bay JBOD Bay 0 timeout must not cross-trip Bay 1, got probes=%+v", jbodProbed)
	}
	// Bay 0 复位重枚举为 host8 /dev/sdc（仍为 LUN 0:0:0）：必须命中已有熔断
	_ = os.Remove(filepath.Join(jbodSys, "block/sda"))
	mkJBODBay(8, 0, "sdc")
	_ = jbodSmp.collectSMART(jbodSys, optsOpen)
	if jbodProbed["/dev/sdc"] != 0 {
		t.Fatalf("multi-bay JBOD Bay 0 reset (host7->host8, sda->sdc) must still hit breaker, got probes=%+v", jbodProbed)
	}

	// 4. Linux libata 16 字节截断 sysfs 型号反向匹配用户从面板复制的完整 40 字节型号，且不误伤通用占位型号
	if !matchesSMARTExclude(DiskSMART{Device: "/dev/sde", Model: "Samsung SSD 870"}, []string{"Samsung SSD 870 EVO 1TB"}) {
		t.Fatalf("16-char truncated sysfs model must match full UI model in SmartExcludeDisks")
	}
	if !matchesSMARTExclude(DiskSMART{Device: "/dev/sdf", Model: "Seagate ST4000VN008-2DR1"}, []string{"ST4000VN008-2DR166"}) {
		t.Fatalf("vendor-prefixed truncated sysfs model must match full model without vendor prefix")
	}
	if matchesSMARTExclude(DiskSMART{Device: "/dev/sdg", Model: "Generic STORAGE DEVICE"}, []string{"Generic STORAGE DEVICE 12345"}) {
		t.Fatalf("generic USB storage placeholder model must not reverse-match longer exclude strings")
	}
	if matchesSMARTExclude(DiskSMART{Device: "/dev/sdh", Model: "Generic MassStorageClass"}, []string{"Generic MassStorageClass 99999"}) {
		t.Fatalf("Generic MassStorageClass must not bypass isGenericSysfsModel via modelNoVendor")
	}

	// 5. 已排除的 NVMe 盘必须跳过 Linux nvme hwmon 温度轮询
	nvmeSys := t.TempDir()
	nvmeDev := filepath.Join(nvmeSys, "devices/pci0000:00/nvme/nvme0")
	_ = os.MkdirAll(filepath.Join(nvmeDev, "nvme0n1"), 0o755)
	_ = os.WriteFile(filepath.Join(nvmeDev, "model"), []byte("Samsung SSD 980 PRO 1TB\n"), 0o644)
	hwNVMe := filepath.Join(nvmeSys, "class/hwmon/hwmon0")
	_ = os.MkdirAll(hwNVMe, 0o755)
	_ = os.Symlink(nvmeDev, filepath.Join(hwNVMe, "device"))
	_ = os.WriteFile(filepath.Join(hwNVMe, "name"), []byte("nvme\n"), 0o644)
	_ = os.WriteFile(filepath.Join(hwNVMe, "temp1_input"), []byte("42000\n"), 0o644)
	thNVMe := collectThermalAndFansWithOpts(nvmeSys, ProbeOptions{RespectStandby: true, SmartExcludeDisks: []string{"nvme0n1"}}, NewSampler())
	if len(thNVMe.Zones) != 0 {
		t.Fatalf("excluded NVMe drive must skip nvme hwmon polling, got %+v", thNVMe.Zones)
	}
	thNVMe = collectThermalAndFansWithOpts(nvmeSys, DefaultProbeOptions(), NewSampler())
	if len(thNVMe.Zones) != 1 || thNVMe.Zones[0].Controller != "nvme0" || thNVMe.Zones[0].Device != "/dev/nvme0n1" {
		t.Fatalf("expected NVMe sensor to identify the controller's sole namespace: %+v", thNVMe.Zones)
	}
	if err := os.Mkdir(filepath.Join(nvmeDev, "nvme0n2"), 0o755); err != nil {
		t.Fatal(err)
	}
	thNVMe = collectThermalAndFansWithOpts(nvmeSys, DefaultProbeOptions(), NewSampler())
	if len(thNVMe.Zones) != 1 || thNVMe.Zones[0].Controller != "nvme0" || thNVMe.Zones[0].Device != "" {
		t.Fatalf("expected controller attribution without guessing amongst multiple namespaces: %+v", thNVMe.Zones)
	}
}
