package store

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// WriterDelta 描述单次采样周期内某个进程/容器身份产生的新增写入字节。
type WriterDelta struct {
	Key             string // 稳定聚合键：name|container
	Name            string
	Container       string
	Category        string
	Target          string // "sysdisk" | "datadisk" | "mixed" | "other"
	Command         string
	ActiveFiles     []string // 最近确认的活跃写入文件路径（已脱敏，最多 3 条）
	HasFileEvidence bool     // Target 是否由真实 FD 或 jbd2 块设备精确判定
	DateTarget      string   // 本轮实测线索，空值保留旧记录调用方式
	DateUnknown     bool     // 同组还有无来源线索的写入
	DeltaBytes      uint64   // 本周期新增写入字节
	BootTotal       uint64   // 该进程当前从开机/启动以来的内核累计写入
}

// WriterDayRecord 记录某一天内单个进程/容器的累计写入。
type WriterDayRecord struct {
	Key          string   `json:"key"`
	Name         string   `json:"name"`
	Container    string   `json:"container,omitempty"`
	Category     string   `json:"category,omitempty"`
	Target       string   `json:"target,omitempty"`
	ScopeUnknown bool     `json:"scope_unknown,omitempty"`
	Command      string   `json:"command,omitempty"`
	ActiveFiles  []string `json:"active_files,omitempty"`
	WrittenBytes uint64   `json:"written_bytes"`
}

// WriterRankEntry 是写入排行返回给前端的条目。
type WriterRankEntry struct {
	Key          string   `json:"key"`
	Name         string   `json:"name"`
	Container    string   `json:"container,omitempty"`
	Category     string   `json:"category"`
	Target       string   `json:"target,omitempty"`
	ScopeUnknown bool     `json:"scope_unknown,omitempty"`
	Command      string   `json:"command,omitempty"`
	ActiveFiles  []string `json:"active_files,omitempty"`
	PeriodBytes  uint64   `json:"period_write_bytes"`
	AllTimeBytes uint64   `json:"all_time_write_bytes"`
}

type writersDiskFile struct {
	FirstSeenAt *time.Time                   `json:"first_seen_at,omitempty"`
	Days        map[string][]WriterDayRecord `json:"days"`
	Totals      []WriterDayRecord            `json:"totals"`
}

// WritersDailyStore 持久化各进程/容器的每日写入与历史总累计写入（/data/writers_daily.json）。
// 每天保留整体 Top 40 和各来源分组的 Top 10，总累计落盘保留 Top 80。
type WritersDailyStore struct {
	mu               sync.Mutex
	path             string
	retainDays       int
	flushInterval    time.Duration
	firstSeenAt      time.Time
	days             map[string]map[string]*WriterDayRecord // date(YYYY-MM-DD) -> key -> rec
	totals           map[string]*WriterDayRecord            // key -> all-time accumulated rec
	dirty            bool
	lastFlush        time.Time
	lastFlushAttempt time.Time
}

// OpenWritersDaily 打开或初始化 writers_daily.json。
func OpenWritersDaily(dataDir string, retainDays int) (*WritersDailyStore, error) {
	if retainDays <= 0 {
		retainDays = 180
	}
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, fmt.Errorf("创建数据目录失败：%w", err)
	}
	s := &WritersDailyStore{
		path:          filepath.Join(dataDir, "writers_daily.json"),
		retainDays:    retainDays,
		flushInterval: 5 * time.Minute,
		days:          make(map[string]map[string]*WriterDayRecord),
		totals:        make(map[string]*WriterDayRecord),
	}
	if err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *WritersDailyStore) SetRetainDays(days int) {
	if days <= 0 {
		return
	}
	s.mu.Lock()
	s.retainDays = days
	s.dirty = true
	s.mu.Unlock()
}

func (s *WritersDailyStore) SetFlushInterval(d time.Duration) {
	if d < time.Minute {
		d = time.Minute
	}
	s.mu.Lock()
	s.flushInterval = d
	s.mu.Unlock()
}

func (s *WritersDailyStore) load() error {
	b, err := os.ReadFile(s.path)
	if os.IsNotExist(err) || len(b) == 0 {
		return nil
	}
	if err != nil {
		return fmt.Errorf("读取 %s 失败：%w", s.path, err)
	}
	var raw writersDiskFile
	if err := json.Unmarshal(b, &raw); err != nil {
		backupCorruptFile(s.path)
		return nil
	}
	if raw.FirstSeenAt != nil && !raw.FirstSeenAt.IsZero() {
		s.firstSeenAt = *raw.FirstSeenAt
	}
	cutoff := time.Now().Local().AddDate(0, 0, -s.retainDays).Format("2006-01-02")
	var earliestDate string
	for dt, list := range raw.Days {
		if dt == "" || dt < cutoff {
			continue
		}
		m := make(map[string]*WriterDayRecord, len(list))
		for _, r := range list {
			if r.Key == "" || r.WrittenBytes == 0 {
				continue
			}
			cp := r
			m[r.Key] = &cp
		}
		if len(m) > 0 {
			s.days[dt] = m
			if earliestDate == "" || dt < earliestDate {
				earliestDate = dt
			}
		}
	}
	// 兼容旧版 writers_daily.json 缺少 first_seen_at 的情况，用最早落盘日期补齐
	if s.firstSeenAt.IsZero() && earliestDate != "" {
		if t, err := time.ParseInLocation("2006-01-02", earliestDate, time.Local); err == nil {
			s.firstSeenAt = t
		}
	}
	for _, r := range raw.Totals {
		if r.Key == "" || r.WrittenBytes == 0 {
			continue
		}
		cp := r
		s.totals[r.Key] = &cp
	}
	return nil
}

// MergeWriterTarget 合并进程历史目标盘与新观测目标盘（sysdisk+datadisk 自动升级为 mixed，不降级覆盖）。
func MergeWriterTarget(cur, next string) string {
	return mergeStoredTarget(cur, next)
}

func mergeStoredTarget(cur, next string) string {
	if next == "" || next == "other" {
		return cur
	}
	if cur == "" || cur == "other" || cur == next {
		return next
	}
	return "mixed"
}

func clampFiles(files []string) []string {
	if len(files) == 0 {
		return nil
	}
	n := len(files)
	if n > 3 {
		n = 3
	}
	out := make([]string, n)
	copy(out, files[:n])
	return out
}

func sameStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func nextRecordTarget(name, cur, next string, curHasFiles, nextHasEvidence bool) string {
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(name)), "jbd2/") && next != "" && next != "other" {
		return next
	}
	if nextHasEvidence && next != "" && next != "other" {
		// 真实 FD 证据首次抵达时直接覆盖启动期未验证的启发式猜测，避免 dockerd(/data_n002) 等被误锁为 mixed
		if !curHasFiles {
			return next
		}
		return mergeStoredTarget(cur, next)
	}
	if curHasFiles && cur != "" && cur != "other" {
		return cur
	}
	return mergeStoredTarget(cur, next)
}

// Reconcile 清洗旧版记录中的标签、命令行与文件路径。
// reclassify 用于修正总累计条目的归属。每日条目始终保留当日记录的归属。
func (s *WritersDailyStore) Reconcile(
	sanitizeCmd func(string) string,
	sanitizeLabel func(string) string,
	isNoiseFile func(string) bool,
	reclassify func(name, cmd, container string, files []string) (target string, hasEvidence bool),
) {
	s.mu.Lock()
	defer s.mu.Unlock()
	changed := false
	cleanRec := func(r *WriterDayRecord) {
		if sanitizeLabel != nil && r.Name != "" {
			if c := sanitizeLabel(r.Name); c != r.Name {
				r.Name = c
				changed = true
			}
		}
		if sanitizeCmd != nil && r.Command != "" {
			if c := sanitizeCmd(r.Command); c != r.Command {
				r.Command = c
				changed = true
			}
		}
		if sanitizeLabel != nil && r.Container != "" {
			if c := sanitizeLabel(r.Container); c != r.Container {
				r.Container = c
				changed = true
			}
		}
		if len(r.ActiveFiles) > 0 {
			filtered := make([]string, 0, len(r.ActiveFiles))
			seen := make(map[string]bool)
			for _, fp := range r.ActiveFiles {
				if isNoiseFile != nil && isNoiseFile(fp) {
					continue
				}
				if sanitizeLabel != nil {
					fp = sanitizeLabel(fp)
				}
				if fp != "" && !seen[fp] {
					seen[fp] = true
					filtered = append(filtered, fp)
					if len(filtered) >= 3 {
						break
					}
				}
			}
			if !sameStrings(r.ActiveFiles, filtered) {
				r.ActiveFiles = filtered
				changed = true
			}
		}
		if r.Name != "" {
			if nk := r.Name + "|" + r.Container; nk != r.Key {
				r.Key = nk
				changed = true
			}
		}
	}
	mergeInto := func(dst map[string]*WriterDayRecord, r *WriterDayRecord, dated bool) {
		if ex, ok := dst[r.Key]; ok {
			ex.WrittenBytes += r.WrittenBytes
			curHasFiles := len(ex.ActiveFiles) > 0
			rHasFiles := len(r.ActiveFiles) > 0
			if dated {
				ex.ScopeUnknown = WriterScopesFromHint(ex.Target, ex.ScopeUnknown)&WriterScopeUnknown != 0 ||
					WriterScopesFromHint(r.Target, r.ScopeUnknown)&WriterScopeUnknown != 0
				ex.Target = mergeStoredTarget(ex.Target, r.Target)
				if ex.Target == "" {
					ex.Target = r.Target
				}
			} else {
				ex.Target = nextRecordTarget(ex.Name, ex.Target, r.Target, curHasFiles, rHasFiles)
			}
			if ex.Command == "" && r.Command != "" {
				ex.Command = r.Command
			}
			if !curHasFiles && rHasFiles {
				ex.ActiveFiles = clampFiles(r.ActiveFiles)
			}
			changed = true
		} else {
			dst[r.Key] = r
		}
	}
	rebuiltTotals := make(map[string]*WriterDayRecord, len(s.totals))
	for _, r := range s.totals {
		cleanRec(r)
		if reclassify != nil {
			t, hasEv := reclassify(r.Name, r.Command, r.Container, r.ActiveFiles)
			if hasEv && t != "" && t != "other" && t != r.Target {
				r.Target = t
				changed = true
			}
		}
		mergeInto(rebuiltTotals, r, false)
	}
	s.totals = rebuiltTotals
	for dt, dm := range s.days {
		rebuiltDay := make(map[string]*WriterDayRecord, len(dm))
		for _, r := range dm {
			cleanRec(r)
			mergeInto(rebuiltDay, r, true)
		}
		s.days[dt] = rebuiltDay
	}
	if changed {
		s.dirty = true
	}
}

// RecordDeltas 将本周期各进程/容器新增写入字节累加到当日记录与总累计记录。
func (s *WritersDailyStore) RecordDeltas(now time.Time, deltas []WriterDelta) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(deltas) == 0 {
		if s.dirty {
			s.maybeFlushLocked(now)
		}
		return
	}

	if s.firstSeenAt.IsZero() && len(s.days) == 0 {
		s.firstSeenAt = now
	}
	date := now.Local().Format("2006-01-02")

	changed := false
	for _, d := range deltas {
		if d.Key == "" {
			continue
		}
		files := clampFiles(d.ActiveFiles)
		if d.DeltaBytes > 0 {
			dateTarget := d.Target
			dateFiles := files
			if d.DateTarget != "" {
				dateTarget = d.DateTarget
				dateFiles = nil
				if dateTarget == "unknown" {
					dateTarget = "other"
				}
			}
			dayMap, ok := s.days[date]
			if !ok {
				dayMap = make(map[string]*WriterDayRecord)
				s.days[date] = dayMap
			}
			rec, exists := dayMap[d.Key]
			if !exists {
				rec = &WriterDayRecord{
					Key:         d.Key,
					Name:        d.Name,
					Container:   d.Container,
					Category:    d.Category,
					Target:      dateTarget,
					Command:     d.Command,
					ActiveFiles: dateFiles,
				}
				dayMap[d.Key] = rec
			}
			rec.WrittenBytes += d.DeltaBytes
			if d.Command != "" {
				rec.Command = d.Command
			}
			if d.Category != "" {
				rec.Category = d.Category
			}
			if d.DateTarget == "" {
				rec.Target = nextRecordTarget(d.Name, rec.Target, dateTarget, len(rec.ActiveFiles) > 0, d.HasFileEvidence)
			} else {
				scopes := WriterScopesFromHint(rec.Target, rec.ScopeUnknown) | WriterScopesFromHint(dateTarget, d.DateUnknown)
				rec.Target = mergeStoredTarget(rec.Target, dateTarget)
				rec.ScopeUnknown = scopes&WriterScopeUnknown != 0
			}
			if len(dateFiles) > 0 {
				rec.ActiveFiles = dateFiles
			}

			tot, tExists := s.totals[d.Key]
			if !tExists {
				target := dateTarget
				if d.DateTarget == "" {
					target = d.Target
				}
				tot = &WriterDayRecord{
					Key:          d.Key,
					Name:         d.Name,
					Container:    d.Container,
					Category:     d.Category,
					Target:       target,
					ScopeUnknown: d.DateTarget != "" && d.DateUnknown,
					Command:      d.Command,
					ActiveFiles:  files,
				}
				s.totals[d.Key] = tot
			}
			tot.WrittenBytes += d.DeltaBytes
			if d.BootTotal > tot.WrittenBytes {
				tot.WrittenBytes = d.BootTotal
			}
			if d.Command != "" {
				tot.Command = d.Command
			}
			if d.DateTarget == "" {
				tot.Target = nextRecordTarget(d.Name, tot.Target, d.Target, len(tot.ActiveFiles) > 0, d.HasFileEvidence)
			} else {
				scopes := WriterScopesFromHint(tot.Target, tot.ScopeUnknown) | WriterScopesFromHint(dateTarget, d.DateUnknown)
				tot.Target = mergeStoredTarget(tot.Target, dateTarget)
				tot.ScopeUnknown = scopes&WriterScopeUnknown != 0
			}
			if len(files) > 0 {
				tot.ActiveFiles = files
			}
			changed = true
		} else if d.BootTotal > 0 {
			// 首次启动或运行中的常驻进程：将内核已累计写入作为总累计下限，但不污染「今日」增量；
			// 若巡检到更精确的目标盘归属、脱敏命令行或活跃文件路径，也立即固化，防止总累计榜单在轮询间反复跳变。
			tot, tExists := s.totals[d.Key]
			if !tExists {
				s.totals[d.Key] = &WriterDayRecord{
					Key:          d.Key,
					Name:         d.Name,
					Container:    d.Container,
					Category:     d.Category,
					Target:       d.Target,
					Command:      d.Command,
					ActiveFiles:  files,
					WrittenBytes: d.BootTotal,
				}
				changed = true
			} else {
				if d.BootTotal > tot.WrittenBytes {
					tot.WrittenBytes = d.BootTotal
					changed = true
				}
				if d.Command != "" && d.Command != tot.Command {
					tot.Command = d.Command
					changed = true
				}
				mergedTarget := nextRecordTarget(d.Name, tot.Target, d.Target, len(tot.ActiveFiles) > 0, d.HasFileEvidence)
				if mergedTarget != tot.Target {
					tot.Target = mergedTarget
					changed = true
				}
				if len(files) > 0 && !sameStrings(tot.ActiveFiles, files) {
					tot.ActiveFiles = files
					changed = true
				}
			}
		}
	}

	if changed {
		s.dirty = true
	}
	if s.dirty {
		s.maybeFlushLocked(now)
	}
}

// SeedDemo 为演示模式预填今日、本月及历史总累计进程写入排行（仅当尚无数据时填充）。
func (s *WritersDailyStore) SeedDemo(now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.days) > 0 || len(s.totals) > 0 {
		return
	}

	type demoProc struct {
		name, container, cat, target, cmd string
		dailyGB                           float64
		priorTotalGB                      float64
	}
	procs := []demoProc{
		{"zfsv3", "nas-service", "system", "datadisk", "/usr/bin/zfsv3 --pool=/data_n002", 42.5, 590.4},
		{"qemu-system-x86", "宿主机进程", "app", "datadisk", "qemu-system-x86_64 -drive file=/data_n002/virt/vms/fnOS-vda.qcow2", 18.2, 246.2},
		{"qbittorrent-nox", "容器 5e10b7d42c98", "docker", "datadisk", "/usr/bin/qbittorrent-nox --save-path=/data_n002/PT", 9.6, 133.0},
		{"zfilev2", "系统服务", "system", "sysdisk", "/zspace/applications/services/zfilev2/zfilev2", 0.96, 10.2},
		{"zdocker", "Docker 引擎", "docker", "sysdisk", "/usr/bin/dockerd -H fd://", 0.48, 3.78},
		{"zalbumv2", "系统服务", "system", "sysdisk", "/zspace/applications/services/zalbumv2/indexer", 0.32, 2.59},
		{"systemd-journald", "系统日志", "system", "sysdisk", "/lib/systemd/systemd-journald", 0.14, 0.82},
		{"emmcguard", "容器 21d9f0a871bc", "docker", "datadisk", "/usr/bin/emmcguard -data /data", 0.002, 0.016},
	}

	// 填充本月近 25 天数据（保证本月排行明显大于今日排行）
	for dayBack := 24; dayBack >= 0; dayBack-- {
		dt := now.AddDate(0, 0, -dayBack).Local().Format("2006-01-02")
		dm := make(map[string]*WriterDayRecord, len(procs))
		for idx, p := range procs {
			key := p.name + "|" + p.container
			factor := 0.82 + 0.36*float64((dayBack+idx*3)%5)/4.0
			if dayBack == 0 {
				factor = 1.0
			}
			bytes := uint64(p.dailyGB * factor * 1e9)
			dm[key] = &WriterDayRecord{
				Key:          key,
				Name:         p.name,
				Container:    p.container,
				Category:     p.cat,
				Target:       p.target,
				Command:      p.cmd,
				WrittenBytes: bytes,
			}
			tot, ok := s.totals[key]
			if !ok {
				tot = &WriterDayRecord{
					Key:          key,
					Name:         p.name,
					Container:    p.container,
					Category:     p.cat,
					Target:       p.target,
					Command:      p.cmd,
					WrittenBytes: uint64(p.priorTotalGB * 1e9),
				}
				s.totals[key] = tot
			}
			tot.WrittenBytes += bytes
		}
		s.days[dt] = dm
	}
	s.firstSeenAt = now.AddDate(0, 0, -25)
	s.dirty = true
	_ = s.flushLocked(now)
}

// TopDate 返回指定日期按写入量排序的整体前 globalLimit 名，以及各来源分组的前 10 名。
func (s *WritersDailyStore) TopDate(date string, globalLimit int) []WriterRankEntry {
	s.mu.Lock()
	defer s.mu.Unlock()

	records := keepDailyWriterLeaders(sortedWriterRecords(s.days[date]), globalLimit)
	entries := make([]WriterRankEntry, 0, len(records))
	for i := range records {
		entry := newWriterRankEntry(&records[i])
		entry.PeriodBytes = records[i].WrittenBytes
		entries = append(entries, entry)
	}
	return entries
}

// Top 返回指定周期（"day" | "month" | "total"）的写入排行 Top N。
// liveBootTotals 允许传入当前实时采到的各聚合键开机总写入，保证「总累计」首日即有完整数据。
func (s *WritersDailyStore) Top(period string, now time.Time, liveBootTotals map[string]WriterDayRecord, limit int) (entries []WriterRankEntry, periodLabel string, trackedDays int) {
	s.mu.Lock()
	defer s.mu.Unlock()

	localNow := now.Local()
	today := localNow.Format("2006-01-02")
	monthPrefix := localNow.Format("2006-01")
	calendarDays := 0
	for _, dm := range s.days {
		if len(dm) > 0 {
			calendarDays++
		}
	}
	trackedDays = calendarDays
	shortDurLabel := ""
	if !s.firstSeenAt.IsZero() && now.After(s.firstSeenAt) {
		elapsed := now.Sub(s.firstSeenAt)
		if elapsed < 24*time.Hour {
			trackedDays = 0
			if elapsed >= time.Hour {
				shortDurLabel = fmt.Sprintf("已追踪 %.1f 小时", elapsed.Hours())
			} else {
				mins := int(elapsed.Minutes())
				if mins < 1 {
					mins = 1
				}
				shortDurLabel = fmt.Sprintf("已追踪 %d 分钟", mins)
			}
		} else {
			elapsedDays := int(elapsed / (24 * time.Hour))
			if elapsedDays < 1 {
				elapsedDays = 1
			}
			if period == "total" && elapsedDays > trackedDays && calendarDays >= s.retainDays {
				// 长期运行超过 retainDays 后，totals 仍保存历史总累计，按实际追踪跨度显示
				trackedDays = elapsedDays
			} else if trackedDays > elapsedDays {
				trackedDays = elapsedDays
			}
		}
	}

	agg := make(map[string]*WriterRankEntry)
	ensure := func(r *WriterDayRecord) *WriterRankEntry {
		e, ok := agg[r.Key]
		if !ok {
			entry := newWriterRankEntry(r)
			e = &entry
			agg[r.Key] = e
		}
		if e.Command == "" && r.Command != "" {
			e.Command = r.Command
		}
		curHasFiles := len(e.ActiveFiles) > 0
		rHasFiles := len(r.ActiveFiles) > 0
		e.Target = nextRecordTarget(r.Name, e.Target, r.Target, curHasFiles, rHasFiles)
		if !curHasFiles && rHasFiles {
			e.ActiveFiles = clampFiles(r.ActiveFiles)
		}
		return e
	}

	switch period {
	case "day":
		periodLabel = "今日写入（" + today + "）"
		if dm, ok := s.days[today]; ok {
			for _, r := range dm {
				if r.WrittenBytes == 0 {
					continue
				}
				e := ensure(r)
				e.PeriodBytes += r.WrittenBytes
			}
		}
	case "month":
		periodLabel = "本月累计（" + monthPrefix + "）"
		monthDays := 0
		for dt, dm := range s.days {
			if !strings.HasPrefix(dt, monthPrefix) || dt > today || len(dm) == 0 {
				continue
			}
			monthDays++
			for _, r := range dm {
				if r.WrittenBytes == 0 {
					continue
				}
				e := ensure(r)
				e.PeriodBytes += r.WrittenBytes
			}
		}
		if shortDurLabel != "" {
			periodLabel = fmt.Sprintf("本月累计（%s · %s）", monthPrefix, shortDurLabel)
		} else if monthDays > 0 {
			dispMonthDays := monthDays
			if trackedDays > 0 && dispMonthDays > trackedDays {
				dispMonthDays = trackedDays
			}
			periodLabel = fmt.Sprintf("本月累计（%s · 已录 %d 天）", monthPrefix, dispMonthDays)
		}
	default: // "total"
		periodLabel = "历史总累计（跨重启）"
		if shortDurLabel != "" {
			periodLabel = fmt.Sprintf("历史总累计（%s）", shortDurLabel)
		} else if trackedDays > 0 {
			periodLabel = fmt.Sprintf("历史总累计（已追踪 %d 天）", trackedDays)
		}
		for _, r := range s.totals {
			if r.WrittenBytes == 0 {
				continue
			}
			e := ensure(r)
			e.PeriodBytes = r.WrittenBytes
			e.AllTimeBytes = r.WrittenBytes
		}
		for k, lr := range liveBootTotals {
			if lr.WrittenBytes == 0 {
				continue
			}
			cp := lr
			cp.Key = k
			e := ensure(&cp)
			if lr.WrittenBytes > e.PeriodBytes {
				e.PeriodBytes = lr.WrittenBytes
			}
			if lr.WrittenBytes > e.AllTimeBytes {
				e.AllTimeBytes = lr.WrittenBytes
			}
		}
	}

	// 补齐每个条目的总累计字段与持久化活跃文件，供副标签与稳定展示
	for k, e := range agg {
		if tot, ok := s.totals[k]; ok {
			if tot.WrittenBytes > e.AllTimeBytes {
				e.AllTimeBytes = tot.WrittenBytes
			}
			curHasFiles := len(e.ActiveFiles) > 0
			totHasFiles := len(tot.ActiveFiles) > 0
			e.Target = nextRecordTarget(e.Name, e.Target, tot.Target, curHasFiles, totHasFiles)
			if !curHasFiles && totHasFiles {
				e.ActiveFiles = clampFiles(tot.ActiveFiles)
			}
		}
		if lr, ok := liveBootTotals[k]; ok && lr.WrittenBytes > e.AllTimeBytes {
			e.AllTimeBytes = lr.WrittenBytes
		}
		if e.PeriodBytes > e.AllTimeBytes {
			e.AllTimeBytes = e.PeriodBytes
		}
	}

	out := make([]WriterRankEntry, 0, len(agg))
	for _, e := range agg {
		if e.PeriodBytes == 0 {
			continue
		}
		out = append(out, *e)
	}
	return sortWriterRank(out, limit), periodLabel, trackedDays
}

func newWriterRankEntry(r *WriterDayRecord) WriterRankEntry {
	return WriterRankEntry{
		Key:          r.Key,
		Name:         r.Name,
		Container:    r.Container,
		Category:     r.Category,
		Target:       r.Target,
		ScopeUnknown: r.ScopeUnknown,
		Command:      r.Command,
		ActiveFiles:  clampFiles(r.ActiveFiles),
	}
}

func sortWriterRank(entries []WriterRankEntry, limit int) []WriterRankEntry {
	if limit <= 0 {
		limit = 10
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].PeriodBytes != entries[j].PeriodBytes {
			return entries[i].PeriodBytes > entries[j].PeriodBytes
		}
		return entries[i].Key < entries[j].Key
	})
	if len(entries) > limit {
		return entries[:limit]
	}
	return entries
}

func (s *WritersDailyStore) Prune() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.flushLocked(time.Now())
}

func (s *WritersDailyStore) Flush() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.flushLocked(time.Now())
}

func (s *WritersDailyStore) maybeFlushLocked(now time.Time) {
	if !s.dirty {
		return
	}
	gap := s.flushInterval
	if gap < time.Minute {
		gap = 5 * time.Minute
	}
	if !s.lastFlushAttempt.IsZero() && now.Sub(s.lastFlushAttempt) < time.Minute {
		return
	}
	if s.lastFlush.IsZero() || now.Sub(s.lastFlush) >= gap {
		s.lastFlushAttempt = now
		_ = s.flushLocked(now)
	}
}

func sortedWriterRecords(records map[string]*WriterDayRecord) []WriterDayRecord {
	list := make([]WriterDayRecord, 0, len(records))
	for _, record := range records {
		if record.WrittenBytes > 0 {
			list = append(list, *record)
		}
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].WrittenBytes != list[j].WrittenBytes {
			return list[i].WrittenBytes > list[j].WrittenBytes
		}
		return list[i].Key < list[j].Key
	})
	return list
}

func keepDailyWriterLeaders(sorted []WriterDayRecord, globalLimit int) []WriterDayRecord {
	if globalLimit <= 0 {
		globalLimit = writerScopeLimit
	}
	return keepWriterLeaders(sorted, globalLimit, func(record WriterDayRecord) WriterScopes {
		return WriterScopesFromHint(record.Target, record.ScopeUnknown)
	})
}

func (s *WritersDailyStore) flushLocked(now time.Time) error {
	const (
		maxPerDay      = 40
		maxTodayInMem  = 256
		maxTotals      = 80
		maxTotalsInMem = 256
	)
	localNow := now.Local()
	today := localNow.Format("2006-01-02")
	cutoff := localNow.AddDate(0, 0, -s.retainDays).Format("2006-01-02")
	outDays := make(map[string][]WriterDayRecord, len(s.days))
	nextDays := make(map[string]map[string]*WriterDayRecord, len(s.days))
	for dt, dm := range s.days {
		if dt < cutoff {
			continue
		}
		list := sortedWriterRecords(dm)
		if len(list) == 0 {
			continue
		}
		diskList := keepDailyWriterLeaders(list, maxPerDay)
		outDays[dt] = diskList
		// 当天内存保留更多整体排名条目，避免每次刷盘清零持续写入的进程。
		keptList := diskList
		if dt == today {
			keptList = keepDailyWriterLeaders(list, maxTodayInMem)
		}
		kept := make(map[string]*WriterDayRecord, len(keptList))
		for _, record := range keptList {
			kept[record.Key] = &record
		}
		nextDays[dt] = kept
	}

	outTotals := sortedWriterRecords(s.totals)
	nextTotals := make(map[string]*WriterDayRecord, len(outTotals))
	totMemLimit := len(outTotals)
	if totMemLimit > maxTotalsInMem {
		totMemLimit = maxTotalsInMem
	}
	for i := 0; i < totMemLimit; i++ {
		cp := outTotals[i]
		nextTotals[cp.Key] = &cp
	}
	if len(outTotals) > maxTotals {
		outTotals = outTotals[:maxTotals]
	}

	var firstPtr *time.Time
	if !s.firstSeenAt.IsZero() {
		t := s.firstSeenAt
		firstPtr = &t
	}
	payload := writersDiskFile{FirstSeenAt: firstPtr, Days: outDays, Totals: outTotals}
	b, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return err
	}
	if err := atomicWriteFile(s.path, b, 0o644); err != nil {
		return err
	}
	// 原子写成功后才提交内存裁剪，防止磁盘满/IO 错误丢失在途内存累计
	s.days = nextDays
	s.totals = nextTotals
	s.dirty = false
	s.lastFlush = now
	return nil
}
