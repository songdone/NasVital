package iotop

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMeasuredWriterIntervalsAndScope(t *testing.T) {
	root := t.TempDir()
	const pid = "44"
	put := func(path, content string) {
		t.Helper()
		path = filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	put("1/mountinfo", "33 22 179:2 / / rw - ext4 /dev/mmcblk0p2 rw\n")
	put(pid+"/mountinfo", "34 22 8:2 / /data rw - ext4 /dev/sda2 rw\n")
	put(pid+"/comm", "dockerd\n")
	put(pid+"/fdinfo/5", "flags:\t0100001\nmnt_id:\t34\n")
	fdDir := filepath.Join(root, pid, "fd")
	if err := os.MkdirAll(fdDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/data/app/data.db", filepath.Join(fdDir, "5")); err != nil {
		t.Fatal(err)
	}
	sampler := NewSampler()
	measure := func(start, writes, cancelled int, inspect bool) (Snapshot, ProcDelta) {
		t.Helper()
		put(pid+"/stat", fmt.Sprintf("%s (dockerd) S %s%d\n", pid, strings.Repeat("0 ", 18), start))
		put(pid+"/io", fmt.Sprintf("write_bytes: %d\ncancelled_write_bytes: %d\n", writes, cancelled))
		snap, deltas := sampler.SampleWithDeltas(root, inspect)
		if len(deltas) != 1 {
			t.Fatalf("deltas = %+v", deltas)
		}
		return snap, deltas[0]
	}
	baseline, d := measure(111, 2_000_000, 0, true)
	if !baseline.MeasuredSince.IsZero() || d.MeasuredBytes != 0 {
		t.Fatalf("baseline measured historical bytes: %+v", d)
	}
	snap, d := measure(111, 2_010_000, 20_000, true)
	if !snap.MeasuredSince.Equal(baseline.GeneratedAt) || d.MeasuredBytes != 10_000 || d.DeltaBytes != 0 || d.ScopeHint != "datadisk" || d.ScopeUnknown || len(snap.Writers[0].ObservedFiles) != 1 {
		t.Fatalf("raw observed delta = %+v, snapshot = %+v", d, snap)
	}
	snap, d = measure(111, 2_020_000, 20_000, false)
	if d.MeasuredBytes != 10_000 || d.ScopeHint != "unknown" || !d.ScopeUnknown || d.Target != "datadisk" || len(snap.Writers[0].ObservedFiles) != 0 {
		t.Fatalf("idle observation reused old clue: %+v, snapshot = %+v", d, snap)
	}
	_, d = measure(222, 3_000_000, 0, false)
	if d.MeasuredBytes != 0 {
		t.Fatalf("reused PID = %+v", d)
	}
	_, d = measure(222, 1_000_000, 0, false)
	if d.MeasuredBytes != 0 {
		t.Fatalf("reset counter = %+v", d)
	}
	sampler.Reset()
	if !sampler.Last().GeneratedAt.IsZero() {
		t.Fatal("reset left a stale live snapshot")
	}
	_, d = measure(222, 4_000_000, 0, false)
	if d.MeasuredBytes != 0 {
		t.Fatalf("seed after reset = %+v", d)
	}
}

func TestWriterScopesFollowEachMetricsContributingPIDs(t *testing.T) {
	root := t.TempDir()
	put := func(path, content string) {
		t.Helper()
		path = filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	mounts := "33 22 179:2 / / rw - ext4 /dev/mmcblk0p2 rw\n34 22 8:2 / /data rw - ext4 /dev/sda2 rw\n"
	put("1/mountinfo", mounts)
	addPID := func(pid, path string, mountID, fdCount int) {
		t.Helper()
		put(pid+"/comm", "backup\n")
		put(pid+"/mountinfo", mounts)
		if err := os.MkdirAll(filepath.Join(root, pid, "fd"), 0o755); err != nil {
			t.Fatal(err)
		}
		for fd := 3; fd < 3+fdCount; fd++ {
			put(fmt.Sprintf("%s/fdinfo/%d", pid, fd), fmt.Sprintf("flags:\t0100001\nmnt_id:\t%d\n", mountID))
			if err := os.Symlink(fmt.Sprintf("%s/file-%d.db", path, fd), filepath.Join(root, pid, "fd", fmt.Sprint(fd))); err != nil {
				t.Fatal(err)
			}
		}
	}
	addPID("41", "/var/log", 33, 4)
	addPID("42", "/data/work", 34, 1)
	addPID("43", "/data/idle", 34, 1)
	update := func(pid string, start, writes, cancelled int) {
		put(pid+"/stat", fmt.Sprintf("%s (backup) S %s%d\n", pid, strings.Repeat("0 ", 18), start))
		put(pid+"/io", fmt.Sprintf("write_bytes: %d\ncancelled_write_bytes: %d\n", writes, cancelled))
	}
	s := NewSampler()
	update("41", 111, 2_000_000, 0)
	update("42", 222, 1_000_000, 0)
	update("43", 333, 5_000_000, 0)
	s.SampleWithDeltas(root, true)
	update("41", 111, 2_030_000, 0)
	update("42", 222, 1_020_000, 20_000)
	snap, deltas := s.SampleWithDeltas(root, true)
	if len(deltas) != 1 || len(snap.Writers) != 1 {
		t.Fatalf("grouped snapshot = %+v, deltas = %+v", snap, deltas)
	}
	d := deltas[0]
	if d.MeasuredBytes != 50_000 || d.ScopeHint != "mixed" || d.ScopeUnknown || d.DeltaBytes != 30_000 || d.DateScopeHint != "sysdisk" || d.DateScopeUnknown {
		t.Fatalf("cancelled sibling affected archive scope or rolling scope lost a writer: %+v", d)
	}
	if w := snap.Writers[0]; w.ScopeHint != "sysdisk" || w.ScopeUnknown {
		t.Fatalf("a sibling without net writes affected the live scope: %+v", w)
	}

	// The verified PID's writes are entirely cancelled. Its raw count is still
	// greater than the reused PID's contribution to the legacy byte metric.
	update("41", 111, 2_090_000, 60_000)
	update("42", 444, 20_000, 0)
	snap, deltas = s.SampleWithDeltas(root, true)
	if len(deltas) != 1 || len(snap.Writers) != 1 {
		t.Fatalf("grouped snapshot = %+v, deltas = %+v", snap, deltas)
	}
	d = deltas[0]
	if d.MeasuredBytes != 60_000 || d.ScopeHint != "sysdisk" || d.ScopeUnknown || d.DeltaBytes != 20_000 || d.DateScopeHint != "unknown" || !d.DateScopeUnknown {
		t.Fatalf("the raw counter masked unverified archived bytes: %+v", d)
	}
	if w := snap.Writers[0]; w.ScopeHint != "unknown" || !w.ScopeUnknown {
		t.Fatalf("unverified live bytes were assigned to a sibling's disk: %+v", w)
	}
}
