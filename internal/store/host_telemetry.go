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

	"emmcguard/internal/health"
)

const (
	hostHistoryCell      = 5 * time.Minute
	hostHistoryRetention = 30 * 24 * time.Hour
	hostDateFormat       = "2006-01-02"
)

// HostHistoryMetrics pairs numeric values with their independent observed coverage.
// Percentages are null when the corresponding metric has no observations.
type HostHistoryMetrics struct {
	CPUAvg         *float64 `json:"cpu_avg"`
	CPUPeak        *float64 `json:"cpu_peak"`
	UserAvg        *float64 `json:"user_avg"`
	UserPeak       *float64 `json:"user_peak"`
	IOWaitAvg      *float64 `json:"iowait_avg"`
	IOWaitPeak     *float64 `json:"iowait_peak"`
	MemAvg         *float64 `json:"mem_avg"`
	MemPeak        *float64 `json:"mem_peak"`
	CPUSeconds     float64  `json:"cpu_seconds"`
	MemSeconds     float64  `json:"mem_seconds"`
	NetworkSeconds float64  `json:"network_seconds"`
	RxBytes        uint64   `json:"rx_bytes"`
	TxBytes        uint64   `json:"tx_bytes"`
}

type HostHistoryBucket struct {
	StartedAt time.Time `json:"started_at"`
	EndedAt   time.Time `json:"ended_at"`
	HostHistoryMetrics
}

type HostHistoryReport struct {
	Period                 string              `json:"period"`
	StartedAt              time.Time           `json:"started_at"`
	EndedAt                time.Time           `json:"ended_at"`
	Demo                   bool                `json:"demo"`
	Summary                HostHistoryMetrics  `json:"summary"`
	Buckets                []HostHistoryBucket `json:"buckets"`
	BucketPrecisionSeconds int                 `json:"bucket_precision_seconds,omitempty"`
}

type hostCPUTotals struct {
	CPUSeconds  float64 `json:"cs,omitempty"`
	TotalTicks  uint64  `json:"ct,omitempty"`
	BusyTicks   uint64  `json:"cb,omitempty"`
	UserTicks   uint64  `json:"cu,omitempty"`
	IOWaitTicks uint64  `json:"ci,omitempty"`
	CPUPeak     float64 `json:"cp,omitempty"`
	UserPeak    float64 `json:"up,omitempty"`
	IOWaitPeak  float64 `json:"ip,omitempty"`
}

type hostMemoryTotals struct {
	MemSeconds  float64 `json:"ms,omitempty"`
	MemIntegral float64 `json:"mi,omitempty"`
	MemPeak     float64 `json:"mp,omitempty"`
}

type hostNetworkTotals struct {
	NetworkSeconds float64 `json:"ns,omitempty"`
	RxBytes        uint64  `json:"rx,omitempty"`
	TxBytes        uint64  `json:"tx,omitempty"`
}

type hostTotals struct {
	hostCPUTotals
	hostMemoryTotals
	hostNetworkTotals
}

func hostPercentage(v float64) *float64 {
	rounded := math.Round(100*min(max(v, 0), 100)) / 100
	return &rounded
}

func (a hostTotals) metrics() HostHistoryMetrics {
	result := HostHistoryMetrics{
		CPUSeconds: a.CPUSeconds, MemSeconds: a.MemSeconds, NetworkSeconds: a.NetworkSeconds,
		RxBytes: a.RxBytes, TxBytes: a.TxBytes,
	}
	if a.TotalTicks > 0 {
		result.CPUAvg = hostPercentage(100 * float64(a.BusyTicks) / float64(a.TotalTicks))
		result.UserAvg = hostPercentage(100 * float64(a.UserTicks) / float64(a.TotalTicks))
		result.IOWaitAvg = hostPercentage(100 * float64(a.IOWaitTicks) / float64(a.TotalTicks))
		result.CPUPeak = hostPercentage(a.CPUPeak)
		result.UserPeak = hostPercentage(a.UserPeak)
		result.IOWaitPeak = hostPercentage(a.IOWaitPeak)
	}
	if a.MemSeconds > 0 {
		result.MemAvg = hostPercentage(a.MemIntegral / a.MemSeconds)
		result.MemPeak = hostPercentage(a.MemPeak)
	}
	return result
}

func (a *hostTotals) merge(b hostTotals) {
	a.CPUSeconds += b.CPUSeconds
	a.MemSeconds += b.MemSeconds
	a.NetworkSeconds += b.NetworkSeconds
	a.TotalTicks += b.TotalTicks
	a.BusyTicks += b.BusyTicks
	a.UserTicks += b.UserTicks
	a.IOWaitTicks += b.IOWaitTicks
	a.CPUPeak = max(a.CPUPeak, b.CPUPeak)
	a.UserPeak = max(a.UserPeak, b.UserPeak)
	a.IOWaitPeak = max(a.IOWaitPeak, b.IOWaitPeak)
	a.MemIntegral += b.MemIntegral
	a.MemPeak = max(a.MemPeak, b.MemPeak)
	a.RxBytes += b.RxBytes
	a.TxBytes += b.TxBytes
}

type hostMetric int

const (
	hostCPU hostMetric = iota
	hostMemory
	hostNetwork
	hostMetricCount
)

type hostCoverage struct {
	First int64 `json:"first"`
	Last  int64 `json:"last"`
}

func (r hostCoverage) within(from, to int64) (include, clipped bool) {
	if r.Last <= from || r.First >= to {
		return false, false
	}
	if r.First < from || r.Last > to {
		return false, true
	}
	return true, false
}

// Each complete measurement belongs to the UTC cell in which it ended. The
// coverage bounds let a report omit aggregates spanning a requested cutoff.
type hostHistoryCellData struct {
	Covered [hostMetricCount]hostCoverage `json:"covered"`
	hostTotals
}

func (c hostHistoryCellData) totalsWithin(from, to int64) (hostTotals, bool) {
	values := c.hostTotals
	cpu, clippedCPU := c.Covered[hostCPU].within(from, to)
	if !cpu {
		values.hostCPUTotals = hostCPUTotals{}
	}
	mem, clippedMem := c.Covered[hostMemory].within(from, to)
	if !mem {
		values.hostMemoryTotals = hostMemoryTotals{}
	}
	net, clippedNet := c.Covered[hostNetwork].within(from, to)
	if !net {
		values.hostNetworkTotals = hostNetworkTotals{}
	}
	return values, clippedCPU || clippedMem || clippedNet
}

type hostHistoryDay map[int64]hostHistoryCellData

type HostHistoryStore struct {
	dir string

	mu            sync.RWMutex
	days          map[string]hostHistoryDay
	dirty         map[string]bool
	latestEnds    [hostMetricCount]int64
	pruneDay      time.Time
	pruneBefore   int64
	flushInterval time.Duration
	lastFlush     time.Time
	flushMu       sync.Mutex
}

func OpenHostHistory(dataDir string) (*HostHistoryStore, error) {
	return openHostHistory(dataDir, time.Now())
}

func openHostHistory(dataDir string, now time.Time) (*HostHistoryStore, error) {
	s := &HostHistoryStore{
		dir: filepath.Join(dataDir, "host-telemetry-v2"), days: make(map[string]hostHistoryDay),
		dirty: make(map[string]bool), flushInterval: 5 * time.Minute, lastFlush: now,
	}
	entries, err := os.ReadDir(s.dir)
	if errors.Is(err, os.ErrNotExist) {
		s.prune(now)
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	oldest := now.Add(-hostHistoryRetention).UTC().Format(hostDateFormat)
	for _, entry := range entries {
		name := entry.Name()
		day := strings.TrimSuffix(name, ".json")
		if entry.IsDir() || day == name {
			continue
		}
		date, err := time.Parse(hostDateFormat, day)
		if err != nil || date.Format(hostDateFormat) != day {
			continue
		}
		if day < oldest {
			s.dirty[day] = true
			continue
		}
		path := filepath.Join(s.dir, name)
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		var cells hostHistoryDay
		if err := json.Unmarshal(data, &cells); err != nil {
			backupCorruptFile(path)
			continue
		}
		for key, cell := range cells {
			start := time.Unix(key, 0).UTC()
			if start.Before(date) || !start.Before(date.Add(24*time.Hour)) || !start.Equal(start.Truncate(hostHistoryCell)) {
				delete(cells, key)
				continue
			}
			var valid bool
			for metric, covered := range cell.Covered {
				if covered.Last <= start.UnixNano() || covered.Last > start.Add(hostHistoryCell).UnixNano() ||
					covered.First < start.Add(-health.HostTelemetryMaxGap).UnixNano() || covered.Last <= covered.First {
					cell.Covered[metric] = hostCoverage{}
					continue
				}
				valid = true
				s.latestEnds[metric] = max(s.latestEnds[metric], covered.Last)
			}
			if valid {
				cells[key] = cell
			} else {
				delete(cells, key)
			}
		}
		if len(cells) > 0 {
			s.days[day] = cells
		}
	}
	s.prune(now)
	return s, nil
}

func (s *HostHistoryStore) SetFlushInterval(interval time.Duration) {
	if interval <= 0 {
		interval = 5 * time.Minute
	}
	s.mu.Lock()
	s.flushInterval = interval
	s.mu.Unlock()
}

func (s *HostHistoryStore) prune(now time.Time) {
	today := now.UTC().Truncate(24 * time.Hour)
	if !today.After(s.pruneDay) {
		return
	}
	s.pruneDay = today
	start := today.Add(-hostHistoryRetention)
	s.pruneBefore = start.UnixNano()
	oldest := start.Format(hostDateFormat)
	for day := range s.days {
		if day < oldest {
			delete(s.days, day)
			s.dirty[day] = true
		}
	}
}

// Record adds independent counter and gauge intervals. It never writes to disk.
func (s *HostHistoryStore) Record(sample health.HostTelemetry) {
	latest := sample.CPU.End
	if sample.Memory.End.After(latest) {
		latest = sample.Memory.End
	}
	if sample.Network.End.After(latest) {
		latest = sample.Network.End
	}
	if latest.IsZero() {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.prune(latest)

	cpu := sample.CPU
	if cpu.TotalTicks > 0 {
		s.recordInterval(hostCPU, cpu.HostInterval, hostTotals{hostCPUTotals: hostCPUTotals{
			CPUSeconds: cpu.End.UTC().Sub(cpu.Start.UTC()).Seconds(), TotalTicks: cpu.TotalTicks,
			BusyTicks: cpu.BusyTicks, UserTicks: cpu.UserTicks, IOWaitTicks: cpu.IOWaitTicks,
			CPUPeak:    100 * float64(cpu.BusyTicks) / float64(cpu.TotalTicks),
			UserPeak:   100 * float64(cpu.UserTicks) / float64(cpu.TotalTicks),
			IOWaitPeak: 100 * float64(cpu.IOWaitTicks) / float64(cpu.TotalTicks),
		}})
	}
	mem := sample.Memory
	if mem.UsedPercent >= 0 && mem.UsedPercent <= 100 {
		seconds := mem.End.UTC().Sub(mem.Start.UTC()).Seconds()
		s.recordInterval(hostMemory, mem.HostInterval, hostTotals{hostMemoryTotals: hostMemoryTotals{
			MemSeconds: seconds, MemIntegral: mem.UsedPercent * seconds, MemPeak: mem.UsedPercent,
		}})
	}
	net := sample.Network
	s.recordInterval(hostNetwork, net.HostInterval, hostTotals{hostNetworkTotals: hostNetworkTotals{
		NetworkSeconds: net.End.UTC().Sub(net.Start.UTC()).Seconds(), RxBytes: net.RxBytes, TxBytes: net.TxBytes,
	}})
}

func (s *HostHistoryStore) recordInterval(metric hostMetric, interval health.HostInterval, totals hostTotals) {
	if interval.Start.IsZero() || interval.End.IsZero() {
		return
	}
	first, last := interval.Start.UnixNano(), interval.End.UnixNano()
	if first < s.pruneBefore || last <= first || last-first > int64(health.HostTelemetryMaxGap) || first < s.latestEnds[metric] {
		return
	}
	// Anchor the interval by its end. An interval completing exactly on a
	// boundary belongs to the cell before the boundary.
	cellStart := interval.End.UTC().Add(-time.Nanosecond).Truncate(hostHistoryCell)
	day := cellStart.Format(hostDateFormat)
	if s.days[day] == nil {
		s.days[day] = make(hostHistoryDay)
	}
	key := cellStart.Unix()
	cell := s.days[day][key]
	covered := &cell.Covered[metric]
	if covered.First == 0 {
		covered.First = first
	}
	covered.Last = last
	cell.merge(totals)
	s.days[day][key] = cell
	s.latestEnds[metric] = last
	s.dirty[day] = true
}

func (s *HostHistoryStore) FlushIfDue(now time.Time) error {
	s.mu.RLock()
	due := now.Sub(s.lastFlush) >= s.flushInterval && (len(s.dirty) > 0 || !now.Before(s.pruneDay.Add(24*time.Hour)))
	s.mu.RUnlock()
	if !due {
		return nil
	}
	return s.flush(now)
}

func (s *HostHistoryStore) Flush() error {
	return s.flush(time.Now())
}

func (s *HostHistoryStore) flush(now time.Time) error {
	s.flushMu.Lock()
	defer s.flushMu.Unlock()

	s.mu.Lock()
	s.prune(now)
	s.lastFlush = now
	days := make(map[string]hostHistoryDay, len(s.dirty))
	for day := range s.dirty {
		if cells := s.days[day]; cells != nil {
			copyDay := make(hostHistoryDay, len(cells))
			for key, cell := range cells {
				copyDay[key] = cell
			}
			days[day] = copyDay
		} else {
			days[day] = nil
		}
	}
	clear(s.dirty)
	s.mu.Unlock()

	var result error
	for day, cells := range days {
		if err := s.writeDay(day, cells); err != nil {
			s.mu.Lock()
			s.dirty[day] = true
			s.mu.Unlock()
			result = errors.Join(result, fmt.Errorf("%s: %w", day, err))
		}
	}
	return result
}

func (s *HostHistoryStore) writeDay(day string, cells hostHistoryDay) error {
	path := filepath.Join(s.dir, day+".json")
	if cells == nil {
		err := os.Remove(path)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err == nil {
			fsyncDir(s.dir)
		}
		return err
	}
	data, err := json.Marshal(cells)
	if err != nil {
		return err
	}
	return AtomicWriteFile(path, data, 0o640)
}

func hostHistoryWindow(period string, now time.Time) (time.Time, time.Duration, error) {
	switch period {
	case "today":
		return time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location()), 15 * time.Minute, nil
	case "24h":
		return now.Add(-24 * time.Hour), 15 * time.Minute, nil
	case "7d":
		return now.Add(-7 * 24 * time.Hour), 2 * time.Hour, nil
	case "30d":
		return now.Add(-hostHistoryRetention), 6 * time.Hour, nil
	default:
		return time.Time{}, 0, fmt.Errorf("不支持的历史时间范围 %q", period)
	}
}

func (s *HostHistoryStore) Report(period string, now time.Time) (HostHistoryReport, error) {
	start, width, err := hostHistoryWindow(period, now)
	if err != nil {
		return HostHistoryReport{}, err
	}
	if s != nil {
		s.mu.RLock()
		defer s.mu.RUnlock()
	}
	windowStart, windowEnd := start.UnixNano(), now.UnixNano()
	return buildHostHistoryReport(period, start, now, width, false, func(from, to time.Time) (hostTotals, bool) {
		var aggregate hostTotals
		if s == nil {
			return aggregate, false
		}
		clipped := false
		var dayEnd time.Time
		var cells hostHistoryDay
		for cellStart := from.UTC().Truncate(hostHistoryCell); cellStart.Before(to); cellStart = cellStart.Add(hostHistoryCell) {
			if !cellStart.Before(dayEnd) {
				dayEnd = cellStart.Truncate(24 * time.Hour).Add(24 * time.Hour)
				cells = s.days[cellStart.Format(hostDateFormat)]
			}
			cell, ok := cells[cellStart.Unix()]
			if !ok {
				continue
			}
			values, partial := cell.totalsWithin(windowStart, windowEnd)
			clipped = clipped || partial
			aggregate.merge(values)
		}
		return aggregate, clipped
	}), nil
}

func buildHostHistoryReport(period string, start, end time.Time, width time.Duration, demo bool, summarize func(time.Time, time.Time) (hostTotals, bool)) HostHistoryReport {
	result := HostHistoryReport{
		Period: period, StartedAt: start, EndedAt: end, Demo: demo,
		Buckets: make([]HostHistoryBucket, 0, int(end.Sub(start)/width)+2),
	}
	var summary hostTotals
	for binStart := start.Truncate(width); binStart.Before(end); binStart = binStart.Add(width) {
		from, to := binStart, binStart.Add(width)
		if from.Before(start) {
			from = start
		}
		if to.After(end) {
			to = end
		}
		if !to.After(from) {
			continue
		}
		values, clipped := summarize(from, to)
		if clipped {
			result.BucketPrecisionSeconds = int((hostHistoryCell + health.HostTelemetryMaxGap) / time.Second)
		}
		summary.merge(values)
		result.Buckets = append(result.Buckets, HostHistoryBucket{StartedAt: from, EndedAt: to, HostHistoryMetrics: values.metrics()})
	}
	result.Summary = summary.metrics()
	return result
}

func DemoHostHistory(period string, now time.Time) (HostHistoryReport, error) {
	start, width, err := hostHistoryWindow(period, now)
	if err != nil {
		return HostHistoryReport{}, err
	}
	return buildHostHistoryReport(period, start, now, width, true, func(from, to time.Time) (hostTotals, bool) {
		seconds := to.Sub(from).Seconds()
		hours := float64(from.Unix()) / 3600
		cpu := 18 + 9*math.Sin(hours/1.7) + 4*math.Cos(hours/0.7)
		user := cpu * 0.67
		wait := 2 + 1.3*math.Sin(hours/0.85)
		mem := 43 + 6*math.Cos(hours/5.5)
		ticks := uint64(seconds * 10000)
		return hostTotals{
			hostCPUTotals: hostCPUTotals{
				CPUSeconds: seconds, TotalTicks: ticks, BusyTicks: uint64(float64(ticks) * cpu / 100),
				UserTicks: uint64(float64(ticks) * user / 100), IOWaitTicks: uint64(float64(ticks) * wait / 100),
				CPUPeak: cpu + 12, UserPeak: user + 8, IOWaitPeak: wait + 4,
			},
			hostMemoryTotals: hostMemoryTotals{MemSeconds: seconds, MemIntegral: seconds * mem, MemPeak: mem + 2},
			hostNetworkTotals: hostNetworkTotals{
				NetworkSeconds: seconds,
				RxBytes:        uint64(seconds * (1300000 + 1100000*math.Sin(hours/2.6))),
				TxBytes:        uint64(seconds * (650000 + 560000*math.Cos(hours/2.3))),
			},
		}, false
	}), nil
}
