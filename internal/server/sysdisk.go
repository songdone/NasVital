package server

import (
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"emmcguard/internal/emmc"
	"emmcguard/internal/health"
)

var (
	partSuffixDigitDiskRe  = regexp.MustCompile(`^((?:nvme\d+n\d+|mmcblk\d+|loop\d+))p(\d+)$`)
	partSuffixLetterDiskRe = regexp.MustCompile(`^((?:sd|vd|hd|xvd)[a-z]{1,2})(\d+)$`)
)

// isPartitionOf 判断 partName 是否为整盘 diskName 的子分区（兼容 mmcblk0p1、nvme0n1p5、sda2）。
func isPartitionOf(partName, diskName string) bool {
	if partName == "" || diskName == "" || partName == diskName {
		return false
	}
	if m := partSuffixDigitDiskRe.FindStringSubmatch(partName); len(m) == 3 {
		return m[1] == diskName
	}
	if m := partSuffixLetterDiskRe.FindStringSubmatch(partName); len(m) == 3 {
		return m[1] == diskName
	}
	return false
}

// parentBlockDevice 将分区名还原为其所属整盘名（如 nvme0n1p3 -> nvme0n1，sda2 -> sda）。
func parentBlockDevice(devName string) string {
	devName = filepath.Base(strings.TrimSpace(devName))
	if m := partSuffixDigitDiskRe.FindStringSubmatch(devName); len(m) == 3 {
		return m[1]
	}
	if m := partSuffixLetterDiskRe.FindStringSubmatch(devName); len(m) == 3 {
		return m[1]
	}
	return devName
}

func isCoreSystemMount(mp string) bool {
	switch mp {
	case "/", "/boot", "/boot/efi", "/zspace", "/zspace/applications/logs", "/overlay", "/logs":
		return true
	}
	return strings.HasPrefix(mp, "/zspace/applications/logs/")
}

func hasZSpaceSystemMount(mps []string) bool {
	for _, mp := range mps {
		if mp == "/zspace" || mp == "/overlay" || mp == "/logs" || mp == "/zspace/applications/logs" || strings.HasPrefix(mp, "/zspace/applications/logs/") {
			return true
		}
	}
	return false
}

// isBayHubBridgedEMMC 识别经 BayHub / O2Micro PCIe-to-eMMC 桥接暴露为 NVMe 的板载 eMMC 芯片（如极空间 Z423 的 BAYHUB Samsung-BJTD4R-0x0003-32GB）。
func isBayHubBridgedEMMC(d health.DiskSMART) bool {
	short := filepath.Base(strings.TrimSpace(d.Device))
	isNVMe := strings.HasPrefix(short, "nvme") || d.Kind == "NVMe SSD"
	if !isNVMe {
		return false
	}
	up := strings.ToUpper(strings.TrimSpace(d.Model))
	isBridge := strings.Contains(up, "BAYHUB") || strings.Contains(up, "O2MICRO") || strings.Contains(up, "BH72") || strings.Contains(up, "BJTD4R") || strings.Contains(up, "AJTD4R") || strings.Contains(up, "EMMC")
	if !isBridge {
		return false
	}
	// 板载 eMMC 常见容量为 8~128GB（含少量标称余量 <= 135GB），排除大容量用户 NVMe 数据盘。
	if d.CapacityBytes > 135*1e9 {
		return false
	}
	return true
}

// isSmallZSpaceBridgedNVMe 兜底识别未暴露 BAYHUB 字样、但容量 <= 135GB 且挂载了极空间系统分区的 NVMe 桥接 eMMC。
func isSmallZSpaceBridgedNVMe(d health.DiskSMART, sysMounts []string) bool {
	short := filepath.Base(strings.TrimSpace(d.Device))
	if !(strings.HasPrefix(short, "nvme") || d.Kind == "NVMe SSD") {
		return false
	}
	if d.CapacityBytes <= 0 || d.CapacityBytes > 135*1e9 {
		return false
	}
	return hasZSpaceSystemMount(sysMounts)
}

// isBridgedSATAEMMC 识别极空间 Z425 旗舰版等经 USB/SATA 桥接暴露为 /dev/sd* 的小容量（<=135GB）板载 eMMC。
// 注意：USB-to-eMMC 桥接（如 Genesys Logic 05e3:0756）常因无 SCSI VPD 0xB1 页导致内核 queue/rotational=1，
// 因此只要存在明确极空间系统挂载（/overlay / /zspace / /logs）、属于 USB 桥接（无真实转速 RPM==0）或满足小容量无 SMART+多 ext4 分区条件，均正确识别。
func isBridgedSATAEMMC(d health.DiskSMART, sysMounts []string, ext4Parts []emmc.Ext4PartitionInfo, hasAnyHostMounts bool) bool {
	short := filepath.Base(strings.TrimSpace(d.Device))
	if !strings.HasPrefix(short, "sd") {
		return false
	}
	if d.CapacityBytes <= 0 || d.CapacityBytes > 135*1e9 {
		return false
	}
	// 真正上报机械转速（如 5400/7200 RPM）的机械硬盘绝不是桥接 eMMC
	if d.RPM > 0 {
		return false
	}
	isUSB := strings.EqualFold(d.Transport, "usb") || d.USBVidPid != "" || strings.EqualFold(d.Kind, "USB Disk")
	if d.Kind == "HDD" && !isUSB && !hasZSpaceSystemMount(sysMounts) {
		return false
	}
	if hasZSpaceSystemMount(sysMounts) {
		return true
	}
	// 容器未开启 pid: host 读不到宿主机 mountinfo 时：仅对真正不支持透传的小容量（<=68GB，典型 Z425 32/64GB）
	// 且拥有 >=2 个 ext4 系统分区的盘兜底识别为桥接 eMMC；若仅为默认 USB 避让或手动排除，不强行误判为板载桥接 eMMC（除已知 Genesys 05e3: 桥接芯片外）。
	isKnownBridgeChip := strings.HasPrefix(strings.ToLower(d.USBVidPid), "05e3:")
	if !hasAnyHostMounts && !d.Available && d.CapacityBytes <= 68*1e9 && len(ext4Parts) >= 2 &&
		(isKnownBridgeChip || (d.SkipReason != "usb_skipped" && d.SkipReason != "excluded")) {
		return true
	}
	return false
}

func inferManufacturerFromModel(model string) string {
	up := strings.ToUpper(model)
	switch {
	case strings.Contains(up, "SAMSUNG"):
		return "Samsung"
	case strings.Contains(up, "FORESEE") || strings.Contains(up, "LONGSYS"):
		return "FORESEE"
	case strings.Contains(up, "KIOXIA") || strings.Contains(up, "TOSHIBA"):
		return "Kioxia"
	case strings.Contains(up, "MICRON") || strings.Contains(up, "CRUCIAL"):
		return "Micron"
	case strings.Contains(up, "HYNIX"):
		return "SK Hynix"
	case strings.Contains(up, "SANDISK") || strings.Contains(up, "WESTERN DIGITAL") || strings.Contains(up, "WDC"):
		return "Western Digital / SanDisk"
	case strings.Contains(up, "KINGSTON"):
		return "Kingston"
	case strings.Contains(up, "YMTC") || strings.Contains(up, "ZHITAI"):
		return "YMTC"
	case strings.Contains(up, "INTEL") || strings.Contains(up, "SOLIDIGM"):
		return "Intel"
	case strings.Contains(up, "PHISON"):
		return "Phison"
	case strings.Contains(up, "BAYHUB"):
		return "BayHub"
	default:
		return ""
	}
}

type sysDiskRole struct {
	IsSystemDisk  bool
	IsBridgedEMMC bool
	RoleLabel     string
}

func diskSMARTToSystemDevice(d health.DiskSMART, kind, role, transportNote string, sysMounts []string, ext4Parts []emmc.Ext4PartitionInfo, enduranceFactor int) emmc.Device {
	return diskSMARTToSystemDeviceWithSettings(d, kind, role, transportNote, sysMounts, ext4Parts, enduranceFactor, health.DefaultProbeOptions(), true)
}

func diskSMARTToSystemDeviceWithOpts(d health.DiskSMART, kind, role, transportNote string, sysMounts []string, ext4Parts []emmc.Ext4PartitionInfo, enduranceFactor int, opts health.ProbeOptions) emmc.Device {
	return diskSMARTToSystemDeviceWithSettings(d, kind, role, transportNote, sysMounts, ext4Parts, enduranceFactor, opts, true)
}

func diskSMARTToSystemDeviceWithSettings(d health.DiskSMART, kind, role, transportNote string, sysMounts []string, ext4Parts []emmc.Ext4PartitionInfo, enduranceFactor int, opts health.ProbeOptions, showLifespanEstimate bool) emmc.Device {
	if enduranceFactor <= 0 {
		enduranceFactor = 1000
	}
	if opts.TempWarnHDD <= 0 {
		opts.TempWarnHDD = 52
	}
	if opts.TempWarnNVMe <= 0 {
		opts.TempWarnNVMe = 65
	}
	short := filepath.Base(strings.TrimSpace(d.Device))
	dev := emmc.Device{
		Name:              short,
		Path:              d.Device,
		Kind:              kind,
		Role:              role,
		TransportNote:     transportNote,
		Model:             strings.TrimSpace(d.Model),
		ManufacturerName:  inferManufacturerFromModel(d.Model),
		SizeBytes:         d.CapacityBytes,
		FlashRef:          emmc.LookupFlashRef("", inferManufacturerFromModel(d.Model), d.Model),
		LifeTimeTypA:      -1,
		LifeTimeTypB:      -1,
		PreEOLInfo:        -1,
		AvailableSpare:    d.AvailableSpare,
		TotalWrittenBytes: d.TotalWrittenBytes,
		PowerOnHours:      d.PowerOnHours,
		TempC:             d.TempC,
		CriticalWarning:   d.CriticalWarning,
		MediaErrors:       d.MediaErrors,
		UnsafeShutdowns:   d.UnsafeShutdowns,
		EstRemainDays:     d.EstRemainDays,
		EstTotalTBW:       d.EstTotalTBW,
		SMARTAvailable:    d.Available,
	}
	attachExt4ToDevice(&dev, ext4Parts)

	isNVMeBridged := kind == "emmc_nvme_bridge"
	isSATABridged := kind == "emmc_sata_bridge"
	kindCN := "系统盘"
	if isNVMeBridged {
		kindCN = "板载 eMMC（PCIe-NVMe 桥接）"
	} else if isSATABridged {
		kindCN = "板载 eMMC（USB/SATA 桥接）"
	} else if kind == "nvme_sys" {
		kindCN = "NVMe 系统盘"
	} else if kind == "sata_sys" {
		kindCN = "SATA 系统盘"
	}

	tempWarn := opts.TempWarnHDD
	if d.Kind == "NVMe SSD" || isNVMeBridged || kind == "nvme_sys" {
		tempWarn = opts.TempWarnNVMe
	}
	tempCrit := tempWarn + 10

	if d.Available {
		if isNVMeBridged || kind == "nvme_sys" {
			if d.Readings().CriticalWarning != nil {
				dev.RawPreEOL = fmt.Sprintf("0x%02x", d.CriticalWarning)
			}
		} else if d.SMARTPassed != nil {
			if *d.SMARTPassed {
				dev.RawPreEOL = "PASSED"
			} else {
				dev.RawPreEOL = "FAILED"
			}
		}

		usedPct := -1
		if d.UsedPercent != nil {
			usedPct = *d.UsedPercent
			dev.RawLifeTime = fmt.Sprintf("%d%%", usedPct)
		}

		lvl := d.HealthLevel
		if lvl != "ok" && lvl != "warn" && lvl != "crit" {
			lvl = "unknown"
		}
		// 保持与 /api/system 一致：按真实盘型与用户自定义温度阈值判定过热，同时检查坏道激增避免将坏扇区高危误标为过热
		newBad := d.ReallocatedDelta7d + d.PendingDelta7d
		lvlLabel := "暂无数据"
		switch lvl {
		case "ok":
			lvlLabel = "状态正常"
		case "warn":
			switch {
			case d.ReallocatedSectorCt > 0 || d.PendingSectorCt > 0 || newBad > 0:
				lvlLabel = "存在坏扇区"
			case d.AvailableSpare != nil && *d.AvailableSpare <= 20:
				lvlLabel = "备用块偏低"
			case usedPct >= 100:
				lvlLabel = "超出标称寿命"
			case usedPct >= 80:
				lvlLabel = "磨损偏高"
			case d.CRCDelta7d > 0:
				lvlLabel = "接口校验异常"
			case d.TempC >= tempWarn:
				lvlLabel = "温度偏高"
			default:
				lvlLabel = "需要关注"
			}
		case "crit":
			switch {
			case d.TempC >= tempCrit && newBad < 3 && d.CriticalWarning == 0 && d.MediaErrors == 0 && d.UncorrectableSectorCt == 0 && (d.SMARTPassed == nil || *d.SMARTPassed) && (d.AvailableSpare == nil || *d.AvailableSpare > 10):
				lvlLabel = "严重过热（高危）"
			default:
				lvlLabel = "临近失效（高危）"
			}
		}

		headline := d.HealthHeadline
		advice := "保持日常备份习惯即可，可结合日写入趋势与热点分区持续观察。"
		if lvl == "ok" && usedPct >= 0 {
			rem := 100 - usedPct
			if rem < 0 {
				rem = 0
			}
			spareTxt := ""
			if d.AvailableSpare != nil {
				spareTxt = fmt.Sprintf("，备用块 %d%%", *d.AvailableSpare)
			}
			headline = fmt.Sprintf("%s健康状态良好，已用寿命 %d%%（余 %d%%）%s。", kindCN, usedPct, rem, spareTxt)
		} else if lvl == "warn" {
			hasBadOrSpare := d.ReallocatedSectorCt > 0 || d.PendingSectorCt > 0 || newBad > 0 || (d.AvailableSpare != nil && *d.AvailableSpare <= 20)
			if !hasBadOrSpare && d.TempC < tempWarn && d.CRCDelta7d == 0 {
				if usedPct >= 100 {
					headline = fmt.Sprintf("%s已用寿命达 %d%%，已超标称擦写预算但目前无硬件紧急告警，并非立刻损坏。", kindCN, usedPct)
				} else if usedPct >= 80 {
					headline = fmt.Sprintf("%s已用寿命达 %d%%（余 %d%%），仍可正常使用，建议留意后台写入负载并做好日常备份。", kindCN, usedPct, maxIntLocal(0, 100-usedPct))
				}
			}
			advice = "照片与文件保存在独立硬盘存储池中，与系统盘物理隔离；建议通过热点分区与「系统盘」进程排行观察高写入来源，并保持定期备份习惯。"
		} else if lvl == "crit" {
			advice = "你的照片与文件保存在独立存储池中不会直接随系统盘丢失，建议立即导出系统配置、加强重要数据备份并提前规划维护。"
		}

		src := "nvme_smart"
		if kind == "sata_sys" || isSATABridged {
			src = "ata_smart"
		}
		dev.Health = emmc.Health{
			Level:       lvl,
			LevelLabel:  lvlLabel,
			UsedPercent: usedPct,
			Headline:    headline,
			Advice:      advice,
			Source:      src,
		}
	} else if dev.Ext4TotalWrittenBytes > 0 {
		// Z425 旗舰版等 USB/SATA 桥接 eMMC 或避让 SMART 的 USB 系统盘，Linux 内核仍完整记录 ext4 超级块跨重启累计写入。
		writtenTB := float64(dev.Ext4TotalWrittenBytes) / 1e12
		ageTxt := ""
		if dev.Ext4AgeDays >= 1 {
			ageTxt = fmt.Sprintf(" / 分区建盘约 %.0f 天", dev.Ext4AgeDays)
		}
		reasonPrefix := kindCN + "不支持 SMART 透传"
		switch d.SkipReason {
		case "usb_skipped":
			reasonPrefix = kindCN + "（当前已默认避让 USB 外接盘 SMART 轮询）"
		case "excluded":
			reasonPrefix = kindCN + "（已在设置中手动排除 SMART 轮询）"
		case "breaker_timeout":
			reasonPrefix = kindCN + "（单次 SMART 探测超时已自动熔断）"
		case "unauthorized":
			reasonPrefix = kindCN + "（未授权读取 SMART，请确认已开启 privileged: true）"
		case "no_smartctl":
			reasonPrefix = kindCN + "（缺少 smartctl 工具暂未读取 SMART）"
		case "standby":
			reasonPrefix = kindCN + "（当前休眠避让未读取 SMART）"
		case "breaker_unsupported", "unsupported":
			reasonPrefix = kindCN + "不支持 SMART 透传"
		}
		if !showLifespanEstimate || dev.SizeBytes <= 0 {
			lvl := "unknown"
			lvlLabel := "ext4 实测追踪"
			if d.SkipReason == "breaker_timeout" {
				lvl = "warn"
				lvlLabel = "探测已熔断"
			}
			dev.Health = emmc.Health{
				Level:       lvl,
				LevelLabel:  lvlLabel,
				UsedPercent: -1,
				Headline:    fmt.Sprintf("%s，当前展示 ext4 超级块建盘累计写入（%.2f TB%s）。", reasonPrefix, writtenTB, ageTxt),
				Advice:      "当前仅展示真实文件系统累计写入量与实时写入速率，照片与个人文件保存在独立存储池中不受系统盘直接影响。",
				Source:      "ext4_lifetime",
			}
		} else {
			usedPct := -1
			lvl := "ok"
			lvlLabel := "状态正常（估算）"
			if dev.SizeBytes > 0 {
				budget := float64(dev.SizeBytes) * float64(enduranceFactor)
				u := int(float64(dev.Ext4TotalWrittenBytes)*100.0/budget + 0.5)
				if u > 100 {
					u = 100
				}
				usedPct = u
				if u >= 100 {
					lvl = "warn"
					lvlLabel = "超出标称（估算）"
				} else if u >= 80 {
					lvl = "warn"
					lvlLabel = "磨损偏高（估算）"
				}
			}
			if d.SkipReason == "breaker_timeout" && lvl == "ok" {
				lvl = "warn"
				lvlLabel = "探测已熔断"
			}
			usedTxt := ""
			if usedPct >= 0 {
				usedTxt = fmt.Sprintf("，按 %d× 基准推算已用约 %d%%", enduranceFactor, usedPct)
			}
			dev.Health = emmc.Health{
				Level:       lvl,
				LevelLabel:  lvlLabel,
				UsedPercent: usedPct,
				Headline:    fmt.Sprintf("%s，已基于 ext4 超级块建盘累计写入（%.2f TB%s）估算损耗%s。", reasonPrefix, writtenTB, ageTxt, usedTxt),
				Advice:      "当前为基于文件系统跨重启累计写入的保守估值，可在顶部主卡右上角「耐写基准」或「设置 → 监测告警」按实际闪存工艺切换；照片与文件在独立存储池中不受系统盘直接影响。",
				Source:      "ext4_lifetime",
			}
		}
		if d.Note != "" && d.SkipReason != "" && d.SkipReason != "unsupported" && d.SkipReason != "breaker_unsupported" {
			dev.Warnings = append(dev.Warnings, d.Note)
		}
	} else {
		lvl := "unknown"
		lvlLabel := "待授权读取"
		headline := fmt.Sprintf("已识别到 %s（%s），当前未获取到 SMART 或 ext4 累计写入读数。", kindCN, short)
		advice := "请确认 Compose 中已启用 privileged: true 与 pid: host；实时写入曲线与日写入趋势仍可正常查看。"
		switch d.SkipReason {
		case "usb_skipped":
			lvlLabel = "USB 已避让"
			headline = fmt.Sprintf("已识别到 %s（%s），因默认开启「跳过 USB 外接盘 SMART 轮询」暂未读取 SMART。", kindCN, short)
			advice = "若确认该 USB 系统盘盒稳定支持 SMART 透传，可在「设置 → 监测告警」关闭 USB 避让开关；实时读写速率与日写入趋势不受影响。"
		case "excluded":
			lvlLabel = "已排除 SMART"
			headline = fmt.Sprintf("已识别到 %s（%s），该盘命中「设置 → 监测告警」的 SMART 排除规则。", kindCN, short)
			advice = "如需恢复 SMART 读取，请从设置页的排除列表中移除该盘；实时读写速率仍持续采集。"
		case "breaker_timeout":
			lvl = "warn"
			lvlLabel = "探测已熔断"
			headline = fmt.Sprintf("已识别到 %s（%s），因单次 SMART 探测超时/传输异常已自动熔断 24 小时保护磁盘。", kindCN, short)
			advice = "已停止向该盘下发 SMART 命令避免触发链路复位；如需重试可在设置页调整 SMART 选项触发重新探测。"
		case "breaker_unsupported", "unsupported":
			lvlLabel = "不支持透传"
			headline = fmt.Sprintf("已识别到 %s（%s），设备或桥接主控不支持 SMART 透传。", kindCN, short)
			advice = "这属于桥接主控/硬件限制而非权限问题；实时读写速率与日写入趋势仍可正常查看。"
		case "standby":
			lvlLabel = "休眠避让"
			headline = fmt.Sprintf("已识别到 %s（%s），磁盘当前处于休眠状态已跳过 SMART 轮询。", kindCN, short)
			advice = "磁盘恢复活动后将在下一次巡检自动读取 SMART 状态。"
		case "no_smartctl":
			lvlLabel = "缺少工具"
			headline = fmt.Sprintf("已识别到 %s（%s），运行环境中未找到 smartctl 命令。", kindCN, short)
			advice = "建议使用官方镜像部署以内置 smartmontools；实时读写速率不受影响。"
		}
		dev.Health = emmc.Health{
			Level:       lvl,
			LevelLabel:  lvlLabel,
			UsedPercent: -1,
			Headline:    headline,
			Advice:      advice,
			Source:      "sysfs",
		}
		if d.Note != "" {
			dev.Warnings = append(dev.Warnings, d.Note)
		}
	}
	if !showLifespanEstimate {
		dev.EstRemainDays = nil
		dev.EstTotalTBW = nil
	}

	if isNVMeBridged && role == "双系统备盘" && len(sysMounts) == 0 {
		dev.Warnings = append(dev.Warnings, "当前为未挂载的双系统备用 eMMC 分区（正常冗余待命状态），实时写入速率通常为 0 B/s。")
	}

	return dev
}

func maxIntLocal(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// classifyAndBuildSystemDevices 负责系统盘识别与多形态兼容：
// 1. 原生 /sys/block/mmcblk*（挂载 ext4 出厂累计写入）
// 2. BayHub / O2Micro PCIe-NVMe 桥接板载 eMMC（如极空间 Z423 双 32GB eMMC）
// 3. USB / SATA 桥接小容量板载 eMMC（如极空间 Z425 /dev/sda，无 SMART 时自动启用 ext4 超级块估算）
// 4. 挂载 / 或 /boot 的通用 NVMe / SATA 系统盘（飞牛 / 群晖 / 通用 Linux）
func classifyAndBuildSystemDevices(nativeEMMC []emmc.Device, sysDisks []health.DiskSMART, allMounts map[string][]string, ext4ByDisk map[string][]emmc.Ext4PartitionInfo) ([]emmc.Device, map[string]sysDiskRole) {
	return classifyAndBuildSystemDevicesWithFactor(nativeEMMC, sysDisks, allMounts, ext4ByDisk, 1000)
}

func classifyAndBuildSystemDevicesWithFactor(nativeEMMC []emmc.Device, sysDisks []health.DiskSMART, allMounts map[string][]string, ext4ByDisk map[string][]emmc.Ext4PartitionInfo, enduranceFactor int) ([]emmc.Device, map[string]sysDiskRole) {
	return classifyAndBuildSystemDevicesWithOpts(nativeEMMC, sysDisks, allMounts, ext4ByDisk, enduranceFactor, health.DefaultProbeOptions())
}

func classifyAndBuildSystemDevicesWithOpts(nativeEMMC []emmc.Device, sysDisks []health.DiskSMART, allMounts map[string][]string, ext4ByDisk map[string][]emmc.Ext4PartitionInfo, enduranceFactor int, opts health.ProbeOptions) ([]emmc.Device, map[string]sysDiskRole) {
	return classifyAndBuildSystemDevicesWithSettings(nativeEMMC, sysDisks, allMounts, ext4ByDisk, enduranceFactor, opts, true)
}

func classifyAndBuildSystemDevicesWithSettings(nativeEMMC []emmc.Device, sysDisks []health.DiskSMART, allMounts map[string][]string, ext4ByDisk map[string][]emmc.Ext4PartitionInfo, enduranceFactor int, opts health.ProbeOptions, showLifespanEstimate bool) ([]emmc.Device, map[string]sysDiskRole) {
	if enduranceFactor <= 0 {
		enduranceFactor = 1000
	}
	roles := make(map[string]sysDiskRole)

	// 汇总每块物理整盘挂载了哪些核心系统目录（如 /、/boot/efi、/zspace、/zspace/applications/logs、/overlay）
	sysMountsByDisk := make(map[string][]string)
	hasRootByDisk := make(map[string]bool)
	for devName, mps := range allMounts {
		parent := parentBlockDevice(devName)
		for _, mp := range mps {
			if !isCoreSystemMount(mp) {
				continue
			}
			sysMountsByDisk[parent] = append(sysMountsByDisk[parent], mp)
			if mp == "/" {
				hasRootByDisk[parent] = true
			}
		}
	}
	hasAnyHostMounts := len(sysMountsByDisk) > 0

	// 无论是否存在原生 mmcblk*，先给物理盘中的 NVMe 桥接 eMMC 打上准确角色标识
	var bridgedNVMe []health.DiskSMART
	for _, d := range sysDisks {
		short := filepath.Base(strings.TrimSpace(d.Device))
		if isBayHubBridgedEMMC(d) || isSmallZSpaceBridgedNVMe(d, sysMountsByDisk[short]) {
			bridgedNVMe = append(bridgedNVMe, d)
			roleLabel := "板载 eMMC 双系统备盘"
			if len(sysMountsByDisk[short]) > 0 {
				roleLabel = "板载 eMMC 主系统盘"
			}
			roles[short] = sysDiskRole{
				IsSystemDisk:  true,
				IsBridgedEMMC: true,
				RoleLabel:     roleLabel,
			}
		}
	}

	// 1. 存在原生 mmcblk*：保持原行为不变，并附加 ext4 出厂累计写入统计
	if len(nativeEMMC) > 0 {
		out := make([]emmc.Device, len(nativeEMMC))
		copy(out, nativeEMMC)
		for i := range out {
			if parts := ext4ByDisk[out[i].Name]; len(parts) > 0 {
				attachExt4ToDevice(&out[i], parts)
			}
		}
		return out, roles
	}

	// 2. 无原生 mmcblk*，但检测到 PCIe-NVMe 桥接板载 eMMC（极空间 Z423 / 同类旗舰桥接方案）
	if len(bridgedNVMe) > 0 {
		sort.SliceStable(bridgedNVMe, func(i, j int) bool {
			si := filepath.Base(bridgedNVMe[i].Device)
			sj := filepath.Base(bridgedNVMe[j].Device)
			ri := hasRootByDisk[si]
			rj := hasRootByDisk[sj]
			if ri != rj {
				return ri
			}
			mi := len(sysMountsByDisk[si]) > 0
			mj := len(sysMountsByDisk[sj]) > 0
			if mi != mj {
				return mi
			}
			return si < sj
		})
		out := make([]emmc.Device, 0, len(bridgedNVMe))
		for idx, d := range bridgedNVMe {
			short := filepath.Base(d.Device)
			role := "双系统备盘"
			if len(sysMountsByDisk[short]) > 0 {
				role = "主系统盘"
			} else if len(bridgedNVMe) == 1 {
				role = "主系统盘"
			} else if idx == 0 && !hasAnyHostMounts {
				role = "主系统盘"
			}
			if role == "主系统盘" {
				roles[short] = sysDiskRole{IsSystemDisk: true, IsBridgedEMMC: true, RoleLabel: "板载 eMMC 主系统盘"}
			}
			note := "BayHub PCIe-NVMe 桥接 eMMC"
			if !isBayHubBridgedEMMC(d) {
				note = "PCIe-NVMe 桥接板载 eMMC"
			}
			out = append(out, diskSMARTToSystemDeviceWithSettings(d, "emmc_nvme_bridge", role, note, sysMountsByDisk[short], ext4ByDisk[short], enduranceFactor, opts, showLifespanEstimate))
		}
		return out, roles
	}

	// 3. 识别极空间 Z425 旗舰版等经 USB/SATA 桥接暴露为 /dev/sd* 的小容量板载 eMMC（含无 pid:host 时的 ext4 兜底）
	var bridgedSATA []health.DiskSMART
	for _, d := range sysDisks {
		short := filepath.Base(strings.TrimSpace(d.Device))
		if isBridgedSATAEMMC(d, sysMountsByDisk[short], ext4ByDisk[short], hasAnyHostMounts) {
			bridgedSATA = append(bridgedSATA, d)
			roles[short] = sysDiskRole{
				IsSystemDisk:  true,
				IsBridgedEMMC: true,
				RoleLabel:     "板载 eMMC（桥接系统盘）",
			}
		}
	}
	if len(bridgedSATA) > 0 {
		sort.SliceStable(bridgedSATA, func(i, j int) bool {
			si := filepath.Base(bridgedSATA[i].Device)
			sj := filepath.Base(bridgedSATA[j].Device)
			return len(ext4ByDisk[si]) > len(ext4ByDisk[sj])
		})
		out := make([]emmc.Device, 0, len(bridgedSATA))
		for idx, d := range bridgedSATA {
			short := filepath.Base(d.Device)
			note := "USB/SATA 桥接板载 eMMC"
			ext4ModeLabel := "ext4 超级块实测"
			if showLifespanEstimate {
				ext4ModeLabel = "ext4 超级块估算"
			}
			if strings.HasPrefix(strings.ToLower(d.USBVidPid), "05e3:") {
				note = fmt.Sprintf("USB 桥接 eMMC（Genesys Logic %s · %s）", d.USBVidPid, ext4ModeLabel)
				if d.Model == "" {
					d.Model = "Genesys USB-eMMC (" + d.USBVidPid + ")"
				}
			} else if d.USBVidPid != "" {
				note = fmt.Sprintf("USB 桥接 eMMC（%s · %s）", d.USBVidPid, ext4ModeLabel)
			} else if !d.Available && len(ext4ByDisk[short]) > 0 {
				note = fmt.Sprintf("USB/SATA 桥接 eMMC（%s）", ext4ModeLabel)
			}
			role := "主系统盘"
			if idx > 0 && len(sysMountsByDisk[short]) == 0 {
				role = "双系统备盘"
				roles[short] = sysDiskRole{IsSystemDisk: true, IsBridgedEMMC: true, RoleLabel: "板载 eMMC 双系统备盘"}
			}
			out = append(out, diskSMARTToSystemDeviceWithSettings(d, "emmc_sata_bridge", role, note, sysMountsByDisk[short], ext4ByDisk[short], enduranceFactor, opts, showLifespanEstimate))
		}
		return out, roles
	}

	// 4. 兜底：无 pid:host 时的 NVMe ext4 系统盘识别，或挂载了 /、/boot 的通用 NVMe/SATA 系统盘（飞牛/群晖/Linux）
	var genericSys []health.DiskSMART
	for _, d := range sysDisks {
		short := filepath.Base(strings.TrimSpace(d.Device))
		if len(sysMountsByDisk[short]) == 0 {
			if hasAnyHostMounts || d.CapacityBytes <= 0 || d.CapacityBytes > 135*1e9 || len(ext4ByDisk[short]) < 2 {
				continue
			}
		}
		genericSys = append(genericSys, d)
		roles[short] = sysDiskRole{
			IsSystemDisk:  true,
			IsBridgedEMMC: false,
			RoleLabel:     "系统盘",
		}
	}
	if len(genericSys) == 0 {
		return nil, roles
	}

	sort.SliceStable(genericSys, func(i, j int) bool {
		si := filepath.Base(genericSys[i].Device)
		sj := filepath.Base(genericSys[j].Device)
		if hasRootByDisk[si] != hasRootByDisk[sj] {
			return hasRootByDisk[si]
		}
		return si < sj
	})

	out := make([]emmc.Device, 0, len(genericSys))
	for _, d := range genericSys {
		short := filepath.Base(d.Device)
		kind := "sata_sys"
		note := d.Kind + " 系统盘"
		if strings.HasPrefix(short, "nvme") || d.Kind == "NVMe SSD" {
			kind = "nvme_sys"
			note = "NVMe SSD 系统盘"
		}
		out = append(out, diskSMARTToSystemDeviceWithSettings(d, kind, "系统盘", note, sysMountsByDisk[short], ext4ByDisk[short], enduranceFactor, opts, showLifespanEstimate))
	}
	return out, roles
}
