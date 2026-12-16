package server

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"emmcguard/internal/emmc"
	"emmcguard/internal/health"
	"emmcguard/internal/iotop"
	"emmcguard/internal/store"
)

var (
	reportPhoneRe    = regexp.MustCompile(`(^|[^0-9])(1[3-9][0-9]{9})([^0-9]|$)`)
	reportIPv4Re     = regexp.MustCompile(`\b(?:\d{1,3}\.){3}\d{1,3}\b`)
	reportEmailRe    = regexp.MustCompile(`(?i)\b[a-z0-9._%+\-]+@[a-z0-9.\-]+\.[a-z]{2,}\b`)
	reportHomeUserRe = regexp.MustCompile(`(/(?:home|homes|Users)/)([^/\s,;:'"]+)`)
	reportMACRe      = regexp.MustCompile(`(?i)(^|[^0-9a-f])((?:[0-9a-f]{2}[:-]){5}[0-9a-f]{2})([^0-9a-f]|$)`)
	reportZIDRe      = regexp.MustCompile(`(?i)(^|[^a-z0-9])(Z[0-9]{8,})([^a-z0-9]|$)`)
)

func sanitizeText(s string) string {
	for i := 0; i < 3; i++ {
		next := reportPhoneRe.ReplaceAllString(s, "${1}***${3}")
		if next == s {
			break
		}
		s = next
	}
	s = reportEmailRe.ReplaceAllString(s, "***@***")
	s = reportHomeUserRe.ReplaceAllString(s, "${1}***")
	// 必须先于 MAC 正则执行 IPv6 脱敏，避免 240e:390:12:34:56:78:9a:bc 后 6 段被 MAC 截走而泄露前 2 段公网前缀
	s = iotop.RedactIPv6Tokens(s)
	for i := 0; i < 3; i++ {
		next := reportMACRe.ReplaceAllString(s, "${1}xx:xx:xx:xx:xx:xx${3}")
		if next == s {
			break
		}
		s = next
	}
	s = reportIPv4Re.ReplaceAllString(s, "x.x.x.x")
	for i := 0; i < 3; i++ {
		next := reportZIDRe.ReplaceAllString(s, "${1}Z***${3}")
		if next == s {
			break
		}
		s = next
	}
	return s
}

func maskModelTail(model string) string {
	m := strings.TrimSpace(model)
	if m == "" {
		return m
	}
	runes := []rune(m)
	n := len(runes)
	switch {
	case n <= 4:
		return m
	case n <= 6:
		return string(runes[:n-2]) + "**"
	default:
		return string(runes[:n-4]) + "****"
	}
}

// SanitizedReport 是 /api/report 输出的脱敏体检报告结构，同时驱动 Markdown/JSON 导出与手机长图海报生成。
type SanitizedReport struct {
	GeneratedAt          time.Time            `json:"generated_at"`
	Version              string               `json:"version"`
	Demo                 bool                 `json:"demo"`
	HostLabel            string               `json:"host_label"`
	SanitizedNotice      string               `json:"sanitized_notice"`
	OverallLevel         string               `json:"overall_level"`
	OverallReason        string               `json:"overall_reason,omitempty"`
	ShowLifespanEstimate bool                 `json:"show_lifespan_estimate"`
	EnduranceFactor      int                  `json:"endurance_factor"`
	SpikeMultiplier      float64              `json:"spike_multiplier,omitempty"`
	DailyWriteWarnGB     float64              `json:"daily_write_warn_gb,omitempty"`
	EMMC                 []ReportEMMC         `json:"emmc"`
	DailyIO              store.DailyIOSummary `json:"daily_io"`
	TopWriters           []ReportWriter       `json:"top_writers"`
	System               ReportSystem         `json:"system"`
	Disks                []ReportDisk         `json:"disks"`
	Disclaimer           string               `json:"disclaimer"`
}

type ReportEMMC struct {
	Name                  string         `json:"name"`
	Kind                  string         `json:"kind,omitempty"`
	Role                  string         `json:"role,omitempty"`
	TransportNote         string         `json:"transport_note,omitempty"`
	Model                 string         `json:"model"`
	FirmwareRev           string         `json:"firmware_rev,omitempty"`
	FlashRef              *emmc.FlashRef `json:"flash_ref,omitempty"`
	SizeBytes             int64          `json:"size_bytes"`
	Level                 string         `json:"level"`
	LevelLabel            string         `json:"level_label,omitempty"`
	HealthSource          string         `json:"health_source,omitempty"`
	Headline              string         `json:"headline"`
	UsedPercent           int            `json:"used_percent"`
	LifeTimeTypA          int            `json:"life_time_typ_a"`
	LifeTimeTypB          int            `json:"life_time_typ_b"`
	PreEOLInfo            int            `json:"pre_eol_info"`
	AvailableSpare        *int           `json:"available_spare,omitempty"`
	TotalWrittenBytes     int64          `json:"total_written_bytes,omitempty"`
	PowerOnHours          int64          `json:"power_on_hours,omitempty"`
	TempC                 float64        `json:"temp_c,omitempty"`
	CriticalWarning       int64          `json:"critical_warning,omitempty"`
	MediaErrors           int64          `json:"media_errors,omitempty"`
	EstRemainDays         *float64       `json:"est_remain_days,omitempty"`
	EstTotalTBW           *float64       `json:"est_total_tbw,omitempty"`
	SMARTAvailable        bool           `json:"smart_available,omitempty"`
	Ext4TotalWrittenBytes uint64         `json:"ext4_total_written_bytes,omitempty"`
	Ext4AgeDays           float64        `json:"ext4_age_days,omitempty"`
	Ext4DailyAvgBytes     float64        `json:"ext4_daily_avg_bytes,omitempty"`
	Ext4HotMount          string         `json:"ext4_hot_mount,omitempty"`
	Ext4HotShare          float64        `json:"ext4_hot_share,omitempty"`
	HotPartition          string         `json:"hot_partition,omitempty"`
	HotMountPoint         string         `json:"hot_mount_point,omitempty"`
}

type ReportWriter struct {
	Name             string   `json:"name"`
	Container        string   `json:"container,omitempty"`
	Category         string   `json:"category"`
	Target           string   `json:"target,omitempty"`
	WriteBytesPerSec float64  `json:"write_bytes_per_sec"`
	TotalWriteBytes  uint64   `json:"total_write_bytes"`
	ActiveFiles      []string `json:"active_files,omitempty"`
}

type ReportSystem struct {
	UptimeSeconds int64                `json:"uptime_seconds"`
	CPU           health.CPUInfo       `json:"cpu"`
	Memory        health.MemInfo       `json:"memory"`
	RxBytesPerSec *float64             `json:"rx_bytes_per_sec"`
	TxBytesPerSec *float64             `json:"tx_bytes_per_sec"`
	MaxTempC      *float64             `json:"max_temp_c"`
	Fans          []health.FanSensor   `json:"fans,omitempty"`
	StoppedFans   []health.FanSensor   `json:"stopped_fans,omitempty"`
	Zones         []health.ThermalZone `json:"zones,omitempty"`
}

type ReportDisk struct {
	health.DiskReadings
	TempSource           string     `json:"temp_source,omitempty"`
	TempChannel          string     `json:"temp_channel,omitempty"`
	TempSampledAt        *time.Time `json:"temp_sampled_at,omitempty"`
	Device               string     `json:"device"`
	Model                string     `json:"model"`
	Kind                 string     `json:"kind"`
	CapacityBytes        int64      `json:"capacity_bytes"`
	HealthLevel          string     `json:"health_level"`
	HealthHeadline       string     `json:"health_headline"`
	UsedPercent          *int       `json:"used_percent,omitempty"`
	AvailableSpare       *int       `json:"available_spare,omitempty"`
	TotalWrittenBytes    int64      `json:"total_written_bytes,omitempty"`
	ReallocatedDelta7d   int64      `json:"reallocated_delta_7d"`
	PendingDelta7d       int64      `json:"pending_delta_7d"`
	UncorrectableDelta7d int64      `json:"uncorrectable_delta_7d"`
	EstRemainDays        *float64   `json:"est_remain_days,omitempty"`
	EstTotalTBW          *float64   `json:"est_total_tbw,omitempty"`
	LifespanSummary      string     `json:"lifespan_summary,omitempty"`
	IsSystemDisk         bool       `json:"is_system_disk,omitempty"`
	IsBridgedEMMC        bool       `json:"is_bridged_emmc,omitempty"`
	SystemRole           string     `json:"system_role,omitempty"`
	Available            bool       `json:"available"`
	SkipReason           string     `json:"skip_reason,omitempty"`
}

func (s *Server) handleReport(w http.ResponseWriter, r *http.Request) {
	st := store.DefaultSettings()
	if s.settings != nil {
		st = s.settings.Get()
	}
	maskHost := st.ReportMaskHostname
	maskModel := st.ReportMaskModelTail
	if q := r.URL.Query().Get("mask_host"); q == "true" || q == "1" {
		maskHost = true
	} else if q == "false" || q == "0" {
		maskHost = false
	}
	if q := r.URL.Query().Get("mask_model"); q == "true" || q == "1" {
		maskModel = true
	} else if q == "false" || q == "0" {
		maskModel = false
	}
	targetDev := strings.TrimSpace(r.URL.Query().Get("device"))
	if strings.HasPrefix(targetDev, "/dev/") {
		targetDev = filepath.Base(targetDev)
	}

	hostLabel := "NAS 设备（已隐藏主机名）"
	if s.cfg.Demo {
		hostLabel = "演示 NAS 主机"
	} else if !maskHost {
		if hn, err := os.Hostname(); err == nil && hn != "" {
			hostLabel = sanitizeText(hn)
		}
	}

	s.mu.RLock()
	emmcDevs := make([]emmc.Device, len(s.last))
	copy(emmcDevs, s.last)
	s.mu.RUnlock()

	var sys health.SystemInfo
	var writersSnap iotop.Snapshot
	if s.cfg.Demo {
		sys = demoSystemSnapshot()
		if st.EnableProcessIO {
			writersSnap = iotop.DemoSnapshot()
		}
	} else {
		s.sysMu.RLock()
		sys = s.sysLast
		if len(s.sysLast.Disks) > 0 {
			sys.Disks = make([]health.DiskSMART, len(s.sysLast.Disks))
			copy(sys.Disks, s.sysLast.Disks)
		}
		s.sysMu.RUnlock()
		if st.EnableProcessIO {
			writersSnap = s.iotopSampler.Last()
			if writersSnap.GeneratedAt.IsZero() || !writersSnap.HasInspectedFiles || time.Since(writersSnap.GeneratedAt) > 15*time.Second {
				writersSnap = s.sampleWritersAndRecord(true)
			}
		}
	}

	if targetDev == "" && len(emmcDevs) > 0 {
		targetDev = emmcDevs[0].Name
	} else if targetDev != "" && len(emmcDevs) > 0 {
		matched := false
		for _, d := range emmcDevs {
			if d.Name == targetDev {
				matched = true
				break
			}
		}
		if !matched {
			// The report's daily summary belongs to the primary system disk.
			// Do not attach a physical data disk's daily history to an eMMC card.
			targetDev = emmcDevs[0].Name
		}
	}

	repEMMC := make([]ReportEMMC, 0, len(emmcDevs))
	emmcShortSet := make(map[string]bool, len(emmcDevs))
	primaryKind := "emmc"
	for _, d := range emmcDevs {
		emmcShortSet[d.Name] = true
		if d.Name == targetDev && d.Kind != "" {
			primaryKind = d.Kind
		}
		model := sanitizeText(d.Model)
		if maskModel && model != "" {
			model = maskModelTail(model)
		}
		var flashRefCopy *emmc.FlashRef
		if d.FlashRef != nil {
			cp := *d.FlashRef
			if maskModel && cp.PartNumber != "" {
				cp.PartNumber = maskModelTail(cp.PartNumber)
			}
			flashRefCopy = &cp
		}
		var ext4HotMount, hotPart, hotMount string
		var ext4HotShare float64
		if len(d.Ext4Partitions) > 0 {
			hotPart = sanitizeText(d.Ext4Partitions[0].Device)
			hotMount = sanitizeText(d.Ext4Partitions[0].MountPoint)
			ext4HotMount = hotMount
			if ext4HotMount == "" {
				ext4HotMount = hotPart
			}
			ext4HotShare = d.Ext4Partitions[0].SharePercent
		}
		effLevel := d.Health.Level
		effLevelLabel := d.Health.LevelLabel
		effHeadline := d.Health.Headline
		effUsed := d.Health.UsedPercent
		// 对 ext4_lifetime 估算设备仅在开启寿命估算时按耐写基准推算损耗与等级；默认关闭时只输出客观实测写入，不误升 warn（但 SMART 超时熔断必须保留 warn）
		if d.Health.Source == "ext4_lifetime" && d.Ext4TotalWrittenBytes > 0 {
			writtenTB := float64(d.Ext4TotalWrittenBytes) / 1e12
			ageTxt := ""
			if d.Ext4AgeDays >= 1 {
				ageTxt = fmt.Sprintf(" / 分区建盘约 %.0f 天", d.Ext4AgeDays)
			}
			reasonPrefix := ext4HeadlinePrefix(d.Health.Headline)
			isBreaker := strings.Contains(d.Health.Headline, "熔断") || strings.Contains(d.Health.LevelLabel, "熔断")
			if st.ShowLifespanEstimate && st.EnduranceFactor > 0 && d.SizeBytes > 0 {
				budget := float64(d.SizeBytes) * float64(st.EnduranceFactor)
				u := int(float64(d.Ext4TotalWrittenBytes)*100.0/budget + 0.5)
				if u > 100 {
					u = 100
				}
				effUsed = u
				if u >= 100 {
					effLevel = "warn"
					effLevelLabel = "超出标称（估算）"
				} else if u >= 80 {
					effLevel = "warn"
					effLevelLabel = "磨损偏高（估算）"
				} else if isBreaker {
					effLevel = "warn"
					effLevelLabel = "探测已熔断"
				} else {
					effLevel = "ok"
					effLevelLabel = "状态正常（估算）"
				}
				effHeadline = fmt.Sprintf("%s，已基于 ext4 超级块建盘累计写入（%.2f TB%s）估算损耗，按 %d× 基准推算已用约 %d%%。", reasonPrefix, writtenTB, ageTxt, st.EnduranceFactor, u)
			} else {
				if isBreaker {
					effLevel = "warn"
					effLevelLabel = "探测已熔断"
				} else {
					effLevel = "unknown"
					effLevelLabel = "ext4 实测追踪"
				}
				effUsed = -1
				effHeadline = fmt.Sprintf("%s，当前展示 ext4 超级块建盘累计写入（%.2f TB%s）。", reasonPrefix, writtenTB, ageTxt)
			}
		}
		var repEstRemain *float64
		var repEstTotalTBW *float64
		if st.ShowLifespanEstimate {
			repEstRemain = d.EstRemainDays
			repEstTotalTBW = d.EstTotalTBW
		}
		repEMMC = append(repEMMC, ReportEMMC{
			Name:                  sanitizeText(d.Name),
			Kind:                  d.Kind,
			Role:                  d.Role,
			TransportNote:         sanitizeText(d.TransportNote),
			Model:                 model,
			FirmwareRev:           sanitizeText(d.FirmwareRev),
			FlashRef:              flashRefCopy,
			SizeBytes:             d.SizeBytes,
			Level:                 effLevel,
			LevelLabel:            effLevelLabel,
			HealthSource:          d.Health.Source,
			Headline:              sanitizeText(effHeadline),
			UsedPercent:           effUsed,
			LifeTimeTypA:          d.LifeTimeTypA,
			LifeTimeTypB:          d.LifeTimeTypB,
			PreEOLInfo:            d.PreEOLInfo,
			AvailableSpare:        d.AvailableSpare,
			TotalWrittenBytes:     d.TotalWrittenBytes,
			PowerOnHours:          d.PowerOnHours,
			TempC:                 d.TempC,
			CriticalWarning:       d.CriticalWarning,
			MediaErrors:           d.MediaErrors,
			EstRemainDays:         repEstRemain,
			EstTotalTBW:           repEstTotalTBW,
			SMARTAvailable:        d.SMARTAvailable,
			Ext4TotalWrittenBytes: d.Ext4TotalWrittenBytes,
			Ext4AgeDays:           d.Ext4AgeDays,
			Ext4DailyAvgBytes:     d.Ext4DailyAvgBytes,
			Ext4HotMount:          ext4HotMount,
			Ext4HotShare:          ext4HotShare,
			HotPartition:          hotPart,
			HotMountPoint:         hotMount,
		})
	}

	var dailySummary store.DailyIOSummary
	if targetDev != "" && s.dailyIO != nil {
		var devSize int64
		for _, d := range emmcDevs {
			if d.Name == targetDev {
				devSize = d.SizeBytes
				break
			}
		}
		dailySummary = s.dailyIO.Summary(targetDev, 30, s.hist, devSize)
		s.applyDemoDailySummary(&dailySummary, targetDev)
	}

	// 优先纳入落盘至系统盘/eMMC 的活跃进程（按 name|container 去重，最多 5 个），再按需补足其他磁盘进程，明确携带 target 标签防止混淆
	var sysWriters, otherWriters []iotop.WriterProc
	seenReportKey := make(map[string]bool, len(writersSnap.Writers))
	for _, wt := range writersSnap.Writers {
		k := wt.Name + "|" + wt.Container
		if seenReportKey[k] {
			continue
		}
		seenReportKey[k] = true
		t := wt.Target
		if t == "" {
			if len(writersSnap.AllMounts) > 0 {
				t = iotop.ClassifyWriterTargetWithAllMounts(wt.Name, wt.Command, wt.Container, wt.ActiveFiles, writersSnap.AllMounts)
			} else {
				t = iotop.ClassifyWriterTargetWithMounts(wt.Name, wt.Command, wt.Container, wt.ActiveFiles, writersSnap.Mounts)
			}
		}
		wt.Target = t
		if t == "sysdisk" || t == "mixed" {
			sysWriters = append(sysWriters, wt)
		} else {
			otherWriters = append(otherWriters, wt)
		}
	}
	orderedWriters := append(sysWriters, otherWriters...)
	repWriters := make([]ReportWriter, 0, 5)
	for i, wt := range orderedWriters {
		if i >= 5 {
			break
		}
		files := make([]string, 0, len(wt.ActiveFiles))
		for _, f := range wt.ActiveFiles {
			files = append(files, sanitizeText(f))
		}
		repWriters = append(repWriters, ReportWriter{
			Name:             sanitizeText(wt.Name),
			Container:        sanitizeText(wt.Container),
			Category:         wt.Category,
			Target:           wt.Target,
			WriteBytesPerSec: wt.WriteBytesPerSec,
			TotalWriteBytes:  wt.TotalWriteBytes,
			ActiveFiles:      files,
		})
	}

	var maxTemp *float64
	zones := append([]health.ThermalZone(nil), sys.Thermal.Zones...)
	for i := range zones {
		z := &zones[i]
		z.Name, z.Label = sanitizeText(z.Name), sanitizeText(z.Label)
		if maxTemp == nil || z.TempC > *maxTemp {
			maxTemp = &z.TempC
		}
	}
	fans := append([]health.FanSensor(nil), sys.Thermal.Fans...)
	for i := range fans {
		fans[i].Name, fans[i].Label = sanitizeText(fans[i].Name), sanitizeText(fans[i].Label)
	}
	stoppedFans := append([]health.FanSensor(nil), sys.Thermal.StoppedFans...)
	for i := range stoppedFans {
		stoppedFans[i].Name, stoppedFans[i].Label = sanitizeText(stoppedFans[i].Name), sanitizeText(stoppedFans[i].Label)
	}

	repDisks := make([]ReportDisk, 0, len(sys.Disks))
	rank := map[string]int{"unknown": 0, "ok": 1, "warn": 2, "crit": 3}

	// 综合评级：演示模式仅按当前选中虚拟盘判定（避免演示超标称盘误拉高正常演示盘）；
	// 真实运行模式评估全部真实板载系统盘（含双 eMMC 备盘）+ 全部物理硬盘，避免副系统盘故障被漏报。
	// 若系统盘自身预计剩余服役时长 < 180 天，与前端驾驶舱/长图口径对齐自动升级为 warn，避免总评与卡片自相矛盾。
	overall := "unknown"
	var emmcCrit, emmcWarn, emmcShortLife, diskCrit, diskWarn int
	unassessed := len(repEMMC) == 0
	sanTarget := sanitizeText(targetDev)
	for i := range repEMMC {
		d := &repEMMC[i]
		if s.cfg.Demo && targetDev != "" && d.Name != sanTarget {
			continue
		}
		effLvl := d.Level
		if st.ShowLifespanEstimate && effLvl == "ok" && isShortRemainLifespan(*d, dailySummary, sanTarget, st.EnduranceFactor) {
			effLvl = "warn"
			d.Level = "warn"
			d.LevelLabel = "预计剩余时长偏短"
			if d.Headline != "" && !strings.Contains(d.Headline, "剩余") {
				d.Headline = "按当前写入速度，预计剩余时长不足 180 天；" + d.Headline
			}
			emmcShortLife++
		}
		if rank[effLvl] > rank[overall] {
			overall = effLvl
		}
		if effLvl == "crit" {
			emmcCrit++
		} else if effLvl == "warn" {
			emmcWarn++
		} else if effLvl != "ok" {
			unassessed = true
		}
	}

	for _, d := range sys.Disks {
		model := sanitizeText(d.Model)
		if maskModel && model != "" {
			model = maskModelTail(model)
		}
		short := filepath.Base(d.Device)
		if d.Available && !emmcShortSet[short] {
			if rank[d.HealthLevel] > rank[overall] {
				overall = d.HealthLevel
			}
			if d.HealthLevel == "crit" {
				diskCrit++
			} else if d.HealthLevel == "warn" {
				diskWarn++
			}
			if d.HealthLevel != "ok" && d.HealthLevel != "warn" && d.HealthLevel != "crit" {
				unassessed = true
			}
		} else if !d.Available && !emmcShortSet[short] && d.SkipReason == "breaker_timeout" {
			if rank["warn"] > rank[overall] {
				overall = "warn"
			}
			diskWarn++
		} else if !emmcShortSet[short] && (d.IsSystemDisk || (d.SkipReason != "excluded" && d.SkipReason != "usb_skipped" && d.SkipReason != "standby")) {
			unassessed = true
		}
		var diskEstRemain *float64
		var diskEstTBW *float64
		diskSummary := d.LifespanSummary
		if st.ShowLifespanEstimate {
			diskEstRemain = d.EstRemainDays
			diskEstTBW = d.EstTotalTBW
		} else if strings.Contains(diskSummary, "预计还可服役") || strings.Contains(diskSummary, "推算时长") {
			diskSummary = ""
		}
		repDisks = append(repDisks, ReportDisk{
			DiskReadings:         d.Readings(),
			TempSource:           d.TempSource,
			TempChannel:          d.TempChannel,
			TempSampledAt:        d.TempSampledAt,
			Device:               sanitizeText(d.Device),
			Model:                model,
			Kind:                 d.Kind,
			CapacityBytes:        d.CapacityBytes,
			HealthLevel:          d.HealthLevel,
			HealthHeadline:       d.HealthHeadline,
			UsedPercent:          d.UsedPercent,
			AvailableSpare:       d.AvailableSpare,
			TotalWrittenBytes:    d.TotalWrittenBytes,
			ReallocatedDelta7d:   d.ReallocatedDelta7d,
			PendingDelta7d:       d.PendingDelta7d,
			UncorrectableDelta7d: d.UncorrectableDelta7d,
			EstRemainDays:        diskEstRemain,
			EstTotalTBW:          diskEstTBW,
			LifespanSummary:      diskSummary,
			IsSystemDisk:         d.IsSystemDisk,
			IsBridgedEMMC:        d.IsBridgedEMMC,
			SystemRole:           d.SystemRole,
			Available:            d.Available,
			SkipReason:           d.SkipReason,
		})
	}

	sysLabel := "eMMC 系统盘"
	if primaryKind == "nvme_sys" || primaryKind == "sata_sys" {
		sysLabel = "系统盘"
	}
	if overall == "ok" && unassessed {
		overall = "unknown"
	}
	overallReason := "已检查的存储设备状态正常"
	switch {
	case emmcCrit > 0 && diskCrit > 0:
		overallReason = "系统盘与物理盘存在高危项"
	case emmcCrit > 0:
		overallReason = sysLabel + "固件触发高危告警"
	case diskCrit > 0:
		overallReason = "物理硬盘存在高危项"
	case emmcWarn > 0 && diskWarn > 0:
		overallReason = "系统盘与物理盘存在关注项"
	case emmcWarn > 0:
		if emmcShortLife > 0 && emmcShortLife == emmcWarn {
			overallReason = sysLabel + "预计剩余时长偏短，建议留意"
		} else {
			overallReason = sysLabel + "磨损或状态需关注，建议留意"
		}
	case diskWarn > 0:
		overallReason = "物理硬盘存在预警项"
	case overall == "unknown":
		overallReason = "缺少足够的存储健康读数"
	}

	disclaimer := "本报告由 NasVital 只读采集生成，各项健康度与实测数据仅供日常运维参考，不构成专业检测结论或厂商售后凭证。"
	if st.ShowLifespanEstimate {
		disclaimer = "本报告由 NasVital 只读采集生成，各项健康度与剩余时长预估仅供日常运维参考，不构成专业检测结论或厂商售后凭证。"
	}
	report := SanitizedReport{
		GeneratedAt:          time.Now(),
		Version:              s.cfg.Version,
		Demo:                 s.cfg.Demo,
		HostLabel:            hostLabel,
		SanitizedNotice:      "已自动脱敏：隐去 IP/IPv6、MAC、个人账号/手机号路径与磁盘序列号",
		OverallLevel:         overall,
		OverallReason:        overallReason,
		ShowLifespanEstimate: st.ShowLifespanEstimate,
		EnduranceFactor:      st.EnduranceFactor,
		SpikeMultiplier:      st.SpikeMultiplier,
		DailyWriteWarnGB:     st.DailyWriteWarnGB,
		EMMC:                 repEMMC,
		DailyIO:              dailySummary,
		TopWriters:           repWriters,
		System: ReportSystem{
			UptimeSeconds: sys.UptimeSeconds,
			CPU:           sys.CPU,
			Memory:        sys.Memory,
			RxBytesPerSec: observedMetric(sys.Network.RxBytesPerSec, sys.Network.Available),
			TxBytesPerSec: observedMetric(sys.Network.TxBytesPerSec, sys.Network.Available),
			MaxTempC:      maxTemp,
			Fans:          fans,
			StoppedFans:   stoppedFans,
			Zones:         zones,
		},
		Disks:      repDisks,
		Disclaimer: disclaimer,
	}
	writeJSON(w, http.StatusOK, report)
}

// isShortRemainLifespan 判断系统盘保守预估剩余时长是否短于 180 天，与前端驾驶舱/手机长图的 <180 天预警口径严格一致。
func isShortRemainLifespan(d ReportEMMC, daily store.DailyIOSummary, targetName string, enduranceFactor int) bool {
	if enduranceFactor <= 0 {
		enduranceFactor = 1000
	}
	isSmart := d.Kind != "" && d.Kind != "emmc"
	isExt4 := d.HealthSource == "ext4_lifetime"
	if d.EstRemainDays != nil && *d.EstRemainDays > 0 {
		return *d.EstRemainDays < 180
	}
	if d.SizeBytes <= 0 {
		return false
	}

	var remainBytes float64
	hasRemain := false
	switch {
	case isExt4 && d.Ext4TotalWrittenBytes > 0:
		budget := float64(d.SizeBytes) * float64(enduranceFactor)
		if budget > float64(d.Ext4TotalWrittenBytes) {
			remainBytes = budget - float64(d.Ext4TotalWrittenBytes)
			hasRemain = true
		}
	case isSmart && !isExt4 && d.SMARTAvailable && d.UsedPercent >= 2 && d.UsedPercent < 100 && d.TotalWrittenBytes > 0:
		impliedTotal := float64(d.TotalWrittenBytes) / (float64(d.UsedPercent) / 100.0)
		if impliedTotal > float64(d.TotalWrittenBytes) {
			remainBytes = impliedTotal - float64(d.TotalWrittenBytes)
			hasRemain = true
		}
	case isSmart && !isExt4 && d.SMARTAvailable && d.UsedPercent >= 0 && d.UsedPercent < 100:
		remainBytes = float64(d.SizeBytes) * float64(enduranceFactor) * (float64(100-d.UsedPercent) / 100.0)
		hasRemain = true
	case !isSmart:
		worstTyp := 0
		if d.LifeTimeTypA >= 1 && d.LifeTimeTypA <= 11 && d.LifeTimeTypA > worstTyp {
			worstTyp = d.LifeTimeTypA
		}
		if d.LifeTimeTypB >= 1 && d.LifeTimeTypB <= 11 && d.LifeTimeTypB > worstTyp {
			worstTyp = d.LifeTimeTypB
		}
		if d.Name == targetName && daily.CalibratedTierBytes > 0 && worstTyp >= 1 && worstTyp <= 10 {
			remainBytes = daily.CalibratedTierBytes * float64(11-worstTyp)
			hasRemain = true
		} else if d.UsedPercent >= 0 && d.UsedPercent < 100 {
			remainBytes = float64(d.SizeBytes) * float64(enduranceFactor) * (float64(100-d.UsedPercent) / 100.0)
			hasRemain = true
		}
	}
	if !hasRemain || remainBytes <= 0 {
		return false
	}

	var stableDaily float64
	if d.Name == targetName {
		stableDaily = daily.StableDailyBytes
	}
	usedExt4 := false
	usedSmartHist := false
	if isExt4 && d.Ext4DailyAvgBytes >= 512 {
		stableDaily = d.Ext4DailyAvgBytes
		usedExt4 = true
	} else if !isSmart && d.Ext4AgeDays >= 14 && d.Ext4DailyAvgBytes >= 512 && (daily.Confidence == "low" || daily.TrackedDays < 1) {
		stableDaily = d.Ext4DailyAvgBytes
		usedExt4 = true
	} else if !isSmart && d.Ext4AgeDays >= 14 && d.Ext4DailyAvgBytes >= 512 && daily.TrackedDays >= 1 && daily.TrackedDays < 14 && stableDaily >= 512 {
		localCap := d.Ext4DailyAvgBytes * 2.5
		if alt := d.Ext4DailyAvgBytes + 15*1024*1024*1024; alt > localCap {
			localCap = alt
		}
		damped := stableDaily
		if damped > localCap {
			damped = localCap
		}
		wLocal := float64(daily.TrackedDays) / 14.0
		if wLocal < 0.05 {
			wLocal = 0.05
		} else if wLocal > 1 {
			wLocal = 1
		}
		stableDaily = damped*wLocal + d.Ext4DailyAvgBytes*(1-wLocal)
	} else if !isSmart && (daily.Confidence == "low" || daily.TrackedDays == 0) && d.Ext4AgeDays >= 7 && d.Ext4DailyAvgBytes >= 512 {
		stableDaily = d.Ext4DailyAvgBytes
		usedExt4 = true
	} else if stableDaily < 512 && isSmart && !isExt4 && d.PowerOnHours >= 24 && d.TotalWrittenBytes > 0 {
		stableDaily = float64(d.TotalWrittenBytes) / (float64(d.PowerOnHours) / 24.0)
		usedSmartHist = true
	} else if stableDaily < 512 && !isSmart && d.Ext4AgeDays >= 7 && d.Ext4DailyAvgBytes >= 512 {
		stableDaily = d.Ext4DailyAvgBytes
		usedExt4 = true
	}
	// 满 1 天（24h）解锁口径：无长期 ext4 / SMART 历史基线且本地监测不足 24h 时，不因短期流量误升预警
	if !usedExt4 && !usedSmartHist && daily.TrackedDays < 1 && daily.TrackedSeconds < 86400 {
		return false
	}
	if stableDaily < 512 {
		return false
	}
	return (remainBytes / stableDaily) < 180.0
}
