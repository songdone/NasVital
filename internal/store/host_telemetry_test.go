package store

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"emmcguard/internal/health"
)

func TestHostHistoryWeightsSeparateCoverageAndSurvivesRestart(t *testing.T) {
	day := time.Date(2026, 4, 3, 0, 0, 0, 0, time.UTC)
	now := day.Add(time.Hour)
	dir := t.TempDir()
	store, err := openHostHistory(dir, now)
	if err != nil {
		t.Fatal(err)
	}
	span := func(from, to int) health.HostInterval {
		return health.HostInterval{Start: day.Add(time.Duration(from) * time.Second), End: day.Add(time.Duration(to) * time.Second)}
	}
	store.Record(health.HostTelemetry{
		CPU:     health.HostCPUInterval{HostInterval: span(10, 20), TotalTicks: 200, BusyTicks: 100, UserTicks: 50, IOWaitTicks: 20},
		Memory:  health.HostMemoryInterval{HostInterval: span(0, 10), UsedPercent: 30},
		Network: health.HostNetworkInterval{HostInterval: span(-2, 3), RxBytes: 127, TxBytes: 29},
	})
	store.Record(health.HostTelemetry{
		CPU:    health.HostCPUInterval{HostInterval: span(25, 55), TotalTicks: 300, BusyTicks: 60, UserTicks: 30, IOWaitTicks: 30},
		Memory: health.HostMemoryInterval{HostInterval: span(15, 45), UsedPercent: 50},
	})
	before, err := store.Report("today", now)
	if err != nil {
		t.Fatal(err)
	}
	got := before.Summary
	if got.CPUSeconds != 40 || got.MemSeconds != 40 || got.NetworkSeconds != 0 || got.RxBytes != 0 || got.TxBytes != 0 || before.BucketPrecisionSeconds != 375 {
		t.Fatalf("independent coverage or the omitted midnight interval is incorrect: %+v", got)
	}
	for name, pair := range map[string]struct {
		got  *float64
		want float64
	}{
		"CPU average": {got.CPUAvg, 32}, "CPU peak": {got.CPUPeak, 50},
		"user average": {got.UserAvg, 16}, "user peak": {got.UserPeak, 25},
		"wait average": {got.IOWaitAvg, 10}, "wait peak": {got.IOWaitPeak, 10},
		"memory average": {got.MemAvg, 45}, "memory peak": {got.MemPeak, 50},
	} {
		if pair.got == nil || *pair.got != pair.want {
			t.Errorf("%s should be %v, got %v", name, pair.want, pair.got)
		}
	}
	if len(before.Buckets) != 4 || before.Buckets[1].CPUAvg != nil || before.Buckets[1].MemAvg != nil || before.Buckets[1].NetworkSeconds != 0 {
		t.Fatalf("gaps must retain their chronological bucket: %+v", before.Buckets)
	}
	if err := store.flush(now); err != nil {
		t.Fatal(err)
	}
	reopened, err := openHostHistory(dir, now)
	if err != nil {
		t.Fatal(err)
	}
	after, err := reopened.Report("today", now)
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatalf("history changed after reopen: %v\nbefore %+v\nafter %+v", err, before, after)
	}
	rolling, err := reopened.Report("24h", now)
	if err != nil || rolling.Summary.RxBytes != 127 || rolling.Summary.TxBytes != 29 || rolling.Summary.NetworkSeconds != 5 {
		t.Fatalf("full raw deltas must be conserved across UTC day shards: %+v, %v", rolling.Summary, err)
	}
}

func TestHostHistoryDisclosesEdgeOmissionAndPrunesCleanShards(t *testing.T) {
	day := time.Date(2026, 4, 3, 12, 0, 0, 0, time.UTC)
	dir := t.TempDir()
	store, err := openHostHistory(dir, day)
	if err != nil {
		t.Fatal(err)
	}
	for _, at := range []time.Time{day.Add(20 * time.Second), day.Add(2 * time.Minute), day.Add(6 * time.Minute)} {
		store.Record(health.HostTelemetry{Network: health.HostNetworkInterval{
			HostInterval: health.HostInterval{Start: at, End: at.Add(30 * time.Second)}, RxBytes: 100,
		}})
	}
	end := day.Add(24*time.Hour + time.Minute)
	report, err := store.Report("24h", end)
	if err != nil {
		t.Fatal(err)
	}
	if report.BucketPrecisionSeconds != 375 || report.Summary.NetworkSeconds != 30 || report.Summary.RxBytes != 100 {
		t.Fatalf("mixed edge must be excluded and marked: precision=%d summary=%+v", report.BucketPrecisionSeconds, report.Summary)
	}
	if len(report.Buckets) != 97 || !report.Buckets[0].StartedAt.Equal(end.Add(-24*time.Hour)) || !report.Buckets[96].EndedAt.Equal(end) {
		t.Fatalf("rolling window has unexpected bucket bounds: %+v", report)
	}
	if err := store.flush(end); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "host-telemetry-v2", "2026-04-03.json")
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
	if err := store.FlushIfDue(end.AddDate(0, 0, 31)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expired shard remains after retention sweep: %v", err)
	}
}

func TestHostHistoryRejectsOverlappingClockRewindAfterRestart(t *testing.T) {
	start := time.Date(2026, 4, 3, 12, 14, 50, 0, time.UTC)
	end := start.Add(time.Minute)
	dir := t.TempDir()
	store, err := openHostHistory(dir, end)
	if err != nil {
		t.Fatal(err)
	}
	record := func(store *HostHistoryStore, from, to time.Time, bytes uint64) {
		store.Record(health.HostTelemetry{Network: health.HostNetworkInterval{
			HostInterval: health.HostInterval{Start: from, End: to}, RxBytes: bytes,
		}})
	}
	record(store, start, start.Add(20*time.Second), 51)
	record(store, start.Add(-15*time.Second), start.Add(5*time.Second), 500)
	if err := store.flush(end); err != nil {
		t.Fatal(err)
	}
	rewound, err := openHostHistory(dir, start.Add(-time.Second))
	if err != nil {
		t.Fatal(err)
	}
	record(rewound, start.Add(5*time.Second), start.Add(25*time.Second), 500)
	record(rewound, start.Add(25*time.Second), start.Add(35*time.Second), 23)
	got, err := rewound.Report("today", end)
	if err != nil || got.Summary.RxBytes != 74 || got.Summary.NetworkSeconds != 30 || got.BucketPrecisionSeconds != 0 {
		t.Fatalf("overlap after clock rewind inflated history or broke chart bucket edges: %+v, %v", got.Summary, err)
	}
	last := got.Buckets[len(got.Buckets)-1]
	if last.RxBytes != 74 || last.NetworkSeconds != 30 {
		t.Fatalf("whole measurement crossing a chart boundary should land in its ending bucket: %+v", last)
	}
}

func TestHostHistoryEmptySeriesUsesNullAndDemoIsFlagged(t *testing.T) {
	now := time.Date(2026, 4, 3, 13, 13, 30, 0, time.FixedZone("UTC+8", 8*3600))
	var empty *HostHistoryStore
	real, err := empty.Report("30d", now)
	if err != nil || real.Demo || real.BucketPrecisionSeconds != 0 || len(real.Buckets) != 121 || real.Summary.CPUAvg != nil || real.Summary.MemAvg != nil {
		t.Fatalf("unexpected empty report: %+v, %v", real.Summary, err)
	}
	raw, err := json.Marshal(real.Summary)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	avg, exists := fields["cpu_avg"]
	if !exists || avg != nil || fields["network_seconds"] != float64(0) {
		t.Fatalf("unexpected empty summary JSON: %s", raw)
	}
	demo, err := DemoHostHistory("today", now)
	if err != nil || !demo.Demo || demo.Summary.CPUAvg == nil || demo.Summary.RxBytes == 0 || demo.StartedAt.Hour() != 0 || demo.Summary.NetworkSeconds != now.Sub(demo.StartedAt).Seconds() {
		t.Fatalf("unexpected demo report: %+v, %v", demo.Summary, err)
	}
}
