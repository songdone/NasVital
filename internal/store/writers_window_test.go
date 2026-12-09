package store

import (
	"testing"
	"time"
)

func TestWriterWindowMeasuredBoundsAndPersistence(t *testing.T) {
	dir := t.TempDir()
	midnight := time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC)
	now := midnight.Add(10 * time.Minute)
	s, err := openWriterWindow(dir, now)
	if err != nil {
		t.Fatal(err)
	}
	observe := func(from, to time.Duration, count uint64, scope WriterScopes) {
		s.Record(midnight.Add(from), midnight.Add(to), []WriterWindowEntry{{Name: "backup", Bytes: count, Scopes: scope}})
	}
	observe(-time.Minute, 30*time.Second, 100, WriterScopeSystem)
	observe(30*time.Second, time.Minute, 25, WriterScopeData)
	observe(time.Minute, 2*time.Minute, 30, WriterScopeUnknown)
	observe(time.Minute, 2*time.Minute, 500, WriterScopeSystem)   // replay
	observe(2*time.Minute, 6*time.Minute, 900, WriterScopeSystem) // gap
	observe(6*time.Minute, 7*time.Minute, 40, WriterScopeSystem)
	s.Record(midnight.Add(8*time.Minute), midnight.Add(9*time.Minute), nil)

	check := func(s *WriterWindowStore) {
		t.Helper()
		today := s.Top(midnight, now)
		if today.Tracked != 210*time.Second || !today.BoundarySkipped || len(today.Entries) != 1 || today.Entries[0].Bytes != 95 || today.Entries[0].Scopes != WriterScopeSystem|WriterScopeData|WriterScopeUnknown {
			t.Fatalf("today = %+v", today)
		}
		all := s.Top(now.Add(-24*time.Hour), now)
		if all.Tracked != 300*time.Second || all.BoundarySkipped || len(all.Entries) != 1 || all.Entries[0].Bytes != 195 {
			t.Fatalf("24h = %+v", all)
		}
		clipped := s.Top(midnight.Add(30*time.Second+time.Nanosecond), now)
		if clipped.Tracked != 120*time.Second || !clipped.BoundarySkipped || len(clipped.Entries) != 1 || clipped.Entries[0].Bytes != 40 {
			t.Fatalf("clipped = %+v", clipped)
		}
	}
	check(s)
	if err := s.Flush(now); err != nil {
		t.Fatal(err)
	}
	reopened, err := openWriterWindow(dir, now)
	if err != nil {
		t.Fatal(err)
	}
	check(reopened)
	if err := reopened.Flush(now.Add(31 * 24 * time.Hour)); err != nil {
		t.Fatal(err)
	}
	if result := reopened.Top(midnight, now); result.Tracked != 0 || len(result.Entries) != 0 {
		t.Fatalf("pruned = %+v", result)
	}
}
