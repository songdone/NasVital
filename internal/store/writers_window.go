package store

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	writerWindowRetention   = 30 * 24 * time.Hour
	writerWindowBucketSize  = 5 * time.Minute
	maxWriterInterval       = 2 * time.Minute // idle samples are normally 60 seconds apart
	writerWindowBucketLimit = 128
	writerScopeLimit        = 10
	writerScopeGroupCount   = 4
	maxWriterShardBytes     = 1 << 20
)

// WriterWindowEntry holds whole-process byte counts and independently observed clues.
// Scope flags describe the existence of clues, never a division of Bytes between disks.
type WriterWindowEntry struct {
	Name      string       `json:"n"`
	Container string       `json:"c,omitempty"`
	Category  string       `json:"k,omitempty"`
	Bytes     uint64       `json:"b"`
	Scopes    WriterScopes `json:"s"`
}

type WriterScopes uint8

const (
	WriterScopeSystem WriterScopes = 1 << iota
	WriterScopeData
	WriterScopeUnknown
)

// WriterScopesFromHint decodes the stored or API clue, including partial observations.
func WriterScopesFromHint(hint string, unknown bool) WriterScopes {
	var scopes WriterScopes
	switch hint {
	case "sysdisk":
		scopes = WriterScopeSystem
	case "datadisk":
		scopes = WriterScopeData
	case "mixed":
		scopes = WriterScopeSystem | WriterScopeData
	default:
		scopes = WriterScopeUnknown
	}
	if unknown {
		scopes |= WriterScopeUnknown
	}
	return scopes
}

func (s WriterScopes) Hint() string {
	switch s & (WriterScopeSystem | WriterScopeData) {
	case WriterScopeSystem:
		return "sysdisk"
	case WriterScopeData:
		return "datadisk"
	case WriterScopeSystem | WriterScopeData:
		return "mixed"
	default:
		return "unknown"
	}
}

type writerWindowBucket struct {
	Start        int64               `json:"start"`
	End          int64               `json:"end"`
	TrackedNanos int64               `json:"tracked"`
	Truncated    bool                `json:"truncated,omitempty"`
	Entries      []WriterWindowEntry `json:"entries,omitempty"`
}

type writerWindowShard struct {
	Buckets []*writerWindowBucket
	dirty   bool
}

type WriterWindowStore struct {
	mu            sync.Mutex
	dir           string
	shards        map[int64]*writerWindowShard
	lastEnd       int64
	active        *writerWindowBucket
	activeEntries map[writerWindowIdentity]WriterWindowEntry
	flushInterval time.Duration
	lastAttempt   time.Time
}

type writerWindowIdentity struct{ name, container string }

type WriterWindowResult struct {
	Entries          []WriterWindowEntry
	Tracked          time.Duration
	BoundarySkipped  bool
	RankingTruncated bool
}

func OpenWriterWindow(dataDir string) (*WriterWindowStore, error) {
	return openWriterWindow(dataDir, time.Now())
}

func openWriterWindow(dataDir string, now time.Time) (*WriterWindowStore, error) {
	s := &WriterWindowStore{
		dir:           filepath.Join(dataDir, "writers_window"),
		shards:        make(map[int64]*writerWindowShard),
		flushInterval: 5 * time.Minute,
		lastAttempt:   now,
	}
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		return nil, err
	}
	files, err := os.ReadDir(s.dir)
	if err != nil {
		return nil, err
	}
	for _, f := range files {
		if f.IsDir() || !strings.HasSuffix(f.Name(), ".json.gz") {
			continue
		}
		hour, err := strconv.ParseInt(strings.TrimSuffix(f.Name(), ".json.gz"), 10, 64)
		if err != nil || f.Name() != writerShardName(hour) {
			continue
		}
		if oldWriterShard(hour, now) {
			if err := os.Remove(filepath.Join(s.dir, f.Name())); err != nil && !os.IsNotExist(err) {
				return nil, err
			}
			continue
		}
		if hour > now.Truncate(time.Hour).Unix() {
			continue
		}
		buckets, err := loadWriterShard(filepath.Join(s.dir, f.Name()), hour)
		if errors.Is(err, errInvalidWriterShard) {
			backupCorruptFile(filepath.Join(s.dir, f.Name()))
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, b := range buckets {
			s.lastEnd = max(s.lastEnd, b.End)
		}
		s.shards[hour] = &writerWindowShard{Buckets: buckets}
	}
	return s, nil
}

func writerShardName(hour int64) string { return strconv.FormatInt(hour, 10) + ".json.gz" }

func oldWriterShard(hour int64, now time.Time) bool {
	return time.Unix(hour, 0).Add(time.Hour + maxWriterInterval).Before(now.Add(-writerWindowRetention))
}

var errInvalidWriterShard = errors.New("invalid writer history segment")

func loadWriterShard(path string, hour int64) ([]*writerWindowBucket, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		return nil, errInvalidWriterShard
	}
	defer z.Close()
	data, err := io.ReadAll(io.LimitReader(z, maxWriterShardBytes+1))
	if err != nil || len(data) > maxWriterShardBytes {
		return nil, errInvalidWriterShard
	}
	var buckets []*writerWindowBucket
	if json.Unmarshal(data, &buckets) != nil || len(buckets) > int(time.Hour/writerWindowBucketSize) {
		return nil, errInvalidWriterShard
	}
	var prevEnd int64
	for _, b := range buckets {
		if b == nil || b.Start < prevEnd || b.End <= b.Start || b.TrackedNanos <= 0 || b.TrackedNanos > b.End-b.Start ||
			time.Unix(0, b.Start).Truncate(time.Hour).Unix() != hour || time.Duration(b.End-b.Start) > writerWindowBucketSize+maxWriterInterval ||
			len(b.Entries) > writerWindowBucketLimit {
			return nil, errInvalidWriterShard
		}
		prevEnd = b.End
	}
	return buckets, nil
}

func (s *WriterWindowStore) SetFlushInterval(interval time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.flushInterval = max(interval, time.Minute)
}

// Record keeps whole verified intervals. Long gaps and overlapping/replayed
// intervals leave coverage unchanged. Short intervals may span two buckets.
func (s *WriterWindowStore) Record(start, end time.Time, entries []WriterWindowEntry) {
	if start.IsZero() || end.IsZero() || end.Sub(start) <= 0 || end.Sub(start) > maxWriterInterval {
		return
	}
	from, to := start.UnixNano(), end.UnixNano()
	if to <= from || time.Duration(to-from) > maxWriterInterval {
		return
	}
	bucketStart := start.Truncate(writerWindowBucketSize)
	hour := start.Truncate(time.Hour).Unix()

	s.mu.Lock()
	defer s.mu.Unlock()
	if from < s.lastEnd {
		return
	}
	shard := s.shards[hour]
	if shard == nil {
		shard = &writerWindowShard{}
		s.shards[hour] = shard
	}
	if s.active == nil || !time.Unix(0, s.active.Start).Truncate(writerWindowBucketSize).Equal(bucketStart) {
		if s.active != nil {
			s.active.Entries = rankWriterWindow(s.activeEntries)
		}
		last := len(shard.Buckets) - 1
		if last >= 0 && time.Unix(0, shard.Buckets[last].Start).Truncate(writerWindowBucketSize).Equal(bucketStart) {
			s.active = shard.Buckets[last]
		} else {
			s.active = &writerWindowBucket{Start: from}
			shard.Buckets = append(shard.Buckets, s.active)
		}
		s.activeEntries = make(map[writerWindowIdentity]WriterWindowEntry)
		for _, entry := range s.active.Entries {
			mergeWriterWindow(s.activeEntries, entry)
		}
	}
	s.active.End = to
	s.active.TrackedNanos += to - from
	for _, entry := range entries {
		if entry.Bytes == 0 || entry.Name == "" {
			continue
		}
		mergeWriterWindow(s.activeEntries, entry)
	}
	if len(s.activeEntries) > writerWindowBucketLimit {
		s.active.Truncated = true
		const globalLimit = writerWindowBucketLimit - writerScopeGroupCount*writerScopeLimit
		ranked := keepWriterWindowLeaders(rankWriterWindow(s.activeEntries), globalLimit)
		clear(s.activeEntries)
		for _, entry := range ranked {
			mergeWriterWindow(s.activeEntries, entry)
		}
	}
	shard.dirty = true
	s.lastEnd = to
}

func mergeWriterWindow(entries map[writerWindowIdentity]WriterWindowEntry, next WriterWindowEntry) {
	key := writerWindowIdentity{next.Name, next.Container}
	prev := entries[key]
	next.Bytes += prev.Bytes
	next.Scopes |= prev.Scopes
	entries[key] = next
}

func rankWriterWindow(entries map[writerWindowIdentity]WriterWindowEntry) []WriterWindowEntry {
	rows := make([]WriterWindowEntry, 0, len(entries))
	for _, e := range entries {
		rows = append(rows, e)
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Bytes != rows[j].Bytes {
			return rows[i].Bytes > rows[j].Bytes
		}
		if rows[i].Name != rows[j].Name {
			return rows[i].Name < rows[j].Name
		}
		return rows[i].Container < rows[j].Container
	})
	return rows
}

func keepWriterWindowLeaders(rows []WriterWindowEntry, globalLimit int) []WriterWindowEntry {
	return keepWriterLeaders(rows, globalLimit, func(row WriterWindowEntry) WriterScopes { return row.Scopes })
}

// Keep each exclusive filter's leaders alongside the overall ranking. A row
// with partial evidence belongs to the unclassified filter, as in the UI.
func keepWriterLeaders[T any](rows []T, globalLimit int, scopesOf func(T) WriterScopes) []T {
	if len(rows) <= globalLimit {
		return rows
	}
	var counts [WriterScopeUnknown + 1]int
	kept := make([]T, 0, min(len(rows), globalLimit+writerScopeGroupCount*writerScopeLimit))
	for i, row := range rows {
		group := scopesOf(row) & (WriterScopeSystem | WriterScopeData | WriterScopeUnknown)
		if group == 0 || group&WriterScopeUnknown != 0 {
			group = WriterScopeUnknown
		}
		counts[group]++
		if i < globalLimit || counts[group] <= writerScopeLimit {
			kept = append(kept, row)
		}
	}
	return kept
}

func (s *WriterWindowStore) Top(start, end time.Time) WriterWindowResult {
	s.mu.Lock()
	defer s.mu.Unlock()
	var result WriterWindowResult
	entries := make(map[writerWindowIdentity]WriterWindowEntry)
	from, to := start.UnixNano(), end.UnixNano()
	for hour := start.Add(-writerWindowBucketSize - maxWriterInterval).Truncate(time.Hour); !hour.After(end); hour = hour.Add(time.Hour) {
		shard := s.shards[hour.Unix()]
		if shard == nil {
			continue
		}
		for _, bucket := range shard.Buckets {
			if bucket.End <= from || bucket.Start >= to {
				continue
			}
			if bucket.Start < from || bucket.End > to {
				result.BoundarySkipped = true
				continue
			}
			result.Tracked += time.Duration(bucket.TrackedNanos)
			result.RankingTruncated = result.RankingTruncated || bucket.Truncated
			if bucket == s.active {
				for _, entry := range s.activeEntries {
					mergeWriterWindow(entries, entry)
				}
			} else {
				for _, entry := range bucket.Entries {
					mergeWriterWindow(entries, entry)
				}
			}
		}
	}
	result.Entries = keepWriterWindowLeaders(rankWriterWindow(entries), 64)
	return result
}

func (s *WriterWindowStore) FlushIfDue(now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if now.Sub(s.lastAttempt) < s.flushInterval {
		return nil
	}
	return s.flushLocked(now)
}

func (s *WriterWindowStore) Flush(now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.flushLocked(now)
}

func (s *WriterWindowStore) flushLocked(now time.Time) error {
	s.lastAttempt = now
	var errs []error
	for hour, shard := range s.shards {
		path := filepath.Join(s.dir, writerShardName(hour))
		if oldWriterShard(hour, now) {
			if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
				errs = append(errs, err)
				continue
			}
			for _, bucket := range shard.Buckets {
				if bucket == s.active {
					s.active, s.activeEntries = nil, nil
				}
			}
			delete(s.shards, hour)
			continue
		}
		if !shard.dirty {
			continue
		}
		for _, bucket := range shard.Buckets {
			if bucket == s.active {
				bucket.Entries = rankWriterWindow(s.activeEntries)
			}
		}
		if err := saveWriterShard(path, shard.Buckets); err != nil {
			errs = append(errs, err)
			continue
		}
		shard.dirty = false
	}
	return errors.Join(errs...)
}

func saveWriterShard(path string, buckets []*writerWindowBucket) error {
	var buf bytes.Buffer
	z, err := gzip.NewWriterLevel(&buf, gzip.BestSpeed)
	if err != nil {
		return err
	}
	if err := json.NewEncoder(z).Encode(buckets); err != nil {
		return err
	}
	if err := z.Close(); err != nil {
		return err
	}
	if err := AtomicWriteFile(path, buf.Bytes(), 0o600); err != nil {
		return fmt.Errorf("persist writer history segment: %w", err)
	}
	return nil
}
