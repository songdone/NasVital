// Package containertraffic samples independent Docker network counters and stores measured deltas.
package containertraffic

import (
	"context"
	"fmt"
	"log"
	"maps"
	"math"
	"sort"
	"sync"
	"time"
)

const (
	pollInterval = 5 * time.Minute
	pollTimeout  = 20 * time.Second
	maxGap       = pollInterval + 2*pollTimeout
	historySpan  = 30 * 24 * time.Hour
)

// Report describes bytes measured at Docker interfaces, including container-local and LAN traffic.
type Report struct {
	Period          string     `json:"period"`
	Enabled         bool       `json:"enabled"`
	Demo            bool       `json:"demo"`
	Status          string     `json:"status"`
	Rows            []Row      `json:"rows"`
	Excluded        []Excluded `json:"excluded"`
	BoundarySkipped bool       `json:"boundary_skipped,omitempty"`
}

type Row struct {
	Name           string `json:"name"`
	RXBytes        uint64 `json:"rx_bytes"`
	TXBytes        uint64 `json:"tx_bytes"`
	TrackedSeconds int64  `json:"tracked_seconds"`
}

type Excluded struct {
	Name   string `json:"name"`
	Reason string `json:"reason"`
}

type delta struct {
	ID    string `json:"i,omitempty"`
	Name  string `json:"n"`
	Start int64  `json:"s"`
	End   int64  `json:"e"`
	RX    uint64 `json:"r"`
	TX    uint64 `json:"t"`
}

type Sampler struct {
	docker *dockerReader
	demo   bool
	dir    string

	mu       sync.RWMutex
	status   string
	excluded []Excluded
	history  history
}

// New sets up collection only when an explicit socket path is provided. Demo never opens a socket or history file.
func New(socket, dataDir string, demo bool) *Sampler {
	s := &Sampler{demo: demo, status: "disabled"}
	if demo {
		s.status = "demo"
	} else if socket != "" {
		s.docker = newDockerReader(socket)
		s.dir = historyDir(dataDir)
		s.status = "collecting"
	}
	return s
}

func (s *Sampler) CollectsDocker() bool { return s.docker != nil }

// Run owns one bounded poll at a time and discards baselines when observations are missed.
func (s *Sampler) Run(ctx context.Context) {
	if !s.CollectsDocker() {
		return
	}
	defer s.docker.client.CloseIdleConnections()
	now := time.Now()
	previous := make(map[string]observation)
	days, loadErr := loadHistory(s.dir, now)
	if loadErr != nil {
		log.Printf("读取容器流量历史失败：%v", loadErr)
	}
	s.mu.Lock()
	s.history = days
	s.mu.Unlock()
	latestEnds := days.coverageEnds()
	var lastPruneDay string
	var lastPollError string
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()
	for ctx.Err() == nil {
		pollCtx, cancel := context.WithTimeout(ctx, pollTimeout)
		samples, excluded, err := s.docker.collect(pollCtx)
		cancel()
		if ctx.Err() != nil {
			return
		}
		now = time.Now()
		status := "ok"
		if err != nil {
			status = "unavailable"
			if err.Error() != lastPollError {
				log.Printf("读取 Docker 容器流量失败：%v", err)
				lastPollError = err.Error()
			}
		} else {
			lastPollError = ""
			for _, item := range excluded {
				if item.Reason == "stats_unavailable" {
					status = "partial"
					break
				}
			}
		}
		var records []delta
		next := make(map[string]observation, len(samples))
		for _, sample := range samples {
			id := sample.container.ID
			if record, ok := measure(previous[id], sample); ok && latestEnds.accept(record) {
				records = append(records, record)
			}
			next[id] = sample
		}
		previous = next

		pruneDay := dayKey(now.Unix())
		if pruneDay != lastPruneDay {
			latestEnds.prune(now.Add(-historySpan).UTC().Truncate(dayLength).Unix())
			if pruneErr := pruneHistory(s.dir, now); pruneErr != nil {
				log.Printf("清理容器流量历史失败：%v", pruneErr)
			} else {
				lastPruneDay = pruneDay
			}
		}
		// Publish only persisted deltas, so a failed write cannot make displayed totals disappear after restart.
		persisted, writeErr := appendHistory(s.dir, records)
		if writeErr != nil {
			log.Printf("保存容器流量历史失败：%v", writeErr)
		}
		if status == "ok" && (loadErr != nil || writeErr != nil) {
			status = "partial"
		}
		sort.Slice(excluded, func(i, j int) bool { return excluded[i].Name < excluded[j].Name })
		s.mu.Lock()
		for _, record := range persisted {
			s.history.add(record)
		}
		s.history.prune(now)
		s.status, s.excluded = status, excluded
		s.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func sameGeneration(before, after container) bool {
	return before.ID != "" && before.ID == after.ID && before.HostConfig == after.HostConfig &&
		before.State.StartedAt.Equal(after.State.StartedAt) && before.NetworkSettings.SandboxID == after.NetworkSettings.SandboxID &&
		maps.Equal(before.NetworkSettings.Networks, after.NetworkSettings.Networks)
}

func measure(before, after observation) (delta, bool) {
	seconds := after.at.Unix() - before.at.Unix()
	wallElapsed := after.at.Round(0).Sub(before.at.Round(0))
	clockAdjustment := after.at.Sub(before.at) - wallElapsed
	if seconds <= 0 || seconds > int64(maxGap/time.Second) ||
		clockAdjustment > 2*time.Second || clockAdjustment < -2*time.Second || !sameGeneration(before.container, after.container) ||
		len(before.interfaces) == 0 || len(before.interfaces) != len(after.interfaces) {
		return delta{}, false
	}
	record := delta{ID: after.container.ID, Name: after.container.Name, Start: before.at.Unix(), End: after.at.Unix()}
	for name, counters := range after.interfaces {
		prev, ok := before.interfaces[name]
		if !ok || counters.rx < prev.rx || counters.tx < prev.tx {
			return delta{}, false
		}
		rx, tx := counters.rx-prev.rx, counters.tx-prev.tx
		if math.MaxUint64-record.RX < rx || math.MaxUint64-record.TX < tx {
			return delta{}, false
		}
		record.RX += rx
		record.TX += tx
	}
	return record, true
}

func (s *Sampler) Report(period string, now time.Time) (Report, error) {
	start, err := periodStart(period, now)
	if err != nil {
		return Report{}, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	report := Report{
		Period: period, Enabled: s.demo || s.CollectsDocker(), Demo: s.demo, Status: s.status,
		Rows: []Row{}, Excluded: append([]Excluded{}, s.excluded...),
	}
	if s.demo {
		report.Rows, report.Excluded = demoTraffic(now.Unix() - start.Unix())
	} else if s.CollectsDocker() {
		report.Rows, report.BoundarySkipped = s.history.rows(start.Unix(), now.Unix())
	}
	return report, nil
}

func periodStart(period string, now time.Time) (time.Time, error) {
	switch period {
	case "today":
		year, month, day := now.Date()
		return time.Date(year, month, day, 0, 0, 0, 0, now.Location()), nil
	case "24h":
		return now.Add(-24 * time.Hour), nil
	case "7d":
		return now.Add(-7 * 24 * time.Hour), nil
	case "30d":
		return now.Add(-historySpan), nil
	default:
		return time.Time{}, fmt.Errorf("period must be today, 24h, 7d, or 30d")
	}
}

func demoTraffic(seconds int64) ([]Row, []Excluded) {
	rows := []Row{}
	for _, mock := range []struct {
		name   string
		rx, tx uint64
		maxAge time.Duration
	}{
		{"jellyfin", 5220, 51357, 30 * 24 * time.Hour},
		{"immich-server", 19908, 15380, 21 * 24 * time.Hour},
		{"syncthing", 10698, 7484, 30 * 24 * time.Hour},
		{"nginx", 1686, 4251, 18 * 24 * time.Hour},
	} {
		tracked := min(seconds, int64(mock.maxAge/time.Second))
		if tracked > 0 {
			rows = append(rows, Row{mock.name, uint64(tracked) * mock.rx, uint64(tracked) * mock.tx, tracked})
		}
	}
	return rows, []Excluded{{"media-discovery", "host_network"}, {"vpn-gateway", "shared_network"}, {"downloads", "shared_network"}}
}
