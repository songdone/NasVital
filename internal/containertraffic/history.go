package containertraffic

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	dayFormat        = "2006-01-02"
	dayLength        = 24 * time.Hour
	maxRecordsPerDay = 320 * maxContainers
	maxHistoryFile   = 16 << 20
	maxHistoryBatch  = 128 << 10
	maxHistoryDays   = int(historySpan/dayLength) + 1
)

type history map[string][]delta

type historyIdentity struct {
	id         string
	legacyName string
}

func (d delta) identity() historyIdentity {
	if d.ID == "" {
		return historyIdentity{legacyName: d.Name}
	}
	return historyIdentity{id: d.ID}
}

type coverageEnds map[historyIdentity]int64

func (h history) coverageEnds() coverageEnds {
	ends := make(coverageEnds)
	for _, records := range h {
		for _, record := range records {
			key := record.identity()
			ends[key] = max(ends[key], record.End)
		}
	}
	return ends
}

func (ends coverageEnds) accept(record delta) bool {
	key := record.identity()
	if record.Start < ends[key] {
		return false
	}
	ends[key] = record.End
	return true
}

func (ends coverageEnds) prune(cutoff int64) {
	for key, end := range ends {
		if end < cutoff {
			delete(ends, key)
		}
	}
}

func historyDir(dataDir string) string { return filepath.Join(dataDir, "container-traffic") }
func dayKey(unix int64) string         { return time.Unix(unix, 0).UTC().Format(dayFormat) }
func oldestDay(now time.Time) string   { return dayKey(now.Add(-historySpan).Unix()) }

func loadHistory(dir string, now time.Time) (history, error) {
	days := make(history)
	files, err := historyDays(dir)
	if err != nil {
		return days, err
	}
	// A clock rollback can leave a day ahead of now. Read it too so its recorded end survives a restart.
	first := max(sort.SearchStrings(files, oldestDay(now)), len(files)-maxHistoryDays)
	var firstErr error
	for _, day := range files[first:] {
		records, err := loadDay(filepath.Join(dir, day+".jsonl"), day)
		if len(records) > 0 {
			days[day] = records
		}
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return days, firstErr
}

func loadDay(path, day string) ([]delta, error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxHistoryFile {
		return nil, fmt.Errorf("invalid container traffic history file %s", day)
	}
	scanner := bufio.NewScanner(io.LimitReader(f, maxHistoryFile))
	scanner.Buffer(make([]byte, 8192), maxHistoryBatch)
	var records []delta
	var firstErr error
	for scanner.Scan() {
		line := scanner.Bytes()
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var batch []delta
		if err := json.Unmarshal(line, &batch); err != nil || len(batch) > maxContainers {
			// The process may have stopped partway through appending one batch.
			firstErr = fmt.Errorf("invalid container traffic batch for %s", day)
			continue
		}
		if len(records)+len(batch) > maxRecordsPerDay {
			return records, fmt.Errorf("too many container traffic records for %s", day)
		}
		for _, record := range batch {
			if (record.ID != "" && !containerID.MatchString(record.ID)) || !containerName.MatchString(record.Name) ||
				record.Start <= 0 || record.End <= record.Start ||
				record.End-record.Start > int64(maxGap/time.Second) || dayKey(record.End) != day {
				firstErr = fmt.Errorf("invalid container traffic interval for %s", day)
				continue
			}
			records = append(records, record)
		}
	}
	return records, errors.Join(firstErr, scanner.Err())
}

func appendHistory(dir string, records []delta) ([]delta, error) {
	if len(records) == 0 {
		return nil, nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	grouped := make(map[string][]delta)
	for _, record := range records {
		day := dayKey(record.End)
		grouped[day] = append(grouped[day], record)
	}
	var saved []delta
	var errs []error
	for day, batch := range grouped {
		if err := appendDay(filepath.Join(dir, day+".jsonl"), batch); err != nil {
			errs = append(errs, err)
			continue
		}
		saved = append(saved, batch...)
	}
	return saved, errors.Join(errs...)
}

func appendDay(path string, batch []delta) error {
	b, err := json.Marshal(batch)
	if err != nil {
		return err
	}
	// Start a new line even if a preceding write was interrupted.
	b = append(append([]byte{'\n'}, b...), '\n')
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	size, err := f.Stat()
	if err != nil {
		return err
	}
	if !size.Mode().IsRegular() || size.Size()+int64(len(b)) > maxHistoryFile {
		return fmt.Errorf("container traffic history limit reached for %s", filepath.Base(path))
	}
	if _, err := f.Write(b); err != nil {
		return err
	}
	return f.Sync()
}

func historyDays(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var days []string
	for _, entry := range entries {
		day, ok := strings.CutSuffix(entry.Name(), ".jsonl")
		if !ok || !entry.Type().IsRegular() {
			continue
		}
		if _, err := time.Parse(dayFormat, day); err == nil {
			days = append(days, day)
		}
	}
	return days, nil
}

func pruneHistory(dir string, now time.Time) error {
	days, err := historyDays(dir)
	if err != nil {
		return err
	}
	first := max(sort.SearchStrings(days, oldestDay(now)), len(days)-maxHistoryDays)
	var errs []error
	for _, day := range days[:first] {
		errs = append(errs, os.Remove(filepath.Join(dir, day+".jsonl")))
	}
	return errors.Join(errs...)
}

func (h history) add(record delta) {
	day := dayKey(record.End)
	if len(h[day]) < maxRecordsPerDay {
		h[day] = append(h[day], record)
	}
}

func (h history) prune(now time.Time) {
	oldest := oldestDay(now)
	for day := range h {
		if day < oldest {
			delete(h, day)
		}
	}
}

func (h history) rows(start, end int64) ([]Row, bool) {
	firstDay, lastDay := dayKey(start), dayKey(end+int64(maxGap/time.Second))
	type total struct {
		row       Row
		latestEnd int64
	}
	sums := make(map[historyIdentity]total)
	boundarySkipped := false
	for day, records := range h {
		if day < firstDay || day > lastDay {
			continue
		}
		for _, record := range records {
			if record.End <= start || record.Start >= end {
				continue
			}
			if record.Start < start || record.End > end {
				boundarySkipped = true
				continue
			}
			key := record.identity()
			sum := sums[key]
			if record.End > sum.latestEnd {
				sum.row.Name = record.Name
				sum.latestEnd = record.End
			}
			sum.row.TrackedSeconds += record.End - record.Start
			sum.row.RXBytes = saturatingAdd(sum.row.RXBytes, record.RX)
			sum.row.TXBytes = saturatingAdd(sum.row.TXBytes, record.TX)
			sums[key] = sum
		}
	}
	idsByName := make(map[string][]string)
	for key, sum := range sums {
		if key.id != "" {
			idsByName[sum.row.Name] = append(idsByName[sum.row.Name], key.id)
		}
	}
	rows := make([]Row, 0, len(sums))
	for key, sum := range sums {
		row := sum.row
		if key.id == "" {
			row.Name += "（旧版按名称统计）"
		} else if ids := idsByName[row.Name]; len(ids) > 1 {
			row.Name += " (" + uniqueIDPrefix(key.id, ids) + ")"
		}
		rows = append(rows, row)
	}
	sort.Slice(rows, func(i, j int) bool {
		a := saturatingAdd(rows[i].RXBytes, rows[i].TXBytes)
		b := saturatingAdd(rows[j].RXBytes, rows[j].TXBytes)
		if a != b {
			return a > b
		}
		return rows[i].Name < rows[j].Name
	})
	return rows, boundarySkipped
}

func uniqueIDPrefix(id string, ids []string) string {
	length := 12
	for _, other := range ids {
		if other == id {
			continue
		}
		for strings.HasPrefix(other, id[:length]) {
			length++
		}
	}
	return id[:length]
}

func saturatingAdd(a, b uint64) uint64 {
	if math.MaxUint64-a < b {
		return math.MaxUint64
	}
	return a + b
}
