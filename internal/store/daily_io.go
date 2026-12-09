package store

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"emmcguard/internal/diskstats"
)

// DailyIORecord 保存单个设备在某个自然日的累计写入统计，持久化至 daily_io.json。
// LastRawBytes 记录最近一次读取到的内核单调写入计数器值（SectorsWritten * 512），
// 用于仅在同一计数器周期内续算当日写入量。
type DailyIORecord struct {
	Date         string                  `json:"date"`
	WrittenBytes uint64                  `json:"written_bytes"`
	UntimedBytes uint64                  `json:"untimed_bytes,omitempty"`
	TrackedSecs  int64                   `json:"tracked_secs"`
	LastRawBytes uint64                  `json:"last_raw_bytes"`
	HasBaseline  bool                    `json:"has_baseline,omitempty"`
	LastSampleAt *time.Time              `json:"last_sample_at,omitempty"`
	CounterEpoch *diskstats.CounterEpoch `json:"counter_epoch,omitempty"`
}

// measuredBytes is the share of the daily total with a known sampling duration.
func (r DailyIORecord) measuredBytes() uint64 {
	if r.TrackedSecs <= 0 || r.UntimedBytes >= r.WrittenBytes {
		return 0
	}
	return r.WrittenBytes - r.UntimedBytes
}

type diskHistoryBinding struct {
	Series    string     `json:"series"`
	WearSince *time.Time `json:"wear_since,omitempty"`
}

const (
	rollingIOWindow     = 24 * time.Hour
	rollingIOBucketSize = time.Minute
	maxRollingIOBuckets = int(rollingIOWindow/rollingIOBucketSize) + 1
)

// A bucket groups intervals that end in the same minute. The bounds describe
// the observed intervals, and the accumulated duration excludes gaps between them.
// Timestamps and durations are stored as nanoseconds to preserve sample precision.
type rollingIOBucket struct {
	StartNS      int64  `json:"start_ns"`
	EndNS        int64  `json:"end_ns"`
	TrackedNS    int64  `json:"tracked_ns"`
	WrittenBytes uint64 `json:"written_bytes,omitempty"`
}

type rollingIOHistory struct {
	// Only a sample made by this version can establish a rolling baseline.
	LastSampleNS int64             `json:"last_sample_ns"`
	Buckets      []rollingIOBucket `json:"buckets,omitempty"`
}

type dailyIOFile struct {
	Version     int                           `json:"version"`
	Series      map[string][]DailyIORecord    `json:"series"`
	Bindings    map[string]diskHistoryBinding `json:"bindings,omitempty"`
	Conflicting map[string]bool               `json:"conflicting_identities,omitempty"`
	Rolling     map[string]*rollingIOHistory  `json:"rolling,omitempty"`
}

// DailyIOPoint 是接口返回给前端的单日写入柱状图数据点。
type DailyIOPoint struct {
	Date         string  `json:"date"`
	WrittenBytes uint64  `json:"written_bytes"`
	UntimedBytes uint64  `json:"untimed_bytes,omitempty"`
	TrackedSecs  int64   `json:"tracked_secs"`
	AvgBps       float64 `json:"avg_bps"`
}

// DailyIOSummary 汇总单设备的长期日均写入统计与置信度，用于稳定的寿命预估。
type DailyIOSummary struct {
	Demo                     bool           `json:"demo,omitempty"`
	Device                   string         `json:"device"`
	Days                     []DailyIOPoint `json:"days"`
	TrackedDays              int            `json:"tracked_days"`
	TrackedSeconds           int64          `json:"tracked_seconds"`
	TodayWrittenBytes        uint64         `json:"today_written_bytes"`
	TodayMeasuredBytes       uint64         `json:"-"`
	TodayTrackedSeconds      int64          `json:"today_tracked_seconds"`
	Rolling24hWrittenBytes   uint64         `json:"rolling_24h_written_bytes"`
	Rolling24hTrackedSeconds int64          `json:"rolling_24h_tracked_seconds"`
	AvgDailyBytes7d          float64        `json:"avg_daily_bytes_7d"`
	AvgDailyBytes30d         float64        `json:"avg_daily_bytes_30d"`
	StableDailyBytes         float64        `json:"stable_daily_bytes"`
	Confidence               string         `json:"confidence"`       // "low" | "medium" | "high"
	ConfidenceLabel          string         `json:"confidence_label"` // 人类可读置信度说明
	BasisLabel               string         `json:"basis_label"`      // 推算口径说明
	SpikeFilteredDays        int            `json:"spike_filtered_days,omitempty"`
	CalibratedTierBytes      float64        `json:"calibrated_tier_bytes,omitempty"`
	CalibratedNote           string         `json:"calibrated_note,omitempty"`
}

// DailyIOStore 管理所有块设备的每日累计写入落盘存储。
type DailyIOStore struct {
	mu               sync.Mutex
	path             string
	retainDays       int
	flushInterval    time.Duration
	data             map[string]map[string]*DailyIORecord // device -> date -> record
	lastRaw          map[string]uint64                    // device -> 全局最新单调计数器（防止 NTP 跨午夜回拨重复计入）
	hasLastRaw       map[string]bool
	lastSampleAt     map[string]time.Time
	lastEpoch        map[string]*diskstats.CounterEpoch
	bindings         map[string]diskHistoryBinding
	conflicting      map[string]bool
	rolling          map[string]*rollingIOHistory
	legacySnapshot   []byte
	dirty            bool
	lastFlush        time.Time
	lastFlushAttempt time.Time
}

// OpenDailyIO 打开或初始化 daily_io.json 存储。
func OpenDailyIO(dataDir string, retainDays int) (*DailyIOStore, error) {
	if retainDays <= 0 {
		retainDays = 180
	}
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, fmt.Errorf("创建数据目录失败：%w", err)
	}
	s := &DailyIOStore{
		path:          filepath.Join(dataDir, "daily_io.json"),
		retainDays:    retainDays,
		flushInterval: 5 * time.Minute,
		data:          make(map[string]map[string]*DailyIORecord),
		lastRaw:       make(map[string]uint64),
		hasLastRaw:    make(map[string]bool),
		lastSampleAt:  make(map[string]time.Time),
		lastEpoch:     make(map[string]*diskstats.CounterEpoch),
		bindings:      make(map[string]diskHistoryBinding),
		conflicting:   make(map[string]bool),
		rolling:       make(map[string]*rollingIOHistory),
	}
	if err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

// SetRetainDays 动态更新每日写入记录的保留天数。
func (s *DailyIOStore) SetRetainDays(days int) {
	if days <= 0 {
		return
	}
	s.mu.Lock()
	s.retainDays = days
	s.dirty = true
	s.mu.Unlock()
}

// SetFlushInterval 动态调整合并落盘周期，减少对 NAS 系统盘的自身写入频次。
func (s *DailyIOStore) SetFlushInterval(d time.Duration) {
	if d < time.Minute {
		d = time.Minute
	}
	s.mu.Lock()
	s.flushInterval = d
	s.mu.Unlock()
}

// Prune 立即按当前保留天数裁剪过期记录并原子落盘。
func (s *DailyIOStore) Prune() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.flushLocked(time.Now())
}

func (s *DailyIOStore) load() error {
	b, err := os.ReadFile(s.path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("读取 %s 失败：%w", s.path, err)
	}
	if len(b) == 0 {
		return nil
	}
	var contents dailyIOFile
	if err := json.Unmarshal(b, &contents); err != nil || contents.Version == 0 {
		// Older versions stored a single map keyed by the kernel device name.
		var legacy map[string][]DailyIORecord
		if err := json.Unmarshal(b, &legacy); err != nil {
			backupCorruptFile(s.path)
			return nil
		}
		contents = dailyIOFile{Series: legacy}
		s.legacySnapshot = b
	} else if contents.Version != 1 {
		return fmt.Errorf("不支持的每日写入存储版本：%d", contents.Version)
	}
	for name, binding := range contents.Bindings {
		s.bindings[name] = binding
	}
	for identity, conflicting := range contents.Conflicting {
		s.conflicting[identity] = conflicting
	}
	now := time.Now()
	s.rolling = pruneRollingIO(contents.Rolling, now)
	cutoff := now.Local().AddDate(0, 0, -s.retainDays).Format("2006-01-02")
	for dev, list := range contents.Series {
		if _, ok := s.data[dev]; !ok {
			s.data[dev] = make(map[string]*DailyIORecord)
		}
		var latestDate string
		for _, r := range list {
			if r.Date == "" || r.Date < cutoff {
				continue
			}
			cp := r
			// 仅当旧版数据确实记录了 LastRawBytes>0 才补标 HasBaseline，防止演示模式 SeedDay（LastRawBytes=0）污染真实模式首条基线
			if !cp.HasBaseline && cp.LastRawBytes > 0 {
				cp.HasBaseline = true
			}
			s.data[dev][r.Date] = &cp
			if r.Date >= latestDate && cp.HasBaseline {
				latestDate = r.Date
				s.lastRaw[dev] = cp.LastRawBytes
				s.hasLastRaw[dev] = true
				s.lastEpoch[dev] = cp.CounterEpoch
				if cp.LastSampleAt != nil && !cp.LastSampleAt.IsZero() {
					s.lastSampleAt[dev] = *cp.LastSampleAt
				} else {
					delete(s.lastSampleAt, dev)
					delete(s.lastEpoch, dev)
				}
			}
		}
	}
	return nil
}

// Record 记录某设备最新一次内核单调累计写入字节数与采样间隔秒数。
// 严格配对写入字节与有效采样时长：跨日停机重启不把昨日停机写入算进今天，当日短暂停机续算同步补齐真实经过时长。
func (s *DailyIOStore) Record(device string, rawWrittenBytes uint64, dtSec float64, now time.Time) {
	if device == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.recordLocked(device, rawWrittenBytes, dtSec, now, nil, false, false)
}

// RecordDisk binds the public device name to a private series and computes
// deltas only between samples from the same counter epoch.
func (s *DailyIOStore) RecordDisk(name string, metadata diskstats.DiskMetadata, rawWrittenBytes uint64, dtSec float64, now time.Time) {
	if name == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	binding, previouslySampled := s.bindings[name]
	if binding.Series == "" {
		binding.Series = name
	}
	key := binding.Series
	epoch := metadata.Epoch
	prevEpoch := s.lastEpoch[key]
	sameInstance := prevEpoch != nil && epoch.DiskSequence != 0 && epoch.Boot != "" && *prevEpoch == epoch
	identity := metadata.Identity
	if identity != "" && metadata.AmbiguousIdentity {
		s.conflicting[identity] = true
	}
	conflictingIdentity := s.conflicting[identity]
	if conflictingIdentity {
		identity = ""
	}
	quarantinedSeries := s.quarantinedSeriesLocked(key)
	newEpoch := prevEpoch != nil && ((prevEpoch.Boot != "" && epoch.Boot != "" && prevEpoch.Boot != epoch.Boot) ||
		(prevEpoch.DeviceNumber != "" && epoch.DeviceNumber != "" && prevEpoch.DeviceNumber != epoch.DeviceNumber) ||
		(prevEpoch.DiskSequence != 0 && epoch.DiskSequence != 0 && prevEpoch.DiskSequence != epoch.DiskSequence))
	// Without diskseq, a device that returned after an observed absence
	// cannot reuse a raw counter baseline even if its major:minor is reused.
	disconnected := metadata.Reappeared && epoch.DiskSequence == 0
	adopted := false

	if identity != "" {
		key = "disk:" + identity
		if len(s.data[key]) == 0 && len(s.data[binding.Series]) > 0 && !strings.HasPrefix(binding.Series, "disk:") && (!previouslySampled || sameInstance) {
			// Attach unassigned history on the first upgrade. A tracked anonymous
			// series can only move once its current disk instance is confirmed.
			s.moveSeriesLocked(binding.Series, key)
			adopted = true
		}
	} else if quarantinedSeries || (conflictingIdentity && !previouslySampled && len(s.data[key]) > 0) ||
		(strings.HasPrefix(key, "disk:") && !sameInstance) || (previouslySampled && disconnected) || newEpoch {
		// Keep archived observations separate when the attribution is uncertain.
		key = fmt.Sprintf("anonymous:%s:%d", name, now.UnixNano())
	}
	if key != binding.Series && !adopted {
		// The wear-register store is still keyed by display name. Samples from
		// before this binding may describe the predecessor at that name.
		binding.WearSince = &now
	}
	previousKey := binding.Series
	binding.Series = key
	s.bindings[name] = binding
	if quarantinedSeries && strings.HasPrefix(key, "anonymous:") && sameInstance && !metadata.Reappeared {
		// A matching counter epoch proves the current delta belongs to the
		// incumbent. The earlier aggregate can span unrelated counter epochs.
		if prevAt := s.lastSampleAt[previousKey]; !prevAt.IsZero() && now.After(prevAt) {
			s.recordLocked(key, s.lastRaw[previousKey], 0, prevAt, prevEpoch, false, false)
		}
	}
	s.recordLocked(key, rawWrittenBytes, dtSec, now, &epoch, disconnected, metadata.Reappeared)
}

func (s *DailyIOStore) quarantinedSeriesLocked(key string) bool {
	identity, identified := strings.CutPrefix(key, "disk:")
	return identified && s.conflicting[identity]
}

func (s *DailyIOStore) moveSeriesLocked(from, to string) {
	s.data[to], s.lastRaw[to], s.hasLastRaw[to] = s.data[from], s.lastRaw[from], s.hasLastRaw[from]
	s.lastSampleAt[to], s.lastEpoch[to] = s.lastSampleAt[from], s.lastEpoch[from]
	if history := s.rolling[from]; history != nil {
		s.rolling[to] = history
		delete(s.rolling, from)
	}
	delete(s.data, from)
	delete(s.lastRaw, from)
	delete(s.hasLastRaw, from)
	delete(s.lastSampleAt, from)
	delete(s.lastEpoch, from)
}

func (s *DailyIOStore) recordLocked(device string, rawWrittenBytes uint64, dtSec float64, now time.Time, epoch *diskstats.CounterEpoch, reset, reappeared bool) {
	localNow := now.Local()
	date := localNow.Format("2006-01-02")
	byDate, ok := s.data[device]
	if !ok {
		byDate = make(map[string]*DailyIORecord)
		s.data[device] = byDate
	}

	nowCopy := now
	rec, exists := byDate[date]
	prevAt := s.lastSampleAt[device]
	hasGlobal := s.hasLastRaw[device]
	globalRaw := s.lastRaw[device]
	previousEpoch := s.lastEpoch[device]
	continuous := !reset && (epoch == nil || (hasGlobal && previousEpoch != nil && *epoch == *previousEpoch && rawWrittenBytes >= globalRaw))

	rolling := s.rolling[device]
	if rolling == nil {
		rolling = &rollingIOHistory{}
		s.rolling[device] = rolling
	}
	if continuous && hasGlobal && !reappeared && rawWrittenBytes >= globalRaw && !prevAt.IsZero() && rolling.LastSampleNS == prevAt.UnixNano() {
		rolling.recordInterval(prevAt, now, rawWrittenBytes-globalRaw)
	}
	rolling.LastSampleNS = now.UnixNano()

	if !exists {
		prevDate := localNow.AddDate(0, 0, -1).Format("2006-01-02")
		rec = &DailyIORecord{
			Date:         date,
			LastRawBytes: rawWrittenBytes,
			HasBaseline:  true,
			LastSampleAt: &nowCopy,
			CounterEpoch: epoch,
		}
		// Preserve the historical behavior of the name-only Record API.
		// Identified counters cannot attribute a midnight-crossing delta to either day.
		if pr, ok := byDate[prevDate]; epoch == nil && continuous && ok && (pr.HasBaseline || pr.LastRawBytes > 0) {
			refPrev := prevAt
			if refPrev.IsZero() && pr.LastSampleAt != nil {
				refPrev = *pr.LastSampleAt
			}
			if !refPrev.IsZero() && now.After(refPrev) && now.Sub(refPrev) <= 5*time.Minute {
				baseRaw := pr.LastRawBytes
				if hasGlobal {
					baseRaw = globalRaw
				}
				if rawWrittenBytes >= baseRaw {
					rec.WrittenBytes = rawWrittenBytes - baseRaw
				} else {
					rec.WrittenBytes = rawWrittenBytes
				}
				stepSecs := int64(math.Round(now.Sub(refPrev).Seconds()))
				if stepSecs < 1 && dtSec > 0 && dtSec < 3600 {
					stepSecs = int64(math.Round(dtSec))
				}
				if stepSecs == 0 && rec.WrittenBytes > 0 {
					stepSecs = 1
				}
				if stepSecs > 86400 {
					stepSecs = 86400
				}
				rec.TrackedSecs = stepSecs
			}
		}
		byDate[date] = rec
		s.lastRaw[device] = rawWrittenBytes
		s.hasLastRaw[device] = true
		s.lastSampleAt[device] = now
		s.lastEpoch[device] = epoch
		s.dirty = true
		s.maybeFlushLocked(now)
		return
	}

	hasBase := rec.HasBaseline || rec.LastRawBytes > 0 || hasGlobal
	baseRaw := rec.LastRawBytes
	if hasGlobal {
		baseRaw = globalRaw
	}
	if !hasBase || !continuous {
		rec.LastRawBytes = rawWrittenBytes
		rec.HasBaseline = true
		rec.LastSampleAt = &nowCopy
		rec.CounterEpoch = epoch
		s.lastRaw[device] = rawWrittenBytes
		s.hasLastRaw[device] = true
		s.lastSampleAt[device] = now
		s.lastEpoch[device] = epoch
		s.dirty = true
		s.maybeFlushLocked(now)
		return
	}

	var deltaBytes uint64
	if rawWrittenBytes >= baseRaw {
		deltaBytes = rawWrittenBytes - baseRaw
	} else {
		// 宿主机重启导致内核计数器归零
		deltaBytes = rawWrittenBytes
	}

	refAt := prevAt
	if refAt.IsZero() && rec.LastSampleAt != nil {
		refAt = *rec.LastSampleAt
	}

	var addSecs int64
	validInterval := false
	if !refAt.IsZero() {
		if now.After(refAt) {
			elapsed := now.Sub(refAt).Seconds()
			if elapsed >= 3600 {
				// 当日容器重启、长时间休眠或热插拔盘重连（>= 1h）：必须按该设备真实经过秒数补齐，绝不沿用全局短 dtSec
				if elapsed < 86400 && refAt.Local().Format("2006-01-02") == date {
					addSecs = int64(math.Round(elapsed))
					validInterval = true
				}
			} else if elapsed > 0 {
				validInterval = true
				step := elapsed
				if epoch == nil && dtSec > elapsed && dtSec < 3600 {
					step = dtSec
				}
				addSecs = int64(math.Round(step))
				if addSecs == 0 && deltaBytes > 0 {
					addSecs = 1
				}
			}
		}
	}
	if epoch != nil && validInterval {
		wallGap := now.Round(0).Sub(refAt.Round(0))
		clockOffset := now.Sub(refAt) - wallGap
		validInterval = refAt.Local().Format("2006-01-02") == date && wallGap > 0 && clockOffset > -time.Second && clockOffset < time.Second
		if !validInterval {
			addSecs = 0
		}
	}
	// 无历史时间戳 refAt（例如从 v0.3.x 升级首帧或新发现热插拔盘）时保持 validInterval=false，
	// 丢弃离线期间未知时长的累计增量并重新建立带时间戳的新基线，防止把几小时离线写入塞进 2 秒窗口。

	// 严格不变量：若未能配对到有效经过时长（如 NTP 倒拨、无时间戳的旧记录停机恢复或跨日断档），
	// 仅刷新基线，绝不把未计时期间的累计写入强行加进 WrittenBytes 导致速率畸高。
	if !validInterval {
		deltaBytes = 0
	}

	if rec.TrackedSecs <= 0 && addSecs > 0 {
		// Older records can contain writes without a sampling duration.
		rec.UntimedBytes = rec.WrittenBytes
	}
	rec.WrittenBytes += deltaBytes
	rec.LastRawBytes = rawWrittenBytes
	rec.HasBaseline = true
	rec.LastSampleAt = &nowCopy
	rec.CounterEpoch = epoch
	if addSecs > 0 {
		rec.TrackedSecs += addSecs
		limit := int64(86400)
		if epoch != nil {
			midnight := time.Date(localNow.Year(), localNow.Month(), localNow.Day(), 0, 0, 0, 0, localNow.Location())
			limit = int64(midnight.AddDate(0, 0, 1).Sub(midnight).Seconds())
		}
		rec.TrackedSecs = min(rec.TrackedSecs, limit)
	}

	s.lastRaw[device] = rawWrittenBytes
	s.hasLastRaw[device] = true
	s.lastSampleAt[device] = now
	s.lastEpoch[device] = epoch
	s.dirty = true
	s.maybeFlushLocked(now)
}

func (h *rollingIOHistory) recordInterval(start, end time.Time, writtenBytes uint64) {
	startNS, endNS := start.UnixNano(), end.UnixNano()
	wallElapsed := time.Duration(endNS - startNS)
	elapsed := end.Sub(start)
	// The online sampler runs every 2–10 seconds. A longer gap can still
	// inform today's counter total without counting as rolling coverage.
	if wallElapsed <= 0 || elapsed <= 0 || wallElapsed > rollingIOBucketSize || elapsed > rollingIOBucketSize {
		return
	}
	trackedNS := int64(min(wallElapsed, elapsed))
	minute := int64(rollingIOBucketSize)
	if n := len(h.Buckets); n > 0 {
		last := &h.Buckets[n-1]
		if startNS < last.EndNS {
			return // A backward clock adjustment would overlap existing coverage.
		}
		if endNS/minute == last.EndNS/minute {
			last.EndNS = endNS
			last.TrackedNS += trackedNS
			last.WrittenBytes += writtenBytes
			return
		}
	}
	h.Buckets = append(h.Buckets, rollingIOBucket{
		StartNS: startNS, EndNS: endNS, TrackedNS: trackedNS, WrittenBytes: writtenBytes,
	})
	if len(h.Buckets) > maxRollingIOBuckets {
		h.Buckets = h.Buckets[1:]
	}
}

func pruneRollingIO(series map[string]*rollingIOHistory, now time.Time) map[string]*rollingIOHistory {
	cutoff := now.Add(-rollingIOWindow).UnixNano()
	pruned := make(map[string]*rollingIOHistory, len(series))
	for device, history := range series {
		if history == nil {
			continue
		}
		first := sort.Search(len(history.Buckets), func(i int) bool {
			return history.Buckets[i].EndNS > cutoff
		})
		first = max(first, len(history.Buckets)-maxRollingIOBuckets)
		copy := *history
		copy.Buckets = history.Buckets[first:]
		if len(copy.Buckets) > 0 || copy.LastSampleNS > cutoff {
			pruned[device] = &copy
		}
	}
	return pruned
}

func (h *rollingIOHistory) totals(now time.Time) (uint64, int64) {
	if h == nil {
		return 0, 0
	}
	cutoff, nowNS := now.Add(-rollingIOWindow).UnixNano(), now.UnixNano()
	var writtenBytes uint64
	var trackedNS int64
	for _, bucket := range h.Buckets {
		// A counter delta gives no information about when the bytes were
		// written inside its interval. Exclude a whole boundary bucket.
		if bucket.StartNS >= cutoff && bucket.EndNS <= nowNS {
			writtenBytes += bucket.WrittenBytes
			trackedNS += bucket.TrackedNS
		}
	}
	return writtenBytes, trackedNS / int64(time.Second)
}

// SeedDay 用于演示模式或测试写入历史某天的模拟写入数据（仅在无数据时写入）。
func (s *DailyIOStore) SeedDay(device, date string, writtenBytes uint64, trackedSecs int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	byDate, ok := s.data[device]
	if !ok {
		byDate = make(map[string]*DailyIORecord)
		s.data[device] = byDate
	}
	if _, exists := byDate[date]; exists {
		return
	}
	byDate[date] = &DailyIORecord{
		Date:         date,
		WrittenBytes: writtenBytes,
		TrackedSecs:  trackedSecs,
	}
	s.dirty = true
}

// HasDevice 判断设备是否已有任何日写入记录。
func (s *DailyIOStore) HasDevice(device string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if binding := s.bindings[device]; binding.Series != "" {
		device = binding.Series
	}
	return !s.quarantinedSeriesLocked(device) && len(s.data[device]) > 0
}

// Flush 强制将内存状态原子落盘到 daily_io.json。
func (s *DailyIOStore) Flush() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.flushLocked(time.Now())
}

func (s *DailyIOStore) maybeFlushLocked(now time.Time) {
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

func (s *DailyIOStore) flushLocked(now time.Time) error {
	cutoff := now.Local().AddDate(0, 0, -s.retainDays).Format("2006-01-02")
	out := make(map[string][]DailyIORecord, len(s.data))
	nextData := make(map[string]map[string]*DailyIORecord, len(s.data))
	for dev, byDate := range s.data {
		list := make([]DailyIORecord, 0, len(byDate))
		kept := make(map[string]*DailyIORecord, len(byDate))
		for dt, rec := range byDate {
			if dt < cutoff {
				continue
			}
			cp := *rec
			kept[dt] = &cp
			list = append(list, cp)
		}
		sort.Slice(list, func(i, j int) bool { return list[i].Date < list[j].Date })
		if len(list) > 0 {
			out[dev] = list
			nextData[dev] = kept
		}
	}
	nextRolling := pruneRollingIO(s.rolling, now)
	nextBindings := make(map[string]diskHistoryBinding, len(s.bindings))
	for name, binding := range s.bindings {
		if len(nextData[binding.Series]) > 0 || len(nextData[name]) > 0 || nextRolling[binding.Series] != nil {
			nextBindings[name] = binding
		}
	}
	if len(s.legacySnapshot) > 0 {
		// Save the original name-keyed file so a downgrade can restore it.
		legacyPath := fmt.Sprintf("%s.legacy.%d", s.path, time.Now().UnixNano())
		if err := atomicWriteFile(legacyPath, s.legacySnapshot, 0o600); err != nil {
			return err
		}
		s.legacySnapshot = nil
	}
	// Keep the frequent snapshots compact as minute buckets accumulate.
	b, err := json.Marshal(dailyIOFile{
		Version: 1, Series: out, Bindings: nextBindings, Conflicting: s.conflicting, Rolling: nextRolling,
	})
	if err != nil {
		return err
	}
	if err := atomicWriteFile(s.path, b, 0o644); err != nil {
		return err
	}
	// 仅在原子落盘成功后再提交内存裁剪，防止 ENOSPC/EIO 失败时丢失内存态
	s.data = nextData
	s.bindings = nextBindings
	s.rolling = nextRolling
	for dev := range s.lastRaw {
		if _, ok := nextData[dev]; !ok {
			delete(s.lastRaw, dev)
			delete(s.hasLastRaw, dev)
			delete(s.lastSampleAt, dev)
			delete(s.lastEpoch, dev)
		}
	}
	s.dirty = false
	s.lastFlush = now
	return nil
}

// Summary 返回指定设备近 days 天的每日写入柱状图序列、7d/30d 日均及置信度评估。
// 可传入 hist 与 sizeBytes 用于检查是否存在覆盖完整的真实磨损档位跃迁，反推实测每档（10%）可写字节数。
func (s *DailyIOStore) Summary(device string, days int, hist *History, sizeBytes ...int64) DailyIOSummary {
	return s.summaryAt(device, days, time.Now(), hist, sizeBytes...)
}

func (s *DailyIOStore) summaryAt(device string, days int, now time.Time, hist *History, sizeBytes ...int64) DailyIOSummary {
	if days <= 0 {
		days = 30
	}
	localNow := now.Local()
	today := localNow.Format("2006-01-02")

	s.mu.Lock()
	binding := s.bindings[device]
	key := device
	if binding.Series != "" {
		key = binding.Series
	}
	if s.quarantinedSeriesLocked(key) {
		key = ""
	}
	byDate := s.data[key]
	copied := make(map[string]DailyIORecord, len(byDate))
	for k, v := range byDate {
		copied[k] = *v
	}
	rollingBytes, rollingSeconds := s.rolling[key].totals(now)
	s.mu.Unlock()

	points := make([]DailyIOPoint, 0, days)
	var winTrackedSecs int64
	for i := days - 1; i >= 0; i-- {
		d := localNow.AddDate(0, 0, -i).Format("2006-01-02")
		pt := DailyIOPoint{Date: d}
		if rec, ok := copied[d]; ok {
			measured := rec.measuredBytes()
			pt.WrittenBytes = rec.WrittenBytes
			pt.UntimedBytes = rec.WrittenBytes - measured
			pt.TrackedSecs = rec.TrackedSecs
			if rec.TrackedSecs > 0 {
				winTrackedSecs += rec.TrackedSecs
				pt.AvgBps = float64(measured) / float64(rec.TrackedSecs)
			}
		}
		points = append(points, pt)
	}

	todayRecord := copied[today]

	// 置信度窗口与近 30 天滚动日均保持同口径，避免“两个月前采过 10 天、停机 40 天刚重启 30 秒”仍误报可信度高
	var recentCalDays int
	var recentTrackedSecs int64
	for i := 0; i < 30; i++ {
		d := localNow.AddDate(0, 0, -i).Format("2006-01-02")
		if rec, ok := copied[d]; ok && rec.TrackedSecs > 0 {
			recentCalDays++
			recentTrackedSecs += rec.TrackedSecs
		}
	}

	// 按真实累计监测时长（满 24 小时计 1 天）折算有效天数，
	// 防止晚间部署跨午夜（如 22:30 到次日 01:45，实际仅 3.25 小时）被误算成「已测 2 天 / 可信度中」，
	// 同时将 TrackedDays/TrackedSeconds 严格锚定在当前查询窗口 days 内（30 天查询与置信度口径 100% 一致）。
	winEffectiveDays := int(winTrackedSecs / 86400)
	recentEffectiveDays := int(recentTrackedSecs / 86400)

	avg7, spike7 := computeRollingDailyAvgDetailed(copied, localNow, 7)
	avg30, spike30 := computeRollingDailyAvgDetailed(copied, localNow, 30)

	// 根据近 30 天真实有效监测时长分级选择稳定日均基准，并评估置信度：
	// - 累计 < 24h 或尚无有效日均（即使跨越自然日）：低可信度（冷启动，显示精确小时/分钟）
	// - 累计满 1~6 天：中可信度（优先近 7 天抗尖峰日均）
	// - 累计满 >= 7 天（或跨 >=7 个自然日且累计 >= 5×24h）：高可信度（优先近 30 天抗尖峰稳健日均）
	var stable float64
	var spikeFiltered int
	var conf, confLabel, basis string

	switch {
	case recentEffectiveDays >= 7 || (recentCalDays >= 7 && recentTrackedSecs >= 5*86400):
		dispDays := recentEffectiveDays
		if dispDays < 1 {
			dispDays = recentCalDays
		}
		stable = avg30
		spikeFiltered = spike30
		if stable <= 0 {
			stable = avg7
			spikeFiltered = spike7
		}
		conf = "high"
		if stable <= 0 {
			confLabel = fmt.Sprintf("长期静默（近 30 天已测 %d 天 · 可信度高）", dispDays)
			basis = "长期静默待命（近 30 天写入极低）"
		} else {
			confLabel = fmt.Sprintf("长期稳定（近 30 天已测 %d 天 · 可信度高）", dispDays)
			if dispDays >= 30 {
				basis = "基于近 30 天稳健日均写入量"
			} else {
				basis = fmt.Sprintf("基于近 %d 天稳健日均写入量", dispDays)
			}
		}
	case recentEffectiveDays >= 1:
		stable = avg7
		spikeFiltered = spike7
		if stable <= 0 {
			stable = avg30
			spikeFiltered = spike30
		}
		conf = "medium"
		if stable <= 0 {
			confLabel = fmt.Sprintf("持续静默（已测 %d 天 · 可信度中）", recentEffectiveDays)
			basis = fmt.Sprintf("已连续监测 %d 天，写入量接近 0", recentEffectiveDays)
		} else {
			confLabel = fmt.Sprintf("中期校准中（已测 %d 天 · 可信度中）", recentEffectiveDays)
			if recentEffectiveDays == 1 {
				basis = "基于已测满 1 天累计日均写入"
			} else {
				basis = fmt.Sprintf("基于近 %d 天稳健日均写入", recentEffectiveDays)
			}
		}
	default:
		stable = avg7
		spikeFiltered = spike7
		if stable <= 0 {
			stable = avg30
			spikeFiltered = spike30
		}
		hours := float64(recentTrackedSecs) / 3600.0
		conf = "low"
		if hours >= 1 {
			confLabel = fmt.Sprintf("样本积累中（已测 %.1f 小时 · 可信度低）", hours)
		} else if recentTrackedSecs > 0 {
			confLabel = fmt.Sprintf("刚启动采样（已测 %d 分钟 · 可信度低）", int(math.Max(1, float64(recentTrackedSecs)/60.0)))
		} else {
			confLabel = "等待写入采样（可信度低）"
		}
		basis = "样本不足 24 小时，按已测时段折算日均"
	}

	sum := DailyIOSummary{
		Device:                   device,
		Days:                     points,
		TrackedDays:              winEffectiveDays,
		TrackedSeconds:           winTrackedSecs,
		TodayWrittenBytes:        todayRecord.WrittenBytes,
		TodayMeasuredBytes:       todayRecord.measuredBytes(),
		TodayTrackedSeconds:      todayRecord.TrackedSecs,
		Rolling24hWrittenBytes:   rollingBytes,
		Rolling24hTrackedSeconds: rollingSeconds,
		AvgDailyBytes7d:          avg7,
		AvgDailyBytes30d:         avg30,
		StableDailyBytes:         stable,
		Confidence:               conf,
		ConfidenceLabel:          confLabel,
		BasisLabel:               basis,
		SpikeFilteredDays:        spikeFiltered,
	}

	// 若长期监测中实际观测到覆盖完整的 eMMC 寿命档位（1~10 档）真实跃迁，反推每 10% 磨损的实测写入字节。
	if hist != nil {
		var devSize int64
		if len(sizeBytes) > 0 {
			devSize = sizeBytes[0]
		}
		if tierBytes, note := calibrateTierBytes(device, copied, hist, devSize, binding.WearSince); tierBytes > 0 {
			sum.CalibratedTierBytes = tierBytes
			sum.CalibratedNote = note
		}
	}

	return sum
}

// computeRollingDailyAvg 计算过去 windowDays 天的抗尖峰稳健日均写入字节数（兼容单测签名）。
func computeRollingDailyAvg(byDate map[string]DailyIORecord, now time.Time, windowDays int) float64 {
	avg, _ := computeRollingDailyAvgDetailed(byDate, now, windowDays)
	return avg
}

func medianSorted(sorted []float64) float64 {
	n := len(sorted)
	if n == 0 {
		return 0
	}
	if n%2 == 1 {
		return sorted[n/2]
	}
	return (sorted[n/2-1] + sorted[n/2]) / 2.0
}

// computeRollingDailyAvgDetailed 计算过去 windowDays 天的稳健日均写入字节数与被平滑削峰的异常高写天数：
// - 完整历史日 >= 3 天时，以中位数为锚点对超过 max(3×中位数, 中位数+15GB) 的单日异常尖峰（如系统 OTA 更新、一次性镜像迁移）自动 Winsorize 削峰至 2×中位数；
// - 完整历史日 >= 7 天时，若未触发削峰仍维持原轻度去最高 1 天策略，兼顾长期稳定性；
// - 完整历史日 1~6 天时，若今日突发写入远超历史常态（> 3×历史日均且高出 >15GB），对今日突发部分削峰后再合并，防止次日系统更新把预测瞬间拉崩。
func computeRollingDailyAvgDetailed(byDate map[string]DailyIORecord, now time.Time, windowDays int) (float64, int) {
	const spikeMinDeltaBytes = 15.0 * 1024 * 1024 * 1024 // 至少比常态多出 15 GiB 才视为系统更新/大文件尖峰
	localNow := now.Local()
	var fullDays []float64
	var totalBytes float64
	var totalSecs int64
	var todayBytes float64
	var todaySecs int64

	for i := 0; i < windowDays; i++ {
		d := localNow.AddDate(0, 0, -i).Format("2006-01-02")
		rec, ok := byDate[d]
		if !ok || rec.TrackedSecs <= 0 {
			continue
		}
		measured := float64(rec.measuredBytes())
		if i == 0 {
			todayBytes = measured
			todaySecs = rec.TrackedSecs
		}
		if i > 0 && rec.TrackedSecs >= 12*3600 {
			dayEquiv := measured
			if rec.TrackedSecs < 86400 {
				dayEquiv = dayEquiv * (86400.0 / float64(rec.TrackedSecs))
			}
			fullDays = append(fullDays, dayEquiv)
		}
		totalBytes += measured
		totalSecs += rec.TrackedSecs
	}

	if len(fullDays) >= 3 {
		sort.Float64s(fullDays)
		med := medianSorted(fullDays)
		spikeThresh := math.Max(med*3.0, med+spikeMinDeltaBytes)
		filtered := 0
		if len(fullDays) >= 7 {
			// 完整日 >= 7 天：直接剔除超出尖峰阈值的异常高写日（含 med==0 的空闲盘，最多剔除 20% 且至少保留 6 天）；若无极端尖峰仍维持温和去最高 1 天
			maxDrop := len(fullDays) / 5
			if maxDrop < 1 {
				maxDrop = 1
			}
			drop := 0
			for idx := len(fullDays) - 1; idx >= 0 && drop < maxDrop && len(fullDays)-drop > 6; idx-- {
				if fullDays[idx] > spikeThresh {
					drop++
					filtered++
				} else {
					break
				}
			}
			if drop == 0 {
				drop = 1
			}
			trimmed := fullDays[:len(fullDays)-drop]
			var sum float64
			for _, v := range trimmed {
				sum += v
			}
			return sum / float64(len(trimmed)), filtered
		}
		// 3~6 个完整日：将超出阈值的单日尖峰（如系统更新或冷盘单次大备份）平滑截顶至 2×中位数（冷盘 med==0 时截顶至 2 GiB），再与防尖峰后的今日样本加权合并
		const idleSpikeCapBytes = 2 * 1024 * 1024 * 1024.0
		capVal := med * 2.0
		if capVal <= 0 {
			capVal = idleSpikeCapBytes
		}
		for idx, v := range fullDays {
			if v > spikeThresh {
				fullDays[idx] = capVal
				filtered++
			}
		}
		var histSum float64
		for _, v := range fullDays {
			histSum += v
		}
		histAvg := histSum / float64(len(fullDays))
		if todaySecs >= 300 {
			todayFrac := math.Min(1.0, float64(todaySecs)/86400.0)
			expectedToday := histAvg * todayFrac
			if todayBytes > math.Max(expectedToday*3.0, expectedToday+spikeMinDeltaBytes) {
				cappedToday := expectedToday * 2.0
				if cappedToday <= 0 {
					cappedToday = idleSpikeCapBytes * todayFrac
				}
				todayBytes = cappedToday
				filtered++
			}
			return (histSum + todayBytes) / (float64(len(fullDays)) + todayFrac), filtered
		}
		return histAvg, filtered
	}

	if len(fullDays) > 0 {
		var histSum float64
		for _, v := range fullDays {
			histSum += v
		}
		histAvg := histSum / float64(len(fullDays))
		filtered := 0
		if totalSecs >= 12*3600 {
			const idleSpikeCapBytes = 2 * 1024 * 1024 * 1024.0
			adjTotal := totalBytes
			if todaySecs >= 60 {
				todayFrac := math.Min(1.0, float64(todaySecs)/86400.0)
				expectedToday := histAvg * todayFrac
				if todayBytes > math.Max(expectedToday*3.0, expectedToday+spikeMinDeltaBytes) {
					// 按今日实际监测时长占比等比截顶，杜绝短窗（如刚过午夜 30 分钟 OTA）叠加未缩放全天常数的 10× 畸高放大
					cappedToday := expectedToday * 2.0
					if cappedToday <= 0 {
						cappedToday = idleSpikeCapBytes * todayFrac
					}
					adjTotal = (totalBytes - todayBytes) + cappedToday
					filtered++
				}
			}
			return adjTotal * (86400.0 / float64(totalSecs)), filtered
		}
		return histAvg, filtered
	}

	// 尚无完整历史日：至少积累满 60 秒真实采样间隔才做日均折算
	if totalSecs >= 60 {
		return totalBytes * (86400.0 / float64(totalSecs)), 0
	}
	return 0, 0
}

// validWorstLifeTime 仅在 JEDEC 合法有效区间 [1, 11] 内取较差通道，防止 0x0b 0xff 这类保留值污染历史聚合与校准。
func validWorstLifeTime(a, b int) int {
	best := 0
	if a >= 1 && a <= 11 && a > best {
		best = a
	}
	if b >= 1 && b <= 11 && b > best {
		best = b
	}
	return best
}

// calibrateTierBytes 检查设备历史上是否出现过跨至少 2 个完整档位跃迁（1~10 档）且期间每日写入记录覆盖率 >= 70%，
// 按真实监测秒数对缺失/非完整时段做比例校正，并校验反推结果符合闪存物理合理下界（每 10% 档 >= 10× 标称容量）。
func calibrateTierBytes(device string, byDate map[string]DailyIORecord, hist *History, devSizeBytes int64, wearSince *time.Time) (float64, string) {
	samples := hist.Recent(device, 365*24*time.Hour)
	if len(samples) < 2 {
		return 0, ""
	}
	initialTier := 0
	var monoTiers []int
	firstTierTime := map[int]time.Time{}
	maxObserved := 0
	for _, smp := range samples {
		if wearSince != nil && smp.Time.Before(*wearSince) {
			continue
		}
		tier := validWorstLifeTime(smp.LifeTimeTypA, smp.LifeTimeTypB)
		if tier < 1 || tier > 10 {
			continue
		}
		if initialTier == 0 {
			initialTier = tier
			maxObserved = tier
			firstTierTime[tier] = smp.Time
			continue
		}
		// 严格按时间顺序追踪单调递增的新档位，防止偶发回落毛刺破坏初始档位剔除保护
		if tier > maxObserved {
			maxObserved = tier
			firstTierTime[tier] = smp.Time
			monoTiers = append(monoTiers, tier)
		}
	}
	// 除初始档位外至少再观测到 2 个更高档位（即至少跨过 1 个完整 10% 区间）
	if len(monoTiers) < 2 {
		return 0, ""
	}
	lo, hi := monoTiers[0], monoTiers[len(monoTiers)-1]
	tLoExact, tHiExact := firstTierTime[lo], firstTierTime[hi]
	if hi <= lo || !tHiExact.After(tLoExact) {
		return 0, ""
	}
	spanSecs := tHiExact.Sub(tLoExact).Seconds()
	if spanSecs < 7*86400 {
		return 0, ""
	}

	// 采用左开右闭区间 (dLo, dHi] 避免两端日同时整天计入造成 +1 天系统偏差
	dLo := tLoExact.Local().Format("2006-01-02")
	dHi := tHiExact.Local().Format("2006-01-02")
	var sumBytes uint64
	var sumTrackedSecs int64
	var coveredDays int
	for d, rec := range byDate {
		if d > dLo && d <= dHi && rec.TrackedSecs > 0 {
			sumBytes += rec.measuredBytes()
			sumTrackedSecs += rec.TrackedSecs
			if rec.TrackedSecs >= 12*3600 {
				coveredDays++
			}
		}
	}
	coverage := float64(sumTrackedSecs) / spanSecs
	if coveredDays < 7 || coverage < 0.70 {
		return 0, ""
	}
	// 对期间缺采/过覆盖时段统一按实际覆盖率对称校准，避免低覆盖低估或跨日边界高估
	scaledBytes := float64(sumBytes) / coverage
	bytesPerTier := scaledBytes / float64(hi-lo)
	minPlausible := float64(100 * 1024 * 1024)
	if devSizeBytes > 0 {
		// 物理合理下界：总耐写至少 100× 标称容量（每 10% 档位至少 10× 容量）
		minPlausible = float64(devSizeBytes) * 10
	}
	if bytesPerTier < minPlausible {
		return 0, ""
	}
	note := fmt.Sprintf("已按实测磨损校准（第 %d→%d 档，实测 %d 天）", lo, hi, coveredDays)
	return bytesPerTier, note
}
