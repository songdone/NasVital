package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	blockWriteCell          = 5 * time.Minute
	BlockWriteMaxGap        = 30 * time.Second
	BlockWriteLiveFreshness = 15 * time.Second
	BlockWriteLiveRange     = 4 * time.Minute
)

// BlockWriteInterval contains counter deltas from one pair of samples. A nil
// disk delta means a partition can be measured independently for this interval.
type BlockWriteInterval struct {
	StartedAt, EndedAt time.Time
	DiskBytes          *uint64
	PartitionBytes     map[string]uint64
	UnsafeShares       bool
}

type BlockWriteMetrics struct {
	WrittenBytes   uint64  `json:"written_bytes"`
	TrackedSeconds float64 `json:"tracked_seconds"`
	WriteBPS       float64 `json:"write_bps"`
	RateAvailable  bool    `json:"rate_available"`
}

type BlockWritePoint struct {
	StartedAt      time.Time `json:"started_at"`
	EndedAt        time.Time `json:"ended_at"`
	WrittenBytes   uint64    `json:"written_bytes"`
	TrackedSeconds float64   `json:"tracked_seconds"`
	WriteBPS       *float64  `json:"write_bps,omitempty"`
}

type BlockWriteDisk struct {
	BlockWriteMetrics
	Points []BlockWritePoint `json:"points"`
}

type BlockWritePartition struct {
	Key        string `json:"-"`
	Device     string `json:"device"`
	MountPoint string `json:"mount_point"`
	BlockWriteMetrics
}

type BlockWriteQuickMetric struct {
	WrittenBytes   uint64  `json:"written_bytes"`
	TrackedSeconds float64 `json:"tracked_seconds"`
}

type BlockWriteQuick struct {
	Today      BlockWriteQuickMetric `json:"today"`
	Rolling24h BlockWriteQuickMetric `json:"24h"`
}

type BlockWriteReport struct {
	Device                 string                `json:"device"`
	Period                 string                `json:"period"`
	Demo                   bool                  `json:"demo"`
	StartedAt              time.Time             `json:"started_at"`
	EndedAt                time.Time             `json:"ended_at"`
	BucketPrecisionSeconds int                   `json:"bucket_precision_seconds,omitempty"`
	Disk                   BlockWriteDisk        `json:"disk"`
	Partitions             []BlockWritePartition `json:"partitions"`
	PartitionComparable    bool                  `json:"partition_comparable"`
	Quick                  BlockWriteQuick       `json:"quick"`
}

// Each cell keeps whole intervals, assigned by their end, without spreading
// bytes across the cutoff. Common counts exact nanoseconds during which both
// a partition and its whole disk had a valid delta in the same sample pair.
type blockWriteTotals struct {
	First    int64  `json:"f"`
	Last     int64  `json:"l"`
	Observed int64  `json:"o"`
	Bytes    uint64 `json:"b"`
	Common   int64  `json:"c,omitempty"`
	Unsafe   bool   `json:"u,omitempty"`
}

func (t *blockWriteTotals) merge(other blockWriteTotals) {
	if other.Observed == 0 {
		return
	}
	if t.Observed == 0 || other.First < t.First {
		t.First = other.First
	}
	t.Last = max(t.Last, other.Last)
	t.Observed += other.Observed
	t.Bytes += other.Bytes
	t.Common += other.Common
	t.Unsafe = t.Unsafe || other.Unsafe
}

func (t blockWriteTotals) metrics() BlockWriteMetrics {
	seconds := time.Duration(t.Observed).Seconds()
	m := BlockWriteMetrics{WrittenBytes: t.Bytes, TrackedSeconds: seconds, RateAvailable: seconds > 0}
	if m.RateAvailable {
		m.WriteBPS = float64(t.Bytes) / seconds
	}
	return m
}

func (t blockWriteTotals) point(start, end time.Time) BlockWritePoint {
	m := t.metrics()
	p := BlockWritePoint{StartedAt: start, EndedAt: end, WrittenBytes: m.WrittenBytes, TrackedSeconds: m.TrackedSeconds}
	if m.RateAvailable {
		p.WriteBPS = &m.WriteBPS
	}
	return p
}

func (t blockWriteTotals) quick() BlockWriteQuickMetric {
	return BlockWriteQuickMetric{WrittenBytes: t.Bytes, TrackedSeconds: time.Duration(t.Observed).Seconds()}
}

// Series are keyed by whole-disk identity and, for a partition, its geometry.
// A bucket from a former disk can never be read through a reused kernel name.
type blockWriteDay struct {
	Series    map[string]map[int64]blockWriteTotals `json:"series,omitempty"`
	Ambiguous map[string]bool                       `json:"ambiguous,omitempty"`
}

type BlockWriteStore struct {
	dir           string
	mu            sync.RWMutex
	flushMu       sync.Mutex
	days          map[string]*blockWriteDay
	dirty         map[string]bool
	latest        map[string]int64
	ambiguous     map[string]string
	flushInterval time.Duration
	lastFlush     time.Time
}

func OpenBlockWrites(dataDir string) (*BlockWriteStore, error) {
	return openBlockWrites(dataDir, time.Now())
}

func openBlockWrites(dataDir string, now time.Time) (*BlockWriteStore, error) {
	s := &BlockWriteStore{
		dir: filepath.Join(dataDir, "block-writes"), days: make(map[string]*blockWriteDay),
		dirty: make(map[string]bool), latest: make(map[string]int64), ambiguous: make(map[string]string), flushInterval: 5 * time.Minute, lastFlush: now,
	}
	entries, err := os.ReadDir(s.dir)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	oldest := now.Add(-hostHistoryRetention).UTC().Format(hostDateFormat)
	for _, entry := range entries {
		day, ok := strings.CutSuffix(entry.Name(), ".json")
		date, dateErr := time.Parse(hostDateFormat, day)
		if entry.IsDir() || !ok || dateErr != nil || date.Format(hostDateFormat) != day {
			continue
		}
		if day < oldest {
			s.dirty[day] = true
			continue
		}
		path := filepath.Join(s.dir, entry.Name())
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		var bucketDay blockWriteDay
		if err := json.Unmarshal(data, &bucketDay); err != nil {
			backupCorruptFile(path)
			continue
		}
		for key, cells := range bucketDay.Series {
			for bucket, totals := range cells {
				start := time.Unix(bucket, 0).UTC()
				if start.Format(hostDateFormat) != day || !start.Equal(start.Truncate(blockWriteCell)) ||
					totals.Last <= start.UnixNano() || totals.Last > start.Add(blockWriteCell).UnixNano() ||
					totals.First < start.Add(-BlockWriteMaxGap).UnixNano() || totals.First >= totals.Last ||
					totals.Observed <= 0 || totals.Observed > totals.Last-totals.First || totals.Common < 0 || totals.Common > totals.Observed {
					delete(cells, bucket)
					continue
				}
				s.latest[key] = max(s.latest[key], totals.Last)
			}
			if len(cells) == 0 {
				delete(bucketDay.Series, key)
			}
		}
		for identity, ambiguous := range bucketDay.Ambiguous {
			if ambiguous && s.ambiguous[identity] < day {
				s.ambiguous[identity] = day
			}
		}
		if len(bucketDay.Series) > 0 || len(bucketDay.Ambiguous) > 0 {
			s.days[day] = &bucketDay
		}
	}
	return s, nil
}

func (s *BlockWriteStore) SetFlushInterval(interval time.Duration) {
	if interval > 0 {
		s.mu.Lock()
		s.flushInterval = interval
		s.mu.Unlock()
	}
}

// DiskIdentityUsable quarantines a duplicate hardware identifier for as long
// as its ambiguous history can be displayed, including after an app restart.
func (s *BlockWriteStore) DiskIdentityUsable(identity string, duplicate bool, now time.Time) bool {
	if identity == "" {
		return false
	}
	if duplicate {
		day := now.UTC().Format(hostDateFormat)
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.ambiguous[identity] < day {
			bucket := s.getDay(day)
			if bucket.Ambiguous == nil {
				bucket.Ambiguous = make(map[string]bool)
			}
			bucket.Ambiguous[identity] = true
			s.ambiguous[identity] = day
			s.dirty[day] = true
		}
		return false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.ambiguous[identity] == ""
}

func (s *BlockWriteStore) getDay(day string) *blockWriteDay {
	bucket := s.days[day]
	if bucket == nil {
		bucket = &blockWriteDay{}
		s.days[day] = bucket
	}
	return bucket
}

func (s *BlockWriteStore) Record(disk string, interval BlockWriteInterval) {
	if s == nil || disk == "" {
		return
	}
	first, last := interval.StartedAt.UnixNano(), interval.EndedAt.UnixNano()
	if duration := last - first; interval.StartedAt.IsZero() || duration <= 0 || duration > int64(BlockWriteMaxGap) {
		return
	}
	if interval.DiskBytes == nil && len(interval.PartitionBytes) == 0 {
		return
	}
	bucket := interval.EndedAt.Add(-time.Nanosecond).UTC().Truncate(blockWriteCell)
	day, key := bucket.Format(hostDateFormat), bucket.Unix()
	s.mu.Lock()
	defer s.mu.Unlock()
	bucketDay := s.getDay(day)
	if bucketDay.Series == nil {
		bucketDay.Series = make(map[string]map[int64]blockWriteTotals)
	}
	series := bucketDay.Series
	add := func(name string, totals blockWriteTotals) bool {
		if totals.First < s.latest[name] {
			return false
		}
		cells := series[name]
		if cells == nil {
			cells = make(map[int64]blockWriteTotals)
			series[name] = cells
		}
		previous := cells[key]
		if totals.Bytes > math.MaxUint64-previous.Bytes {
			return false
		}
		previous.merge(totals)
		cells[key] = previous
		s.latest[name] = totals.Last
		s.dirty[day] = true
		return true
	}
	totals := blockWriteTotals{First: first, Last: last, Observed: last - first}
	if interval.DiskBytes != nil {
		diskTotals := totals
		diskTotals.Bytes = *interval.DiskBytes
		diskTotals.Unsafe = interval.UnsafeShares
		if add(disk, diskTotals) {
			totals.Common = totals.Observed
		}
	}
	for partition, bytes := range interval.PartitionBytes {
		if partition != "" {
			totals.Bytes = bytes
			add(disk+"/"+partition, totals)
		}
	}
}

func (s *BlockWriteStore) FlushIfDue(now time.Time) error {
	s.mu.RLock()
	due := now.Sub(s.lastFlush) >= s.flushInterval
	s.mu.RUnlock()
	if !due {
		return nil
	}
	return s.flush(now)
}

func (s *BlockWriteStore) Flush() error {
	return s.flush(time.Now())
}

func (s *BlockWriteStore) flush(now time.Time) error {
	s.flushMu.Lock()
	defer s.flushMu.Unlock()

	s.mu.Lock()
	oldest := now.Add(-hostHistoryRetention).UTC().Format(hostDateFormat)
	for day := range s.days {
		if day < oldest {
			delete(s.days, day)
			s.dirty[day] = true
		}
	}
	for identity, day := range s.ambiguous {
		if day < oldest {
			delete(s.ambiguous, identity)
		}
	}
	for key, last := range s.latest {
		if last < now.Add(-hostHistoryRetention-blockWriteCell).UnixNano() {
			delete(s.latest, key)
		}
	}
	s.lastFlush = now
	days := make(map[string][]byte, len(s.dirty))
	var result error
	for day := range s.dirty {
		if s.days[day] != nil {
			data, err := json.Marshal(s.days[day])
			if err != nil {
				result = errors.Join(result, err)
				continue
			}
			days[day] = data
		} else {
			days[day] = nil
		}
		delete(s.dirty, day)
	}
	s.mu.Unlock()
	for day, data := range days {
		path := filepath.Join(s.dir, day+".json")
		var err error
		if data == nil {
			err = os.Remove(path)
			if err == nil {
				fsyncDir(s.dir)
			}
			if errors.Is(err, os.ErrNotExist) {
				err = nil
			}
		} else {
			err = AtomicWriteFile(path, data, 0o640)
		}
		if err != nil {
			s.mu.Lock()
			s.dirty[day] = true
			s.mu.Unlock()
			result = errors.Join(result, fmt.Errorf("%s: %w", day, err))
		}
	}
	return result
}

func WriteWindowBounds(period string, now time.Time) (time.Time, time.Duration, error) {
	if period == "live" {
		return now.Add(-BlockWriteLiveRange), 0, nil
	}
	return hostHistoryWindow(period, now)
}

type blockWriteRange struct {
	start, end time.Time
}

func (r blockWriteRange) includes(c blockWriteTotals) (bool, bool) {
	return (hostCoverage{First: c.First, Last: c.Last}).within(r.start.UnixNano(), r.end.UnixNano())
}

func canCompareBlockWrites(disk blockWriteTotals, partitions []blockWriteTotals, distinct bool) bool {
	if !distinct || len(partitions) == 0 || disk.Bytes == 0 || disk.Unsafe {
		return false
	}
	remaining := disk.Bytes
	for _, p := range partitions {
		if p.Observed != disk.Observed || p.Common != disk.Observed || p.Bytes > remaining {
			return false
		}
		remaining -= p.Bytes
	}
	return true
}

// Rolling24h returns the same whole-disk window used by Report without building chart points.
func (s *BlockWriteStore) Rolling24h(key string, now time.Time) BlockWriteQuickMetric {
	if s == nil || key == "" {
		return BlockWriteQuickMetric{}
	}
	start, _, _ := WriteWindowBounds("24h", now)
	window := blockWriteRange{start, now}
	s.mu.RLock()
	defer s.mu.RUnlock()
	totals, _ := s.totalsWithin(key, key, window, window)
	return totals.quick()
}

func (s *BlockWriteStore) Report(device, key, period string, now time.Time, partitions []BlockWritePartition, distinct bool, live []BlockWriteInterval) (BlockWriteReport, error) {
	start, width, err := WriteWindowBounds(period, now)
	if err != nil {
		return BlockWriteReport{}, err
	}
	if s != nil {
		s.mu.RLock()
		defer s.mu.RUnlock()
	}
	read := func(series string, buckets, window blockWriteRange) (blockWriteTotals, bool) {
		if s == nil || key == "" || series == key+"/" {
			return blockWriteTotals{}, false
		}
		return s.totalsWithin(series, key, buckets, window)
	}
	return buildBlockWriteReport(device, key, period, start, now, width, partitions, distinct, live, read), nil
}

// totalsWithin assigns whole cells to the chart bucket in which they ended.
// Admission always uses the selected window, even when making chart points.
func (s *BlockWriteStore) totalsWithin(key, diskKey string, buckets, window blockWriteRange) (blockWriteTotals, bool) {
	var total blockWriteTotals
	clipped := false
	var dayEnd time.Time
	var cells, diskCells map[int64]blockWriteTotals
	for bucket := buckets.start.UTC().Truncate(blockWriteCell); bucket.Before(buckets.end); bucket = bucket.Add(blockWriteCell) {
		if !bucket.Before(dayEnd) {
			dayEnd = bucket.Truncate(24 * time.Hour).Add(24 * time.Hour)
			day := s.days[bucket.Format(hostDateFormat)]
			cells, diskCells = nil, nil
			if day != nil {
				cells, diskCells = day.Series[key], day.Series[diskKey]
			}
		}
		cell := cells[bucket.Unix()]
		if cell.Observed == 0 {
			continue
		}
		include, partial := window.includes(cell)
		clipped = clipped || partial
		if !include {
			continue
		}
		// A partition can have valid coverage in a boundary cell whose
		// whole-disk aggregate was clipped. Those observations are not common.
		if key != diskKey {
			if diskIncluded, _ := window.includes(diskCells[bucket.Unix()]); !diskIncluded {
				cell.Common = 0
			}
		}
		total.merge(cell)
	}
	return total, clipped
}

func buildBlockWriteReport(device, key, period string, start, now time.Time, width time.Duration, partitions []BlockWritePartition, distinct bool, live []BlockWriteInterval, read func(string, blockWriteRange, blockWriteRange) (blockWriteTotals, bool)) BlockWriteReport {
	r := BlockWriteReport{Device: device, Period: period, StartedAt: start, EndedAt: now,
		Disk: BlockWriteDisk{Points: []BlockWritePoint{}}, Partitions: append([]BlockWritePartition{}, partitions...)}
	partitionTotals := make([]blockWriteTotals, len(partitions))
	window := blockWriteRange{start, now}
	readWindow := func(key string, window blockWriteRange) (blockWriteTotals, bool) {
		return read(key, window, window)
	}
	var disk blockWriteTotals
	if period == "live" {
		disk = r.addLive(live, partitionTotals)
	} else {
		var clipped bool
		disk, clipped = readWindow(key, window)
		for i, part := range partitions {
			if part.Key != "" {
				var partial bool
				partitionTotals[i], partial = readWindow(key+"/"+part.Key, window)
				clipped = clipped || partial
			}
		}
		if clipped {
			r.BucketPrecisionSeconds = int((blockWriteCell + BlockWriteMaxGap) / time.Second)
		}
		for bucket := start.Truncate(width); bucket.Before(now); bucket = bucket.Add(width) {
			from, to := bucket, bucket.Add(width)
			if from.Before(start) {
				from = start
			}
			if to.After(now) {
				to = now
			}
			if from.Before(to) {
				point, _ := read(key, blockWriteRange{from, to}, window)
				r.Disk.Points = append(r.Disk.Points, point.point(from, to))
			}
		}
	}
	r.Disk.BlockWriteMetrics = disk.metrics()
	keys, names := make(map[string]bool), make(map[string]bool)
	for i, totals := range partitionTotals {
		part := &r.Partitions[i]
		part.BlockWriteMetrics = totals.metrics()
		if part.Key == "" || keys[part.Key] || names[part.Device] {
			distinct = false
		}
		keys[part.Key], names[part.Device] = true, true
	}
	r.PartitionComparable = canCompareBlockWrites(disk, partitionTotals, distinct)

	today, _, _ := hostHistoryWindow("today", now)
	rolling, _, _ := hostHistoryWindow("24h", now)
	todayTotals, rollingTotals := disk, disk
	if period != "today" {
		todayTotals, _ = readWindow(key, blockWriteRange{today, now})
	}
	if period != "24h" {
		rollingTotals, _ = readWindow(key, blockWriteRange{rolling, now})
	}
	r.Quick = BlockWriteQuick{Today: todayTotals.quick(), Rolling24h: rollingTotals.quick()}
	return r
}

func (r *BlockWriteReport) addLive(live []BlockWriteInterval, partitions []blockWriteTotals) blockWriteTotals {
	var disk blockWriteTotals
	last := r.StartedAt
	for i, sample := range live {
		if sample.StartedAt.Before(r.StartedAt) || sample.EndedAt.After(r.EndedAt) {
			continue
		}
		totals := blockWriteTotals{Observed: int64(sample.EndedAt.Sub(sample.StartedAt))}
		if sample.DiskBytes != nil {
			if sample.StartedAt.After(last) {
				r.Disk.Points = append(r.Disk.Points, (blockWriteTotals{}).point(last, sample.StartedAt))
			}
			totals.Bytes = *sample.DiskBytes
			totals.Unsafe = sample.UnsafeShares
			r.Disk.Points = append(r.Disk.Points, totals.point(sample.StartedAt, sample.EndedAt))
			last = sample.EndedAt
		}
		if i != len(live)-1 || r.EndedAt.Sub(sample.EndedAt) > BlockWriteLiveFreshness {
			continue
		}
		if sample.DiskBytes != nil {
			disk = totals
			totals.Common = totals.Observed
		}
		for j, part := range r.Partitions {
			if bytes, ok := sample.PartitionBytes[part.Key]; ok {
				totals.Bytes = bytes
				partitions[j] = totals
			}
		}
	}
	if len(r.Disk.Points) != 0 && r.EndedAt.Sub(last) > BlockWriteLiveFreshness {
		r.Disk.Points = append(r.Disk.Points, (blockWriteTotals{}).point(last, r.EndedAt))
	}
	return disk
}
