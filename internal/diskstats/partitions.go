package diskstats

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// PartitionWriteSample identifies a partition by its kernel device number and
// geometry in 512-byte sectors. Its counter is valid only with both verified.
type PartitionWriteSample struct {
	Name, DeviceNumber string
	Start, Size        uint64
	SectorsWritten     uint64
	HasCounter         bool
}

func (p PartitionWriteSample) Key() string {
	if p.DeviceNumber == "" || p.Size == 0 {
		return ""
	}
	return fmt.Sprintf("%s:%d:%d", p.DeviceNumber, p.Start, p.Size)
}

// ReadPartitionWrites reads each partition stat under its exact sysfs parent
// and verifies the parent still has the epoch of the whole-disk counter.
// Reading this metadata never opens a block device.
func ReadPartitionWrites(sysRoot string, parent RawStat, epoch CounterEpoch, raw map[string]RawStat) ([]PartitionWriteSample, bool) {
	if sysRoot == "" {
		sysRoot = "/sys"
	}
	dir := filepath.Join(sysRoot, "block", parent.Device)
	matchesParent := func() bool {
		dev := readAttribute(dir, "dev")
		seq, _ := strconv.ParseUint(readAttribute(dir, "diskseq"), 10, 64)
		return dev != "" && dev == parent.DeviceNumber && seq == epoch.DiskSequence
	}
	if !matchesParent() {
		return nil, false
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, false
	}
	parts := make([]PartitionWriteSample, 0)
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		name := entry.Name()
		partDir := filepath.Join(dir, name)
		partition := readAttribute(partDir, "partition")
		if partition == "" {
			continue
		}
		part := PartitionWriteSample{Name: name}
		dev, startText, sizeText := partitionGeometry(partDir)
		start, startErr := strconv.ParseUint(startText, 10, 64)
		size, sizeErr := strconv.ParseUint(sizeText, 10, 64)
		number, numberErr := strconv.ParseUint(partition, 10, 64)
		if startErr == nil && sizeErr == nil && size > 0 && size <= math.MaxUint64-start && numberErr == nil && number > 0 && dev != "" {
			stats := strings.Fields(readAttribute(partDir, "stat"))
			currentDev, currentStart, currentSize := partitionGeometry(partDir)
			if dev == currentDev && startText == currentStart && sizeText == currentSize && partition == readAttribute(partDir, "partition") {
				part.DeviceNumber, part.Start, part.Size = dev, start, size
				if current, ok := raw[name]; ok && current.DeviceNumber == dev && len(stats) >= 7 {
					sectors, err := strconv.ParseUint(stats[6], 10, 64)
					part.SectorsWritten, part.HasCounter = sectors, err == nil
				}
			}
		}
		parts = append(parts, part)
	}
	if !matchesParent() {
		return nil, false
	}
	return parts, true
}

func partitionGeometry(dir string) (dev, start, size string) {
	return readAttribute(dir, "dev"), readAttribute(dir, "start"), readAttribute(dir, "size")
}
