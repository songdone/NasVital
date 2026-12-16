package store

import (
	"testing"
	"time"
)

func TestWritersDailyStorePeriodsAndPersistence(t *testing.T) {
	dir := t.TempDir()
	ws, err := OpenWritersDaily(dir, 90)
	if err != nil {
		t.Fatalf("open writers store: %v", err)
	}

	now := time.Now()
	yesterday := now.AddDate(0, 0, -1)

	// 1. 昨日增量
	ws.RecordDeltas(yesterday, []WriterDelta{
		{Key: "zfsv3|nas-service", Name: "zfsv3", Container: "nas-service", Category: "system", Target: "datadisk", DeltaBytes: 40_000_000_000, BootTotal: 400_000_000_000},
		{Key: "dockerd|Docker 引擎", Name: "dockerd", Container: "Docker 引擎", Category: "docker", Target: "sysdisk", DeltaBytes: 5_000_000_000, BootTotal: 20_000_000_000},
	})
	// 2. 今日基线（DeltaBytes=0，BootTotal=520GB 不应污染今日）
	ws.RecordDeltas(now, []WriterDelta{
		{Key: "zfsv3|nas-service", Name: "zfsv3", Container: "nas-service", Category: "system", Target: "datadisk", DeltaBytes: 0, BootTotal: 520_000_000_000},
	})
	// 3. 今日真实新增（+2GB zfsv3，+3GB qemu）
	ws.RecordDeltas(now, []WriterDelta{
		{Key: "zfsv3|nas-service", Name: "zfsv3", Container: "nas-service", Category: "system", Target: "datadisk", DeltaBytes: 2_000_000_000, BootTotal: 522_000_000_000},
		{Key: "qemu-system-x86|宿主机进程", Name: "qemu-system-x86", Container: "宿主机进程", Category: "app", Target: "datadisk", DeltaBytes: 3_000_000_000, BootTotal: 200_000_000_000},
	})
	if err := ws.Flush(); err != nil {
		t.Fatalf("flush: %v", err)
	}

	// 重启后重新打开验证持久化
	ws2, err := OpenWritersDaily(dir, 90)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}

	dayTop, _, _ := ws2.Top("day", now, nil, 10)
	if len(dayTop) != 2 {
		t.Fatalf("expected 2 entries in day top, got %+v", dayTop)
	}
	if dayTop[0].Name != "qemu-system-x86" || dayTop[0].PeriodBytes != 3_000_000_000 || dayTop[0].Target != "datadisk" {
		t.Fatalf("expected qemu top #1 today with 3GB datadisk, got %+v", dayTop[0])
	}
	if dayTop[1].Name != "zfsv3" || dayTop[1].PeriodBytes != 2_000_000_000 || dayTop[1].Target != "datadisk" {
		t.Fatalf("expected zfsv3 #2 today with 2GB datadisk (not polluted by 520GB boot total), got %+v", dayTop[1])
	}

	totalTop, _, _ := ws2.Top("total", now, nil, 10)
	if len(totalTop) < 3 || totalTop[0].Name != "zfsv3" || totalTop[0].PeriodBytes < 522_000_000_000 {
		t.Fatalf("expected zfsv3 #1 all-time >= 522GB, got %+v", totalTop)
	}

	// 验证同月聚合（若昨日与今日同月则 zfsv3 本月应为 42GB，跨月首日则为 2GB）
	monthTop, _, _ := ws2.Top("month", now, nil, 10)
	if len(monthTop) == 0 {
		t.Fatalf("expected non-empty month top")
	}
	if yesterday.Local().Format("2006-01") == now.Local().Format("2006-01") {
		if monthTop[0].Name != "zfsv3" || monthTop[0].PeriodBytes != 42_000_000_000 {
			t.Fatalf("expected zfsv3 #1 this month with 42GB, got %+v", monthTop[0])
		}
	}
}

func TestWritersDailyCrossMidnightUnder24hShowsHoursNot2Days(t *testing.T) {
	ws, err := OpenWritersDaily(t.TempDir(), 90)
	if err != nil {
		t.Fatalf("open writers store: %v", err)
	}
	// 22:30 -> 次日 01:45（实际仅 3.25 小时，跨 2 个自然日）
	tStart := time.Date(2026, 12, 1, 22, 30, 0, 0, time.Local)
	tEnd := time.Date(2026, 12, 2, 1, 45, 0, 0, time.Local)
	ws.RecordDeltas(tStart, []WriterDelta{
		{Key: "zfilev2|系统服务", Name: "zfilev2", Container: "系统服务", Category: "system", Target: "sysdisk", DeltaBytes: 100_000_000},
	})
	ws.RecordDeltas(tEnd, []WriterDelta{
		{Key: "zfilev2|系统服务", Name: "zfilev2", Container: "系统服务", Category: "system", Target: "sysdisk", DeltaBytes: 120_000_000},
	})

	_, totalLbl, trackedDays := ws.Top("total", tEnd, nil, 10)
	if trackedDays != 0 {
		t.Fatalf("expected trackedDays=0 under 24h across midnight, got %d (%q)", trackedDays, totalLbl)
	}
	if totalLbl != "历史总累计（已追踪 3.2 小时）" && totalLbl != "历史总累计（已追踪 3.3 小时）" {
		t.Fatalf("expected hour-based label, got %q", totalLbl)
	}
	_, monthLbl, _ := ws.Top("month", tEnd, nil, 10)
	if monthLbl != "本月累计（2026-12 · 已追踪 3.2 小时）" && monthLbl != "本月累计（2026-12 · 已追踪 3.3 小时）" {
		t.Fatalf("expected hour-based month label, got %q", monthLbl)
	}
}

func TestWritersDailyTargetUpgradeOnZeroDeltaAndDeterministicTieBreak(t *testing.T) {
	ws, err := OpenWritersDaily(t.TempDir(), 90)
	if err != nil {
		t.Fatalf("open writers store: %v", err)
	}
	now := time.Now()
	// 1. 初次仅拿到 BootTotal 且 target="other"
	ws.RecordDeltas(now, []WriterDelta{
		{Key: "searchd|App-video", Name: "searchd", Container: "App-video", Category: "app", Target: "other", DeltaBytes: 0, BootTotal: 10_000_000},
		{Key: "searchd|App-photoAlbum", Name: "searchd", Container: "App-photoAlbum", Category: "app", Target: "other", DeltaBytes: 0, BootTotal: 10_000_000},
		{Key: "jbd2/md1-8|系统服务", Name: "jbd2/md1-8", Container: "系统服务", Category: "system", Target: "sysdisk", DeltaBytes: 0, BootTotal: 5_000_000},
	})
	// 2. 后续轮次 DeltaBytes=0 且 BootTotal 未涨，但 fd 巡检识别出真实目标盘与文件路径 -> 必须立即固化，且 jbd2/md1-8 允许纠正为 datadisk
	ws.RecordDeltas(now, []WriterDelta{
		{Key: "searchd|App-video", Name: "searchd", Container: "App-video", Category: "app", Target: "datadisk", ActiveFiles: []string{"/zspace/zsrp/zvideo/manticore/videos.0.spa"}, DeltaBytes: 0, BootTotal: 10_000_000},
		{Key: "jbd2/md1-8|系统服务", Name: "jbd2/md1-8", Container: "系统服务", Category: "system", Target: "datadisk", DeltaBytes: 0, BootTotal: 5_000_000},
	})

	// 连续多次 Top 必须 100% 确定性排序（同 Name 同字节按 Key 字典序稳定排列，不随 map 遍历随机翻转）
	for i := 0; i < 20; i++ {
		top, _, _ := ws.Top("total", now, nil, 10)
		if len(top) != 3 {
			t.Fatalf("expected 3 entries, got %d", len(top))
		}
		if top[0].Key != "searchd|App-photoAlbum" || top[1].Key != "searchd|App-video" {
			t.Fatalf("iter %d: non-deterministic tie-break: %+v", i, top)
		}
		if top[1].Target != "datadisk" || len(top[1].ActiveFiles) != 1 {
			t.Fatalf("expected zero-delta target & active_files upgrade persisted, got %+v", top[1])
		}
		if top[2].Key != "jbd2/md1-8|系统服务" || top[2].Target != "datadisk" {
			t.Fatalf("expected jbd2/md1-8 corrected to datadisk, got %+v", top[2])
		}
	}

	// 验证 Reconcile 清洗旧版遗留脏数据（去掉 /run/ 噪声路径、重新脱敏命令行并按真实活跃文件纠正目标盘）
	ws.RecordDeltas(now, []WriterDelta{
		{Key: "dockerd|容器环境", Name: "dockerd", Container: "容器环境", Category: "docker", Target: "mixed", Command: "dockerd --hosts=Z4Pro-0000", ActiveFiles: []string{"/run/docker.sock", "/data_n002/zdocker/metadata.db"}, DeltaBytes: 1000, BootTotal: 1000},
	})
	ws.Reconcile(
		func(s string) string { return "dockerd --hosts=***" },
		func(s string) string { return s },
		func(fp string) bool { return fp == "/run/docker.sock" },
		func(name, cmd, ctr string, files []string) (string, bool) {
			if len(files) == 1 && files[0] == "/data_n002/zdocker/metadata.db" {
				return "datadisk", true
			}
			return "", false
		},
	)
	topAfter, _, _ := ws.Top("total", now, nil, 10)
	foundDocker := false
	for _, it := range topAfter {
		if it.Key == "dockerd|容器环境" {
			foundDocker = true
			if it.Target != "datadisk" || it.Command != "dockerd --hosts=***" || len(it.ActiveFiles) != 1 || it.ActiveFiles[0] != "/data_n002/zdocker/metadata.db" {
				t.Fatalf("expected Reconcile to sanitize and reclassify legacy dockerd, got %+v", it)
			}
		}
	}
	if !foundDocker {
		t.Fatalf("dockerd missing after Reconcile")
	}
}

func TestWritersDateDoesNotUseZeroDeltaMetadata(t *testing.T) {
	s, err := OpenWritersDaily(t.TempDir(), 30)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	s.RecordDeltas(now, []WriterDelta{{Key: "syncd|", Name: "syncd", DeltaBytes: 500, DateTarget: "unknown", Target: "sysdisk", ActiveFiles: []string{"/cached/path"}}})
	s.RecordDeltas(now, []WriterDelta{{Key: "syncd|", Name: "syncd", DeltaBytes: 0, BootTotal: 3000, Target: "datadisk", ActiveFiles: []string{"/another/path"}, HasFileEvidence: true}})
	dated := s.TopDate(now.Local().Format(time.DateOnly), 10)
	if len(dated) != 1 || dated[0].PeriodBytes != 500 || dated[0].Target != "other" || !dated[0].ScopeUnknown || len(dated[0].ActiveFiles) != 0 {
		t.Fatalf("date picked up unrelated metadata: %+v", dated)
	}
}

func TestWritersDailyTotalsPreserveUnknownScopeFromMeasuredInterval(t *testing.T) {
	ws, err := OpenWritersDaily(t.TempDir(), 90)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	ws.RecordDeltas(now, []WriterDelta{{
		Key: "mystery|", Name: "mystery", Category: "app",
		Target: "sysdisk", DateTarget: "unknown", DateUnknown: true,
		DeltaBytes: 1024, BootTotal: 2048,
	}})
	day, _, _ := ws.Top("day", now, nil, 10)
	if len(day) != 1 || !day[0].ScopeUnknown {
		t.Fatalf("day record missing unknown scope: %+v", day)
	}
	total, _, _ := ws.Top("total", now, nil, 10)
	if len(total) != 1 || !total[0].ScopeUnknown {
		t.Fatalf("total record dropped unknown measured scope: %+v", total)
	}
}
