package store

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

var legacyEMMCDeviceRe = regexp.MustCompile(`^mmcblk\d+$`)

const legacyEMMCMarker = ".legacy-emmc-import-v1"

// ImportLegacyEMMCOnce runs the legacy eMMC recovery at most once per archive.
// The marker is written only after the source was parsed and merged, so a
// transient read/flush failure can be retried on the next startup. This keeps
// old history from being reattached to a replacement disk or restoring
// already-pruned dates on every restart.
func (s *DailyIOStore) ImportLegacyEMMCOnce(sourcePath string) (int, error) {
	marker := filepath.Join(filepath.Dir(s.path), legacyEMMCMarker)
	if _, err := os.Stat(marker); err == nil {
		return 0, nil
	} else if !os.IsNotExist(err) {
		return 0, fmt.Errorf("检查旧版 eMMC 归档迁移状态：%w", err)
	}
	if _, err := os.Stat(sourcePath); os.IsNotExist(err) {
		return 0, nil
	} else if err != nil {
		return 0, fmt.Errorf("检查旧版每日写入归档：%w", err)
	}
	n, err := s.ImportLegacyEMMC(sourcePath)
	if err != nil {
		return 0, err
	}
	if err := atomicWriteFile(marker, []byte("done\n"), 0o600); err != nil {
		return 0, fmt.Errorf("记录旧版 eMMC 归档迁移状态：%w", err)
	}
	return n, nil
}

// ImportLegacyEMMC recovers clearly attributable eMMC daily records from a
// preserved legacy archive when it had to be isolated because demo fixtures
// shared the same file. The source file is only read, never rewritten.
// Series are merged into the currently bound real series without replacing
// any dates already collected by the isolated archive.
func (s *DailyIOStore) ImportLegacyEMMC(sourcePath string) (int, error) {
	b, err := os.ReadFile(sourcePath)
	if os.IsNotExist(err) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("读取旧版每日写入归档：%w", err)
	}
	if len(b) == 0 {
		return 0, nil
	}
	recordsByName, err := parseLegacyEMMCSeries(b)
	if err != nil {
		return 0, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	cutoff := time.Now().Local().AddDate(0, 0, -s.retainDays).Format("2006-01-02")
	imported := 0
	now := time.Now()
	for name, records := range recordsByName {
		// Plain mmcblkN names are real kernel device names and never match the
		// old demo fixtures, whose eMMC names carried a Chinese suffix.
		foundSafe := false
		for _, record := range records {
			if record.Date != "" && record.Date >= cutoff {
				foundSafe = true
				break
			}
		}
		if !foundSafe {
			continue
		}
		key := name
		if binding := s.bindings[name]; binding.Series != "" {
			key = binding.Series
		}
		if s.quarantinedSeriesLocked(key) {
			continue
		}
		for _, record := range records {
			if record.Date == "" || record.Date < cutoff {
				continue
			}
			byDate, ok := s.data[key]
			if !ok {
				byDate = make(map[string]*DailyIORecord)
				s.data[key] = byDate
			}
			if _, exists := byDate[record.Date]; exists {
				continue
			}
			cp := record
			byDate[record.Date] = &cp
			imported++
		}
	}
	if imported == 0 {
		return 0, nil
	}
	s.dirty = true
	if err := s.flushLocked(now); err != nil {
		return 0, fmt.Errorf("保存恢复的 eMMC 每日写入记录：%w", err)
	}
	return imported, nil
}

func parseLegacyEMMCSeries(b []byte) (map[string][]DailyIORecord, error) {
	recordsByName := make(map[string][]DailyIORecord)
	var legacy map[string][]DailyIORecord
	if err := json.Unmarshal(b, &legacy); err == nil {
		for name, records := range legacy {
			if legacyEMMCDeviceRe.MatchString(name) && len(records) > 0 {
				recordsByName[name] = records
			}
		}
		return recordsByName, nil
	}
	var contents dailyIOFile
	if err := json.Unmarshal(b, &contents); err != nil || contents.Version == 0 {
		return nil, fmt.Errorf("解析旧版每日写入归档失败")
	}
	for name, binding := range contents.Bindings {
		if !legacyEMMCDeviceRe.MatchString(name) || binding.Series == "" {
			continue
		}
		if identity, ok := strings.CutPrefix(binding.Series, "disk:"); ok && contents.Conflicting[identity] {
			continue
		}
		if records := contents.Series[binding.Series]; len(records) > 0 {
			recordsByName[name] = records
		}
	}
	for name, records := range contents.Series {
		if !legacyEMMCDeviceRe.MatchString(name) || len(records) == 0 {
			continue
		}
		if _, exists := recordsByName[name]; !exists {
			recordsByName[name] = records
		}
	}
	return recordsByName, nil
}
