package store

import (
	"math"
	"time"
)

type DemoBlockWritePartition struct {
	Device, MountPoint string
	Percent            uint64
}

// DemoBlockWriteReport feeds the ordinary report builder with synthetic block
// counters. All scopes use the same time profile and partition weights.
func DemoBlockWriteReport(device, period string, now time.Time, baseBytesPerSecond uint64, parts []DemoBlockWritePartition) BlockWriteReport {
	start, width, err := WriteWindowBounds(period, now)
	if err != nil {
		return BlockWriteReport{}
	}
	partitions := make([]BlockWritePartition, 0, len(parts))
	weights := make(map[string]uint64, len(parts)+1)
	weights[device] = 100
	for _, part := range parts {
		partitions = append(partitions, BlockWritePartition{Key: part.Device, Device: part.Device, MountPoint: part.MountPoint})
		weights[device+"/"+part.Device] = part.Percent
	}
	bytesAt := func(t time.Time, seconds, weight uint64) uint64 {
		phase := float64(t.Unix())
		variation := 0.99 + 0.30*math.Sin(phase/2730) + 0.22*math.Cos(phase/3490+1.39) +
			0.13*math.Sin(phase/740+0.92) + 0.24*math.Sin(phase/114000) + 0.18*math.Cos(phase/71000)
		sectorsPerSecond := uint64(float64(baseBytesPerSecond) * max(variation, 0.06) / 512)
		return sectorsPerSecond * weight / 100 * seconds * 512
	}
	read := func(key string, grouping, _ blockWriteRange) (blockWriteTotals, bool) {
		from, to := grouping.start, grouping.end
		if baseBytesPerSecond == 0 {
			return blockWriteTotals{}, false
		}
		var totals blockWriteTotals
		from = from.Add(2*time.Second - time.Nanosecond).Truncate(2 * time.Second)
		to = to.Truncate(2 * time.Second)
		for bucket := from.Truncate(blockWriteCell); bucket.Before(to); bucket = bucket.Add(blockWriteCell) {
			left, right := bucket, bucket.Add(blockWriteCell)
			if from.After(left) {
				left = from
			}
			if to.Before(right) {
				right = to
			}
			if right.After(left) {
				observed := int64(right.Sub(left))
				totals.merge(blockWriteTotals{First: left.UnixNano(), Last: right.UnixNano(), Observed: observed, Common: observed,
					Bytes: bytesAt(bucket, uint64(right.Sub(left)/time.Second), weights[key])})
			}
		}
		return totals, false
	}
	var live []BlockWriteInterval
	if period == "live" && baseBytesPerSecond != 0 {
		const step = 2 * time.Second
		for end := start.Truncate(step).Add(2 * step); !end.After(now); end = end.Add(step) {
			from := end.Add(-step)
			profileAt := from.Truncate(blockWriteCell)
			// Keep the 2-second chart animated with a shared short-term profile.
			wave := 0.92 + 0.24*math.Sin(float64(from.Unix())/11.0) + 0.13*math.Cos(float64(from.Unix())/4.2)
			liveBytes := func(weight uint64) uint64 {
				return uint64(float64(bytesAt(profileAt, 2, weight)/512)*wave) * 512
			}
			disk := liveBytes(100)
			interval := BlockWriteInterval{StartedAt: from, EndedAt: end, DiskBytes: &disk, PartitionBytes: make(map[string]uint64, len(parts))}
			for _, part := range parts {
				interval.PartitionBytes[part.Device] = liveBytes(part.Percent)
			}
			live = append(live, interval)
		}
	}
	r := buildBlockWriteReport(device, device, period, start, now, width, partitions, true, live, read)
	r.Demo = true
	return r
}
