package store

import (
	"testing"
	"time"
)

func TestMonthlyStatsDistinctSequentialMonths(t *testing.T) {
	h, err := Open(t.TempDir(), 400*24*time.Hour, time.Hour)
	if err != nil {
		t.Fatalf("open history: %v", err)
	}
	now := time.Now().Local()
	_ = h.Append(Sample{Time: now, Device: "mmcblk0", LifeTimeTypA: 3, LifeTimeTypB: 4, Level: "ok"})

	stats := h.MonthlyStats("mmcblk0", 12)
	if len(stats) != 12 {
		t.Fatalf("expected 12 months, got %d", len(stats))
	}
	seen := map[string]bool{}
	for i, s := range stats {
		if seen[s.Month] {
			t.Fatalf("duplicate month %q at index %d: %+v", s.Month, i, stats)
		}
		seen[s.Month] = true
		if i > 0 && s.Month <= stats[i-1].Month {
			t.Fatalf("months out of order: %q after %q", s.Month, stats[i-1].Month)
		}
	}
}

func TestRecentAllMergesAndSortsNewestFirst(t *testing.T) {
	h, err := Open(t.TempDir(), 30*24*time.Hour, time.Hour)
	if err != nil {
		t.Fatalf("open history: %v", err)
	}
	t0 := time.Now().Add(-3 * time.Hour)
	_ = h.Append(Sample{Time: t0, Device: "mmcblk0", Level: "ok"})
	_ = h.Append(Sample{Time: t0.Add(time.Hour), Device: "mmcblk1", Level: "crit"})
	_ = h.Append(Sample{Time: t0.Add(2 * time.Hour), Device: "mmcblk0", Level: "warn"})

	all := h.RecentAll(2)
	if len(all) != 2 {
		t.Fatalf("expected 2 events, got %d", len(all))
	}
	if all[0].Device != "mmcblk0" || all[0].Level != "warn" {
		t.Fatalf("expected newest event first, got %+v", all[0])
	}
	if all[1].Device != "mmcblk1" || all[1].Level != "crit" {
		t.Fatalf("expected second newest event from mmcblk1, got %+v", all[1])
	}
}

func TestHistoryAppendRecordsRegisterChangeWithinMinGap(t *testing.T) {
	h, err := Open(t.TempDir(), 30*24*time.Hour, time.Hour)
	if err != nil {
		t.Fatalf("open history: %v", err)
	}
	u := 100
	t0 := time.Now().Add(-10 * time.Minute)
	if err := h.Append(Sample{Time: t0, Device: "mmcblk0", LifeTimeTypA: 11, LifeTimeTypB: 11, PreEOLInfo: 1, UsedPercent: &u, Level: "warn"}); err != nil {
		t.Fatal(err)
	}
	// 5 分钟内 Level 与 UsedPercent 均未变，但 PreEOLInfo 从 1 跃迁到 2，必须立即落盘不能被 minGap 吞掉
	if err := h.Append(Sample{Time: t0.Add(5 * time.Minute), Device: "mmcblk0", LifeTimeTypA: 11, LifeTimeTypB: 11, PreEOLInfo: 2, UsedPercent: &u, Level: "warn"}); err != nil {
		t.Fatal(err)
	}
	got := h.RecentN("mmcblk0", 10)
	if len(got) != 2 || got[0].PreEOLInfo != 2 {
		t.Fatalf("expected PreEOLInfo 1->2 transition to be recorded within minGap, got %+v", got)
	}
}

func TestHistoryAppendMinGapImmuneToFutureNTPSample(t *testing.T) {
	h, err := Open(t.TempDir(), 30*24*time.Hour, time.Hour)
	if err != nil {
		t.Fatalf("open history: %v", err)
	}
	now := time.Now()
	// 先写入一条未来时间（如 NTP 回拨前）
	if err := h.Append(Sample{Time: now.Add(24 * time.Hour), Device: "mmcblk0", LifeTimeTypA: 2, LifeTimeTypB: 2, PreEOLInfo: 1, Level: "ok"}); err != nil {
		t.Fatal(err)
	}
	// 再连续写入两条相隔 1 分钟的当前正常样本，第二条应被 minGap 抑制
	if err := h.Append(Sample{Time: now, Device: "mmcblk0", LifeTimeTypA: 2, LifeTimeTypB: 2, PreEOLInfo: 1, Level: "ok"}); err != nil {
		t.Fatal(err)
	}
	if err := h.Append(Sample{Time: now.Add(time.Minute), Device: "mmcblk0", LifeTimeTypA: 2, LifeTimeTypB: 2, PreEOLInfo: 1, Level: "ok"}); err != nil {
		t.Fatal(err)
	}
	got := h.RecentN("mmcblk0", 10)
	if len(got) != 2 {
		t.Fatalf("expected minGap to suppress duplicate sample 1m after predecessor despite future NTP sample, got %d samples", len(got))
	}
}

func TestHistoryStatsIgnoreReservedJEDECTiers(t *testing.T) {
	h, err := Open(t.TempDir(), 60*24*time.Hour, time.Second)
	if err != nil {
		t.Fatalf("open history: %v", err)
	}
	now := time.Now().Local()
	_ = h.Append(Sample{Time: now.Add(-2 * time.Minute), Device: "mmcblk0", LifeTimeTypA: 4, LifeTimeTypB: 5, PreEOLInfo: 1, Level: "ok"})
	_ = h.Append(Sample{Time: now, Device: "mmcblk0", LifeTimeTypA: 255, LifeTimeTypB: 12, PreEOLInfo: 1, Level: "ok"})

	daily := h.DailyStats("mmcblk0", 7)
	today := daily[len(daily)-1]
	if today.LifeTimeTypA != 5 {
		t.Fatalf("DailyStats must ignore reserved JEDEC tiers >11 and keep LifeTimeTypA=5, got %d", today.LifeTimeTypA)
	}
	monthly := h.MonthlyStats("mmcblk0", 3)
	thisMonth := monthly[len(monthly)-1]
	if thisMonth.LifeTimeTypA != 5 {
		t.Fatalf("MonthlyStats must ignore reserved JEDEC tiers >11 and keep LifeTimeTypA=5, got %d", thisMonth.LifeTimeTypA)
	}

	// 混合档位 0x0b / 0xff（A=11 合法，B=255 保留值）必须保留有效档位 11，绝不因 max=255 整体丢弃为 0
	h2, err := Open(t.TempDir(), 60*24*time.Hour, time.Second)
	if err != nil {
		t.Fatalf("open history 2: %v", err)
	}
	_ = h2.Append(Sample{Time: now, Device: "mmcblk0", LifeTimeTypA: 11, LifeTimeTypB: 255, PreEOLInfo: 1, Level: "warn"})
	d2 := h2.DailyStats("mmcblk0", 7)
	if d2[len(d2)-1].LifeTimeTypA != 11 {
		t.Fatalf("DailyStats must keep valid LifeTimeTypA=11 when LifeTimeTypB=255, got %d", d2[len(d2)-1].LifeTimeTypA)
	}
	m2 := h2.MonthlyStats("mmcblk0", 3)
	if m2[len(m2)-1].LifeTimeTypA != 11 {
		t.Fatalf("MonthlyStats must keep valid LifeTimeTypA=11 when LifeTimeTypB=255, got %d", m2[len(m2)-1].LifeTimeTypA)
	}
}
