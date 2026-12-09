package store

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestBlockWriteHistoryAdmitsWholeCellsAndPreservesCoveredTotals(t *testing.T) {
	const disk = "disk:test"
	now := time.Date(2026, 11, 22, 10, 17, 59, 0, time.FixedZone("CST", 8*3600))
	data := t.TempDir()
	s, err := openBlockWrites(data, now)
	if err != nil {
		t.Fatal(err)
	}
	record := func(start time.Time, seconds int, bytes uint64) {
		s.Record(disk, BlockWriteInterval{StartedAt: start, EndedAt: start.Add(time.Duration(seconds) * time.Second), DiskBytes: &bytes})
	}
	cutoff := now.Add(-24 * time.Hour)
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	record(now.Add(-31*24*time.Hour), 2, 10000)
	record(now.Add(-9*24*time.Hour), 2, 1000)
	record(cutoff.Add(-4*time.Second), 8, 100)
	record(cutoff.Add(6*time.Second), 2, 110) // same clipped 5-minute cell
	record(cutoff.Add(10*time.Minute), 2, 200)
	record(midnight.Add(-5*time.Second), 10, 300)
	record(midnight.Add(6*time.Second), 2, 310) // same clipped midnight cell
	record(midnight.Add(11*time.Minute), 2, 400)
	record(midnight.Add(15*time.Minute-2*time.Second), 4, 500) // crosses an interior plot bucket
	record(midnight.Add(15*time.Minute-time.Second), 4, 50000) // overlapping sample must be ignored
	if err := s.flush(now); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(s.dir, now.Add(-31*24*time.Hour).UTC().Format(hostDateFormat)+".json")); !os.IsNotExist(err) {
		t.Fatalf("expired day retained: %v", err)
	}
	s, err = openBlockWrites(data, now)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []struct {
		period  string
		bytes   uint64
		seconds float64
		clipped bool
	}{{"today", 900, 6, true}, {"24h", 1710, 20, true}, {"7d", 1920, 30, false}, {"30d", 2920, 32, false}} {
		r, err := s.Report("sda", disk, want.period, now, nil, true, nil)
		if err != nil || r.Disk.WrittenBytes != want.bytes || r.Disk.TrackedSeconds != want.seconds || (r.BucketPrecisionSeconds > 0) != want.clipped {
			t.Fatalf("%s total = %+v, precision = %d, err = %v, want %+v", want.period, r.Disk.BlockWriteMetrics, r.BucketPrecisionSeconds, err, want)
		}
		if r.Quick.Today.WrittenBytes != 900 || r.Quick.Rolling24h.WrittenBytes != 1710 {
			t.Fatalf("%s used other data for quick totals: %+v", want.period, r.Quick)
		}
		if r.Disk.WriteBPS != float64(want.bytes)/want.seconds || !r.Disk.RateAvailable {
			t.Fatalf("%s computed rate without measured coverage: %+v", want.period, r.Disk.BlockWriteMetrics)
		}
		var sum uint64
		var gaps int
		for _, p := range r.Disk.Points {
			sum += p.WrittenBytes
			if p.WriteBPS == nil {
				gaps++
			}
		}
		if sum != want.bytes || gaps == 0 {
			t.Fatalf("%s chart was inconsistent or concealed gaps: sum=%d, gaps=%d", want.period, sum, gaps)
		}
	}
}

func TestBlockWriteSharesRequireCommonAdmittedIntervals(t *testing.T) {
	now := time.Date(2026, 11, 22, 10, 1, 0, 0, time.UTC)
	cutoff := now.Add(-24 * time.Hour)
	s, err := openBlockWrites(t.TempDir(), now)
	if err != nil {
		t.Fatal(err)
	}
	parts := []BlockWritePartition{{Key: "p1", Device: "sda1"}}
	const disk = "disk:test"
	record := func(start time.Time, diskBytes *uint64, partBytes map[string]uint64) {
		s.Record(disk, BlockWriteInterval{StartedAt: start, EndedAt: start.Add(2 * time.Second), DiskBytes: diskBytes, PartitionBytes: partBytes})
	}
	query := func(period string, parts []BlockWritePartition) BlockWriteReport {
		t.Helper()
		r, err := s.Report("sda", disk, period, now, parts, true, nil)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	twoKiB := uint64(2048)
	record(cutoff.Add(-3*time.Second), &twoKiB, nil)
	record(cutoff.Add(10*time.Second), &twoKiB, map[string]uint64{"p1": 512})
	record(cutoff.Add(10*time.Minute), &twoKiB, nil)
	r := query("24h", parts)
	if r.PartitionComparable || r.Disk.TrackedSeconds != 2 || r.Partitions[0].TrackedSeconds != 2 || r.Partitions[0].WrittenBytes != 512 {
		t.Fatalf("matched duration concealed different coverage: %+v", r)
	}

	record(now.Add(-time.Minute), &twoKiB, map[string]uint64{"p1": 512, "p2": 1024})
	matched := []BlockWritePartition{{Key: "p1", Device: "sda1"}, {Key: "p2", Device: "sda2"}}
	r = query("today", matched)
	if !r.PartitionComparable || r.Disk.WrittenBytes != twoKiB || r.Partitions[1].WrittenBytes != 1024 {
		t.Fatalf("safe common coverage rejected: %+v", r)
	}
	r = query("today", []BlockWritePartition{matched[0], {Key: "p1", Device: "sda2"}})
	if r.PartitionComparable {
		t.Fatal("duplicate partition key was usable for shares")
	}
	record(now.Add(-50*time.Second), nil, map[string]uint64{"p1": 0})
	r = query("today", matched)
	if r.PartitionComparable || !r.Partitions[0].RateAvailable || r.Partitions[0].TrackedSeconds != 4 {
		t.Fatalf("partition's independently measured coverage was rejected or made comparable: %+v", r)
	}
}

func TestBlockWriteLiveDistinguishesIdleMissingAndStaleRates(t *testing.T) {
	now := time.Date(2026, 11, 22, 10, 1, 0, 0, time.UTC)
	zero := uint64(0)
	fresh := BlockWriteInterval{StartedAt: now.Add(-5 * time.Second), EndedAt: now.Add(-3 * time.Second), DiskBytes: &zero, PartitionBytes: map[string]uint64{"p1": 0}}
	var s *BlockWriteStore
	query := func(at time.Time, intervals ...BlockWriteInterval) BlockWriteReport {
		t.Helper()
		r, err := s.Report("sda", "disk:test", "live", at, []BlockWritePartition{{Key: "p1", Device: "sda1"}}, true, intervals)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	r := query(now, fresh)
	if !r.Disk.RateAvailable || r.Disk.WriteBPS != 0 || !r.Partitions[0].RateAvailable || r.PartitionComparable {
		t.Fatalf("zero measured rate appeared missing or supported a share: %+v", r)
	}
	r = query(now.Add(15*time.Second), fresh)
	if r.Disk.RateAvailable || r.Partitions[0].RateAvailable || len(r.Disk.Points) < 2 || r.Disk.Points[len(r.Disk.Points)-1].WriteBPS != nil {
		t.Fatalf("stale rate was returned as current: %+v", r)
	}
	r = query(now, fresh, BlockWriteInterval{StartedAt: fresh.EndedAt, EndedAt: now.Add(-time.Second)})
	if r.Disk.RateAvailable || r.Partitions[0].RateAvailable {
		t.Fatalf("prior measurement hid a missing recent counter: %+v", r)
	}
}

func TestBlockWriteHistoryQuarantinesConflictingIdentitiesAcrossRestart(t *testing.T) {
	now := time.Date(2026, 11, 22, 10, 1, 0, 0, time.UTC)
	data := t.TempDir()
	s, err := openBlockWrites(data, now)
	if err != nil {
		t.Fatal(err)
	}
	const duplicate = "medium-identifier"
	if !s.DiskIdentityUsable(duplicate, false, now) || s.DiskIdentityUsable(duplicate, true, now) {
		t.Fatal("only a unique identifier should be usable")
	}
	if err := s.flush(now); err != nil {
		t.Fatal(err)
	}
	s, err = openBlockWrites(data, now)
	if err != nil {
		t.Fatal(err)
	}
	if s.DiskIdentityUsable(duplicate, false, now) {
		t.Fatal("app restart reattached the ambiguous disk series")
	}
	now = now.Add(31 * 24 * time.Hour)
	if err := s.flush(now); err != nil {
		t.Fatal(err)
	}
	if !s.DiskIdentityUsable(duplicate, false, now) {
		t.Fatal("conflict remained after ambiguous history aged out")
	}
}
