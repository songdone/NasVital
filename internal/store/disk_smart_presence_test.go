package store

import (
	"testing"
	"time"
)

func TestDiskSmartCounterBaselinesIgnoreMissingReadings(t *testing.T) {
	store, err := OpenDiskSmart(t.TempDir(), 30)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().Local()
	day := func(days int) string { return now.AddDate(0, 0, days).Format("2006-01-02") }
	const disk = "/dev/sda"
	samples := []DiskSmartDay{
		{Date: day(-2), Device: disk, PendingSectorCt: 2, ObservedCounters: SmartCountersObserved | SmartPending, HasAttrData: true},
		{Date: day(-2), Device: disk, ObservedCounters: SmartCountersObserved | SmartUncorrectable, HasAttrData: true},
		{Date: day(-2), Device: disk, ReallocatedSectorCt: 8, ObservedCounters: SmartCountersObserved | SmartReallocated, HasAttrData: true},
		{Date: day(-1), Device: disk, ReallocatedSectorCt: 8, ObservedCounters: SmartCountersObserved | SmartReallocated, HasAttrData: true},
	}
	for _, sample := range samples {
		if err := store.Record(sample); err != nil {
			t.Fatal(err)
		}
	}
	current := DiskSmartDay{Device: disk, ReallocatedSectorCt: 9, PendingSectorCt: 3, UncorrectableSectorCt: 1,
		ObservedCounters: SmartCountersObserved | SmartReallocated | SmartPending | SmartUncorrectable}
	if delta := store.Delta(disk, current, 7); delta.ReallocatedDelta != 1 || delta.PendingDelta != 1 || delta.UncorrectableDelta != 1 {
		t.Fatalf("individual baselines should retain the first reported value: %+v", delta)
	}
	current.ObservedCounters = SmartCountersObserved | SmartPending
	if delta := store.Delta(disk, current, 7); delta.ReallocatedDelta != 0 || delta.PendingDelta != 1 || delta.UncorrectableDelta != 0 {
		t.Fatalf("unreadable counters must not generate deltas: %+v", delta)
	}
}
