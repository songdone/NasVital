package server

import (
	"encoding/binary"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"emmcguard/internal/emmc"
	"emmcguard/internal/health"
)

type ext4SuperCacheEntry struct {
	checkedAt  time.Time
	ok         bool
	createdAt  time.Time
	filesystem os.FileInfo
	deviceNode os.FileInfo
	lastKB     uint64
}

type ext4Cache struct {
	mu      sync.Mutex
	entries map[string]ext4SuperCacheEntry
}

func newExt4Cache() *ext4Cache {
	return &ext4Cache{entries: make(map[string]ext4SuperCacheEntry)}
}

func hasAnyCoreSystemMount(mps []string) bool {
	for _, mp := range mps {
		if isCoreSystemMount(mp) {
			return true
		}
	}
	return false
}

// shouldReadExt4Superblock 判断是否允许只读读取该分区的块设备超级块：
// 严格避开所有非系统盘（包括外接 USB 盘、休眠小容量 USB 机械盘、SD 读卡器及大容量机械数据盘），
// 仅对真正的板载 eMMC（mmcblk* 且 device/type == MMC）或挂载了核心系统目录（/、/boot、/zspace、/overlay、/logs）的非大容量旋转盘放行。
func shouldReadExt4Superblock(effectiveSysRoot, parent string, mountPoints ...string) bool {
	return shouldReadExt4SuperblockCtx(effectiveSysRoot, parent, 0, true, mountPoints...)
}

func shouldReadExt4SuperblockCtx(effectiveSysRoot, parent string, ext4PartCount int, hasAnyHostMounts bool, mountPoints ...string) bool {
	if strings.HasPrefix(parent, "mmcblk") {
		if effectiveSysRoot != "" {
			if rawType, err := os.ReadFile(filepath.Join(effectiveSysRoot, "block", parent, "device", "type")); err == nil {
				if dt := strings.TrimSpace(string(rawType)); dt != "" && !strings.EqualFold(dt, "MMC") {
					// 跳过插入的 SD/SDIO 存储卡，仅读取真正板载 eMMC
					return false
				}
			}
		}
		return true
	}
	hasCore := hasAnyCoreSystemMount(mountPoints)
	var isRot, hasRot bool
	var capBytes int64
	if effectiveSysRoot != "" {
		rotPath := filepath.Join(effectiveSysRoot, "block", parent, "queue", "rotational")
		if rotRaw, err := os.ReadFile(rotPath); err == nil {
			hasRot = true
			isRot = strings.TrimSpace(string(rotRaw)) == "1"
		}
		sizePath := filepath.Join(effectiveSysRoot, "block", parent, "size")
		if sizeRaw, serr := os.ReadFile(sizePath); serr == nil {
			if sec, perr := strconv.ParseInt(strings.TrimSpace(string(sizeRaw)), 10, 64); perr == nil && sec > 0 {
				capBytes = sec * 512
			}
		}
	}
	if hasRot && isRot {
		// 大容量或未知容量的旋转机械盘一律拒绝，杜绝唤醒休眠机械硬盘
		if capBytes <= 0 || capBytes > 135*1e9 {
			return false
		}
		if hasCore {
			return true
		}
		// 仅在缺少 pid:host 挂载表时，对多分区小容量（<=68GB，典型 Z425 桥接 eMMC）放行，绝不碰普通单分区外接 USB 盘
		return !hasAnyHostMounts && ext4PartCount >= 2 && capBytes <= 68*1e9 && health.IsBlockUSBBridge(effectiveSysRoot, parent)
	}
	if hasCore {
		return true
	}
	// 无核心系统挂载点时（哪怕是 <=135GB 非旋转外接 USB SSD），仅在缺少宿主机挂载表且符合多分区小容量系统盘特征时才读取
	return !hasAnyHostMounts && ext4PartCount >= 2 && capBytes > 0 && capBytes <= 68*1e9
}

const (
	ext4SuperblockOffset = 1024
	ext4MagicOffset      = 0x38
	ext4MagicValue       = 0xEF53
	ext4MkfsTimeOffset   = 0x108 // uint32 LE, UNIX timestamp when filesystem was created
	ext4KBytesWrOffset   = 0x178 // uint64 LE, cumulative KiB written saved in superblock
)

// readExt4SuperblockInfo 以严格只读方式读取 ext4 超级块（偏移 1024 起 512 字节），
// 提取文件系统创建时间（s_mkfs_time）与超级块累计写入量（s_kbytes_written）。
// 不依赖 dumpe2fs 等外部命令，读取失败或非 ext4 魔数时安静返回 false。
func readExt4SuperblockInfo(devPath string) (createdAt time.Time, kbytesWritten uint64, ok bool) {
	f, err := os.Open(devPath)
	if err != nil {
		return time.Time{}, 0, false
	}
	defer f.Close()

	buf := make([]byte, 512)
	if _, err := f.Seek(ext4SuperblockOffset, io.SeekStart); err != nil {
		return time.Time{}, 0, false
	}
	if _, err := io.ReadFull(f, buf); err != nil {
		return time.Time{}, 0, false
	}
	return parseExt4SuperblockBytes(buf, time.Now())
}

// parseExt4SuperblockBytes 解析 ext4 超级块 512 字节缓冲（独立导出便于单元测试）。
func parseExt4SuperblockBytes(buf []byte, now time.Time) (createdAt time.Time, kbytesWritten uint64, ok bool) {
	if len(buf) < ext4KBytesWrOffset+8 {
		return time.Time{}, 0, false
	}
	magic := binary.LittleEndian.Uint16(buf[ext4MagicOffset : ext4MagicOffset+2])
	if magic != ext4MagicValue {
		return time.Time{}, 0, false
	}
	mkfsSec := int64(binary.LittleEndian.Uint32(buf[ext4MkfsTimeOffset : ext4MkfsTimeOffset+4]))
	// 有效创建时间应在 2010-01-01 至当前时间 +1 天之间，过滤未初始化 0 值或异常时钟
	const minValidUnix = 1262304000
	if mkfsSec >= minValidUnix && mkfsSec <= now.Unix()+86400 {
		createdAt = time.Unix(mkfsSec, 0)
	}
	kbytesWritten = binary.LittleEndian.Uint64(buf[ext4KBytesWrOffset : ext4KBytesWrOffset+8])
	return createdAt, kbytesWritten, true
}

func resolveExt4SysDir(sysRoot string) (ext4Dir string, effectiveSysRoot string) {
	if sysRoot == "" {
		sysRoot = "/sys"
	}
	p := filepath.Join(sysRoot, "fs", "ext4")
	if _, err := os.Stat(p); err == nil {
		return p, sysRoot
	}
	return "", ""
}

// collectExt4ByDisk 扫描 /sys/fs/ext4/<分区>/lifetime_write_kbytes（以及只读超级块 s_mkfs_time），
// 按所属物理整盘分组返回跨重启累计写入明细。纯只读，严格避开机械数据盘。
func collectExt4ByDisk(sysRoot, devRoot string, mounts map[string]string, now time.Time) map[string][]emmc.Ext4PartitionInfo {
	return collectExt4ByDiskWithCache(sysRoot, devRoot, mounts, nil, now, nil)
}

func hasCoreHostMounts(mounts map[string]string, allMounts map[string][]string) bool {
	for _, mp := range mounts {
		if isCoreSystemMount(mp) {
			return true
		}
	}
	for _, mps := range allMounts {
		for _, mp := range mps {
			if isCoreSystemMount(mp) {
				return true
			}
		}
	}
	return false
}

func collectExt4ByDiskWithCache(sysRoot, devRoot string, mounts map[string]string, allMounts map[string][]string, now time.Time, cache *ext4Cache) map[string][]emmc.Ext4PartitionInfo {
	ext4Dir, effectiveSysRoot := resolveExt4SysDir(sysRoot)
	if ext4Dir == "" {
		return nil
	}
	entries, err := os.ReadDir(ext4Dir)
	if err != nil || len(entries) == 0 {
		return nil
	}
	if devRoot == "" {
		devRoot = "/dev"
	}

	hasAnyHostMounts := hasCoreHostMounts(mounts, allMounts)
	ext4CountByParent := make(map[string]int)
	parentHasCoreMount := make(map[string]bool)
	for _, e := range entries {
		name := e.Name()
		if name == "" || strings.HasPrefix(name, "loop") || strings.HasPrefix(name, "ram") || strings.HasPrefix(name, "dm-") || strings.HasPrefix(name, "md") {
			continue
		}
		parent := parentBlockDevice(name)
		ext4CountByParent[parent]++
		if mounts != nil && isCoreSystemMount(mounts[name]) {
			parentHasCoreMount[parent] = true
		}
		if allMounts != nil {
			for _, mp := range allMounts[name] {
				if isCoreSystemMount(mp) {
					parentHasCoreMount[parent] = true
					break
				}
			}
		}
	}

	byDisk := make(map[string][]emmc.Ext4PartitionInfo)
	for _, e := range entries {
		name := e.Name()
		if name == "" || strings.HasPrefix(name, "loop") || strings.HasPrefix(name, "ram") || strings.HasPrefix(name, "dm-") || strings.HasPrefix(name, "md") {
			continue
		}
		fsDir := filepath.Join(ext4Dir, name)
		fsInfo, err := os.Stat(fsDir)
		if err != nil || !fsInfo.IsDir() {
			continue
		}
		kbRaw, err := os.ReadFile(filepath.Join(fsDir, "lifetime_write_kbytes"))
		if err != nil {
			continue
		}
		kbVal, err := strconv.ParseUint(strings.TrimSpace(string(kbRaw)), 10, 64)
		if err != nil || kbVal > ^uint64(0)/1024 {
			continue
		}

		parent := parentBlockDevice(name)
		mp := ""
		if mounts != nil {
			mp = mounts[name]
		}
		var partMounts []string
		if allMounts != nil {
			partMounts = append(partMounts, allMounts[name]...)
		}
		if mp != "" {
			partMounts = append(partMounts, mp)
		} else if len(partMounts) > 0 {
			mp = partMounts[0]
		}

		var createdPtr *time.Time
		var ageDays float64
		devPath := filepath.Join(devRoot, name)

		if parentHasCoreMount[parent] && !hasAnyCoreSystemMount(partMounts) {
			partMounts = append(partMounts, "/")
		}
		if shouldReadExt4SuperblockCtx(effectiveSysRoot, parent, ext4CountByParent[parent], hasAnyHostMounts, partMounts...) {
			nodeInfo, _ := os.Stat(devPath)
			entry := ext4CreationSample(cache, devPath, fsInfo, nodeInfo, kbVal, now)
			if !entry.createdAt.IsZero() && !entry.createdAt.After(now) {
				created := entry.createdAt
				createdPtr = &created
				ageDays = now.Sub(created).Hours() / 24
			}
		}
		byDisk[parent] = append(byDisk[parent], emmc.Ext4PartitionInfo{
			Device:        name,
			MountPoint:    mp,
			LifetimeBytes: kbVal * 1024,
			CreatedAt:     createdPtr,
			AgeDays:       ageDays,
		})
	}

	// 计算每块整盘内各分区占比，按累计写入降序排列
	for disk, list := range byDisk {
		var total uint64
		for _, it := range list {
			total += it.LifetimeBytes
		}
		for i := range list {
			if total > 0 {
				pct := float64(list[i].LifetimeBytes) * 100.0 / float64(total)
				list[i].SharePercent = float64(int(pct*10+0.5)) / 10.0
			}
		}
		sort.SliceStable(list, func(i, j int) bool {
			if list[i].LifetimeBytes != list[j].LifetimeBytes {
				return list[i].LifetimeBytes > list[j].LifetimeBytes
			}
			return list[i].Device < list[j].Device
		})
		byDisk[disk] = list
	}
	return byDisk
}

func ext4CreationSample(cache *ext4Cache, path string, filesystem, deviceNode os.FileInfo, kb uint64, now time.Time) ext4SuperCacheEntry {
	if cache != nil {
		cache.mu.Lock()
		if entry, found := cache.entries[path]; found && os.SameFile(entry.filesystem, filesystem) && kb >= entry.lastKB {
			sameNode := deviceNode != nil && entry.deviceNode != nil && os.SameFile(entry.deviceNode, deviceNode)
			if (entry.ok && sameNode) || (!entry.ok && now.Sub(entry.checkedAt) < time.Hour && (sameNode || entry.deviceNode == nil && deviceNode == nil)) {
				entry.lastKB = kb
				cache.entries[path] = entry
				cache.mu.Unlock()
				return entry
			}
		}
		cache.mu.Unlock()
	}
	entry := ext4SuperCacheEntry{checkedAt: now, filesystem: filesystem, deviceNode: deviceNode, lastKB: kb}
	entry.createdAt, _, entry.ok = readExt4SuperblockInfo(path)
	if cache != nil {
		cache.mu.Lock()
		if newer, ok := cache.entries[path]; !ok || !newer.checkedAt.After(now) {
			cache.entries[path] = entry
		}
		cache.mu.Unlock()
	}
	return entry
}

// attachExt4ToDevice 将整盘名下采集到的 ext4 跨重启累计写入汇总挂到对应系统盘设备对象上。
// 建盘时间优先取写入占比最高的主力可写分区（如 /zspace），避免被出厂预制只读/小容量固件分区（如 /boot、/recovery）的旧母盘镜像时间拉偏。
func attachExt4ToDevice(dev *emmc.Device, parts []emmc.Ext4PartitionInfo) {
	if dev == nil || len(parts) == 0 {
		return
	}
	var total uint64
	var primaryCreated *time.Time
	var primaryAge, dailySum float64
	dailyComplete := true
	copied := make([]emmc.Ext4PartitionInfo, len(parts))
	copy(copied, parts)

	for _, p := range copied {
		total += p.LifetimeBytes
		if p.LifetimeBytes > 0 {
			if p.CreatedAt != nil && p.AgeDays >= 1 {
				dailySum += float64(p.LifetimeBytes) / p.AgeDays
			} else {
				dailyComplete = false
			}
		}
		if primaryCreated == nil && p.CreatedAt != nil {
			c := *p.CreatedAt
			primaryCreated = &c
			primaryAge = p.AgeDays
		}
	}
	dev.Ext4Partitions = copied
	dev.Ext4TotalWrittenBytes = total
	dev.Ext4CreatedAt = primaryCreated
	dev.Ext4AgeDays = primaryAge
	dev.Ext4DailyAvgBytes = 0
	if dailyComplete {
		dev.Ext4DailyAvgBytes = dailySum
	}
}
