package server

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
	"time"

	"emmcguard/internal/emmc"
)

func TestExt4ReformatKeepsObservedZeroAndNewCreationTime(t *testing.T) {
	sys, devRoot := t.TempDir(), t.TempDir()
	const partition = "mmcblk0p1"
	counter := filepath.Join(sys, "fs", "ext4", partition, "lifetime_write_kbytes")
	devPath := filepath.Join(devRoot, partition)
	now := time.Now().Truncate(time.Second)
	setPartition := func(created time.Time, kernelKB string, superblockKB uint64) {
		t.Helper()
		writeTestFile(t, counter, kernelKB)
		image := make([]byte, 2048)
		sb := image[ext4SuperblockOffset:]
		binary.LittleEndian.PutUint16(sb[ext4MagicOffset:], ext4MagicValue)
		binary.LittleEndian.PutUint32(sb[ext4MkfsTimeOffset:], uint32(created.Unix()))
		binary.LittleEndian.PutUint64(sb[ext4KBytesWrOffset:], superblockKB)
		if err := os.WriteFile(devPath, image, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cache := newExt4Cache()
	setPartition(now.Add(-40*24*time.Hour), "1024\n", 1024)
	before := collectExt4ByDiskWithCache(sys, devRoot, nil, nil, now, cache)["mmcblk0"]
	if len(before) != 1 || before[0].LifetimeBytes != 1024*1024 || before[0].AgeDays != 40 {
		t.Fatalf("unexpected baseline: %+v", before)
	}
	setPartition(now, "0\n", 99)
	after := collectExt4ByDiskWithCache(sys, devRoot, nil, nil, now.Add(time.Minute), cache)["mmcblk0"]
	if len(after) != 1 || after[0].LifetimeBytes != 0 || after[0].CreatedAt == nil || !after[0].CreatedAt.Equal(now) {
		t.Fatalf("new filesystem inherited stale bytes or creation date: %+v", after)
	}
}

func TestExt4DailyReferenceUsesEachFilesystemAge(t *testing.T) {
	now := time.Now()
	young, old := now.Add(-10*24*time.Hour), now.Add(-100*24*time.Hour)
	parts := []emmc.Ext4PartitionInfo{
		{Device: "sda1", LifetimeBytes: 2000, CreatedAt: &young, AgeDays: 10},
		{Device: "sda2", LifetimeBytes: 1000, CreatedAt: &old, AgeDays: 100},
	}
	var disk emmc.Device
	attachExt4ToDevice(&disk, parts)
	if disk.Ext4TotalWrittenBytes != 3000 || disk.Ext4DailyAvgBytes != 210 {
		t.Fatalf("filesystem averages used another partition's age: %+v", disk)
	}
	attachExt4ToDevice(&disk, append(parts, emmc.Ext4PartitionInfo{Device: "sda3", LifetimeBytes: 500}))
	if disk.Ext4TotalWrittenBytes != 3500 || disk.Ext4DailyAvgBytes != 0 {
		t.Fatalf("incomplete date coverage generated a whole set daily average: %+v", disk)
	}
}
