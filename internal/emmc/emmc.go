// Package emmc 扫描 Linux eMMC 设备的寿命健康信息（JEDEC EXT_CSD LIFE_TIME / PRE_EOL_INFO），
// 并把原始寄存器值翻译成普通用户能看懂的文字与风险等级。
//
// 参考标准：JEDEC JESD84-B51 EXT_CSD 字节 267（PRE_EOL_INFO）、268/269（DEVICE_LIFE_TIME_EST_TYP_A/B）。
// 内核通过 /sys/block/mmcblkN/device/life_time 和 /sys/block/mmcblkN/device/pre_eol_info 导出这两个字段。
package emmc

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Ext4PartitionInfo 记录单个 ext4 系统分区的跨重启历史累计写入（源自 /sys/fs/ext4/<dev>/lifetime_write_kbytes 与超级块创建时间）。
type Ext4PartitionInfo struct {
	Device        string     `json:"device"`
	MountPoint    string     `json:"mount_point,omitempty"`
	LifetimeBytes uint64     `json:"lifetime_bytes"`
	SharePercent  float64    `json:"share_percent"`
	CreatedAt     *time.Time `json:"created_at,omitempty"`
	AgeDays       float64    `json:"age_days,omitempty"`
}

// Device 是一块被扫描到的系统盘（原生 eMMC、BayHub/SATA 桥接 eMMC，或无 eMMC 时的 NVMe/SATA 系统盘）及其健康信息。
type Device struct {
	Name string `json:"name"` // 如 mmcblk0、nvme0n1 或 sda
	Path string `json:"path"` // /sys/block/mmcblk0 或 /dev/nvme0n1

	// Kind 区分系统盘形态：
	//   "emmc"             原生 Linux mmcblk* 板载 eMMC（JEDEC 寄存器）
	//   "emmc_nvme_bridge" 经 BayHub / O2Micro 等 PCIe-NVMe 桥接暴露为 NVMe 的板载 eMMC（如极空间 Z423）
	//   "emmc_sata_bridge" 经 USB / SATA 桥接暴露为 /dev/sd* 的板载 eMMC（如极空间 Z425，无 SMART 时由 ext4 超级块估算）
	//   "nvme_sys"         通用 NVMe SSD 系统盘（如飞牛/群晖/Linux 装在 NVMe 上）
	//   "sata_sys"         通用 SATA SSD / HDD 系统盘
	Kind          string `json:"kind,omitempty"`
	Role          string `json:"role,omitempty"`           // 如 "主系统盘" / "双系统备盘" / "系统盘"
	TransportNote string `json:"transport_note,omitempty"` // 如 "BayHub PCIe-NVMe 桥接 eMMC"

	Model            string `json:"model,omitempty"`
	Serial           string `json:"-"` // 硬件序列号绝不通过 API 暴露，防隐私泄露
	OEMID            string `json:"oemid,omitempty"`
	FirmwareRev      string `json:"firmware_rev,omitempty"`
	ManufacturerID   string `json:"manufacturer_id,omitempty"`
	ManufacturerName string `json:"manufacturer_name,omitempty"`
	ManufactureDate  string `json:"manufacture_date,omitempty"` // MM/YYYY
	SizeBytes        int64  `json:"size_bytes,omitempty"`

	// 公开芯片数据手册匹配到的颗粒工艺参考（仅在 manfid + PNM 命中时填充，绝不盲猜）。
	FlashRef *FlashRef `json:"flash_ref,omitempty"`

	// 原始寄存器文本，便于懂行的用户核对/截图反馈。
	RawLifeTime string `json:"raw_life_time,omitempty"`    // 如 "0x0b 0x0b"
	RawPreEOL   string `json:"raw_pre_eol_info,omitempty"` // 如 "0x01"

	// 解析出的数值（-1 表示缺失/不支持该字段）。
	LifeTimeTypA int `json:"life_time_typ_a"` // SLC 缓存区域磨损档位，0~10，11 表示超出预估
	LifeTimeTypB int `json:"life_time_typ_b"` // MLC 主存储区域磨损档位
	PreEOLInfo   int `json:"pre_eol_info"`    // 0 未定义 / 1 正常 / 2 警告 / 3 紧急

	// 桥接 eMMC（如 Z423 BayHub）或 NVMe/SATA 系统盘专属 SMART 精细健康指标。
	AvailableSpare    *int     `json:"available_spare,omitempty"`
	TotalWrittenBytes int64    `json:"total_written_bytes,omitempty"`
	PowerOnHours      int64    `json:"power_on_hours,omitempty"`
	TempC             float64  `json:"temp_c,omitempty"`
	CriticalWarning   int64    `json:"critical_warning,omitempty"`
	MediaErrors       int64    `json:"media_errors,omitempty"`
	UnsafeShutdowns   int64    `json:"unsafe_shutdowns,omitempty"`
	EstRemainDays     *float64 `json:"est_remain_days,omitempty"`
	EstTotalTBW       *float64 `json:"est_total_tbw,omitempty"`
	SMARTAvailable    bool     `json:"smart_available,omitempty"`

	// Ext4 超级块跨重启累计写入（覆盖全机型系统分区，且为 Z425 等无 SMART 桥接盘提供估算依据）。
	Ext4TotalWrittenBytes uint64              `json:"ext4_total_written_bytes,omitempty"`
	Ext4CreatedAt         *time.Time          `json:"ext4_created_at,omitempty"`
	Ext4AgeDays           float64             `json:"ext4_age_days,omitempty"`
	Ext4DailyAvgBytes     float64             `json:"ext4_daily_avg_bytes,omitempty"`
	Ext4Partitions        []Ext4PartitionInfo `json:"ext4_partitions,omitempty"`

	// Interpret() 或系统盘桥接转换填充的解读结果。
	Health Health `json:"health"`

	Warnings []string `json:"warnings,omitempty"`
}

// Health 是面向普通用户的解读结果。
type Health struct {
	// Level: "unknown" | "ok" | "warn" | "crit"
	Level       string `json:"level"`
	LevelLabel  string `json:"level_label"`  // 正常 / 需要关注 / 高危
	UsedPercent int    `json:"used_percent"` // 估计已用寿命百分比下限，-1 表示无法估计
	Headline    string `json:"headline"`     // 一句话结论
	Advice      string `json:"advice"`       // 给小白的建议
	Source      string `json:"source"`       // 这个结论主要依据哪个字段
}

var mmcblkNameRe = regexp.MustCompile(`^mmcblk\d+$`)

// ScanDevices 遍历 sysRoot/block 下的 mmcblkN 设备（不含分区），读取其寿命寄存器。
// 默认优先读取 sysRoot（如 "/host/sys"），当宿主机不允许手动挂载 /sys（如极空间 Compose 校验）时自动回退到容器自带的 "/sys"。
func ScanDevices(sysRoot string) ([]Device, error) {
	if sysRoot == "" {
		sysRoot = "/sys"
	}
	blockDir := filepath.Join(sysRoot, "block")
	if filepath.Clean(sysRoot) != "/sys" {
		if _, err := os.Stat(blockDir); err != nil {
			blockDir = "/sys/block"
		}
	}
	entries, err := os.ReadDir(blockDir)
	if err != nil {
		return nil, fmt.Errorf("读取 %s 失败：%w", blockDir, err)
	}

	var devices []Device
	for _, e := range entries {
		name := e.Name()
		if !mmcblkNameRe.MatchString(name) {
			continue
		}
		devPath := filepath.Join(blockDir, name)
		devSysPath := filepath.Join(devPath, "device")
		if _, err := os.Stat(devSysPath); err != nil {
			// 没有 device/ 子目录的块设备不是我们关心的 eMMC 真实设备，跳过。
			continue
		}
		// 仅纳入真正的 eMMC（device/type == "MMC"），避免读卡器插入的 SD/SDIO 卡抢占系统盘识别。
		if devType := readTrim(filepath.Join(devSysPath, "type")); devType != "" && !strings.EqualFold(devType, "MMC") {
			continue
		}
		d := Device{Name: name, Path: devPath, Kind: "emmc", LifeTimeTypA: -1, LifeTimeTypB: -1, PreEOLInfo: -1}
		d.fillAttrs(devPath, devSysPath)
		d.Health = interpret(&d)
		devices = append(devices, d)
	}
	return devices, nil
}

func (d *Device) fillAttrs(devPath, devSysPath string) {
	d.Model = readTrim(filepath.Join(devSysPath, "name"))
	d.Serial = readTrim(filepath.Join(devSysPath, "serial"))
	d.OEMID = readTrim(filepath.Join(devSysPath, "oemid"))
	d.FirmwareRev = readTrim(filepath.Join(devSysPath, "fwrev"))
	d.ManufactureDate = readTrim(filepath.Join(devSysPath, "date"))

	if manfid := readTrim(filepath.Join(devSysPath, "manfid")); manfid != "" {
		d.ManufacturerID = manfid
		if name := LookupManufacturer(manfid); name != "" {
			d.ManufacturerName = name
		}
	}
	d.FlashRef = LookupFlashRef(d.ManufacturerID, d.ManufacturerName, d.Model)

	if sizeSectorsStr := readTrim(filepath.Join(devPath, "size")); sizeSectorsStr != "" {
		if sectors, err := strconv.ParseInt(sizeSectorsStr, 10, 64); err == nil {
			d.SizeBytes = sectors * 512
		}
	}

	if raw := readTrim(filepath.Join(devSysPath, "life_time")); raw != "" {
		d.RawLifeTime = raw
		fields := strings.Fields(raw)
		if len(fields) >= 1 {
			if v, ok := parseHexByte(fields[0]); ok {
				d.LifeTimeTypA = v
			} else {
				d.Warnings = append(d.Warnings, "life_time 字段 A 无法解析："+fields[0])
			}
		}
		if len(fields) >= 2 {
			if v, ok := parseHexByte(fields[1]); ok {
				d.LifeTimeTypB = v
			} else {
				d.Warnings = append(d.Warnings, "life_time 字段 B 无法解析："+fields[1])
			}
		}
	}

	if raw := readTrim(filepath.Join(devSysPath, "pre_eol_info")); raw != "" {
		d.RawPreEOL = raw
		if v, ok := parseHexByte(raw); ok {
			d.PreEOLInfo = v
		} else {
			d.Warnings = append(d.Warnings, "pre_eol_info 无法解析："+raw)
		}
	}

	if d.RawLifeTime == "" && d.RawPreEOL == "" {
		d.Warnings = append(d.Warnings, "这块设备没有暴露寿命寄存器（life_time/pre_eol_info），可能是读卡器/USB 转接导致内核拿不到 eMMC 扩展 CSD，或固件不支持。")
	}
}

func readTrim(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func parseHexByte(s string) (int, bool) {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "0x")
	s = strings.TrimPrefix(s, "0X")
	v, err := strconv.ParseUint(s, 16, 8)
	if err != nil {
		return 0, false
	}
	return int(v), true
}

// Interpret 把寄存器数值翻译成科学、克制且面向普通用户的结论（导出便于单元测试）。
//
// LIFE_TIME_EST_TYP_A/B 定义（JEDEC JESD84-B51）：
//   0x00            尚无数据
//   0x01..0x0A      已用标称寿命 (n-1)*10% ~ n*10%（如 0x01 = 0~10%，0x0A = 90~100%）
//   0x0B 及以上      已超出颗粒出厂标称估算寿命（不代表立刻损坏，需结合 PRE_EOL_INFO 综合评估）
// PRE_EOL_INFO 定义（官方固件备用块状态）：
//   0x00 未定义  0x01 正常（备用块消耗 0~80%）  0x02 预警（消耗 80~90%）  0x03 紧急（消耗 ≥90%，随时可能只读故障）
func Interpret(d *Device) Health {
	return interpret(d)
}

func interpret(d *Device) Health {
	h := Health{Level: "unknown", LevelLabel: "无数据", UsedPercent: -1, Source: "none"}

	// 优先仅在有效磨损档位区间 [1, 11] 取较重通道，防止单通道 0x0b 搭配另一通道保留值 0xff 被误判成保留值而掩盖磨损。
	worstTyp := -1
	hasZero := false
	reservedVal := -1
	for _, v := range []int{d.LifeTimeTypA, d.LifeTimeTypB} {
		if v >= 1 && v <= 11 {
			if v > worstTyp {
				worstTyp = v
			}
		} else if v == 0 {
			hasZero = true
		} else if v > 11 && v > reservedVal {
			reservedVal = v
		}
	}
	if worstTyp < 0 {
		if reservedVal > 11 {
			worstTyp = reservedVal
		} else if hasZero {
			worstTyp = 0
		}
	}

	// 1. 真正的硬件紧急告警：官方固件 PRE_EOL_INFO == 3（备用块消耗 ≥ 90%）才标为高危
	if d.PreEOLInfo == 3 {
		used := 95
		if worstTyp == 11 {
			used = 100
		} else if worstTyp >= 1 && worstTyp <= 10 {
			used = (worstTyp - 1) * 10
		}
		h.Level, h.LevelLabel, h.UsedPercent, h.Source = "crit", "临近失效（高危）", used, "pre_eol_info"
		h.Headline = "官方固件已触发紧急预寿命告警（EOL 0x03，备用块消耗 ≥ 90%），系统盘存在只读或启动异常风险。"
		h.Advice = "注：你的照片和文件保存在独立的机械盘/固态存储池里，不会直接随系统盘丢失；建议立即导出系统配置、加强重要数据多份备份，并结合「系统盘」写入排行排查异常落盘。"
		return h
	}

	// 2. 根据 life_time 档位结合 PRE_EOL_INFO 客观评估（JEDEC JESD84-B51：0x01..0x0A 为 0~100%，0x0B 为超出标称，0x0C..0xFF 为保留值）
	switch {
	case worstTyp > 11:
		h.Level, h.LevelLabel, h.Source = "unknown", "保留寄存器值", "life_time"
		h.Headline = fmt.Sprintf("寿命寄存器返回 JEDEC 保留值（0x%02x），当前固件口径无法直接换算磨损百分比。", worstTyp)
		h.Advice = "建议结合「官方备用块状态」、日写入趋势与「历史累计」统计综合判断。"
	case worstTyp == 11:
		h.Level, h.UsedPercent, h.Source = "warn", 100, "life_time"
		if d.PreEOLInfo == 2 {
			h.LevelLabel = "备用块预警（超标称）"
			h.Headline = "颗粒擦写已超出出厂标称寿命（0x0b），且官方备用块进入预警区间（EOL 0x02，消耗 80%~90%），建议加强配置备份并留意日常写入负载。"
		} else if d.PreEOLInfo == 1 {
			h.LevelLabel = "超出标称寿命"
			h.Headline = "颗粒擦写已超出出厂标称寿命（0x0b），但官方备用块状态仍为正常（EOL 0x01），并不意味着立刻损坏；不过家用 NAS 出现如此高磨损确实偏异常，建议持续留意。"
		} else {
			h.LevelLabel = "超出标称寿命"
			h.Headline = "颗粒擦写已超出出厂标称寿命（0x0b），当前设备未上报有效备用块状态（pre_eol_info），并不意味着立刻损坏，但建议加强备份并留意写入负载。"
		}
		h.Advice = "无需过度恐慌：照片与个人文件存放在独立存储池中，不随 eMMC 丢失。建议结合「历史累计」分区统计与「系统盘」进程排行观察高写入来源，并保持定期备份习惯。"
	case worstTyp >= 9: // 0x09 / 0x0A -> 80%~100%
		h.Level, h.UsedPercent, h.Source = "warn", (worstTyp-1)*10, "life_time"
		if d.PreEOLInfo == 2 {
			h.LevelLabel = "备用块预警"
			h.Headline = fmt.Sprintf("系统盘已用标称寿命 %d%%~%d%%，且备用块已进入预警区间（EOL 0x02），仍可正常运行，建议提前做好配置备份并观察写入趋势。", (worstTyp-1)*10, worstTyp*10)
		} else if d.PreEOLInfo == 1 {
			h.LevelLabel = "磨损偏高"
			h.Headline = fmt.Sprintf("系统盘已用标称寿命 %d%%~%d%%，但官方备用块仍为正常（EOL 0x01），通常仍可稳定运行较长时间，并非即将损坏。", (worstTyp-1)*10, worstTyp*10)
		} else {
			h.LevelLabel = "磨损偏高"
			h.Headline = fmt.Sprintf("系统盘已用标称寿命 %d%%~%d%%（当前未上报有效备用块状态），仍可正常运行，建议留意后台写入负载并保持备份。", (worstTyp-1)*10, worstTyp*10)
		}
		h.Advice = "照片与文件保存在独立硬盘存储池中无需担心；若购机 1~3 年内即达此档位属于偏快磨损，建议结合热点分区与写入排行观察高写入来源并保持定期备份。"
	case worstTyp >= 1:
		used := (worstTyp - 1) * 10
		if d.PreEOLInfo == 2 {
			h.Level, h.LevelLabel, h.UsedPercent, h.Source = "warn", "备用块预警", used, "pre_eol_info"
			h.Headline = fmt.Sprintf("磨损档位约 %d%%~%d%%，但官方备用块报告预警（EOL 0x02），建议保持关注并做好配置备份。", used, worstTyp*10)
			h.Advice = "建议结合日写入趋势观察变化，并保持重要配置与数据定期备份。"
		} else {
			h.Level, h.LevelLabel, h.UsedPercent, h.Source = "ok", "状态正常", used, "life_time"
			h.Headline = fmt.Sprintf("系统盘磨损处于正常区间（标称已用约 %d%%~%d%%），继续正常使用即可。", used, worstTyp*10)
			h.Advice = "保持日常备份习惯即可，不需要特别处理。"
		}
	case worstTyp == 0:
		h.Level, h.LevelLabel, h.Source = "unknown", "设备未上报", "life_time"
		h.Headline = "这块设备的寿命寄存器返回 0x00（尚无数据），暂时无法判断磨损程度。"
		h.Advice = "可以过几天再看看，部分设备需要运行一段时间后才会更新该数值。"
	}

	// 如果没有有效 life_time（缺失、返回 0x00 或保留值 >0x0B），退而采用有效的 pre_eol_info（0x01/0x02）避免漏报备用块预警。
	// 注：pre_eol_info == 1 仅代表备用块消耗在 0~80% 区间，保留 UsedPercent = -1 避免被误当成"已用 0% / 100% 满血"。
	if (worstTyp <= 0 || worstTyp > 11) && d.PreEOLInfo > 0 {
		switch d.PreEOLInfo {
		case 1:
			h.Level, h.LevelLabel, h.UsedPercent, h.Source = "ok", "状态正常", -1, "pre_eol_info"
			h.Headline = "官方固件报告备用块状态正常（EOL 0x01，已用 0~80% 区间）。"
			h.Advice = "继续正常使用，保持日常备份即可。"
		case 2:
			h.Level, h.LevelLabel, h.UsedPercent, h.Source = "warn", "备用块预警", 80, "pre_eol_info"
			h.Headline = "官方固件报告备用块已进入预警区间（EOL 0x02，消耗 80%~90%），建议保持关注并定期备份系统配置。"
			h.Advice = "照片与文件存在独立存储池中不受直接影响，建议观察热点分区与「系统盘」进程写入，减少不必要的后台高频刷盘。"
		default:
			if worstTyp < 0 {
				h.Level, h.LevelLabel, h.Source = "unknown", "设备未上报", "pre_eol_info"
				h.Headline = "pre_eol_info 返回未定义值，暂时无法判断磨损程度。"
				h.Advice = "可结合实时写入速率与「历史累计」写入作为辅助判断。"
			}
		}
	}

	// 客观解释 life_time 超标称但 pre_eol_info 仍正常的原因（不再用恐吓语气）
	if worstTyp == 11 && d.PreEOLInfo == 1 {
		d.Warnings = append(d.Warnings, "寄存器说明：life_time 已达 0x0b（超出出厂标称擦写估算），而 pre_eol_info 仍为 0x01（备用块充足）。这表示颗粒目前仍可继续服役、不会立刻损坏，但如此高的擦写量在家用 NAS 上确实偏异常，建议持续留意系统盘写入趋势并保持数据备份。")
	}

	return h
}

// DemoDevices 返回虚构的设备数据，不读取任何真实硬件信息。
// 覆盖 3 类典型真实场景：正常原生 eMMC、超出标称但 EOL 正常的冷静提示态、以及 Z425 桥接（无 SMART，ext4 超级块估算）。
func DemoDevices() []Device {
	now := time.Now()
	c1 := now.AddDate(0, 0, -320)
	c2 := now.AddDate(0, 0, -410)
	c3 := now.AddDate(0, 0, -449)

	d1 := Device{
		Name: "mmcblk0（演示数据）", Kind: "emmc", Role: "主系统盘", Model: "DEMO-BJTD4R-32G", Serial: "DEMOSERIAL001",
		FirmwareRev: "0x06", ManufacturerID: "0x000015", ManufacturerName: "Samsung", ManufactureDate: "01/2025",
		SizeBytes: 32 * 1e9, LifeTimeTypA: 3, LifeTimeTypB: 4, PreEOLInfo: 1,
		RawLifeTime: "0x03 0x04", RawPreEOL: "0x01",
		FlashRef:              LookupFlashRef("0x000015", "Samsung", "DEMO-BJTD4R-32G"),
		Ext4TotalWrittenBytes: 6_514_000_000_000,
		Ext4CreatedAt:         &c1,
		Ext4AgeDays:           320,
		Ext4DailyAvgBytes:     6_514_000_000_000.0 / 320.0,
		Ext4Partitions: []Ext4PartitionInfo{
			{Device: "mmcblk0p4（演示数据）", MountPoint: "/zspace", LifetimeBytes: 5_800_000_000_000, SharePercent: 89.0, CreatedAt: &c1, AgeDays: 320},
			{Device: "mmcblk0p5（演示数据）", MountPoint: "/zspace/applications/logs", LifetimeBytes: 610_000_000_000, SharePercent: 9.4, CreatedAt: &c1, AgeDays: 320},
			{Device: "mmcblk0p3（演示数据）", MountPoint: "/overlay", LifetimeBytes: 104_000_000_000, SharePercent: 1.6, CreatedAt: &c1, AgeDays: 320},
		},
	}
	d1.Health = interpret(&d1)

	d2 := Device{
		Name: "mmcblk1（演示·超标称）", Kind: "emmc", Role: "主系统盘", Model: "DEMO-BJTD4R-32G", Serial: "DEMOSERIAL002",
		FirmwareRev: "0x06", ManufacturerID: "0x000015", ManufacturerName: "Samsung", ManufactureDate: "10/2024",
		SizeBytes: 32 * 1e9, LifeTimeTypA: 11, LifeTimeTypB: 11, PreEOLInfo: 1,
		RawLifeTime: "0x0b 0x0b", RawPreEOL: "0x01",
		FlashRef:              LookupFlashRef("0x000015", "Samsung", "DEMO-BJTD4R-32G"),
		Ext4TotalWrittenBytes: 28_790_000_000_000,
		Ext4CreatedAt:         &c2,
		Ext4AgeDays:           410,
		Ext4DailyAvgBytes:     28_790_000_000_000.0 / 410.0,
		Ext4Partitions: []Ext4PartitionInfo{
			{Device: "mmcblk1p4（演示数据）", MountPoint: "/zspace", LifetimeBytes: 26_800_000_000_000, SharePercent: 93.1, CreatedAt: &c2, AgeDays: 410},
			{Device: "mmcblk1p5（演示数据）", MountPoint: "/zspace/applications/logs", LifetimeBytes: 1_850_000_000_000, SharePercent: 6.4, CreatedAt: &c2, AgeDays: 410},
			{Device: "mmcblk1p3（演示数据）", MountPoint: "/overlay", LifetimeBytes: 140_000_000_000, SharePercent: 0.5, CreatedAt: &c2, AgeDays: 410},
		},
	}
	d2.Health = interpret(&d2)

	d3 := Device{
		Name: "sda（演示·Z425桥接）", Path: "/dev/sda", Kind: "emmc_sata_bridge", Role: "主系统盘",
		TransportNote: "USB/SATA 桥接 eMMC（ext4 超级块估算）",
		Model: "DEMO-Z425-EMMC-32GB", ManufacturerName: "Samsung",
		SizeBytes: 32 * 1e9, LifeTimeTypA: -1, LifeTimeTypB: -1, PreEOLInfo: -1,
		SMARTAvailable:        false,
		Ext4TotalWrittenBytes: 14_809_000_000_000,
		Ext4CreatedAt:         &c3,
		Ext4AgeDays:           449,
		Ext4DailyAvgBytes:     14_809_000_000_000.0 / 449.0,
		Ext4Partitions: []Ext4PartitionInfo{
			{Device: "sda6（演示数据）", MountPoint: "/zspace", LifetimeBytes: 14_000_000_000_000, SharePercent: 94.5, CreatedAt: &c3, AgeDays: 449},
			{Device: "sda7（演示数据）", MountPoint: "/zspace/applications/logs", LifetimeBytes: 759_000_000_000, SharePercent: 5.1, CreatedAt: &c3, AgeDays: 449},
			{Device: "sda5（演示数据）", MountPoint: "/overlay", LifetimeBytes: 50_000_000_000, SharePercent: 0.3, CreatedAt: &c3, AgeDays: 449},
		},
		Health: Health{
			Level:       "ok",
			LevelLabel:  "状态正常（估算）",
			UsedPercent: 46,
			Headline:    "经 USB/SATA 桥接的板载 eMMC 无 SMART 透传，已基于 ext4 超级块建盘累计写入（14.8 TB / 建盘约 449 天）保守推算已用约 46%（按 1000× 保守基准）。",
			Advice:      "可在顶部主卡右上角「耐写基准」或「设置 → 监测告警」按场景切换主机等效耐写基准（如 1500× 主流 TLC / 3000× 工业或 MLC）；若日均写入长期偏高，建议结合「历史累计」分区统计观察应用服务更新写入。",
			Source:      "ext4_lifetime",
		},
	}

	return []Device{d1, d2, d3}
}
