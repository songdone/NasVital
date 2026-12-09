package store

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"emmcguard/internal/diskstats"
)

func TestDailyIOStoreRecordRebootAndSummary(t *testing.T) {
	dir := t.TempDir()
	st, err := OpenDailyIO(dir, 90)
	if err != nil {
		t.Fatalf("OpenDailyIO: %v", err)
	}

	now := time.Now()
	// 首次建立基线，不应把开机累计 500MB 算成今日写入
	st.Record("mmcblk0", 500_000_000, 2, now)
	// 增量写入 10MB
	st.Record("mmcblk0", 510_000_000, 10, now.Add(10*time.Second))
	// 模拟宿主机重启：内核计数器归零后又写入 4MB
	st.Record("mmcblk0", 4_000_000, 10, now.Add(20*time.Second))

	if err := st.Flush(); err != nil {
		t.Fatalf("Flush: %v", err)
	}

	// 重新打开验证持久化无损
	st2, err := OpenDailyIO(dir, 90)
	if err != nil {
		t.Fatalf("reopen DailyIO: %v", err)
	}
	sum := st2.Summary("mmcblk0", 30, nil)
	if sum.TodayWrittenBytes != 14_000_000 {
		t.Fatalf("expected 14_000_000 written bytes, got %d", sum.TodayWrittenBytes)
	}
	if sum.Confidence != "low" {
		t.Fatalf("expected low confidence on day 1, got %s", sum.Confidence)
	}

	// 补齐 10 天历史记录（其中 1 天极端 80GB 尖峰），验证高置信度 + 去尖峰稳健日均
	for i := 1; i <= 10; i++ {
		d := now.AddDate(0, 0, -i).Local().Format("2006-01-02")
		bytes := uint64(2_000_000_000) // 2 GB/天
		if i == 3 {
			bytes = 80_000_000_000 // 极端尖峰日
		}
		st2.SeedDay("mmcblk0", d, bytes, 86400)
	}
	sum2 := st2.Summary("mmcblk0", 30, nil)
	if sum2.Confidence != "high" {
		t.Fatalf("expected high confidence with 10 full days, got %s", sum2.Confidence)
	}
	// 剔除 1 天 80GB 尖峰后，剩余 9 天全部是 2GB，日均应精确为 2GB
	if sum2.StableDailyBytes < 1_900_000_000 || sum2.StableDailyBytes > 2_100_000_000 {
		t.Fatalf("expected spike-trimmed daily avg ~2GB, got %.0f", sum2.StableDailyBytes)
	}
}

func TestDailyIOStoreKeepsUntimedWritesOutOfRates(t *testing.T) {
	dir := t.TempDir()
	today := time.Now().Local()
	noon := time.Date(today.Year(), today.Month(), today.Day(), 12, 0, 0, 0, today.Location())
	legacy := fmt.Sprintf(`{"mmcblk0":[{"date":%q,"written_bytes":100000000000,"tracked_secs":0,"last_raw_bytes":120000000000}]}`, today.Format(time.DateOnly))
	if err := os.WriteFile(filepath.Join(dir, "daily_io.json"), []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := OpenDailyIO(dir, 90)
	if err != nil {
		t.Fatal(err)
	}
	meta := diskstats.DiskMetadata{Identity: "system-disk", Epoch: diskstats.CounterEpoch{Boot: "boot", DiskSequence: 1}}
	st.RecordDisk("mmcblk0", meta, 120_000_000_000, 0, noon)
	st.RecordDisk("mmcblk0", meta, 121_000_000_000, 3600, noon.Add(time.Hour))
	if err := st.Flush(); err != nil {
		t.Fatal(err)
	}
	st, err = OpenDailyIO(dir, 90)
	if err != nil {
		t.Fatal(err)
	}
	sum := st.Summary("mmcblk0", 30, nil)
	point := sum.Days[len(sum.Days)-1]
	if point.WrittenBytes != 101_000_000_000 || point.UntimedBytes != 100_000_000_000 || point.TrackedSecs != 3600 {
		t.Fatalf("expected 100 GB of untimed writes and 1 GB measured over an hour, got %+v", point)
	}
	if point.AvgBps != 1_000_000_000.0/3600 || sum.TodayMeasuredBytes != 1_000_000_000 || sum.AvgDailyBytes30d != 24_000_000_000 {
		t.Fatalf("measured rates must use only the 1 GB paired with duration, got %.2f B/s, %d B today, %.2f B/day", point.AvgBps, sum.TodayMeasuredBytes, sum.AvgDailyBytes30d)
	}
}

func TestDiskSmartStoreDelta(t *testing.T) {
	dir := t.TempDir()
	st, err := OpenDiskSmart(dir, 90)
	if err != nil {
		t.Fatalf("OpenDiskSmart: %v", err)
	}

	baseDate := time.Now().AddDate(0, 0, -5).Local().Format("2006-01-02")
	_ = st.Record(DiskSmartDay{
		Date:                baseDate,
		Device:              "/dev/sdb",
		TempMaxC:            39,
		ReallocatedSectorCt: 1,
		PendingSectorCt:     0,
		LoadCycleCount:      1000,
	})
	cur := DiskSmartDay{
		Date:                time.Now().Local().Format("2006-01-02"),
		Device:              "/dev/sdb",
		TempMaxC:            44,
		ReallocatedSectorCt: 3,
		PendingSectorCt:     1,
		LoadCycleCount:      1180,
	}
	_ = st.Record(cur)

	delta := st.Delta("/dev/sdb", cur, 7)
	if delta.ReallocatedDelta != 2 || delta.PendingDelta != 1 || delta.LoadCycleDelta != 180 {
		t.Fatalf("unexpected delta: %+v", delta)
	}
}

func TestSettingsStorePersistenceAndBounds(t *testing.T) {
	dir := t.TempDir()
	ss, err := OpenSettings(dir)
	if err != nil {
		t.Fatalf("OpenSettings: %v", err)
	}
	saved, err := ss.Save(Settings{
		EnduranceFactor:     3000,
		TempWarnHDD:         50,
		TempWarnNVMe:        70,
		SpikeMultiplier:     3.0,
		DailyWriteWarnGB:    35,
		RespectStandby:      false,
		ReportMaskHostname:  false,
		ReportMaskModelTail: true,
	})
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	if saved.EnduranceFactor != 3000 || saved.RespectStandby != false {
		t.Fatalf("unexpected saved settings: %+v", saved)
	}

	ss2, err := OpenSettings(dir)
	if err != nil {
		t.Fatalf("reopen Settings: %v", err)
	}
	got := ss2.Get()
	if got.EnduranceFactor != 3000 || got.TempWarnHDD != 50 || !got.ReportMaskModelTail {
		t.Fatalf("settings not persisted: %+v", got)
	}
	// 验证 1500×（主流 TLC WAF≈2）选项合法
	saved1500, err := ss2.Save(Settings{EnduranceFactor: 1500})
	if err != nil || saved1500.EnduranceFactor != 1500 {
		t.Fatalf("expected 1500 endurance factor accepted, got %+v err=%v", saved1500, err)
	}

	// 非法越界值应回落默认
	norm := (Settings{EnduranceFactor: 999, TempWarnHDD: 5, SpikeMultiplier: 0}).Normalize()
	if norm.EnduranceFactor != 1000 || norm.TempWarnHDD != 52 || norm.SpikeMultiplier != 2.5 {
		t.Fatalf("unexpected normalize result: %+v", norm)
	}
}

func TestDailyIOStoreCrossMidnightUnder24hNotCountedAs2Days(t *testing.T) {
	st, err := OpenDailyIO(t.TempDir(), 90)
	if err != nil {
		t.Fatalf("OpenDailyIO: %v", err)
	}
	now := time.Now().Local()
	yesterday := now.AddDate(0, 0, -1).Format("2006-01-02")
	today := now.Format("2006-01-02")

	// 模拟 22:30 部署到次日 01:45：跨 2 个自然日但真实累计仅 3.25 小时（5400s + 6300s = 11700s）
	st.SeedDay("mmcblk0", yesterday, 300_000_000, 5400)
	st.SeedDay("mmcblk0", today, 350_000_000, 6300)

	sum := st.Summary("mmcblk0", 30, nil)
	if sum.TrackedDays != 0 {
		t.Fatalf("expected 0 full tracked days for 3.25h across midnight, got %d", sum.TrackedDays)
	}
	if sum.TrackedSeconds != 11700 {
		t.Fatalf("expected 11700 tracked seconds, got %d", sum.TrackedSeconds)
	}
	if sum.Confidence != "low" {
		t.Fatalf("expected low confidence under 24h even across 2 calendar dates, got %s (%s)", sum.Confidence, sum.ConfidenceLabel)
	}
	if sum.ConfidenceLabel != "样本积累中（已测 3.2 小时 · 可信度低）" {
		t.Fatalf("unexpected confidence label: %q", sum.ConfidenceLabel)
	}

	// 累计满 25 小时跨 2 个自然日时，应计为已测 1 天（而非 2 天）
	st.SeedDay("mmcblk1", yesterday, 1_500_000_000, 45000)
	st.SeedDay("mmcblk1", today, 1_500_000_000, 45000)
	sum25 := st.Summary("mmcblk1", 30, nil)
	if sum25.TrackedDays != 1 || sum25.Confidence != "medium" {
		t.Fatalf("expected 1 full tracked day + medium for 25h across 2 dates, got days=%d conf=%s label=%q", sum25.TrackedDays, sum25.Confidence, sum25.ConfidenceLabel)
	}
}

func TestAuditRegressionsDailyIOCrossMidnightDiskSmartDay0AndSettingsNaN(t *testing.T) {
	// 1. 跨午夜重启断档：不应把昨晚停机期间的巨量写入按 TrackedSecs=0 倒进今天
	dir := t.TempDir()
	st, err := OpenDailyIO(dir, 90)
	if err != nil {
		t.Fatalf("OpenDailyIO: %v", err)
	}
	now := time.Now().Local()
	yestNight := time.Date(now.Year(), now.Month(), now.Day(), 23, 50, 0, 0, now.Location()).AddDate(0, 0, -1)
	todayMorning := time.Date(now.Year(), now.Month(), now.Day(), 8, 0, 0, 0, now.Location())
	st.Record("mmcblk0", 1_000_000_000, 10, yestNight)
	st.Record("mmcblk0", 1_050_000_000, 10, yestNight.Add(10*time.Second))
	// 停机 8 小时跨午夜后恢复，内核计数涨了 50GB：必须作为今天的新基线而不是直接记入今日写入
	st.Record("mmcblk0", 51_050_000_000, 10, todayMorning)
	sum := st.Summary("mmcblk0", 30, nil)
	if sum.TodayWrittenBytes != 0 {
		t.Fatalf("expected cross-midnight restart gap to re-baseline today to 0, got %d", sum.TodayWrittenBytes)
	}

	// 2. DiskSmartStore：Day-0 同日坏道增长必须可检出，更换硬盘(DiskID 变化)必须重置旧盘历史
	smartSt, err := OpenDiskSmart(t.TempDir(), 90)
	if err != nil {
		t.Fatalf("OpenDiskSmart: %v", err)
	}
	todayStr := now.Format("2006-01-02")
	_ = smartSt.Record(DiskSmartDay{Date: todayStr, Device: "/dev/sdb", DiskID: "fp_drive_A", ReallocatedSectorCt: 1})
	cur := DiskSmartDay{Date: todayStr, Device: "/dev/sdb", DiskID: "fp_drive_A", ReallocatedSectorCt: 4}
	_ = smartSt.Record(cur)
	d0 := smartSt.Delta("/dev/sdb", cur, 7)
	if d0.ReallocatedDelta != 3 {
		t.Fatalf("expected Day-0 bad sector growth +3 to be detected, got %+v", d0)
	}
	// 换盘（同 /dev/sdb 但 DiskID 变了）不应误将旧盘计数算作新盘暴增
	swapped := DiskSmartDay{Date: todayStr, Device: "/dev/sdb", DiskID: "fp_drive_B", ReallocatedSectorCt: 10}
	_ = smartSt.Record(swapped)
	dSwap := smartSt.Delta("/dev/sdb", swapped, 7)
	if dSwap.ReallocatedDelta != 0 {
		t.Fatalf("expected drive swap to reset baseline (delta=0), got %+v", dSwap)
	}

	// 3. Settings.Normalize 拒绝 NaN / +Inf
	nanNorm := (Settings{SpikeMultiplier: math.NaN(), DailyWriteWarnGB: math.Inf(1)}).Normalize()
	if math.IsNaN(nanNorm.SpikeMultiplier) || nanNorm.SpikeMultiplier != 2.5 || math.IsInf(nanNorm.DailyWriteWarnGB, 0) || nanNorm.DailyWriteWarnGB != 20 {
		t.Fatalf("expected NaN/Inf settings reset to defaults, got %+v", nanNorm)
	}
}

func TestRound1StoreRegressions(t *testing.T) {
	// 1. computeRollingDailyAvg：刚跨过午夜 2 秒写 1MB，且前 7 天无数据时，不应把 1MB/2s 外推成 43GB/天；
	//    同时满 7 天完整历史 + 今日 2 秒时，总秒数分母仍保持合理均值。
	st, err := OpenDailyIO(t.TempDir(), 90)
	if err != nil {
		t.Fatalf("OpenDailyIO: %v", err)
	}
	now := time.Now().Local()
	for d := 7; d >= 1; d-- {
		st.SeedDay("mmcblk0", now.AddDate(0, 0, -d).Format("2006-01-02"), 2_000_000_000, 86400)
	}
	st.SeedDay("mmcblk0", now.Format("2006-01-02"), 50_000_000, 2)
	sum := st.Summary("mmcblk0", 30, nil)
	if sum.AvgDailyBytes7d > 2_500_000_000 || sum.AvgDailyBytes7d < 1_800_000_000 {
		t.Fatalf("7d rolling avg must stay near 2GB/day without midnight spike explosion, got %.0f", sum.AvgDailyBytes7d)
	}

	// 2. 同日 3 小时容器停机恢复必须同步补齐真实经过时长（10800s），避免 30GB 配 10s 外推成百 TB；
	//    同时 NTP 时钟倒拨（now < refAt）时无有效时间间隔，必须严格丢弃未计时增量防止速率畸高。
	stGap, err := OpenDailyIO(t.TempDir(), 90)
	if err != nil {
		t.Fatalf("OpenDailyIO gap: %v", err)
	}
	t0 := time.Date(now.Year(), now.Month(), now.Day(), 10, 0, 0, 0, now.Location())
	stGap.Record("mmcblk0", 1_000_000_000, 5, t0)
	stGap.Record("mmcblk0", 1_010_000_000, 5, t0.Add(5*time.Second))
	stGap.Record("mmcblk0", 31_010_000_000, 5, t0.Add(3*time.Hour))
	sumGap := stGap.Summary("mmcblk0", 30, nil)
	if sumGap.TodayWrittenBytes != 30_010_000_000 || sumGap.TrackedSeconds < 10800 {
		t.Fatalf("expected same-day 3h gap to pair 30.01GB with >=10800s tracked, got bytes=%d secs=%d", sumGap.TodayWrittenBytes, sumGap.TrackedSeconds)
	}
	// NTP 时钟回拨 10 分钟，即使内核计数涨了 5GB 也绝不计入已测写入
	stGap.Record("mmcblk0", 36_010_000_000, 5, t0.Add(3*time.Hour-10*time.Minute))
	sumRollback := stGap.Summary("mmcblk0", 30, nil)
	if sumRollback.TodayWrittenBytes != 30_010_000_000 {
		t.Fatalf("expected NTP clock rollback (!validInterval) to drop unmeasured writes, got %d", sumRollback.TodayWrittenBytes)
	}

	// 3. 长期零写入备盘（累计监测 10 天、0 字节写入）应给出 high 可信度而非"样本不足 24 小时"
	stIdle, err := OpenDailyIO(t.TempDir(), 90)
	if err != nil {
		t.Fatalf("OpenDailyIO idle: %v", err)
	}
	for d := 9; d >= 0; d-- {
		stIdle.SeedDay("nvme0n2", now.AddDate(0, 0, -d).Format("2006-01-02"), 0, 86400)
	}
	sumIdle := stIdle.Summary("nvme0n2", 30, nil)
	if sumIdle.TrackedDays < 10 || sumIdle.Confidence != "high" {
		t.Fatalf("expected 10-day zero-write backup disk to have high confidence, got days=%d conf=%s label=%q", sumIdle.TrackedDays, sumIdle.Confidence, sumIdle.ConfidenceLabel)
	}

	// 4. DiskSmartStore：无 SMART 属性的部分读数（HasAttrData=false）绝不能把 Day-0 初始基线污染为 0
	smartSt, err := OpenDiskSmart(t.TempDir(), 90)
	if err != nil {
		t.Fatalf("OpenDiskSmart: %v", err)
	}
	todayStr := now.Format("2006-01-02")
	_ = smartSt.Record(DiskSmartDay{Date: todayStr, Device: "/dev/sdc", DiskID: "fp_partial", HasAttrData: false, ReallocatedSectorCt: 0})
	realCur := DiskSmartDay{Date: todayStr, Device: "/dev/sdc", DiskID: "fp_partial", HasAttrData: true, ReallocatedSectorCt: 12}
	_ = smartSt.Record(realCur)
	d := smartSt.Delta("/dev/sdc", realCur, 7)
	if d.ReallocatedDelta != 0 {
		t.Fatalf("partial SMART read must not poison baseline and cause false +12 delta, got %+v", d)
	}
}

func TestRound2StoreRegressions(t *testing.T) {
	now := time.Now().Local()

	// 1. Summary(dev, 30, ...) 必须按窗口统计 TrackedDays / TrackedSeconds / Confidence，
	//    45 天前的陈旧数据绝不能让仅有 2 分钟数据的近 30 天窗口绕过冷启动保护。
	st, err := OpenDailyIO(t.TempDir(), 120)
	if err != nil {
		t.Fatalf("OpenDailyIO: %v", err)
	}
	for d := 45; d <= 54; d++ {
		st.SeedDay("mmcblk0", now.AddDate(0, 0, -d).Format("2006-01-02"), 2_000_000_000, 86400)
	}
	st.SeedDay("mmcblk0", now.Format("2006-01-02"), 10_000_000, 120)

	sum30 := st.Summary("mmcblk0", 30, nil)
	if sum30.TrackedDays != 0 || sum30.TrackedSeconds != 120 || sum30.Confidence != "low" {
		t.Fatalf("30d window must not inherit stale 45d+ history: days=%d secs=%d conf=%s label=%q",
			sum30.TrackedDays, sum30.TrackedSeconds, sum30.Confidence, sum30.ConfidenceLabel)
	}
	sum90 := st.Summary("mmcblk0", 90, nil)
	if sum90.TrackedDays < 10 || sum90.Confidence != "low" {
		t.Fatalf("90d window should include 45..54d history (days>=10) while keeping confidence low due to only 2m recent data: days=%d conf=%s", sum90.TrackedDays, sum90.Confidence)
	}

	// 2. DiskSmartStore：同日后续无 SMART 属性的部分读数（HasAttrData=false, PendingSectorCt=0）
	//    必须保留此前采集到的 PendingSectorCt，避免清零覆盖。
	smartSt, err := OpenDiskSmart(t.TempDir(), 90)
	if err != nil {
		t.Fatalf("OpenDiskSmart: %v", err)
	}
	todayStr := now.Format("2006-01-02")
	_ = smartSt.Record(DiskSmartDay{
		Date:            todayStr,
		Device:          "/dev/sdd",
		DiskID:          "fp_pend",
		HasAttrData:     true,
		PendingSectorCt: 5,
	})
	_ = smartSt.Record(DiskSmartDay{
		Date:            todayStr,
		Device:          "/dev/sdd",
		DiskID:          "fp_pend",
		HasAttrData:     false,
		PendingSectorCt: 0,
	})
	smartSt.mu.Lock()
	rec := smartSt.data["/dev/sdd"][todayStr]
	smartSt.mu.Unlock()
	if rec == nil || rec.PendingSectorCt != 5 {
		t.Fatalf("partial SMART read must preserve PendingSectorCt=5, got %+v", rec)
	}
}

func TestV043Day2OTASpikeFilterAndDiskSmartDeviceReorder(t *testing.T) {
	now := time.Now().Local()

	// 1. 复现社区反馈（哆啦J虎）：昨天刚装面板正常写 4GB，今天系统 OTA 更新突发写 80GB，
	//    均值必须自动削峰过滤，不能被拉爆成 42GB/天 并标出 SpikeFilteredDays >= 1。
	st, err := OpenDailyIO(t.TempDir(), 90)
	if err != nil {
		t.Fatalf("OpenDailyIO: %v", err)
	}
	st.SeedDay("mmcblk0", now.AddDate(0, 0, -1).Format("2006-01-02"), 4_000_000_000, 86400)
	st.SeedDay("mmcblk0", now.Format("2006-01-02"), 80_000_000_000, 43200)
	sum := st.Summary("mmcblk0", 30, nil)
	if sum.SpikeFilteredDays < 1 {
		t.Fatalf("expected Day-2 OTA 80GB spike to set SpikeFilteredDays>=1, got %+v", sum)
	}
	if sum.StableDailyBytes > 12_000_000_000 {
		t.Fatalf("expected Day-2 OTA spike Winsorized well below 12GB/day (not 42GB+), got %.0f", sum.StableDailyBytes)
	}

	// 2. DiskSmartStore：重启后盘符漂移（/dev/sda -> /dev/sdb，同一 DiskID）仍能正确跨桶计算 7 天坏道增量
	smartSt, err := OpenDiskSmart(t.TempDir(), 90)
	if err != nil {
		t.Fatalf("OpenDiskSmart: %v", err)
	}
	_ = smartSt.Record(DiskSmartDay{
		Date:                now.AddDate(0, 0, -3).Format("2006-01-02"),
		Device:              "/dev/sda",
		DiskID:              "sn_seagate_1234",
		HasAttrData:         true,
		ReallocatedSectorCt: 2,
	})
	cur := DiskSmartDay{
		Date:                now.Format("2006-01-02"),
		Device:              "/dev/sdb",
		DiskID:              "sn_seagate_1234",
		HasAttrData:         true,
		ReallocatedSectorCt: 5,
	}
	_ = smartSt.Record(cur)
	d := smartSt.Delta("/dev/sdb", cur, 7)
	if d.ReallocatedDelta != 3 {
		t.Fatalf("expected cross-device DiskID delta +3 after sda->sdb reorder, got %+v", d)
	}
}

func TestReAuditStoreRegressions(t *testing.T) {
	now := time.Now().Local()

	// 1. 第 2 天仅运行 30 分钟且撞上 20 GiB 系统更新尖峰（前一天 12h 写入 0.75 GiB -> 1.5 GiB/天）：
	//    削峰封顶必须按 todayFrac 等比例缩放，不得把 30 分钟按 +7.5 GiB 下限放大到 15+ GiB/天！
	stShort, err := OpenDailyIO(t.TempDir(), 90)
	if err != nil {
		t.Fatalf("OpenDailyIO short: %v", err)
	}
	stShort.SeedDay("mmcblk0", now.AddDate(0, 0, -1).Format("2006-01-02"), 750_000_000, 43200)
	stShort.SeedDay("mmcblk0", now.Format("2006-01-02"), 20_000_000_000, 1800)
	sumShort := stShort.Summary("mmcblk0", 30, nil)
	if sumShort.SpikeFilteredDays < 1 {
		t.Fatalf("expected Day-2 short-window 20GB spike flagged, got %+v", sumShort)
	}
	if sumShort.StableDailyBytes > 2_500_000_000 {
		t.Fatalf("expected Day-2 short-window spike capped proportionally near ~1.5-2.0 GB/day, got %.0f", sumShort.StableDailyBytes)
	}

	// 2. 低负载/休眠为主盘（中位数 med == 0）出现单日 80 GiB 系统更新尖峰时，仍必须触发削峰过滤
	stIdle5, err := OpenDailyIO(t.TempDir(), 90)
	if err != nil {
		t.Fatalf("OpenDailyIO idle5: %v", err)
	}
	stIdle5.SeedDay("mmcblk0", now.AddDate(0, 0, -5).Format("2006-01-02"), 0, 86400)
	stIdle5.SeedDay("mmcblk0", now.AddDate(0, 0, -4).Format("2006-01-02"), 0, 86400)
	stIdle5.SeedDay("mmcblk0", now.AddDate(0, 0, -3).Format("2006-01-02"), 0, 86400)
	stIdle5.SeedDay("mmcblk0", now.AddDate(0, 0, -2).Format("2006-01-02"), 50_000_000, 86400)
	stIdle5.SeedDay("mmcblk0", now.AddDate(0, 0, -1).Format("2006-01-02"), 80_000_000_000, 86400)
	sumIdle5 := stIdle5.Summary("mmcblk0", 30, nil)
	if sumIdle5.SpikeFilteredDays < 1 || sumIdle5.StableDailyBytes > 1_000_000_000 {
		t.Fatalf("expected 5-day med==0 drive to cap 80GB spike, got %+v", sumIdle5)
	}

	stIdle7, err := OpenDailyIO(t.TempDir(), 90)
	if err != nil {
		t.Fatalf("OpenDailyIO idle7: %v", err)
	}
	for d := 7; d >= 2; d-- {
		var b uint64
		if d == 2 {
			b = 50_000_000
		}
		stIdle7.SeedDay("mmcblk0", now.AddDate(0, 0, -d).Format("2006-01-02"), b, 86400)
	}
	stIdle7.SeedDay("mmcblk0", now.AddDate(0, 0, -1).Format("2006-01-02"), 80_000_000_000, 86400)
	sumIdle7 := stIdle7.Summary("mmcblk0", 30, nil)
	if sumIdle7.SpikeFilteredDays < 1 || sumIdle7.StableDailyBytes > 200_000_000 {
		t.Fatalf("expected 7-day med==0 drive to drop 80GB spike, got %+v", sumIdle7)
	}

	// 3. DiskSmartStore.Delta：无序列号同型号盘（mdl_*）与旧空 DiskID 桶绝不跨盘串桶，
	//    而带序列号指纹（sn_*）允许安全跨盘符追踪。
	smartSt, err := OpenDiskSmart(t.TempDir(), 90)
	if err != nil {
		t.Fatalf("OpenDiskSmart: %v", err)
	}
	_ = smartSt.Record(DiskSmartDay{
		Date:                now.AddDate(0, 0, -2).Format("2006-01-02"),
		Device:              "/dev/sda",
		DiskID:              "mdl_same1234",
		Model:               "WDC WD40EFZX",
		HasAttrData:         true,
		ReallocatedSectorCt: 0,
	})
	_ = smartSt.Record(DiskSmartDay{
		Date:                now.AddDate(0, 0, -2).Format("2006-01-02"),
		Device:              "/dev/sdc",
		DiskID:              "",
		Model:               "WDC WD40EFZX",
		HasAttrData:         true,
		ReallocatedSectorCt: 1,
	})
	curSdb := DiskSmartDay{
		Date:                now.Format("2006-01-02"),
		Device:              "/dev/sdb",
		DiskID:              "mdl_same1234",
		Model:               "WDC WD40EFZX",
		HasAttrData:         true,
		ReallocatedSectorCt: 12,
	}
	_ = smartSt.Record(curSdb)
	dNoSerial := smartSt.Delta("/dev/sdb", curSdb, 7)
	if dNoSerial.ReallocatedDelta != 0 {
		t.Fatalf("model-only mdl_* disk must not cross-match /dev/sda or legacy empty DiskID, got %+v", dNoSerial)
	}

	_ = smartSt.Record(DiskSmartDay{
		Date:                now.AddDate(0, 0, -2).Format("2006-01-02"),
		Device:              "/dev/sdd",
		DiskID:              "sn_unique999",
		Model:               "Seagate ST8000",
		HasAttrData:         true,
		ReallocatedSectorCt: 4,
	})
	curSde := DiskSmartDay{
		Date:                now.Format("2006-01-02"),
		Device:              "/dev/sde",
		DiskID:              "sn_unique999",
		Model:               "Seagate ST8000",
		HasAttrData:         true,
		ReallocatedSectorCt: 9,
	}
	_ = smartSt.Record(curSde)
	dSerial := smartSt.Delta("/dev/sde", curSde, 7)
	if dSerial.ReallocatedDelta != 5 {
		t.Fatalf("serial-backed sn_* disk must cross-match after sdd->sde reorder (+5), got %+v", dSerial)
	}

	// 4. 平滑升级兼容：<=v0.4.2 持久化的无前缀 12 位指纹（序列号/型号哈希）在升级带 sn_/mdl_ 前缀后，
	//    当日 Record 保留 Init* 基线与 TempMaxC，且 7 天 Delta 正常延续不归零。
	_ = smartSt.Record(DiskSmartDay{
		Date:                now.AddDate(0, 0, -3).Format("2006-01-02"),
		Device:              "/dev/sdf",
		DiskID:              "a1b2c3d4e5f6", // 旧版无前缀序列号哈希
		Model:               "WDC WD80EFZZ",
		HasAttrData:         true,
		ReallocatedSectorCt: 3,
	})
	_ = smartSt.Record(DiskSmartDay{
		Date:                now.Format("2006-01-02"),
		Device:              "/dev/sdf",
		DiskID:              "a1b2c3d4e5f6",
		Model:               "WDC WD80EFZZ",
		TempMaxC:            47,
		HasAttrData:         true,
		ReallocatedSectorCt: 3,
	})
	upgraded := DiskSmartDay{
		Date:                now.Format("2006-01-02"),
		Device:              "/dev/sdf",
		DiskID:              "sn_a1b2c3d4e5f6",
		Model:               "WDC WD80EFZZ",
		TempMaxC:            41,
		HasAttrData:         true,
		ReallocatedSectorCt: 7,
	}
	_ = smartSt.Record(upgraded)
	dUpgraded := smartSt.Delta("/dev/sdf", upgraded, 7)
	if dUpgraded.ReallocatedDelta != 4 || dUpgraded.BaselineDays < 3 {
		t.Fatalf("upgraded sn_* DiskID must seamlessly match legacy bare hash (+4, >=3d), got %+v", dUpgraded)
	}
	smartSt.mu.Lock()
	sdfToday := smartSt.data["/dev/sdf"][now.Format("2006-01-02")]
	smartSt.mu.Unlock()
	if sdfToday == nil || sdfToday.InitReallocated != 3 || sdfToday.TempMaxC != 47 {
		t.Fatalf("upgraded Record must preserve legacy today InitReallocated=3 and TempMaxC=47, got %+v", sdfToday)
	}
}
