package server

import (
	"crypto/sha256"
	"encoding/hex"
	"log"
	"net/http"
	"time"
	"unicode/utf8"

	"emmcguard/internal/iotop"
	"emmcguard/internal/store"
)

func (s *Server) resetWriterSampler() {
	s.writersSampleMu.Lock()
	defer s.writersSampleMu.Unlock()
	s.iotopSampler.Reset()
}

func writerWindowRange(period string, now time.Time) (start time.Time, label string) {
	switch period {
	case "today":
		local := now.Local()
		return time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, local.Location()), "今天"
	case "24h":
		return now.Add(-24 * time.Hour), "最近 24 小时"
	case "7d":
		return now.Add(-7 * 24 * time.Hour), "最近 7 天"
	case "30d":
		return now.Add(-30 * 24 * time.Hour), "最近 30 天"
	default:
		return time.Time{}, ""
	}
}

func boundedWriterLabel(label string) string {
	const maxPrefixBytes = 112
	if len(label) <= 128 {
		return label
	}
	n := maxPrefixBytes
	for !utf8.RuneStart(label[n]) {
		n--
	}
	digest := sha256.Sum256([]byte(label))
	return label[:n] + "…" + hex.EncodeToString(digest[:6])
}

func (s *Server) recordWriterWindow(snap iotop.Snapshot, deltas []iotop.ProcDelta) {
	if s.writersWindow == nil {
		return
	}
	if !snap.MeasuredSince.IsZero() {
		rows := make([]store.WriterWindowEntry, 0, len(deltas))
		for _, delta := range deltas {
			if delta.MeasuredBytes == 0 {
				continue
			}
			scopes := store.WriterScopesFromHint(delta.ScopeHint, delta.ScopeUnknown)
			rows = append(rows, store.WriterWindowEntry{
				Name: boundedWriterLabel(delta.Name), Container: boundedWriterLabel(delta.Container), Category: delta.Category,
				Bytes: delta.MeasuredBytes, Scopes: scopes,
			})
		}
		s.writersWindow.Record(snap.MeasuredSince, snap.GeneratedAt, rows)
	}
	if err := s.writersWindow.FlushIfDue(snap.GeneratedAt); err != nil {
		log.Printf("保存进程写入观测失败：%v", err)
	}
}

func (s *Server) handleWritersWindow(w http.ResponseWriter, period string, now time.Time) {
	start, label := writerWindowRange(period, now)
	trackingDisabled := s.settings != nil && !s.settings.Get().EnableProcessIO
	var result store.WriterWindowResult
	if s.cfg.Demo {
		result = demoWriterWindow(now.Sub(start))
	} else if s.writersWindow != nil {
		result = s.writersWindow.Top(start, now)
	}
	seconds := int64(result.Tracked / time.Second)
	resp := iotop.Snapshot{
		GeneratedAt: now, Available: result.Tracked > 0,
		Period: period, PeriodLabel: label, TrackedSeconds: &seconds,
		BoundarySkipped: result.BoundarySkipped, RankingTruncated: result.RankingTruncated,
		Demo: s.cfg.Demo, Writers: make([]iotop.WriterProc, 0, len(result.Entries)),
	}
	for _, entry := range result.Entries {
		hint := entry.Scopes.Hint()
		resp.Writers = append(resp.Writers, iotop.WriterProc{
			Name: entry.Name, Container: entry.Container, Category: entry.Category,
			Target: hint, ScopeHint: hint, ScopeUnknown: entry.Scopes&store.WriterScopeUnknown != 0,
			PeriodWriteBytes: entry.Bytes,
		})
	}
	switch {
	case s.cfg.Demo:
		resp.Note = "演示数据。写入量按进程汇总，盘组为来源线索。"
	case result.Tracked == 0:
		resp.Note = "这个时段暂无完整的进程写入观测。"
	case len(resp.Writers) == 0:
		resp.Note = "已覆盖的采样中，未观测到可归入排行的进程写入。"
	default:
		resp.Note = "仅统计有可读进程计数且可验证的采样区间。窗口写入量为内核 write_bytes 原始差值（不扣 cancelled_write_bytes），盘组为来源线索；日期归档则为扣除已取消写入后的净额。"
	}
	if result.BoundarySkipped {
		resp.Note += "已跳过跨越查询边界的采样组。"
	}
	if result.RankingTruncated {
		resp.Note += "部分采样组仅保留写入量较高的进程。"
	}
	if trackingDisabled && !s.cfg.Demo {
		resp.Note = "当前进程写入追踪已关闭。" + resp.Note
	}
	writeJSON(w, http.StatusOK, resp)
}

func demoWriterWindow(coverage time.Duration) store.WriterWindowResult {
	result := store.WriterWindowResult{Tracked: coverage}
	seconds := uint64(coverage / time.Second)
	if seconds == 0 {
		return result
	}
	result.Entries = []store.WriterWindowEntry{
		{Name: "zfsv3", Container: "nas-service", Category: "system", Bytes: seconds * 560_412, Scopes: store.WriterScopeData},
		{Name: "qbittorrent-nox", Container: "容器 5e10b7d42c98", Category: "docker", Bytes: seconds * 205_341, Scopes: store.WriterScopeData},
		{Name: "smbd", Category: "system", Bytes: seconds * 83_300, Scopes: store.WriterScopeSystem | store.WriterScopeData},
		{Name: "zfilev2", Container: "系统服务", Category: "system", Bytes: seconds * 22_418, Scopes: store.WriterScopeSystem},
		{Name: "systemd-journald", Category: "system", Bytes: seconds * 11_712, Scopes: store.WriterScopeSystem},
		{Name: "thumbnailer", Category: "app", Bytes: seconds * 3_995, Scopes: store.WriterScopeUnknown},
	}
	return result
}
