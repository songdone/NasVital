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

// DiskSmartDay 记录单块物理磁盘在某一天的 SMART 关键快照，用于追踪坏道增量与启停趋势。
// DiskID 为非隐私磁盘指纹（如型号/序列号短哈希），用于防止重启盘符重排后不同硬盘互相对比产生误报。
// Init* 记录当日首次观测到的基线值，避免同日刷新覆盖掉当日内的坏道跃增。
type DiskSmartDay struct {
	Date                  string  `json:"date"`
	Device                string  `json:"device"`
	DiskID                string  `json:"disk_id,omitempty"`
	Model                 string  `json:"model,omitempty"`
	TempMaxC              float64 `json:"temp_max_c,omitempty"`
	PowerOnHours          int64   `json:"power_on_hours,omitempty"`
	UsedPercent           *int    `json:"used_percent,omitempty"`
	AvailableSpare        *int    `json:"available_spare,omitempty"`
	TotalWrittenBytes     int64   `json:"total_written_bytes,omitempty"`
	ReallocatedSectorCt   int64   `json:"reallocated_sector_ct"`
	PendingSectorCt       int64   `json:"pending_sector_ct"`
	UncorrectableSectorCt int64   `json:"uncorrectable_sector_ct"`
	UDMACRCErrorCt        int64   `json:"udma_crc_error_ct"`
	StartStopCount        int64   `json:"start_stop_count"`
	PowerCycleCount       int64   `json:"power_cycle_count"`
	LoadCycleCount        int64   `json:"load_cycle_count"`

	HasAttrData       bool          `json:"has_attr_data,omitempty"`
	ObservedCounters  SmartCounters `json:"observed_counters,omitempty"`
	HasInit           bool          `json:"has_init,omitempty"`
	InitWrittenBytes  int64         `json:"init_written_bytes,omitempty"`
	InitReallocated   int64         `json:"init_reallocated,omitempty"`
	InitPending       int64         `json:"init_pending,omitempty"`
	InitUncorrectable int64         `json:"init_uncorrectable,omitempty"`
	InitCRC           int64         `json:"init_crc,omitempty"`
	InitStartStop     int64         `json:"init_start_stop,omitempty"`
	InitLoadCycle     int64         `json:"init_load_cycle,omitempty"`
}

// SmartCounters records which counter values were supplied by SMART, including zeros.
// An empty mask identifies snapshots written before individual presence was recorded.
type SmartCounters uint8

const (
	SmartCountersObserved SmartCounters = 1 << iota
	SmartReallocated
	SmartPending
	SmartUncorrectable
	SmartCRC
	SmartStartStop
	SmartLoadCycle
)

func (d DiskSmartDay) hasCounter(field SmartCounters) bool {
	return d.ObservedCounters == 0 || d.ObservedCounters&field != 0
}

// DiskSmartDelta 反映近 N 天（默认 7 天）某块物理硬盘关键健康计数的变化量。
type DiskSmartDelta struct {
	BaselineDays       int   `json:"baseline_days"`
	ReallocatedDelta   int64 `json:"reallocated_delta"`
	PendingDelta       int64 `json:"pending_delta"`
	UncorrectableDelta int64 `json:"uncorrectable_delta"`
	CRCDelta           int64 `json:"crc_delta"`
	LoadCycleDelta     int64 `json:"load_cycle_delta"`
	StartStopDelta     int64 `json:"start_stop_delta"`
	WrittenDeltaBytes  int64 `json:"written_delta_bytes"`
}

// DiskSmartStore 持久化各物理磁盘的每日 SMART 快照。
type DiskSmartStore struct {
	mu               sync.Mutex
	path             string
	retainDays       int
	flushInterval    time.Duration
	lastFlush        time.Time
	lastFlushAttempt time.Time
	dirty            bool
	data             map[string]map[string]*DiskSmartDay // key(dev) -> date -> snapshot
}

// OpenDiskSmart 打开或创建 disk_smart_daily.json 存储。
func OpenDiskSmart(dataDir string, retainDays int) (*DiskSmartStore, error) {
	if retainDays <= 0 {
		retainDays = 90
	}
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, fmt.Errorf("创建数据目录失败：%w", err)
	}
	s := &DiskSmartStore{
		path:       filepath.Join(dataDir, "disk_smart_daily.json"),
		retainDays: retainDays,
		data:       make(map[string]map[string]*DiskSmartDay),
	}
	if err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *DiskSmartStore) load() error {
	b, err := os.ReadFile(s.path)
	if os.IsNotExist(err) || len(b) == 0 {
		return nil
	}
	if err != nil {
		return fmt.Errorf("读取 %s 失败：%w", s.path, err)
	}
	var raw map[string][]DiskSmartDay
	if err := json.Unmarshal(b, &raw); err != nil {
		backupCorruptFile(s.path)
		return nil
	}
	cutoff := time.Now().Local().AddDate(0, 0, -s.retainDays).Format("2006-01-02")
	for dev, list := range raw {
		m := make(map[string]*DiskSmartDay, len(list))
		for _, item := range list {
			if item.Date == "" || item.Date < cutoff {
				continue
			}
			cp := item
			m[item.Date] = &cp
		}
		if len(m) > 0 {
			s.data[dev] = m
		}
	}
	return nil
}

// SetRetainDays 动态更新物理盘每日 SMART 快照保留天数。
func (s *DiskSmartStore) SetRetainDays(days int) {
	if days <= 0 {
		return
	}
	s.mu.Lock()
	s.retainDays = days
	s.mu.Unlock()
}

// SetFlushInterval 设置磁盘 SMART 快照落盘间隔（0 表示每次变更立即落盘）。
func (s *DiskSmartStore) SetFlushInterval(d time.Duration) {
	if d < 0 {
		d = 0
	}
	s.mu.Lock()
	s.flushInterval = d
	s.mu.Unlock()
}

// Flush 强制将物理盘 SMART 快照原子落盘。
func (s *DiskSmartStore) Flush() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.dirty && len(s.data) == 0 {
		return nil
	}
	return s.flushLocked()
}

// Prune 立即按当前保留天数裁剪过期物理盘快照并落盘。
func (s *DiskSmartStore) Prune() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.flushLocked()
}

func cloneIntPtr(p *int) *int {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func sameDiskID(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	if a == b {
		return true
	}
	// 兼容 <=v0.4.2 持久化的旧版无前缀 12 位指纹（旧版序列号与型号指纹输入域不同，可安全兼容匹配；但 sn_* 与 mdl_* 绝不互通）
	aPrefixed := strings.HasPrefix(a, "sn_") || strings.HasPrefix(a, "mdl_")
	bPrefixed := strings.HasPrefix(b, "sn_") || strings.HasPrefix(b, "mdl_")
	if aPrefixed && !bPrefixed {
		return strings.TrimPrefix(strings.TrimPrefix(a, "sn_"), "mdl_") == b
	}
	if bPrefixed && !aPrefixed {
		return strings.TrimPrefix(strings.TrimPrefix(b, "sn_"), "mdl_") == a
	}
	return false
}

func sameDiskIdentity(a, b DiskSmartDay) bool {
	if a.DiskID != "" && b.DiskID != "" {
		return sameDiskID(a.DiskID, b.DiskID)
	}
	if a.Model != "" && b.Model != "" {
		return a.Model == b.Model
	}
	return true
}

func hasMeaningfulSmartAttrs(d DiskSmartDay) bool {
	// 严禁把顶层 TempMaxC / PowerOnHours 当成完整 SMART 属性表，防止残缺读数把 InitReallocated 锁成 0 或抹掉 PendingSectorCt
	return d.HasAttrData ||
		d.TotalWrittenBytes > 0 ||
		d.UsedPercent != nil ||
		d.AvailableSpare != nil ||
		d.ReallocatedSectorCt > 0 ||
		d.PendingSectorCt > 0 ||
		d.UncorrectableSectorCt > 0 ||
		d.UDMACRCErrorCt > 0 ||
		d.StartStopCount > 0 ||
		d.PowerCycleCount > 0 ||
		d.LoadCycleCount > 0
}

func initBaselineFields(d *DiskSmartDay) {
	d.HasInit = true
	d.InitWrittenBytes = d.TotalWrittenBytes
	d.InitReallocated = d.ReallocatedSectorCt
	d.InitPending = d.PendingSectorCt
	d.InitUncorrectable = d.UncorrectableSectorCt
	d.InitCRC = d.UDMACRCErrorCt
	d.InitStartStop = d.StartStopCount
	d.InitLoadCycle = d.LoadCycleCount
}

// Record 更新某块盘今天的 SMART 快照（保留当日首次有效基线与最高温度/最新非零计数）。
// 仅当采到真实 SMART 属性表时才锁定当日 Init* 基线，防止偶发残缺 SMART 输出的 0 计数污染基线触发虚假坏道高危。
// 若同盘符下检测到不同硬盘指纹（重启重排/换盘），自动重置当日基线防止跨盘误报。
func (s *DiskSmartStore) Record(snap DiskSmartDay) error {
	if snap.Device == "" {
		return nil
	}
	if snap.Date == "" {
		snap.Date = time.Now().Local().Format("2006-01-02")
	}
	snap.UsedPercent = cloneIntPtr(snap.UsedPercent)
	snap.AvailableSpare = cloneIntPtr(snap.AvailableSpare)
	snapHasAttrs := hasMeaningfulSmartAttrs(snap)
	if snapHasAttrs {
		snap.HasAttrData = true
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	byDate, ok := s.data[snap.Device]
	if !ok {
		byDate = make(map[string]*DiskSmartDay)
		s.data[snap.Device] = byDate
	}

	urgentFlush := false
	if prev, exists := byDate[snap.Date]; exists && sameDiskIdentity(*prev, snap) {
		prevHasAttrs := hasMeaningfulSmartAttrs(*prev)
		// 仅保留由有效 SMART 属性锁定的基线；若早先是残缺全零读数且本次首次拿到真实属性，用本次真实属性建基线
		if prev.HasInit && prevHasAttrs {
			snap.HasInit = true
			snap.InitWrittenBytes = prev.InitWrittenBytes
			snap.InitReallocated = prev.InitReallocated
			snap.InitPending = prev.InitPending
			snap.InitUncorrectable = prev.InitUncorrectable
			snap.InitCRC = prev.InitCRC
			snap.InitStartStop = prev.InitStartStop
			snap.InitLoadCycle = prev.InitLoadCycle
		} else if prevHasAttrs {
			prevCp := *prev
			initBaselineFields(&prevCp)
			snap.HasInit = true
			snap.InitWrittenBytes = prevCp.InitWrittenBytes
			snap.InitReallocated = prevCp.InitReallocated
			snap.InitPending = prevCp.InitPending
			snap.InitUncorrectable = prevCp.InitUncorrectable
			snap.InitCRC = prevCp.InitCRC
			snap.InitStartStop = prevCp.InitStartStop
			snap.InitLoadCycle = prevCp.InitLoadCycle
		} else if snapHasAttrs {
			initBaselineFields(&snap)
		}
		if prev.HasAttrData {
			snap.HasAttrData = true
		}
		if snap.DiskID == "" {
			snap.DiskID = prev.DiskID
		}
		if snap.Model == "" {
			snap.Model = prev.Model
		}
		if prev.TempMaxC > snap.TempMaxC {
			snap.TempMaxC = prev.TempMaxC
		}
		// 禁止偶发残缺 SMART 输出的 0 / nil 覆盖掉同日已采到的真实单调计数，避免次日产生虚假高危增量
		if snap.PowerOnHours == 0 && prev.PowerOnHours > 0 {
			snap.PowerOnHours = prev.PowerOnHours
		}
		if snap.TotalWrittenBytes == 0 && prev.TotalWrittenBytes > 0 {
			snap.TotalWrittenBytes = prev.TotalWrittenBytes
		}
		newCounters := snap.ObservedCounters
		if newCounters != 0 {
			keepCounter := func(field SmartCounters, reading, initial *int64, prevReading int64) {
				if !prev.hasCounter(field) && snap.hasCounter(field) {
					// The first observed value for this field is its baseline for today.
					*initial = *reading
				}
				if !snap.hasCounter(field) && prev.hasCounter(field) && prevHasAttrs {
					*reading = prevReading
					newCounters |= field
				}
			}
			keepCounter(SmartReallocated, &snap.ReallocatedSectorCt, &snap.InitReallocated, prev.ReallocatedSectorCt)
			keepCounter(SmartPending, &snap.PendingSectorCt, &snap.InitPending, prev.PendingSectorCt)
			keepCounter(SmartUncorrectable, &snap.UncorrectableSectorCt, &snap.InitUncorrectable, prev.UncorrectableSectorCt)
			keepCounter(SmartCRC, &snap.UDMACRCErrorCt, &snap.InitCRC, prev.UDMACRCErrorCt)
			keepCounter(SmartStartStop, &snap.StartStopCount, &snap.InitStartStop, prev.StartStopCount)
			keepCounter(SmartLoadCycle, &snap.LoadCycleCount, &snap.InitLoadCycle, prev.LoadCycleCount)
			snap.ObservedCounters = newCounters
		} else {
			// Legacy callers did not distinguish missing fields from zero.
			if snap.ReallocatedSectorCt == 0 && prev.ReallocatedSectorCt > 0 {
				snap.ReallocatedSectorCt = prev.ReallocatedSectorCt
			}
			if snap.UncorrectableSectorCt == 0 && prev.UncorrectableSectorCt > 0 {
				snap.UncorrectableSectorCt = prev.UncorrectableSectorCt
			}
			if !snapHasAttrs && snap.PendingSectorCt == 0 && prev.PendingSectorCt > 0 {
				snap.PendingSectorCt = prev.PendingSectorCt
			}
			if snap.UDMACRCErrorCt == 0 && prev.UDMACRCErrorCt > 0 {
				snap.UDMACRCErrorCt = prev.UDMACRCErrorCt
			}
			if snap.StartStopCount == 0 && prev.StartStopCount > 0 {
				snap.StartStopCount = prev.StartStopCount
			}
			if snap.LoadCycleCount == 0 && prev.LoadCycleCount > 0 {
				snap.LoadCycleCount = prev.LoadCycleCount
			}
		}
		if snap.PowerCycleCount == 0 && prev.PowerCycleCount > 0 {
			snap.PowerCycleCount = prev.PowerCycleCount
		}
		if snap.UsedPercent == nil && prev.UsedPercent != nil {
			snap.UsedPercent = cloneIntPtr(prev.UsedPercent)
		}
		if snap.AvailableSpare == nil && prev.AvailableSpare != nil {
			snap.AvailableSpare = cloneIntPtr(prev.AvailableSpare)
		}

		if prevHasAttrs && (snap.ReallocatedSectorCt > prev.ReallocatedSectorCt ||
			snap.PendingSectorCt > prev.PendingSectorCt ||
			snap.UncorrectableSectorCt > prev.UncorrectableSectorCt) {
			urgentFlush = true
		}

		if prev.TempMaxC == snap.TempMaxC &&
			prev.PowerOnHours == snap.PowerOnHours &&
			prev.TotalWrittenBytes == snap.TotalWrittenBytes &&
			prev.ReallocatedSectorCt == snap.ReallocatedSectorCt &&
			prev.PendingSectorCt == snap.PendingSectorCt &&
			prev.UncorrectableSectorCt == snap.UncorrectableSectorCt &&
			prev.UDMACRCErrorCt == snap.UDMACRCErrorCt &&
			prev.StartStopCount == snap.StartStopCount &&
			prev.PowerCycleCount == snap.PowerCycleCount &&
			prev.LoadCycleCount == snap.LoadCycleCount &&
			prev.DiskID == snap.DiskID &&
			prev.HasInit == snap.HasInit &&
			prev.HasAttrData == snap.HasAttrData &&
			prev.ObservedCounters == snap.ObservedCounters &&
			intPtrEqual(prev.UsedPercent, snap.UsedPercent) &&
			intPtrEqual(prev.AvailableSpare, snap.AvailableSpare) {
			if s.dirty {
				return s.maybeFlushLocked(time.Now(), false)
			}
			return nil
		}
	} else if snapHasAttrs {
		initBaselineFields(&snap)
	}
	cp := snap
	byDate[snap.Date] = &cp
	s.dirty = true

	return s.maybeFlushLocked(time.Now(), urgentFlush)
}

func (s *DiskSmartStore) maybeFlushLocked(now time.Time, urgentFlush bool) error {
	if !s.dirty {
		return nil
	}
	if s.flushInterval <= 0 || urgentFlush {
		s.lastFlushAttempt = now
		return s.flushLocked()
	}
	if !s.lastFlushAttempt.IsZero() && now.Sub(s.lastFlushAttempt) < time.Minute {
		return nil
	}
	if s.lastFlush.IsZero() || now.Sub(s.lastFlush) >= s.flushInterval {
		s.lastFlushAttempt = now
		return s.flushLocked()
	}
	return nil
}

func intPtrEqual(a, b *int) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

func isPortableDiskID(id string) bool {
	return strings.HasPrefix(id, "sn_")
}

// Delta 计算某块盘当前快照相对于最近 windowDays 天内最早有效基线的增量变化。
func (s *DiskSmartStore) Delta(device string, cur DiskSmartDay, windowDays int) DiskSmartDelta {
	if windowDays <= 0 {
		windowDays = 7
	}
	s.mu.Lock()
	localNow := time.Now().Local()
	cutoff := localNow.AddDate(0, 0, -windowDays).Format("2006-01-02")
	today := localNow.Format("2006-01-02")
	var base DiskSmartDay
	hasBase := false
	counterFields := [...]SmartCounters{SmartReallocated, SmartPending, SmartUncorrectable, SmartCRC, SmartLoadCycle, SmartStartStop}
	var counterBases [len(counterFields)]*DiskSmartDay
	observe := func(rec *DiskSmartDay) {
		if !hasBase || rec.Date < base.Date {
			base = *rec
			hasBase = true
		}
		for i, field := range counterFields {
			if cur.hasCounter(field) && rec.hasCounter(field) && (counterBases[i] == nil || rec.Date < counterBases[i].Date) {
				counterBases[i] = rec
			}
		}
	}

	// 1. 优先扫描当前设备桶（同日期平局严格优先保留当前盘符记录）
	if byDate := s.data[device]; len(byDate) > 0 {
		for d, rec := range byDate {
			if d >= cutoff && d <= today && sameDiskIdentity(*rec, cur) && hasMeaningfulSmartAttrs(*rec) {
				observe(rec)
			}
		}
	}
	// 2. 仅当具备序列号支撑的可跨盘符唯一指纹（严格 sn_* 白名单）时，才跨其他设备桶严格匹配相同 DiskID（同时向后兼容旧版无前缀序列号哈希）
	if isPortableDiskID(cur.DiskID) {
		var otherKeys []string
		for devKey := range s.data {
			if devKey != device {
				otherKeys = append(otherKeys, devKey)
			}
		}
		sort.Strings(otherKeys)
		for _, devKey := range otherKeys {
			byDate := s.data[devKey]
			for d, rec := range byDate {
				if d >= cutoff && d <= today && rec.DiskID != "" && sameDiskID(rec.DiskID, cur.DiskID) && hasMeaningfulSmartAttrs(*rec) {
					observe(rec)
				}
			}
		}
	}
	s.mu.Unlock()
	if !hasBase {
		return DiskSmartDelta{}
	}

	var baseDays int
	if t0, err0 := time.Parse("2006-01-02", base.Date); err0 == nil {
		if t1, err1 := time.Parse("2006-01-02", today); err1 == nil {
			baseDays = int(t1.Sub(t0).Hours() / 24)
		}
	}
	if baseDays < 0 {
		baseDays = 0
	}

	nonNeg := func(a, b int64) int64 {
		if a > b {
			return a - b
		}
		return 0
	}

	var deltas [len(counterFields)]int64
	current := [...]int64{cur.ReallocatedSectorCt, cur.PendingSectorCt, cur.UncorrectableSectorCt, cur.UDMACRCErrorCt, cur.LoadCycleCount, cur.StartStopCount}
	for i, candidate := range counterBases {
		if candidate == nil {
			continue
		}
		counts := [...]int64{candidate.ReallocatedSectorCt, candidate.PendingSectorCt, candidate.UncorrectableSectorCt, candidate.UDMACRCErrorCt, candidate.LoadCycleCount, candidate.StartStopCount}
		if candidate.HasInit {
			counts = [...]int64{candidate.InitReallocated, candidate.InitPending, candidate.InitUncorrectable, candidate.InitCRC, candidate.InitLoadCycle, candidate.InitStartStop}
		}
		deltas[i] = nonNeg(current[i], counts[i])
	}
	bWritten := base.TotalWrittenBytes
	if base.HasInit {
		bWritten = base.InitWrittenBytes
	}

	return DiskSmartDelta{
		BaselineDays:       baseDays,
		ReallocatedDelta:   deltas[0],
		PendingDelta:       deltas[1],
		UncorrectableDelta: deltas[2],
		CRCDelta:           deltas[3],
		LoadCycleDelta:     deltas[4],
		StartStopDelta:     deltas[5],
		WrittenDeltaBytes:  nonNeg(cur.TotalWrittenBytes, bWritten),
	}
}

func (s *DiskSmartStore) flushLocked() error {
	cutoff := time.Now().Local().AddDate(0, 0, -s.retainDays).Format("2006-01-02")
	out := make(map[string][]DiskSmartDay, len(s.data))
	nextData := make(map[string]map[string]*DiskSmartDay, len(s.data))
	for dev, byDate := range s.data {
		list := make([]DiskSmartDay, 0, len(byDate))
		kept := make(map[string]*DiskSmartDay, len(byDate))
		for dt, rec := range byDate {
			if dt < cutoff {
				continue
			}
			cp := *rec
			cp.UsedPercent = cloneIntPtr(rec.UsedPercent)
			cp.AvailableSpare = cloneIntPtr(rec.AvailableSpare)
			kept[dt] = &cp
			list = append(list, cp)
		}
		sort.Slice(list, func(i, j int) bool { return list[i].Date < list[j].Date })
		if len(list) > 0 {
			out[dev] = list
			nextData[dev] = kept
		}
	}
	b, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return err
	}
	if err := atomicWriteFile(s.path, b, 0o644); err != nil {
		return err
	}
	s.data = nextData
	s.dirty = false
	s.lastFlush = time.Now()
	return nil
}
