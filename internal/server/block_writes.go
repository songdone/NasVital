package server

import (
	"crypto/rand"
	"fmt"
	"log"
	"math"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"

	"emmcguard/internal/diskstats"
	"emmcguard/internal/iotop"
	"emmcguard/internal/store"
)

var writeWindowDiskName = regexp.MustCompile(`^(mmcblk\d+|sd[a-z]+|nvme\d+n\d+)$`)

type blockWriteDiskSample struct {
	key                string
	metadata           diskstats.DiskMetadata
	diskSectors        uint64
	partitions         []diskstats.PartitionWriteSample
	distinctPartitions bool
	live               []store.BlockWriteInterval
}

func validDiskSampleInterval(previous, now time.Time) bool {
	elapsed := now.Sub(previous)
	wallElapsed := now.Round(0).Sub(previous.Round(0))
	return !previous.IsZero() && elapsed > 0 && elapsed <= store.BlockWriteMaxGap && wallElapsed > 0 && wallElapsed <= store.BlockWriteMaxGap &&
		wallElapsed-elapsed < time.Second && elapsed-wallElapsed < time.Second
}

// sampleBlockWrites uses the whole-disk sample already used by the legacy
// statistics. It keeps separate baselines for every physical disk and each
// geometrically identified partition. ioMu protects this state.
func (s *Server) sampleBlockWrites(now time.Time, raw map[string]diskstats.RawStat, disks map[string]diskstats.DiskMetadata, identityCounts map[string]int) {
	if s.blockWrites == nil || (s.ctx != nil && s.ctx.Err() != nil) {
		return
	}
	next := make(map[string]blockWriteDiskSample, len(disks))
	validInterval := validDiskSampleInterval(s.blockWritesAt, now)
	for name, disk := range disks {
		if !writeWindowDiskName.MatchString(name) {
			continue
		}
		counter := raw[name]
		partitions, valid := diskstats.ReadPartitionWrites(s.cfg.SysRoot, counter, disk.Epoch, raw)
		if !valid {
			continue
		}
		prev := s.blockWriteDisks[name]
		sameEpoch := prev.key != "" && prev.metadata.Epoch == disk.Epoch && prev.metadata.Identity == disk.Identity
		usableIdentity := s.blockWrites.DiskIdentityUsable(disk.Identity, identityCounts[disk.Identity] > 1, now)
		key := blockWriteIdentity(disk, usableIdentity)
		if key == "" {
			// Older kernels may lack diskseq. An unidentified disk can only
			// retain measurements within its observed, uninterrupted session.
			if sameEpoch && validInterval && strings.HasPrefix(prev.key, "session:") && counter.SectorsWritten >= prev.diskSectors {
				key = prev.key
			} else {
				key = "session:" + rand.Text()
			}
		}
		current := blockWriteDiskSample{key: key, metadata: disk, diskSectors: counter.SectorsWritten, partitions: partitions, distinctPartitions: disjointBlockPartitions(partitions)}
		if prev.key == key && sameEpoch {
			interval := store.BlockWriteInterval{StartedAt: now, EndedAt: now}
			if validInterval {
				interval = current.delta(prev, s.blockWritesAt, now)
				s.blockWrites.Record(key, interval)
			}
			cutoff := now.Add(-store.BlockWriteLiveRange)
			first := 0
			for first < len(prev.live) && prev.live[first].StartedAt.Before(cutoff) {
				first++
			}
			current.live = append(prev.live[first:], interval)
		}
		next[name] = current
	}
	s.blockWriteDisks, s.blockWritesAt = next, now
}

func blockWriteIdentity(disk diskstats.DiskMetadata, usableIdentity bool) string {
	if usableIdentity {
		return "disk:" + disk.Identity
	}
	if epoch := disk.Epoch; epoch.Boot != "" && epoch.DiskSequence != 0 {
		return fmt.Sprintf("epoch:%s:%d:%s", epoch.Boot, epoch.DiskSequence, epoch.DeviceNumber)
	}
	return ""
}

func disjointBlockPartitions(parts []diskstats.PartitionWriteSample) bool {
	for i, p := range parts {
		if p.Key() == "" {
			return false
		}
		for _, other := range parts[:i] {
			if p.DeviceNumber == other.DeviceNumber || (p.Start < other.Start+other.Size && other.Start < p.Start+p.Size) {
				return false
			}
		}
	}
	return true
}

func (disk blockWriteDiskSample) delta(prev blockWriteDiskSample, start, end time.Time) store.BlockWriteInterval {
	interval := store.BlockWriteInterval{StartedAt: start, EndedAt: end, DiskBytes: blockSectorDelta(disk.diskSectors, prev.diskSectors),
		PartitionBytes: make(map[string]uint64), UnsafeShares: !disk.distinctPartitions || !prev.distinctPartitions}
	previousParts := make(map[string]diskstats.PartitionWriteSample, len(prev.partitions))
	for _, part := range prev.partitions {
		if key := part.Key(); key != "" && part.HasCounter {
			previousParts[key] = part
		}
	}
	for _, part := range disk.partitions {
		key := part.Key()
		if last, ok := previousParts[key]; ok && part.HasCounter {
			if bytes := blockSectorDelta(part.SectorsWritten, last.SectorsWritten); bytes != nil {
				interval.PartitionBytes[key] = *bytes
			}
		}
	}
	return interval
}

func blockSectorDelta(cur, prev uint64) *uint64 {
	if cur < prev || cur-prev > math.MaxUint64/512 {
		return nil
	}
	bytes := (cur - prev) * 512
	return &bytes
}

func (s *Server) flushBlockWrites(now time.Time, force bool) {
	if s.blockWrites == nil {
		return
	}
	var err error
	if force {
		err = s.blockWrites.Flush()
	} else {
		err = s.blockWrites.FlushIfDue(now)
	}
	if err != nil {
		log.Printf("保存块设备写入历史失败：%v", err)
	}
}

func (s *Server) handleWriteWindow(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持 GET"})
		return
	}
	requested := strings.TrimSpace(r.URL.Query().Get("device"))
	name := strings.TrimPrefix(requested, "/dev/")
	if s.cfg.Demo {
		name, _, _ = strings.Cut(name, "（")
	}
	if !writeWindowDiskName.MatchString(name) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请选择整盘设备"})
		return
	}
	period := r.URL.Query().Get("period")
	if period == "" {
		period = "live"
	}
	if _, _, err := store.WriteWindowBounds(period, time.Now()); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	s.markWebActivity()
	w.Header().Set("Cache-Control", "no-store")
	if s.cfg.Demo {
		writeJSON(w, http.StatusOK, demoWriteWindow(requested, name, period, time.Now().Local()))
		return
	}

	mounts := iotop.ResolveMounts(s.cfg.ProcRoot)
	s.ioMu.Lock()
	disk := s.blockWriteDisks[name]
	if s.blockWritesAt.IsZero() {
		disk.live = nil
	}
	partitions := make([]store.BlockWritePartition, 0, len(disk.partitions))
	for _, p := range disk.partitions {
		partitions = append(partitions, store.BlockWritePartition{Key: p.Key(), Device: p.Name, MountPoint: mounts[p.Name]})
	}
	sort.Slice(partitions, func(i, j int) bool { return partitions[i].Device < partitions[j].Device })
	report, err := s.blockWrites.Report(requested, disk.key, period, time.Now().Local(), partitions, disk.distinctPartitions, disk.live)
	s.ioMu.Unlock()
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, report)
}

func demoWriteWindow(device, name, period string, now time.Time) store.BlockWriteReport {
	demoMounts := iotop.DemoSnapshot().Mounts
	part := func(suffix string, percent uint64, mount string) store.DemoBlockWritePartition {
		partition := name + suffix
		if mount == "" {
			mount = demoMounts[partition+"（演示数据）"]
		}
		return store.DemoBlockWritePartition{Device: partition, MountPoint: mount, Percent: percent}
	}
	var base uint64
	var parts []store.DemoBlockWritePartition
	switch name {
	case "mmcblk0":
		base = 24 * 1024
		parts = []store.DemoBlockWritePartition{part("p1", 0, ""), part("p2", 0, ""), part("p3", 8, ""), part("p4", 38, ""), part("p5", 52, ""), part("p6", 0, "")}
	case "mmcblk1":
		base = 52 * 1024
		parts = []store.DemoBlockWritePartition{part("p3", 5, ""), part("p4", 65, ""), part("p5", 28, "")}
	case "sda":
		if device == "sda（演示·Z425桥接）" {
			base = 358 * 1024
			parts = []store.DemoBlockWritePartition{part("5", 2, ""), part("6", 88, ""), part("7", 9, "")}
		} else {
			base = 2150 * 1024
			parts = []store.DemoBlockWritePartition{part("1", 5, ""), part("2", 91, "/volume1")}
		}
	case "sdb":
		base = 610 * 1024
		parts = []store.DemoBlockWritePartition{part("1", 96, "/volume2")}
	case "sdc":
		base = 45 * 1024
		parts = []store.DemoBlockWritePartition{part("1", 88, "/volume3")}
	case "nvme0n1":
		base = 340 * 1024
		parts = []store.DemoBlockWritePartition{part("p1", 65, "/volume4"), part("p2", 31, "")}
	}
	return store.DemoBlockWriteReport(device, period, now, base, parts)
}
