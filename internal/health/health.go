// Package health 采集主机系统实时负载与非 eMMC 硬件健康度（CPU 细粒度占用/IOWait/Load/Uptime、
// 内存与缓存/Swap、网络吞吐、温度与风扇 hwmon、以及 SATA HDD / SATA SSD / NVMe SMART 与读写 I/O）。
// 设计原则：严格只读、任意单项失败均优雅降级并给出说明，不引发 panic 或阻塞请求。
package health

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"emmcguard/internal/diskstats"
)

type CPUInfo struct {
	UsagePercent  float64 `json:"usage_percent"`
	UserPercent   float64 `json:"user_percent"`
	SystemPercent float64 `json:"system_percent"`
	IOWaitPercent float64 `json:"iowait_percent"`
	Cores         int     `json:"cores,omitempty"`
	LoadAvailable bool    `json:"load_available"`
	Load1         float64 `json:"load_1"`
	Load5         float64 `json:"load_5"`
	Load15        float64 `json:"load_15"`
	RunningProcs  int     `json:"running_procs,omitempty"`
	TotalProcs    int     `json:"total_procs,omitempty"`
	Available     bool    `json:"available"`
	Note          string  `json:"note,omitempty"`
}

type MemInfo struct {
	TotalMB      int64   `json:"total_mb"`
	UsedMB       int64   `json:"used_mb"`
	AvailableMB  int64   `json:"available_mb,omitempty"`
	CachedMB     int64   `json:"cached_mb,omitempty"`
	SwapTotalMB  int64   `json:"swap_total_mb,omitempty"`
	SwapUsedMB   int64   `json:"swap_used_mb,omitempty"`
	UsagePercent float64 `json:"usage_percent"`
	Available    bool    `json:"available"`
	Note         string  `json:"note,omitempty"`
}

type NetInterface struct {
	Name  string  `json:"name"`
	RxBps float64 `json:"rx_bps"`
	TxBps float64 `json:"tx_bps"`
}

type NetworkInfo struct {
	RxBytesPerSec float64        `json:"rx_bytes_per_sec"`
	TxBytesPerSec float64        `json:"tx_bytes_per_sec"`
	Interfaces    []NetInterface `json:"interfaces,omitempty"`
	Available     bool           `json:"available"`
	Note          string         `json:"note,omitempty"`
}

type ThermalZone struct {
	Name       string  `json:"name"`
	TempC      float64 `json:"temp_c"`
	Source     string  `json:"source,omitempty"`
	Chip       string  `json:"chip,omitempty"`
	Label      string  `json:"label,omitempty"`
	Channel    string  `json:"channel,omitempty"`
	Controller string  `json:"controller,omitempty"` // Linux NVMe controller, e.g. nvme0
	Device     string  `json:"device,omitempty"`     // exact block device when sysfs identifies one
}

type FanSensor struct {
	Name       string `json:"name"`
	Chip       string `json:"chip,omitempty"`
	Label      string `json:"label,omitempty"`
	Channel    string `json:"channel,omitempty"`
	RPM        int64  `json:"rpm"`
	HasPWM     bool   `json:"has_pwm,omitempty"`
	PWMRaw     int    `json:"pwm_raw,omitempty"`     // hwmon 原始占空比值（0~255）
	PWMPercent int    `json:"pwm_percent,omitempty"` // pwm 原始寄存器换算为百分比（0~100）
	PWMEnable  *int   `json:"pwm_enable,omitempty"`  // 0：关闭调速，1：手动，2 或更高：自动模式
}

type ThermalInfo struct {
	Zones       []ThermalZone `json:"zones"`
	Fans        []FanSensor   `json:"fans,omitempty"`
	StoppedFans []FanSensor   `json:"stopped_fans,omitempty"` // extra channels with no tachometer signal
	SampledAt   *time.Time    `json:"sampled_at,omitempty"`
	Available   bool          `json:"available"`
	Note        string        `json:"note,omitempty"`
}

type DiskSMART struct {
	Device                string   `json:"device"`
	Model                 string   `json:"model,omitempty"`
	Kind                  string   `json:"kind,omitempty"`        // "NVMe SSD" | "SATA SSD" | "HDD" | "USB Disk" | "Disk"
	Transport             string   `json:"transport,omitempty"`   // "nvme" | "usb" | "sata"
	USBVidPid             string   `json:"usb_vid_pid,omitempty"` // 例如 "05e3:0756"（仅对 USB 桥接块设备填充）
	USBSerial             string   `json:"-"`                     // 仅用于进程内 USB 熔断身份消歧，绝不对外暴露
	USBPort               string   `json:"-"`                     // 仅用于进程内 USB 拓扑端口消歧（如 2-4），不对外暴露
	USBLUN                string   `json:"-"`                     // 仅用于进程内多盘位 USB 硬盘柜 LUN 消歧（如 0:0:1），不对外暴露
	CapacityBytes         int64    `json:"capacity_bytes,omitempty"`
	RPM                   int      `json:"rpm,omitempty"`
	TempC                 float64  `json:"temp_c,omitempty"`
	PowerOnHours          int64    `json:"power_on_hours,omitempty"`
	SMARTPassed           *bool    `json:"smart_passed,omitempty"`
	HealthLevel           string   `json:"health_level"` // "ok" | "warn" | "crit" | "unknown"
	HealthHeadline        string   `json:"health_headline,omitempty"`
	ReallocatedSectorCt   int64    `json:"reallocated_sector_ct,omitempty"`
	PendingSectorCt       int64    `json:"pending_sector_ct,omitempty"`
	UncorrectableSectorCt int64    `json:"uncorrectable_sector_ct,omitempty"`
	UDMACRCErrorCt        int64    `json:"udma_crc_error_ct,omitempty"`
	StartStopCount        int64    `json:"start_stop_count,omitempty"`
	PowerCycleCount       int64    `json:"power_cycle_count,omitempty"`
	LoadCycleCount        int64    `json:"load_cycle_count,omitempty"`
	ReallocatedDelta7d    int64    `json:"reallocated_delta_7d,omitempty"`
	PendingDelta7d        int64    `json:"pending_delta_7d,omitempty"`
	UncorrectableDelta7d  int64    `json:"uncorrectable_delta_7d,omitempty"`
	CRCDelta7d            int64    `json:"crc_delta_7d,omitempty"`
	LoadCycleDelta7d      int64    `json:"load_cycle_delta_7d,omitempty"`
	BaselineDays          int      `json:"baseline_days,omitempty"`
	UsedPercent           *int     `json:"used_percent,omitempty"`
	AvailableSpare        *int     `json:"available_spare,omitempty"`
	MediaErrors           int64    `json:"media_errors,omitempty"`
	CriticalWarning       int64    `json:"critical_warning,omitempty"`
	UnsafeShutdowns       int64    `json:"unsafe_shutdowns,omitempty"`
	TotalWrittenBytes     int64    `json:"total_written_bytes,omitempty"`
	DailyWriteAvgBytes    float64  `json:"daily_write_avg_bytes,omitempty"`
	TrackedDays           int      `json:"tracked_days,omitempty"`
	EstRemainDays         *float64 `json:"est_remain_days,omitempty"`
	EstTotalTBW           *float64 `json:"est_total_tbw,omitempty"`
	LifespanSummary       string   `json:"lifespan_summary,omitempty"`
	LifespanConfidence    string   `json:"lifespan_confidence,omitempty"` // "high" | "medium" | "low" | "n/a"
	IORateAvailable       bool     `json:"io_rate_available"`
	ReadBytesPerSec       float64  `json:"read_bytes_per_sec,omitempty"`
	WriteBytesPerSec      float64  `json:"write_bytes_per_sec,omitempty"`
	IOPS                  float64  `json:"iops,omitempty"`
	IsSystemDisk          bool     `json:"is_system_disk,omitempty"`
	IsBridgedEMMC         bool     `json:"is_bridged_emmc,omitempty"`
	SystemRole            string   `json:"system_role,omitempty"`
	Serial                string   `json:"-"`
	HasSMARTAttrs         bool     `json:"-"` // 真正读取到至少一项 SMART 遥测
	Available             bool     `json:"available"`
	SkipReason            string   `json:"skip_reason,omitempty"` // "usb_skipped" | "excluded" | "standby" | "breaker_timeout" | "breaker_unsupported" | "unauthorized" | "unsupported" | "no_smartctl"
	Note                  string   `json:"note,omitempty"`

	TempSampledAt *time.Time `json:"temp_sampled_at,omitempty"`
	TempSource    string     `json:"temp_source,omitempty"`
	TempChannel   string     `json:"temp_channel,omitempty"`
	reported      DiskReadings
}

// ProbeOptions 控制物理盘 SMART 探测策略与告警阈值。
type ProbeOptions struct {
	RespectStandby    bool
	SkipUSBSmart      bool
	SmartExcludeDisks []string
	TempWarnHDD       float64
	TempWarnNVMe      float64
}

// DefaultProbeOptions 返回默认探测选项（默认开启机械盘休眠避让与 USB 外接盘 SMART 避让）。
func DefaultProbeOptions() ProbeOptions {
	return ProbeOptions{
		RespectStandby: true,
		SkipUSBSmart:   true,
		TempWarnHDD:    52,
		TempWarnNVMe:   65,
	}
}

type SystemPoint struct {
	Time          time.Time `json:"t"`
	CPUPercent    *float64  `json:"cpu_pct"`
	UserPercent   *float64  `json:"user_pct"`
	SystemPercent *float64  `json:"sys_pct"`
	IOWaitPercent *float64  `json:"iowait_pct"`
	MemPercent    *float64  `json:"mem_pct"`
	RxBps         *float64  `json:"rx_bps"`
	TxBps         *float64  `json:"tx_bps"`
	Load1         *float64  `json:"load_1"`
}

type SystemInfo struct {
	GeneratedAt   time.Time     `json:"generated_at"`
	UptimeSeconds int64         `json:"uptime_seconds,omitempty"`
	CPU           CPUInfo       `json:"cpu"`
	Memory        MemInfo       `json:"memory"`
	Network       NetworkInfo   `json:"network"`
	Thermal       ThermalInfo   `json:"thermal"`
	Disks         []DiskSMART   `json:"disks"`
	Series        []SystemPoint `json:"series,omitempty"`
}

const (
	smartTimeoutCooldown        = 24 * time.Hour // 单次 SMART 超时（易触发 USB/SATA 桥接整盘复位）自动熔断 24 小时
	smartUSBUnsupportedCooldown = 6 * time.Hour  // USB 桥接不支持 SMART 时缓存 6 小时，避免每 5 分钟无效下发命令
)

type smartBreakerEntry struct {
	until      time.Time
	reason     string // "timeout" | "usb_unsupported"
	skipReason string // "breaker_timeout" | "breaker_unsupported"
	devShort   string // 熔断发生时的盘符短名（如 sda / nvme0n1），辅助 hwmon 避让查询
	headline   string
	note       string
}

// Sampler 保存前一次 /proc 计数器用于无阻塞差值计算，同时缓存耗时较长的 SMART 扫描结果与单盘超时熔断状态。
type Sampler struct {
	hostMu        sync.Mutex
	lastHost      hostObservation
	mu            sync.Mutex
	prevStat      cpuCounters
	prevStatAt    time.Time
	prevNet       map[string]hostNetworkCounter
	prevNetTime   time.Time
	prevNetSource string
	prevDisk      map[string]diskstats.RawStat
	prevDiskAt    time.Time
	cachedSMART   []DiskSMART
	lastSMARTAt   time.Time
	smartBreaker  map[string]smartBreakerEntry
	SmartProbe    func(base DiskSMART, opts ProbeOptions) DiskSMART
}

func NewSampler() *Sampler {
	return &Sampler{
		prevNet:      make(map[string]hostNetworkCounter),
		prevDisk:     make(map[string]diskstats.RawStat),
		smartBreaker: make(map[string]smartBreakerEntry),
	}
}

// ResetSMARTBreaker 清空 SMART 自动熔断缓存（在用户显式调整 SMART 避让/排除配置后调用）。
func (s *Sampler) ResetSMARTBreaker() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.smartBreaker != nil {
		clear(s.smartBreaker)
	}
}

// Collect 保持无参数向后兼容的快速单次体检。
func Collect() SystemInfo {
	return CollectWithRoots("/sys", "/proc")
}

// CollectWithRoots 针对给定 sysRoot/procRoot 执行一次完整系统体检。
func CollectWithRoots(sysRoot, procRoot string) SystemInfo {
	return NewSampler().Sample(sysRoot, procRoot, true)
}

// Sample 执行一次采样；withSMART=true 时刷新物理盘 SMART，否则沿用上次缓存并刷新实时读写 I/O。
func (s *Sampler) Sample(sysRoot, procRoot string, withSMART bool) SystemInfo {
	return s.SampleWithOptions(sysRoot, procRoot, withSMART, DefaultProbeOptions())
}

// SampleWithOptions 支持自定义休眠避让与温度告警阈值的系统采样。
func (s *Sampler) SampleWithOptions(sysRoot, procRoot string, withSMART bool, opts ProbeOptions) SystemInfo {
	return s.SampleWithContext(context.Background(), sysRoot, procRoot, withSMART, opts)
}

// SampleWithContext 支持传入父级 context（如服务优雅退出取消）与自定义选项的系统采样。
func (s *Sampler) SampleWithContext(ctx context.Context, sysRoot, procRoot string, withSMART bool, opts ProbeOptions) SystemInfo {
	return s.SampleWithTelemetry(ctx, sysRoot, procRoot, withSMART, opts, nil)
}

// SampleWithTelemetry records the inexpensive host counters before any slower SMART probes.
// The optional callback is serialized with the host reads and must not block on disk I/O.
func (s *Sampler) SampleWithTelemetry(ctx context.Context, sysRoot, procRoot string, withSMART bool, opts ProbeOptions, record func(HostTelemetry)) SystemInfo {
	if ctx == nil {
		ctx = context.Background()
	}
	if opts.TempWarnHDD <= 0 {
		opts.TempWarnHDD = 52
	}
	if opts.TempWarnNVMe <= 0 {
		opts.TempWarnNVMe = 65
	}
	sysRoot = resolveSysRoot(sysRoot)
	procRoot = resolveProcRoot(procRoot)

	s.hostMu.Lock()
	var observed *hostObservation
	if record != nil {
		observed = &hostObservation{}
	}
	cpuInfo := s.sampleCPU(procRoot, observed)
	memInfo := collectMemory(procRoot, observed)
	netInfo := s.sampleNetwork(sysRoot, procRoot, observed)
	if observed != nil {
		interval := observed.since(s.lastHost)
		s.lastHost = *observed
		record(interval)
	} else {
		s.lastHost = hostObservation{}
	}
	s.hostMu.Unlock()
	uptimeSec := readUptimeSeconds(procRoot)

	s.mu.Lock()
	needSMART := withSMART || s.lastSMARTAt.IsZero()
	cached := make([]DiskSMART, len(s.cachedSMART))
	copy(cached, s.cachedSMART)
	s.mu.Unlock()

	if needSMART && ctx.Err() == nil {
		cached = s.collectSMARTWithContext(ctx, sysRoot, opts)
		if ctx.Err() == nil {
			s.mu.Lock()
			s.cachedSMART = cached
			s.lastSMARTAt = time.Now()
			s.mu.Unlock()
		}
	}

	thermal := collectThermalAndFansWithOpts(sysRoot, opts, s)
	disks := s.attachDiskIO(procRoot, cached)
	attachDiskTemperatures(disks, &thermal)
	for i := range disks {
		if disks[i].Available && disks[i].TempSource == "hwmon" {
			EnrichDiskAssessment(&disks[i], opts)
		}
	}
	return SystemInfo{
		GeneratedAt:   time.Now(),
		UptimeSeconds: uptimeSec,
		CPU:           cpuInfo,
		Memory:        memInfo,
		Network:       netInfo,
		Thermal:       thermal,
		Disks:         disks,
	}
}

func resolveProcRoot(procRoot string) string {
	if procRoot != "" {
		return procRoot
	}
	return "/proc"
}

func resolveSysRoot(sysRoot string) string {
	if sysRoot != "" {
		return sysRoot
	}
	return "/sys"
}

// ---------- CPU & Load Average & Uptime ----------

type cpuCounters struct {
	user, nice, system, idle, iowait, irq, softirq, steal uint64
	cores                                                 int
	valid                                                 bool
}

func (s *Sampler) sampleCPU(procRoot string, observed *hostObservation) CPUInfo {
	l1, l5, l15, runP, totP, loadOK := readLoadAvg(procRoot)
	info := CPUInfo{Load1: l1, Load5: l5, Load15: l15, RunningProcs: runP, TotalProcs: totP, LoadAvailable: loadOK}
	cur, err := readProcStatCounters(procRoot)
	at := time.Now()
	s.mu.Lock()
	prev, prevAt := s.prevStat, s.prevStatAt
	s.prevStat, s.prevStatAt = cur, at
	s.mu.Unlock()
	if err != nil || !cur.valid {
		info.Note = "无法读取有效的 /proc/stat CPU 计数"
		return info
	}
	info.Cores = cur.cores
	if observed != nil {
		observed.cpu, observed.cpuAt = cur, at
	}
	info.Note = "等待两个连续有效的 CPU 采样"
	if !prev.valid || prev.cores != cur.cores || !continuousHostInterval(prevAt, at) {
		return info
	}
	interval := cpuHostInterval(prev, cur, HostInterval{Start: prevAt, End: at})
	if interval.TotalTicks == 0 {
		return info
	}
	pct := func(ticks uint64) float64 { return clampPct(float64(ticks) / float64(interval.TotalTicks) * 100) }
	info.UsagePercent = pct(interval.BusyTicks)
	info.UserPercent = pct(interval.UserTicks)
	info.SystemPercent = pct(interval.SystemTicks)
	info.IOWaitPercent = pct(interval.IOWaitTicks)
	info.Available, info.Note = true, ""
	return info
}

func validTemperatureCelsius(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0) && v >= -40 && v <= 140
}

func validTemperatureMilliC(v float64) bool {
	return validTemperatureCelsius(v / 1000)
}

func clampPct(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return roundTo(v, 1)
}

func readProcStatCounters(procRoot string) (cpuCounters, error) {
	f, err := os.Open(filepath.Join(procRoot, "stat"))
	if err != nil {
		return cpuCounters{}, err
	}
	defer f.Close()

	var c cpuCounters
	var found bool
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "cpu ") {
			fields := strings.Fields(line)[1:]
			var vals [8]uint64
			c.valid = len(fields) >= 4
			for i := 0; i < len(fields) && i < len(vals); i++ {
				v, err := strconv.ParseUint(fields[i], 10, 64)
				if err == nil {
					vals[i] = v
				} else {
					c.valid = false
				}
			}
			c.user = vals[0]
			c.nice = vals[1]
			c.system = vals[2]
			c.idle = vals[3]
			c.iowait = vals[4]
			c.irq = vals[5]
			c.softirq = vals[6]
			c.steal = vals[7]
			found = true
			continue
		}
		if strings.HasPrefix(line, "cpu") && len(line) > 3 && line[3] >= '0' && line[3] <= '9' {
			c.cores++
		}
	}
	if !found {
		return cpuCounters{}, errors.New("未找到 cpu 汇总行")
	}
	c.valid = c.valid && sc.Err() == nil
	return c, nil
}

func readLoadAvg(procRoot string) (l1, l5, l15 float64, runP, totP int, ok bool) {
	raw, err := os.ReadFile(filepath.Join(procRoot, "loadavg"))
	if err != nil {
		return 0, 0, 0, 0, 0, false
	}
	fields := strings.Fields(string(raw))
	if len(fields) < 4 {
		return 0, 0, 0, 0, 0, false
	}
	v1, err1 := strconv.ParseFloat(fields[0], 64)
	v5, err2 := strconv.ParseFloat(fields[1], 64)
	v15, err3 := strconv.ParseFloat(fields[2], 64)
	if err1 != nil || err2 != nil || err3 != nil || !validLoad(v1) || !validLoad(v5) || !validLoad(v15) {
		return 0, 0, 0, 0, 0, false
	}
	parts := strings.SplitN(fields[3], "/", 2)
	if len(parts) == 2 {
		rp, errR := strconv.Atoi(parts[0])
		tp, errT := strconv.Atoi(parts[1])
		if errR == nil && errT == nil && rp >= 0 && tp >= 0 {
			runP, totP = rp, tp
		}
	}
	return roundTo(v1, 2), roundTo(v5, 2), roundTo(v15, 2), runP, totP, true
}

func validLoad(v float64) bool {
	return v >= 0 && !math.IsInf(v, 0)
}

func readUptimeSeconds(procRoot string) int64 {
	raw, err := os.ReadFile(filepath.Join(procRoot, "uptime"))
	if err != nil {
		return 0
	}
	fields := strings.Fields(string(raw))
	if len(fields) == 0 {
		return 0
	}
	v, err := strconv.ParseFloat(fields[0], 64)
	if err != nil || !validLoad(v) || v >= math.MaxInt64 {
		return 0
	}
	return int64(v)
}

// ---------- 内存与 Swap ----------

func collectMemory(procRoot string, observed *hostObservation) MemInfo {
	f, err := os.Open(filepath.Join(procRoot, "meminfo"))
	if err != nil {
		return MemInfo{Available: false, Note: "无法读取 proc/meminfo：" + err.Error()}
	}
	defer f.Close()

	vals := map[string]int64{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		parts := strings.SplitN(sc.Text(), ":", 2)
		if len(parts) != 2 {
			continue
		}
		key := strings.TrimSpace(parts[0])
		numFields := strings.Fields(strings.TrimSpace(parts[1]))
		if len(numFields) == 0 {
			continue
		}
		if v, err := strconv.ParseInt(numFields[0], 10, 64); err == nil {
			vals[key] = v
		}
	}
	total, ok1 := vals["MemTotal"]
	avail, ok2 := vals["MemAvailable"]
	if !ok1 || !ok2 || sc.Err() != nil || total <= 0 || avail < 0 || avail > total {
		return MemInfo{Note: "meminfo 缺少有效的 MemTotal/MemAvailable"}
	}
	used := total - avail
	pct := float64(used) / float64(total) * 100
	if observed != nil {
		observed.memory, observed.memoryAt = pct, time.Now()
	}
	cached := int64(0)
	for _, key := range []string{"Buffers", "Cached", "SReclaimable"} {
		if v, ok := vals[key]; ok && v > 0 {
			cached += v
		}
	}
	swapTotal, hasSwapTotal := vals["SwapTotal"]
	swapFree, hasSwapFree := vals["SwapFree"]
	var swapUsed int64
	if !hasSwapTotal || !hasSwapFree || swapTotal < 0 || swapFree < 0 {
		swapTotal, swapUsed = 0, 0
	} else {
		swapUsed = swapTotal - swapFree
		if swapUsed < 0 {
			swapUsed = 0
		} else if swapUsed > swapTotal {
			swapUsed = swapTotal
		}
	}

	return MemInfo{
		TotalMB:      total / 1024,
		UsedMB:       used / 1024,
		AvailableMB:  avail / 1024,
		CachedMB:     cached / 1024,
		SwapTotalMB:  swapTotal / 1024,
		SwapUsedMB:   swapUsed / 1024,
		UsagePercent: roundTo(pct, 1),
		Available:    true,
	}
}

// ---------- 网络接口实时吞吐 ----------

type netCounters struct {
	rxBytes uint64
	txBytes uint64
}

var (
	bridgeNumNICRe = regexp.MustCompile(`^br\d+$`)
	vlanNumNICRe   = regexp.MustCompile(`^vlan\d+$`)
)

func isVirtualOrLoopbackNIC(name string) bool {
	if name == "lo" || strings.Contains(name, ".") || bridgeNumNICRe.MatchString(name) || vlanNumNICRe.MatchString(name) {
		return true
	}
	for _, prefix := range []string{"veth", "vnet", "macvtap", "macvlan", "ipvlan", "docker", "podman", "br-", "virbr", "vmbr", "kvmbr", "lxcbr", "lxdbr", "incusbr", "ovs", "ifb", "tun", "tap", "tailscale", "wg", "zt", "cni", "flannel", "cali", "dummy"} {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}

// isBondOrTeamMember 仅排除已并入 bond/team 聚合口的从属物理网卡（因为 bond0 已汇总流量，防止 2× 重复计数）；
// 对于桥接到 vmbr0 / ovs_eth0 / br0 的物理网卡则予以保留，避免 Proxmox / 群晖 OVS 宿主机出现 0 B/s 或回退把 veth 全算进来的问题。
func isBondOrTeamMember(sysRoot, name string) bool {
	if sysRoot == "" {
		return false
	}
	target, err := os.Readlink(filepath.Join(sysRoot, "class/net", name, "master"))
	if err != nil {
		return false
	}
	masterName := filepath.Base(target)
	return strings.HasPrefix(masterName, "bond") || strings.HasPrefix(masterName, "team")
}

// Read bond membership in the same namespace as the host counters.
func readHostBondSlaves(procRoot string) map[string]bool {
	out := make(map[string]bool)
	dir := filepath.Join(procRoot, "1/net/bonding")
	entries, _ := os.ReadDir(dir)
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		body, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(body), "\n") {
			if tail, ok := strings.CutPrefix(strings.TrimSpace(line), "Slave Interface:"); ok {
				out[strings.TrimSpace(tail)] = true
			}
		}
	}
	return out
}

func hostNetworkSysRoot(procRoot, sysRoot string) string {
	pidOneSys := filepath.Join(procRoot, "1/root/sys")
	if info, err := os.Stat(filepath.Join(pidOneSys, "class/net")); err == nil && info.IsDir() {
		return pidOneSys
	}
	// A configured sysfs mount can be used directly only when the sampler is
	// in the same network namespace as the source of the counters.
	host, hostErr := os.Stat(filepath.Join(procRoot, "1/ns/net"))
	self, selfErr := os.Stat("/proc/self/ns/net")
	if hostErr == nil && selfErr == nil && os.SameFile(host, self) {
		return sysRoot
	}
	return ""
}

func (s *Sampler) sampleNetwork(sysRoot, procRoot string, observed *hostObservation) NetworkInfo {
	curMap, source, err := readProcNetDev(procRoot)
	if err != nil {
		s.mu.Lock()
		s.prevNet, s.prevNetTime = nil, time.Time{}
		s.mu.Unlock()
		return NetworkInfo{Note: "无法读取宿主机 /proc/1/net/dev：" + err.Error()}
	}
	sampleAt := time.Now()

	netSysRoot := hostNetworkSysRoot(procRoot, sysRoot)
	bondSlaves := readHostBondSlaves(procRoot)
	names := make([]string, 0, len(curMap))
	for name := range curMap {
		if !isVirtualOrLoopbackNIC(name) && !bondSlaves[name] && !isBondOrTeamMember(netSysRoot, name) {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		// 仅在完全找不到物理/聚合网卡时，优先回退到宿主机网桥（br0/vmbr*/kvmbr*/ovs*），最后再退回非 lo/veth 接口
		for name := range curMap {
			if bridgeNumNICRe.MatchString(name) || strings.HasPrefix(name, "vmbr") || strings.HasPrefix(name, "kvmbr") || strings.HasPrefix(name, "ovs") {
				names = append(names, name)
			}
		}
	}
	if len(names) == 0 {
		for name := range curMap {
			if name != "lo" && !strings.HasPrefix(name, "veth") && !strings.HasPrefix(name, "docker") {
				names = append(names, name)
			}
		}
	}
	sort.Strings(names)
	selected := make(map[string]hostNetworkCounter, len(names))
	identityKnown := netSysRoot != ""
	for _, name := range names {
		if !identityKnown {
			break
		}
		ifindex, _ := os.ReadFile(filepath.Join(netSysRoot, "class/net", name, "ifindex"))
		index := strings.TrimSpace(string(ifindex))
		if n, err := strconv.Atoi(index); err != nil || n <= 0 {
			identityKnown = false
			break
		}
		selected[name] = hostNetworkCounter{netCounters: curMap[name], identity: index}
	}
	if !identityKnown {
		selected = nil
	}
	s.mu.Lock()
	prev, prevAt, prevSource := s.prevNet, s.prevNetTime, s.prevNetSource
	s.prevNet, s.prevNetTime, s.prevNetSource = selected, sampleAt, source
	s.mu.Unlock()
	if len(names) == 0 {
		return NetworkInfo{Note: "未检测到可用于统计的宿主机网卡"}
	}
	if !identityKnown {
		return NetworkInfo{Note: "无法核对宿主机网卡标识，等待可验证采样"}
	}
	if observed != nil {
		observed.networkAt, observed.netSource, observed.network = sampleAt, source, selected
	}
	result := NetworkInfo{Note: "等待两个连续有效的同组网卡采样"}
	if prevSource != source || !continuousHostInterval(prevAt, sampleAt) || sampleAt.Sub(prevAt) < 50*time.Millisecond {
		return result
	}
	interval := networkHostInterval(prev, selected, HostInterval{Start: prevAt, End: sampleAt})
	if interval.End.IsZero() {
		return result
	}
	dt := interval.End.Sub(interval.Start).Seconds()
	result.RxBytesPerSec, result.TxBytesPerSec = float64(interval.RxBytes)/dt, float64(interval.TxBytes)/dt
	result.Interfaces = make([]NetInterface, 0, len(names))
	for _, name := range names {
		current, previous := selected[name], prev[name]
		result.Interfaces = append(result.Interfaces, NetInterface{Name: name,
			RxBps: float64(current.rxBytes-previous.rxBytes) / dt,
			TxBps: float64(current.txBytes-previous.txBytes) / dt})
	}
	result.Available, result.Note = true, ""
	return result
}

func readProcNetDev(procRoot string) (map[string]netCounters, string, error) {
	// procRoot/net is scoped to the reading process, even under a host proc mount.
	f, err := os.Open(filepath.Join(procRoot, "1/net/dev"))
	if err != nil {
		return nil, "", err
	}
	defer f.Close()

	out := make(map[string]netCounters)
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		colon := strings.IndexByte(line, ':')
		if colon <= 0 {
			continue
		}
		iface := strings.TrimSpace(line[:colon])
		fields := strings.Fields(line[colon+1:])
		if len(fields) < 9 {
			return nil, "", fmt.Errorf("网卡 %s 计数列缺失", iface)
		}
		rx, err1 := strconv.ParseUint(fields[0], 10, 64)
		tx, err2 := strconv.ParseUint(fields[8], 10, 64)
		if err1 != nil || err2 != nil {
			return nil, "", fmt.Errorf("网卡 %s 计数无效", iface)
		}
		out[iface] = netCounters{rxBytes: rx, txBytes: tx}
	}
	if err := sc.Err(); err != nil {
		return nil, "", err
	}
	return out, f.Name(), nil
}

// ---------- 温度（thermal_zone + hwmon）与风扇 ----------

var trailingNumRe = regexp.MustCompile(`(\d+)`)

func sortDirEntriesNumeric(entries []os.DirEntry) {
	sort.SliceStable(entries, func(i, j int) bool {
		a, b := entries[i].Name(), entries[j].Name()
		ma, mb := trailingNumRe.FindString(a), trailingNumRe.FindString(b)
		if ma != "" && mb != "" {
			pa := a[:strings.Index(a, ma)]
			pb := b[:strings.Index(b, mb)]
			if pa == pb {
				na, ea := strconv.Atoi(ma)
				nb, eb := strconv.Atoi(mb)
				if ea == nil && eb == nil && na != nb {
					return na < nb
				}
			}
		}
		return a < b
	})
}

func isASCIIDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func (s *Sampler) isBreakerTrippedForDev(devShort string, now time.Time) bool {
	if s == nil || devShort == "" {
		return false
	}
	devLow := strings.ToLower(strings.TrimSpace(devShort))
	prefix := devLow + "|"
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, entry := range s.smartBreaker {
		if !now.Before(entry.until) {
			continue
		}
		if strings.HasPrefix(k, prefix) || (entry.devShort != "" && entry.devShort == devLow) {
			return true
		}
	}
	return false
}

func collectThermalAndFans(sysRoot string, respectStandby bool) ThermalInfo {
	opts := DefaultProbeOptions()
	opts.RespectStandby = respectStandby
	return collectThermalAndFansWithOpts(sysRoot, opts, nil)
}

func collectThermalAndFansWithOpts(sysRoot string, opts ProbeOptions, sampler *Sampler) ThermalInfo {
	var zones []ThermalZone
	var fans []FanSensor
	now := time.Now()

	thermalTypes := make(map[string]bool)
	thermalTypeCount := make(map[string]int)
	thermalBase := filepath.Join(sysRoot, "class/thermal")
	if entries, err := os.ReadDir(thermalBase); err == nil {
		sortDirEntriesNumeric(entries)
		for _, e := range entries {
			if !strings.HasPrefix(e.Name(), "thermal_zone") {
				continue
			}
			raw, err := os.ReadFile(filepath.Join(thermalBase, e.Name(), "temp"))
			if err != nil {
				continue
			}
			v, err := strconv.ParseFloat(strings.TrimSpace(string(raw)), 64)
			if err != nil || !validTemperatureMilliC(v) {
				continue
			}
			typeRaw, _ := os.ReadFile(filepath.Join(thermalBase, e.Name(), "type"))
			baseType := strings.TrimSpace(string(typeRaw))
			if baseType == "" {
				baseType = e.Name()
			}
			thermalTypes[baseType] = true
			thermalTypeCount[baseType]++
			name := baseType
			if thermalTypeCount[baseType] > 1 {
				name = fmt.Sprintf("%s #%d", baseType, thermalTypeCount[baseType])
			}
			zones = append(zones, ThermalZone{
				Name: name, TempC: roundTo(v/1000, 1), Source: "thermal",
				Label: baseType, Channel: e.Name() + "/temp",
			})
		}
	}

	var stoppedFans []FanSensor
	hwmonBase := filepath.Join(sysRoot, "class/hwmon")
	if hwmons, err := os.ReadDir(hwmonBase); err == nil {
		sortDirEntriesNumeric(hwmons)
		seenTempNames := make(map[string]bool)
		seenFanNames := make(map[string]bool)
		for _, z := range zones {
			seenTempNames[z.Name] = true
		}
		chipSeenCount := make(map[string]int)
		var fanLabeled []bool
		for _, h := range hwmons {
			dir := filepath.Join(hwmonBase, h.Name())
			chipRaw, _ := os.ReadFile(filepath.Join(dir, "name"))
			chip := strings.TrimSpace(string(chipRaw))
			if chip == "" {
				chip = h.Name()
			}
			var device, controller string
			// 严禁在启用休眠保护时轮询 Linux drivetemp hwmon：读取其 temp1_input 会向 SATA/SCSI 硬盘发送直通命令，
			// 重置休眠倒计时或直接唤醒已休眠机械硬盘（盘温由 smartctl -n standby 按低频安全采集）。
			// 对 USB 桥接盘、无法解析设备的 drivetemp（fail-closed）以及已手动排除/熔断的盘一律跳过。
			if chip == "drivetemp" {
				if opts.RespectStandby {
					continue
				}
				devPath := filepath.Join(dir, "device")
				devTarget, derr := filepath.EvalSymlinks(devPath)
				if derr != nil || strings.Contains(strings.ToLower(devTarget), "/usb") {
					// fail-closed：无法解析真实底层块设备（或位于 USB 总线）时一律跳过，避免误触发外接盘复位或唤醒休眠盘
					continue
				}
				blkEntries, berr := os.ReadDir(filepath.Join(devTarget, "block"))
				if berr != nil {
					continue
				}
				matchedPhys := 0
				skipDrivetemp := false
				for _, be := range blkEntries {
					bn := be.Name()
					if !isPhysicalDiskName(bn) {
						continue
					}
					matchedPhys++
					device = "/dev/" + bn
					if IsBlockUSBBridge(sysRoot, bn) || sampler.isBreakerTrippedForDev(bn, now) {
						skipDrivetemp = true
						break
					}
					if len(opts.SmartExcludeDisks) > 0 {
						var model string
						if mb, merr := os.ReadFile(filepath.Join(devTarget, "model")); merr == nil {
							model = strings.TrimSpace(string(mb))
						}
						if vb, verr := os.ReadFile(filepath.Join(devTarget, "vendor")); verr == nil {
							v := strings.TrimSpace(string(vb))
							if v != "" && !strings.EqualFold(v, "ATA") && !strings.Contains(strings.ToUpper(model), strings.ToUpper(v)) {
								if model == "" {
									model = v
								} else {
									model = v + " " + model
								}
							}
						}
						if matchesSMARTExclude(DiskSMART{Device: "/dev/" + bn, Model: model}, opts.SmartExcludeDisks) {
							skipDrivetemp = true
							break
						}
					}
				}
				if matchedPhys == 0 || skipDrivetemp {
					continue
				}
				if matchedPhys != 1 {
					device = ""
				}
			}
			// 对已手动排除或已触发 SMART 熔断的 NVMe 盘同步跳过 Linux nvme hwmon 轮询（读取其 temp1_input 会同步下发 NVME_LOG_SMART 管理命令）
			if chip == "nvme" && (len(opts.SmartExcludeDisks) > 0 || sampler != nil) {
				if devTarget, derr := filepath.EvalSymlinks(filepath.Join(dir, "device")); derr == nil {
					ctrl := filepath.Base(devTarget)
					if strings.HasPrefix(ctrl, "nvme") && isASCIIDigits(strings.TrimPrefix(ctrl, "nvme")) {
						controller = ctrl
					}
					var nvmeModel string
					for _, mp := range []string{
						filepath.Join(devTarget, "model"),
						filepath.Join(sysRoot, "class", "nvme", ctrl, "model"),
					} {
						if mb, merr := os.ReadFile(mp); merr == nil {
							if m := strings.TrimSpace(string(mb)); m != "" {
								nvmeModel = m
								break
							}
						}
					}
					skipNVMe := false
					if ctrl != "" {
						if sampler.isBreakerTrippedForDev(ctrl, now) || matchesSMARTExclude(DiskSMART{Device: "/dev/" + ctrl, Model: nvmeModel}, opts.SmartExcludeDisks) {
							skipNVMe = true
						}
					}
					var namespace string
					namespaceCount := 0
					if !skipNVMe {
						if nsEntries, nerr := os.ReadDir(devTarget); nerr == nil {
							for _, ne := range nsEntries {
								nn := ne.Name()
								if !isPhysicalDiskName(nn) {
									continue
								}
								if nvmeWholeRe.MatchString(nn) {
									namespace = nn
									namespaceCount++
								}
								if sampler.isBreakerTrippedForDev(nn, now) || matchesSMARTExclude(DiskSMART{Device: "/dev/" + nn, Model: nvmeModel}, opts.SmartExcludeDisks) {
									skipNVMe = true
									break
								}
							}
						}
					}
					if !skipNVMe && strings.HasPrefix(ctrl, "nvme") {
						// 兼容仅存在 nvme0 控制器链接而命名空间挂在 /sys/block/nvme0n* 下的布局
						if blkEntries, berr := os.ReadDir(filepath.Join(sysRoot, "block")); berr == nil {
							for _, be := range blkEntries {
								bn := be.Name()
								if !strings.HasPrefix(bn, ctrl+"n") || !isPhysicalDiskName(bn) {
									continue
								}
								if sampler.isBreakerTrippedForDev(bn, now) || matchesSMARTExclude(DiskSMART{Device: "/dev/" + bn, Model: nvmeModel}, opts.SmartExcludeDisks) {
									skipNVMe = true
									break
								}
							}
						}
					}
					if skipNVMe {
						continue
					}
					// Reuse the enumerated sysfs children. A controller number alone does not identify a namespace on multipath systems.
					if controller != "" && namespaceCount == 1 {
						device = "/dev/" + namespace
					}
				}
			}
			// 识别 Linux CONFIG_THERMAL_HWMON 自动生成的虚拟 thermal 镜像（如 acpitz (hwmon0)），避免与 thermal_zone 重复展示
			isThermalBridge := false
			if resolved, rerr := filepath.EvalSymlinks(dir); rerr == nil && strings.Contains(resolved, "/virtual/thermal/") {
				isThermalBridge = true
			} else if devLink, lerr := os.Readlink(filepath.Join(dir, "device")); lerr == nil && strings.Contains(filepath.Base(devLink), "thermal_zone") {
				isThermalBridge = true
			}
			// 多块 NVMe / SATA 盘及多路 pwmfan 在 Linux hwmon 中均可能同名，按设备符号链接或序号消歧，绝不静默丢弃或碰撞
			chipSeenCount[chip]++
			displayChip := chip
			if chipSeenCount[chip] > 1 || chip == "nvme" || chip == "drivetemp" {
				if target, err := os.Readlink(filepath.Join(dir, "device")); err == nil {
					baseDev := filepath.Base(target)
					if baseDev != "" && baseDev != "." && !strings.Contains(baseDev, ":") {
						displayChip = baseDev
					} else if chipSeenCount[chip] > 1 {
						displayChip = fmt.Sprintf("%s#%d", chip, chipSeenCount[chip])
					}
				} else if chipSeenCount[chip] > 1 {
					displayChip = fmt.Sprintf("%s#%d", chip, chipSeenCount[chip])
				}
			}
			files, err := os.ReadDir(dir)
			if err != nil {
				continue
			}
			sortDirEntriesNumeric(files)
			hasFans := false
			for _, f := range files {
				if strings.HasPrefix(f.Name(), "fan") && strings.HasSuffix(f.Name(), "_input") {
					hasFans = true
					break
				}
			}
			for _, f := range files {
				fn := f.Name()
				if strings.HasPrefix(fn, "temp") && strings.HasSuffix(fn, "_input") {
					prefix := strings.TrimSuffix(fn, "_input")
					lblRaw, _ := os.ReadFile(filepath.Join(dir, prefix+"_label"))
					lbl := strings.TrimSpace(string(lblRaw))
					if isThermalBridge || (thermalTypes[chip] && lbl == "" && !hasFans) {
						continue
					}
					raw, err := os.ReadFile(filepath.Join(dir, fn))
					if err != nil {
						continue
					}
					v, err := strconv.ParseFloat(strings.TrimSpace(string(raw)), 64)
					if err != nil || !validTemperatureMilliC(v) {
						continue
					}
					fullName := displayChip
					if lbl != "" {
						fullName = displayChip + " · " + lbl
					} else if prefix != "temp1" {
						fullName = displayChip + " · " + prefix
					}
					if seenTempNames[fullName] {
						fullName = fmt.Sprintf("%s (%s)", fullName, h.Name())
					}
					seenTempNames[fullName] = true
					zones = append(zones, ThermalZone{
						Name: fullName, TempC: roundTo(v/1000, 1), Source: "hwmon",
						Chip: chip, Label: lbl, Channel: h.Name() + "/" + fn,
						Device: device, Controller: controller,
					})
				} else if strings.HasPrefix(fn, "fan") && strings.HasSuffix(fn, "_input") {
					prefix := strings.TrimSuffix(fn, "_input")
					raw, err := os.ReadFile(filepath.Join(dir, fn))
					if err != nil {
						continue
					}
					rpm, err := strconv.ParseInt(strings.TrimSpace(string(raw)), 10, 64)
					if err != nil || rpm < 0 {
						continue
					}
					lblRaw, _ := os.ReadFile(filepath.Join(dir, prefix+"_label"))
					lbl := strings.TrimSpace(string(lblRaw))
					name := displayChip + " · " + prefix
					if lbl != "" {
						name = displayChip + " · " + lbl
					}
					if seenFanNames[name] {
						name = fmt.Sprintf("%s (%s)", name, h.Name())
					}
					seenFanNames[name] = true
					fan := FanSensor{Name: name, Chip: chip, Label: lbl, Channel: h.Name() + "/" + fn, RPM: rpm}
					// 同步读取同目录 hwmon 真实 PWM 占空比（pwm<N>，0~255），避免按固定最高转速误判小尺寸高速扇；
					// 0 RPM 停转或未接风扇接口不携带 BIOS 默认非零 PWM，防止报告误报虚假占空比。
					idxStr := strings.TrimPrefix(prefix, "fan")
					if rpm > 0 && isASCIIDigits(idxStr) {
						if rawMode, err := os.ReadFile(filepath.Join(dir, "pwm"+idxStr+"_enable")); err == nil {
							if mode, err := strconv.Atoi(strings.TrimSpace(string(rawMode))); err == nil && mode >= 0 {
								fan.PWMEnable = &mode
							}
						}
						if pwmBytes, perr := os.ReadFile(filepath.Join(dir, "pwm"+idxStr)); perr == nil {
							if pwmVal, verr := strconv.Atoi(strings.TrimSpace(string(pwmBytes))); verr == nil && pwmVal >= 0 && pwmVal <= 255 {
								fan.HasPWM = true
								fan.PWMRaw = pwmVal
								fan.PWMPercent = int(math.Round(float64(pwmVal) * 100.0 / 255.0))
							}
						}
					}
					fans = append(fans, fan)
					fanLabeled = append(fanLabeled, lbl != "")
				}
			}
		}
		// 若全机风扇均为 0 RPM，优先保留带真实 label 的风扇接口，否则回退首路
		hasActiveFan := false
		for _, f := range fans {
			if f.RPM > 0 {
				hasActiveFan = true
				break
			}
		}
		if hasActiveFan {
			active := make([]FanSensor, 0, len(fans))
			for _, f := range fans {
				if f.RPM > 0 {
					active = append(active, f)
				} else {
					stoppedFans = append(stoppedFans, f)
				}
			}
			fans = active
		} else if len(fans) > 1 {
			chosen := 0
			for i, ok := range fanLabeled {
				if ok {
					chosen = i
					break
				}
			}
			for i, fan := range fans {
				if i != chosen {
					stoppedFans = append(stoppedFans, fan)
				}
			}
			fans = fans[chosen : chosen+1]
		}
	}

	if len(zones) == 0 && len(fans) == 0 {
		return ThermalInfo{Available: false, Note: "未发现可读取的温度或风扇传感器"}
	}
	return ThermalInfo{Zones: zones, Fans: fans, StoppedFans: stoppedFans, SampledAt: &now, Available: true}
}

// ---------- 物理磁盘探测、Sysfs 降级与 SMART 深度解析 ----------

type diskDesc struct {
	devPath       string
	name          string
	model         string
	kind          string
	transport     string
	usbVidPid     string
	usbSerial     string
	usbPort       string
	usbLUN        string
	capacityBytes int64
}

// IsBlockUSBBridge 判断块设备（如 sda）是否经由 USB 桥接控制器挂载（如极空间 Z425 的 Genesys Logic 05e3:0756）。
func IsBlockUSBBridge(sysRoot, devName string) bool {
	isUSB, _, _, _, _, _ := detectBlockUSBBridge(sysRoot, devName)
	return isUSB
}

var scsiHCTLRe = regexp.MustCompile(`^\d+:(\d+:\d+:\d+)$`)

func extractSCSIRelativeLUN(sysfsPath string) string {
	for _, seg := range strings.Split(filepath.ToSlash(sysfsPath), "/") {
		if m := scsiHCTLRe.FindStringSubmatch(seg); len(m) == 2 {
			return m[1]
		}
	}
	return ""
}

// detectBlockUSBBridge 沿 /sys/block/<dev>（及 device 链接）向上查找 USB 控制器节点，提取 idVendor:idProduct、产品名、USB 序列号、拓扑端口及复位稳定的 SCSI C:T:L。
func detectBlockUSBBridge(sysRoot, devName string) (isUSB bool, vidPid, usbProduct, usbSerial, usbPort, usbLUN string) {
	blockPath := filepath.Join(sysRoot, "block", devName)
	resolved, err := filepath.EvalSymlinks(blockPath)
	if err != nil {
		// 兼容单元测试或只读 symlink 目标不可解析但路径名中直接包含 /usb 的场景
		if target, lerr := os.Readlink(blockPath); lerr == nil && strings.Contains(strings.ToLower(target), "/usb") {
			isUSB = true
			usbLUN = extractSCSIRelativeLUN(target)
		}
		if !isUSB {
			if devTarget, derr := os.Readlink(filepath.Join(blockPath, "device")); derr == nil && strings.Contains(strings.ToLower(devTarget), "/usb") {
				isUSB = true
				usbLUN = extractSCSIRelativeLUN(devTarget)
			}
		}
		if !isUSB {
			return false, "", "", "", "", ""
		}
		resolved = blockPath
	} else if !strings.Contains(strings.ToLower(resolved), "/usb") {
		if devResolved, derr := filepath.EvalSymlinks(filepath.Join(blockPath, "device")); derr == nil && strings.Contains(strings.ToLower(devResolved), "/usb") {
			resolved = devResolved
			isUSB = true
		}
	}
	if strings.Contains(strings.ToLower(resolved), "/usb") {
		isUSB = true
	}
	if usbLUN == "" {
		usbLUN = extractSCSIRelativeLUN(resolved)
	}
	if usbLUN == "" {
		if devResolved, derr := filepath.EvalSymlinks(filepath.Join(blockPath, "device")); derr == nil {
			usbLUN = extractSCSIRelativeLUN(devResolved)
		}
	}
	dir := resolved
	for depth := 0; depth < 14; depth++ {
		vidBytes, verr := os.ReadFile(filepath.Join(dir, "idVendor"))
		pidBytes, perr := os.ReadFile(filepath.Join(dir, "idProduct"))
		if verr == nil && perr == nil {
			vid := strings.ToLower(strings.TrimSpace(string(vidBytes)))
			pid := strings.ToLower(strings.TrimSpace(string(pidBytes)))
			if vid != "" && pid != "" {
				isUSB = true
				vidPid = vid + ":" + pid
				usbPort = filepath.Base(dir)
				if prodBytes, err := os.ReadFile(filepath.Join(dir, "product")); err == nil {
					usbProduct = strings.TrimSpace(string(prodBytes))
				}
				if serBytes, err := os.ReadFile(filepath.Join(dir, "serial")); err == nil {
					usbSerial = strings.TrimSpace(string(serBytes))
				}
				break
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir || parent == "/" || parent == "." {
			break
		}
		dir = parent
	}
	return isUSB, vidPid, usbProduct, usbSerial, usbPort, usbLUN
}

var nvmeWholeRe = regexp.MustCompile(`^nvme\d+n\d+$`)

func isPhysicalDiskName(name string) bool {
	if strings.HasPrefix(name, "nvme") {
		return nvmeWholeRe.MatchString(name)
	}
	if strings.HasPrefix(name, "sd") && len(name) >= 3 && len(name) <= 4 {
		for _, r := range name[2:] {
			if r < 'a' || r > 'z' {
				return false
			}
		}
		return true
	}
	return false
}

func discoverPhysicalDisks(sysRoot string) []diskDesc {
	byName := make(map[string]diskDesc)

	zeroSizeDevs := make(map[string]bool)
	blockDir := filepath.Join(sysRoot, "block")
	if entries, err := os.ReadDir(blockDir); err == nil {
		for _, e := range entries {
			name := e.Name()
			if !isPhysicalDiskName(name) {
				continue
			}
			var capBytes int64
			if rawSize, err := os.ReadFile(filepath.Join(blockDir, name, "size")); err == nil {
				if sec, err := strconv.ParseInt(strings.TrimSpace(string(rawSize)), 10, 64); err == nil {
					if sec <= 0 {
						// 记录并跳过空读卡器或未插介质的 0 字节幽灵块设备，防止下方 /dev 兜底扫描把它重新加回为 HDD
						zeroSizeDevs[name] = true
						continue
					}
					capBytes = sec * 512
				}
			}
			var model string
			modelCandidates := []string{
				filepath.Join(blockDir, name, "device/model"),
				filepath.Join(blockDir, name, "device/device/model"),
			}
			if strings.HasPrefix(name, "nvme") {
				if idx := strings.LastIndex(name, "n"); idx > 4 {
					ctrl := name[:idx]
					modelCandidates = append(modelCandidates, filepath.Join(sysRoot, "class", "nvme", ctrl, "model"))
				}
			}
			for _, mp := range modelCandidates {
				if rawModel, err := os.ReadFile(mp); err == nil {
					if m := strings.TrimSpace(string(rawModel)); m != "" {
						model = m
						break
					}
				}
			}
			if !strings.HasPrefix(name, "nvme") {
				if rawVendor, err := os.ReadFile(filepath.Join(blockDir, name, "device/vendor")); err == nil {
					v := strings.TrimSpace(string(rawVendor))
					if v != "" && !strings.EqualFold(v, "ATA") && !strings.Contains(strings.ToUpper(model), strings.ToUpper(v)) {
						if model == "" {
							model = v
						} else {
							model = v + " " + model
						}
					}
				}
			}
			kind := "Disk"
			transport := ""
			usbVidPid := ""
			usbSerial := ""
			usbPort := ""
			usbLUN := ""
			if strings.HasPrefix(name, "nvme") {
				kind = "NVMe SSD"
				transport = "nvme"
			} else {
				isUSB, vidPid, usbProd, uSer, uPort, uLUN := detectBlockUSBBridge(sysRoot, name)
				if isUSB {
					transport = "usb"
					usbVidPid = vidPid
					usbSerial = uSer
					usbPort = uPort
					usbLUN = uLUN
					if model == "" && usbProd != "" {
						model = usbProd
					}
				} else {
					transport = "sata"
				}
				if rawRot, err := os.ReadFile(filepath.Join(blockDir, name, "queue/rotational")); err == nil {
					switch strings.TrimSpace(string(rawRot)) {
					case "1":
						// USB-to-eMMC 桥接（如极空间 Z425 Genesys Logic 05e3:0756）常因无 SCSI VPD 0xB1 页导致内核默认 rotational=1，
						// 小容量（<=135GB）USB 桥接盘绝不能误判为机械 HDD。
						if isUSB && capBytes > 0 && capBytes <= 135*1e9 {
							kind = "USB Disk"
						} else {
							kind = "HDD"
						}
					case "0":
						if isUSB {
							kind = "USB Disk"
						} else {
							kind = "SATA SSD"
						}
					}
				} else if isUSB {
					kind = "USB Disk"
				}
			}
			byName[name] = diskDesc{
				devPath:       "/dev/" + name,
				name:          name,
				model:         model,
				kind:          kind,
				transport:     transport,
				usbVidPid:     usbVidPid,
				usbSerial:     usbSerial,
				usbPort:       usbPort,
				usbLUN:        usbLUN,
				capacityBytes: capBytes,
			}
		}
	}

	if entries, err := os.ReadDir("/dev"); err == nil {
		for _, e := range entries {
			name := e.Name()
			if !isPhysicalDiskName(name) || zeroSizeDevs[name] {
				continue
			}
			if _, exists := byName[name]; !exists {
				// 二次核对 sysRoot/block/<name>，防止在两次目录扫描间隙热插拔进来的 USB 盘或 0 字节读卡器绕过 USB 避让保护
				if rawSize, serr := os.ReadFile(filepath.Join(blockDir, name, "size")); serr == nil {
					if sec, perr := strconv.ParseInt(strings.TrimSpace(string(rawSize)), 10, 64); perr == nil && sec <= 0 {
						zeroSizeDevs[name] = true
						continue
					}
				}
				kind := "HDD"
				transport := "unknown" // 无法从 sysfs 确认总线类型时置为 unknown，配合 SkipUSBSmart fail-closed 避免误打 USB 盘
				usbVidPid := ""
				usbSerial := ""
				usbPort := ""
				usbLUN := ""
				model := ""
				if strings.HasPrefix(name, "nvme") {
					kind = "NVMe SSD"
					transport = "nvme"
				} else {
					isUSB, vidPid, usbProd, uSer, uPort, uLUN := detectBlockUSBBridge(sysRoot, name)
					if isUSB {
						transport = "usb"
						usbVidPid = vidPid
						usbSerial = uSer
						usbPort = uPort
						usbLUN = uLUN
						model = usbProd
						kind = "USB Disk"
					} else if _, serr := os.Stat(filepath.Join(blockDir, name)); serr == nil {
						transport = "sata"
					}
				}
				byName[name] = diskDesc{
					devPath:   "/dev/" + name,
					name:      name,
					model:     model,
					kind:      kind,
					transport: transport,
					usbVidPid: usbVidPid,
					usbSerial: usbSerial,
					usbPort:   usbPort,
					usbLUN:    usbLUN,
				}
			}
		}
	}

	names := make([]string, 0, len(byName))
	for n := range byName {
		names = append(names, n)
	}
	sort.Strings(names)
	out := make([]diskDesc, 0, len(names))
	for _, n := range names {
		out = append(out, byName[n])
	}
	return out
}

func collectSMART(sysRoot string) []DiskSMART {
	return collectSMARTWithOptions(sysRoot, DefaultProbeOptions())
}

func collectSMARTWithOptions(sysRoot string, opts ProbeOptions) []DiskSMART {
	return collectSMARTWithProbe(sysRoot, opts, nil)
}

func isSmartFatalTransportErr(note string) bool {
	low := strings.ToLower(note)
	return strings.Contains(low, "aborted command") ||
		strings.Contains(low, "i/o error") ||
		strings.Contains(low, "input/output error") ||
		strings.Contains(low, "timed out") ||
		strings.Contains(low, "timeout") ||
		strings.Contains(low, "bus reset") ||
		strings.Contains(low, "device reset") ||
		strings.Contains(low, "unit attention") ||
		strings.Contains(low, "did_reset") ||
		strings.Contains(low, "did_time_out") ||
		strings.Contains(low, "did_abort") ||
		strings.Contains(low, "host_status") ||
		strings.Contains(low, "hardware error") ||
		strings.Contains(low, "no such device")
}

func smartBreakerKeys(d DiskSMART) []string {
	devKey := strings.ToLower(filepath.Base(strings.TrimSpace(d.Device)) + "|" + strings.TrimSpace(d.Model) + "|" + strings.TrimSpace(d.USBVidPid))
	if vp := strings.ToLower(strings.TrimSpace(d.USBVidPid)); vp != "" {
		port := strings.ToLower(strings.TrimSpace(d.USBPort))
		lun := strings.ToLower(strings.TrimSpace(d.USBLUN))
		model := strings.ToLower(strings.TrimSpace(d.Model))
		capStr := strconv.FormatInt(d.CapacityBytes, 10)
		// USB 总线复位重枚举会导致盘符 sda->sdb 漂移，同时常见多盘位单桥接 USB 硬盘柜共享同一 VID:PID/port/serial，
		// 廉价双单盘位盒子也常共享出厂占位 serial；因此有拓扑端口时严格绑定 port+LUN+容量+型号且不写入无端口 devKey，
		// 既保证同端口同盘位复位漂移 100% 命中熔断，又彻底杜绝多盘位柜与双同款盒互相误熔断或拔插串盘。
		if port != "" {
			return []string{"usb|" + vp + "|port:" + port + "|lun:" + lun + "|" + capStr + "|" + model}
		}
		var usbKey string
		if sn := strings.ToLower(strings.TrimSpace(d.USBSerial)); sn != "" {
			usbKey = "usb|" + vp + "|sn:" + sn + "|lun:" + lun + "|" + capStr + "|" + model
		} else if model != "" || d.CapacityBytes > 0 {
			usbKey = "usb|" + vp + "|lun:" + lun + "|" + capStr + "|" + model
		}
		if usbKey != "" {
			return []string{devKey, usbKey}
		}
	}
	return []string{devKey}
}

func isGenericSysfsModel(m string) bool {
	switch strings.ToLower(strings.TrimSpace(m)) {
	case "mass storage", "mass storage device", "massstorageclass", "storage device", "generic storage device",
		"generic massstorageclass", "usb mass storage", "external usb 3.0", "usb flash disk",
		"hard disk", "disk drive", "scsi disk":
		return true
	}
	return false
}

func matchesSMARTExclude(d DiskSMART, patterns []string) bool {
	if len(patterns) == 0 {
		return false
	}
	short := strings.ToLower(filepath.Base(strings.TrimSpace(d.Device)))
	modelLow := strings.ToLower(strings.TrimSpace(d.Model))
	vidPidLow := strings.ToLower(strings.TrimSpace(d.USBVidPid))
	// Linux libata 会把 /sys/block/sdX/device/model 截断至 SCSI INQUIRY 16 字节（如 "Samsung SSD 870" 或 "ST4000VN008-2DR1"），
	// 而面板 UI 展示的是 smartctl 完整 40 字符型号（如 "Samsung SSD 870 EVO 1TB"）；
	// 同步支持从 sysfs 截断前缀反向匹配用户复制的完整型号（排除通用占位型号防误伤）。
	modelIsGeneric := isGenericSysfsModel(modelLow)
	modelNoVendor := ""
	if !modelIsGeneric {
		if sp := strings.IndexByte(modelLow, ' '); sp > 0 {
			modelNoVendor = strings.TrimSpace(modelLow[sp+1:])
		}
	}
	for _, raw := range patterns {
		p := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(raw), "/dev/")))
		if p == "" {
			continue
		}
		if short == p {
			return true
		}
		if vidPidLow != "" && vidPidLow == p {
			return true
		}
		if modelLow != "" {
			if strings.Contains(modelLow, p) {
				return true
			}
			if !modelIsGeneric && len(modelLow) >= 12 && strings.Contains(p, modelLow) {
				return true
			}
			if !modelIsGeneric && len(modelNoVendor) >= 12 && !isGenericSysfsModel(modelNoVendor) && strings.Contains(p, modelNoVendor) {
				return true
			}
		}
	}
	return false
}

func (s *Sampler) collectSMART(sysRoot string, opts ProbeOptions) []DiskSMART {
	return s.collectSMARTWithContext(context.Background(), sysRoot, opts)
}

func (s *Sampler) collectSMARTWithContext(ctx context.Context, sysRoot string, opts ProbeOptions) []DiskSMART {
	return collectSMARTWithBreaker(ctx, sysRoot, opts, s.SmartProbe, s)
}

func collectSMARTWithProbe(sysRoot string, opts ProbeOptions, customProbe func(base DiskSMART, opts ProbeOptions) DiskSMART) []DiskSMART {
	return collectSMARTWithBreaker(context.Background(), sysRoot, opts, customProbe, nil)
}

func collectSMARTWithBreaker(ctx context.Context, sysRoot string, opts ProbeOptions, customProbe func(base DiskSMART, opts ProbeOptions) DiskSMART, sampler *Sampler) []DiskSMART {
	if ctx == nil {
		ctx = context.Background()
	}
	descs := discoverPhysicalDisks(sysRoot)
	if len(descs) == 0 {
		return nil
	}
	var binPath string
	var binErr error
	if customProbe == nil {
		binPath, binErr = exec.LookPath("smartctl")
	}
	now := time.Now()
	out := make([]DiskSMART, 0, len(descs))
	for _, desc := range descs {
		if ctx.Err() != nil {
			break
		}
		base := DiskSMART{
			Device:        desc.devPath,
			Model:         desc.model,
			Kind:          desc.kind,
			Transport:     desc.transport,
			USBVidPid:     desc.usbVidPid,
			USBSerial:     desc.usbSerial,
			USBPort:       desc.usbPort,
			USBLUN:        desc.usbLUN,
			CapacityBytes: desc.capacityBytes,
			HealthLevel:   "unknown",
		}
		// 防线 1：按盘符/型号/VID:PID 手动排除 SMART 轮询
		if matchesSMARTExclude(base, opts.SmartExcludeDisks) {
			base.Available = false
			base.SkipReason = "excluded"
			base.HealthHeadline = "仅基础信息（已手动排除 SMART）"
			base.Note = "该磁盘已命中「设置 → 监测告警」的 SMART 排除规则，跳过 smartctl 轮询，仅保留只读容量与实时读写速率"
			out = append(out, base)
			continue
		}
		// 防线 2：默认跳过 USB 外接盘（以及无法确认总线的 /dev 兜底盘）SMART 轮询，防止 UAS/NVMe 桥接芯片超时复位
		if opts.SkipUSBSmart && (base.Transport == "usb" || base.Transport == "unknown") {
			base.Available = false
			base.SkipReason = "usb_skipped"
			if base.Transport == "unknown" {
				base.HealthHeadline = "仅基础信息（总线未确认已避让 SMART）"
				base.Note = "当前无法通过 sysfs 确认该块设备是否为 USB 外接桥接盘，为安全起见跳过 smartctl 轮询，仅保留只读容量与实时读写"
			} else {
				base.HealthHeadline = "仅基础信息（USB 外接盘已避让 SMART）"
				base.Note = "为防止部分 USB 桥接硬盘盒收到 SMART 厂商命令后超时触发整盘 USB 复位，默认跳过 USB 外接盘 SMART 轮询，仅采集只读容量与实时读写；如确认硬盘盒稳定支持透传，可在「设置 → 监测告警」关闭该避让"
			}
			out = append(out, base)
			continue
		}
		// 防线 3：超时/不支持自动熔断，单次超时后 24 小时内不再重复下发同一探测命令（同时按盘符与 USB VID:PID+型号双键拦截重枚举漂移）
		bKeys := smartBreakerKeys(base)
		if sampler != nil {
			var entry smartBreakerEntry
			var hasBreaker bool
			sampler.mu.Lock()
			for _, bk := range bKeys {
				if e, ok := sampler.smartBreaker[bk]; ok {
					if !now.Before(e.until) {
						delete(sampler.smartBreaker, bk)
						continue
					}
					entry = e
					hasBreaker = true
					break
				}
			}
			sampler.mu.Unlock()
			if hasBreaker {
				base.Available = false
				base.SkipReason = entry.skipReason
				if base.SkipReason == "" {
					if entry.reason == "timeout" {
						base.SkipReason = "breaker_timeout"
					} else {
						base.SkipReason = "breaker_unsupported"
					}
				}
				base.HealthHeadline = entry.headline
				base.Note = entry.note
				out = append(out, base)
				continue
			}
		}

		var res DiskSMART
		if customProbe != nil {
			res = customProbe(base, opts)
		} else if binErr != nil {
			base.Available = false
			base.SkipReason = "no_smartctl"
			base.HealthHeadline = "仅基础信息（未检测到 smartctl）"
			base.Note = "容器未安装 smartmontools，仅显示 sysfs 容量与实时读写速率"
			res = base
		} else {
			res = probeSMART(ctx, binPath, base, opts)
		}
		// 若是父级 context 被主动取消（如容器优雅退出 SIGTERM），不写入熔断状态直接退出
		if ctx.Err() != nil {
			break
		}

		if sampler != nil {
			isStandby := res.SkipReason == "standby" || strings.Contains(res.HealthHeadline, "休眠")
			isUnauth := res.SkipReason == "unauthorized" || strings.Contains(res.HealthHeadline, "未授权")
			isNoBin := res.SkipReason == "no_smartctl" || strings.Contains(res.HealthHeadline, "未检测到 smartctl")
			if !res.Available && (strings.Contains(res.HealthHeadline, "超时") || isSmartFatalTransportErr(res.Note)) {
				if strings.Contains(res.HealthHeadline, "超时") {
					res.HealthHeadline = "SMART 探测超时（已自动熔断）"
				} else {
					res.HealthHeadline = "SMART 探测异常（已自动熔断）"
				}
				res.SkipReason = "breaker_timeout"
				res.Note = "单次 smartctl 探测超时或返回 SCSI/I/O 传输中止（可能引发 USB/SATA 桥接链路复位），已自动熔断 24 小时不再重试，仅保留只读容量与实时读写；如需永久跳过请在设置中排除该盘"
				sampler.mu.Lock()
				if sampler.smartBreaker == nil {
					sampler.smartBreaker = make(map[string]smartBreakerEntry)
				}
				ent := smartBreakerEntry{
					until:      now.Add(smartTimeoutCooldown),
					reason:     "timeout",
					skipReason: "breaker_timeout",
					devShort:   strings.ToLower(filepath.Base(base.Device)),
					headline:   res.HealthHeadline,
					note:       res.Note,
				}
				for _, bk := range bKeys {
					sampler.smartBreaker[bk] = ent
				}
				sampler.mu.Unlock()
			} else if !res.Available && res.Transport == "usb" && !isStandby && !isUnauth && !isNoBin {
				sampler.mu.Lock()
				if sampler.smartBreaker == nil {
					sampler.smartBreaker = make(map[string]smartBreakerEntry)
				}
				note := res.Note
				if note != "" && !strings.Contains(note, "6 小时") {
					note += "（已自动退避，6 小时内不再重复探测）"
				}
				res.SkipReason = "breaker_unsupported"
				res.Note = note
				ent := smartBreakerEntry{
					until:      now.Add(smartUSBUnsupportedCooldown),
					reason:     "usb_unsupported",
					skipReason: "breaker_unsupported",
					devShort:   strings.ToLower(filepath.Base(base.Device)),
					headline:   res.HealthHeadline,
					note:       note,
				}
				for _, bk := range bKeys {
					sampler.smartBreaker[bk] = ent
				}
				sampler.mu.Unlock()
			}
		}
		out = append(out, res)
	}
	return out
}

func isProbeHardStop(d DiskSMART) bool {
	return d.SkipReason == "unauthorized" ||
		strings.Contains(d.HealthHeadline, "超时") ||
		strings.Contains(d.HealthHeadline, "未授权") ||
		isSmartFatalTransportErr(d.Note)
}

func probeSMART(ctx context.Context, binPath string, base DiskSMART, opts ProbeOptions) DiskSMART {
	short := filepath.Base(base.Device)
	isNVMe := strings.HasPrefix(short, "nvme")
	// 机械/SATA 盘默认启用 -n standby 避免唤醒休眠盘体；NVMe 无旋转盘片直接探测。
	args := []string{"-a", "-j", base.Device}
	if opts.RespectStandby && !isNVMe {
		args = []string{"-n", "standby", "-a", "-j", base.Device}
	}
	parsed, ok := runSmartctlOnce(ctx, binPath, args, base, opts)
	if ctx.Err() != nil || (ok && parsed.Available && (!isNVMe || parsed.UsedPercent != nil)) {
		return parsed
	}
	// 若已因超时、权限不足或致命传输中止失败，不再额外重试（防止累计阻塞或反复触发总线复位）
	if isProbeHardStop(parsed) {
		return parsed
	}
	// 部分 PCIe-NVMe 桥接芯片（如极空间 Z423 的 BayHub 桥接双 eMMC）在自动识别模式下可能读不到完整 NVMe 日志，
	// 只要未成功或缺少 UsedPercent，均显式指定 -d nvme 重试；必要时回退探测控制器节点 /dev/nvmeX。
	if isNVMe {
		if retry, rok := runSmartctlOnce(ctx, binPath, []string{"-d", "nvme", "-a", "-j", base.Device}, base, opts); rok && retry.Available {
			if retry.UsedPercent != nil || !parsed.Available {
				parsed = retry
				if parsed.UsedPercent != nil {
					return parsed
				}
			}
		} else if ctx.Err() != nil || isProbeHardStop(retry) {
			return retry
		}
		if idx := strings.LastIndex(short, "n"); idx > 4 {
			ctrlDev := filepath.Join(filepath.Dir(base.Device), short[:idx])
			if ctrlDev != base.Device {
				if retry2, rok2 := runSmartctlOnce(ctx, binPath, []string{"-d", "nvme", "-a", "-j", ctrlDev}, base, opts); rok2 && retry2.Available {
					retry2.Device = base.Device
					if base.CapacityBytes > 0 && retry2.CapacityBytes == 0 {
						retry2.CapacityBytes = base.CapacityBytes
					}
					if retry2.UsedPercent != nil || !parsed.Available {
						return retry2
					}
				} else if ctx.Err() != nil || isProbeHardStop(retry2) {
					retry2.Device = base.Device
					return retry2
				}
			}
		}
	}
	return parsed
}

type limitedBuffer struct {
	buf   bytes.Buffer
	limit int
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	if l.buf.Len() < l.limit {
		remain := l.limit - l.buf.Len()
		if len(p) > remain {
			l.buf.Write(p[:remain])
		} else {
			l.buf.Write(p)
		}
	}
	return len(p), nil
}

func runSmartctlOnce(parentCtx context.Context, binPath string, args []string, base DiskSMART, opts ProbeOptions) (DiskSMART, bool) {
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	ctx, cancel := context.WithTimeout(parentCtx, 12*time.Second)
	defer cancel()

	cmd := exec.Command(binPath, args...)
	stdout := &limitedBuffer{limit: 4 << 20}
	stderr := &limitedBuffer{limit: 64 << 10}
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		base.Available = false
		base.SkipReason = "unsupported"
		base.HealthHeadline = "SMART 探测启动失败"
		base.Note = "启动 smartctl 失败：" + err.Error()
		return base, false
	}

	// 在独立协程中 Wait，避免故障盘/坏 USB 桥接导致 smartctl 卡在内核 D 态（SG_IO 不可中断睡眠）时永久阻塞整机监控
	done := make(chan error, 1)
	go func() {
		done <- cmd.Wait()
	}()

	var waitErr error
	select {
	case waitErr = <-done:
	case <-ctx.Done():
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		// 若子进程能在 200ms 内被正常回收则等待其退出；若已卡死内核 D 态则立即返回超时让熔断生效，后台协程会在 D 态解除后收尸防僵尸进程
		select {
		case <-done:
		case <-time.After(200 * time.Millisecond):
		}
		if parentCtx.Err() != nil {
			base.Available = false
			base.HealthHeadline = "SMART 探测已取消"
			base.Note = "服务正在退出，已取消本次 smartctl 探测"
			return base, false
		}
		base.Available = false
		base.SkipReason = "breaker_timeout"
		base.HealthHeadline = "SMART 探测超时（已跳过）"
		base.Note = "单次 smartctl 读取超过 12 秒已自动中止，避免异常盘或桥接芯片卡死整机监控"
		return base, false
	}

	outBytes := stdout.buf.Bytes()
	errText := strings.TrimSpace(stderr.buf.String())
	if waitErr != nil && len(outBytes) == 0 {
		detail := waitErr.Error()
		if errText != "" {
			detail = errText + " (" + detail + ")"
		}
		lowDetail := strings.ToLower(detail)
		base.Available = false
		if strings.Contains(lowDetail, "permission denied") || strings.Contains(lowDetail, "operation not permitted") {
			base.SkipReason = "unauthorized"
			base.HealthHeadline = "仅基础信息（SMART 未授权）"
			base.Note = "读取 SMART 失败（容器需开启 privileged 或挂载对应 /dev 节点 + CAP_SYS_RAWIO）：" + detail
		} else {
			base.SkipReason = "unsupported"
			base.HealthHeadline = "仅基础信息（SMART 探测失败）"
			base.Note = "smartctl 未返回有效数据：" + detail
		}
		return base, false
	}

	collectedAt := time.Now()
	parsed, perr := ParseSmartJSONWithOptions(base, outBytes, opts)
	if perr != nil {
		base.Available = false
		base.SkipReason = "unsupported"
		base.HealthHeadline = "解析 SMART 失败"
		if errText != "" {
			base.Note = perr.Error() + " · " + errText
		} else {
			base.Note = perr.Error()
		}
		return base, false
	}
	if parsed.Available && parsed.Readings().TempC != nil {
		parsed.TempSource = "smart"
		parsed.TempSampledAt = &collectedAt
	}
	return parsed, true
}

// ParseSmartJSON 从 smartctl -a -j 输出抽取 HDD / SATA SSD / NVMe 核心健康属性。
func ParseSmartJSON(base DiskSMART, rawJSON []byte) (DiskSMART, error) {
	return ParseSmartJSONWithOptions(base, rawJSON, DefaultProbeOptions())
}

// parseSmartAttrCount 针对 smartctl drivedb.h 拆解后的多字段复合值（如 "0 (0/1)" 或 "12 (Min/Max 10/40)"），
// 优先提取前导主计数，防止把东芝/希捷/日立等 48 位打包高位字节误当成几十亿坏扇区触发假高危告警。
func parseSmartAttrCount(rawVal *int64, rawStr string) (int64, bool) {
	s := strings.TrimSpace(rawStr)
	if end := strings.IndexAny(s, " (/,;"); end > 0 {
		s = s[:end]
	}
	if n, err := strconv.ParseInt(s, 10, 64); err == nil && n >= 0 {
		return n, true
	}
	if rawVal != nil && *rawVal >= 0 {
		return *rawVal, true
	}
	return 0, false
}

// safeMulBytes 带 int64 溢出与物理上界（100 PB）保护的写入字节换算。
func safeMulBytes(raw, unit int64) int64 {
	const maxReasonableBytes int64 = 100 * 1000 * 1000 * 1000 * 1000 * 1000 // 100 PB
	if raw <= 0 || unit <= 0 {
		return 0
	}
	if raw > math.MaxInt64/unit {
		return 0
	}
	v := raw * unit
	if v <= 0 || v > maxReasonableBytes {
		return 0
	}
	return v
}

// ParseSmartJSONWithOptions 允许指定温度告警阈值解析 smartctl -a -j。
func ParseSmartJSONWithOptions(base DiskSMART, rawJSON []byte, opts ProbeOptions) (DiskSMART, error) {
	var payload struct {
		ExitStatus int `json:"exit_status"`
		Smartctl   struct {
			ExitStatus int `json:"exit_status"`
			Messages   []struct {
				String string `json:"string"`
			} `json:"messages"`
		} `json:"smartctl"`
		ModelName    string `json:"model_name"`
		SerialNumber string `json:"serial_number"`
		RotationRate *int   `json:"rotation_rate"`
		UserCapacity struct {
			Bytes int64 `json:"bytes"`
		} `json:"user_capacity"`
		SmartStatus *struct {
			Passed *bool `json:"passed"`
		} `json:"smart_status"`
		Temperature struct {
			Current *float64 `json:"current"`
		} `json:"temperature"`
		PowerOnTime struct {
			Hours *int64 `json:"hours"`
		} `json:"power_on_time"`
		PowerCycleCount    *int64 `json:"power_cycle_count"`
		AtaSmartAttributes struct {
			Table []struct {
				ID    int    `json:"id"`
				Name  string `json:"name"`
				Value *int   `json:"value"`
				Raw   struct {
					Value  *int64 `json:"value"`
					String string `json:"string"`
				} `json:"raw"`
			} `json:"table"`
		} `json:"ata_smart_attributes"`
		NVMeLog *struct {
			CriticalWarning  *int64   `json:"critical_warning"`
			Temperature      *float64 `json:"temperature"`
			AvailableSpare   *int     `json:"available_spare"`
			PercentageUsed   *int     `json:"percentage_used"`
			DataUnitsWritten int64    `json:"data_units_written"`
			PowerCycles      *int64   `json:"power_cycles"`
			PowerOnHours     *int64   `json:"power_on_hours"`
			UnsafeShutdowns  *int64   `json:"unsafe_shutdowns"`
			MediaErrors      *int64   `json:"media_errors"`
		} `json:"nvme_smart_health_information_log"`
	}

	if err := json.Unmarshal(rawJSON, &payload); err != nil {
		return base, fmt.Errorf("解析 smartctl JSON 失败：%w", err)
	}

	var allMsgs []string
	for _, m := range payload.Smartctl.Messages {
		if s := strings.TrimSpace(m.String); s != "" {
			allMsgs = append(allMsgs, s)
		}
	}
	joinedMsgs := strings.Join(allMsgs, "; ")

	// 若 smartctl 主动因 STANDBY / SLEEP 模式跳过探测，保留基础盘符说明即可。
	for _, m := range payload.Smartctl.Messages {
		low := strings.ToLower(m.String)
		if strings.Contains(low, "standby") || strings.Contains(low, "sleep mode") || (strings.Contains(low, "sleep") && (payload.Smartctl.ExitStatus&2) != 0) {
			base.Available = false
			base.SkipReason = "standby"
			base.HealthLevel = "unknown"
			base.HealthHeadline = "硬盘休眠中（未唤醒）"
			base.Note = "检测到硬盘处于低功耗 STANDBY/SLEEP 休眠状态，已跳过 SMART 探测以避免频繁唤醒盘体"
			return base, nil
		}
		if strings.Contains(low, "permission denied") || strings.Contains(low, "operation not permitted") {
			base.Available = false
			base.SkipReason = "unauthorized"
			base.HealthLevel = "unknown"
			base.HealthHeadline = "仅基础信息（SMART 未授权）"
			base.Note = joinedMsgs
			return base, nil
		}
	}

	// 若未拿到任何 SMART 健康结论、NVMe 日志或 ATA 属性表（常见于不支持 SAT 透传的 USB 硬盘盒），
	// 必须降级为不可用，避免误报绿色的“SMART 健康状态良好”。
	if payload.SmartStatus == nil && payload.NVMeLog == nil && len(payload.AtaSmartAttributes.Table) == 0 {
		base.Available = false
		base.SkipReason = "unsupported"
		base.HealthLevel = "unknown"
		base.HealthHeadline = "仅基础信息（设备不支持 SMART 透传）"
		if joinedMsgs != "" {
			base.Note = joinedMsgs
		} else {
			base.Note = "smartctl 未返回 SMART 健康属性，可能为 USB 桥接芯片不支持或虚拟磁盘"
		}
		return base, nil
	}

	d := base
	d.Available = true
	d.SkipReason = ""
	if payload.ModelName != "" {
		d.Model = payload.ModelName
	}
	if payload.SerialNumber != "" {
		d.Serial = strings.TrimSpace(payload.SerialNumber)
	}
	if payload.UserCapacity.Bytes > 0 {
		d.CapacityBytes = payload.UserCapacity.Bytes
	}
	if payload.RotationRate != nil && *payload.RotationRate > 0 {
		d.RPM = *payload.RotationRate
		d.Kind = "HDD"
	} else if payload.RotationRate != nil && *payload.RotationRate == 0 && payload.NVMeLog == nil && !strings.Contains(base.Device, "nvme") {
		// smartctl 显式返回 rotation_rate=0 代表固态硬盘（常见于 >135GB USB-SATA SSD 桥接，内核 rotational 误报为 1）
		d.Kind = "SATA SSD"
	} else if d.Kind == "" || d.Kind == "Disk" {
		if payload.NVMeLog != nil || strings.Contains(base.Device, "nvme") {
			d.Kind = "NVMe SSD"
		} else if payload.SmartStatus != nil {
			d.Kind = "SATA SSD"
		}
	}

	if payload.SmartStatus != nil {
		d.SMARTPassed = payload.SmartStatus.Passed
	}
	if t := payload.Temperature.Current; validSmartTemperature(t) {
		d.TempC, d.reported.TempC = *t, t
	}
	setSMARTCounter(&d.PowerOnHours, &d.reported.PowerOnHours, payload.PowerOnTime.Hours)
	setSMARTCounter(&d.PowerCycleCount, &d.reported.PowerCycleCount, payload.PowerCycleCount)

	if nl := payload.NVMeLog; nl != nil {
		d.Kind = "NVMe SSD"
		if nl.PercentageUsed != nil {
			used := *nl.PercentageUsed
			d.UsedPercent = &used
		}
		if nl.AvailableSpare != nil {
			spare := *nl.AvailableSpare
			d.AvailableSpare = &spare
		}
		setSMARTCounter(&d.MediaErrors, &d.reported.MediaErrors, nl.MediaErrors)
		setSMARTCounter(&d.CriticalWarning, &d.reported.CriticalWarning, nl.CriticalWarning)
		setSMARTCounter(&d.UnsafeShutdowns, &d.reported.UnsafeShutdowns, nl.UnsafeShutdowns)
		if d.reported.PowerCycleCount == nil {
			setSMARTCounter(&d.PowerCycleCount, &d.reported.PowerCycleCount, nl.PowerCycles)
		}
		if d.reported.TempC == nil && validSmartTemperature(nl.Temperature) {
			d.TempC, d.reported.TempC = *nl.Temperature, nl.Temperature
		}
		if d.reported.PowerOnHours == nil {
			setSMARTCounter(&d.PowerOnHours, &d.reported.PowerOnHours, nl.PowerOnHours)
		}

		if nl.DataUnitsWritten > 0 {
			// NVMe 规范：1 data unit = 1000 * 512 bytes = 512,000 bytes
			if b := safeMulBytes(nl.DataUnitsWritten, 512000); b > 0 {
				d.TotalWrittenBytes = b
			}
		}
	}

	var wearRemain *int
	wearPriority := 0
	for _, attr := range payload.AtaSmartAttributes.Table {
		lowName := strings.ToLower(strings.TrimSpace(attr.Name))
		cntVal, countReported := parseSmartAttrCount(attr.Raw.Value, attr.Raw.String)
		var count *int64
		if countReported {
			count = &cntVal
		}
		switch {
		case attr.Name == "Start_Stop_Count" || attr.ID == 4:
			setSMARTCounter(&d.StartStopCount, &d.reported.StartStopCount, count)
		case attr.Name == "Reallocated_Sector_Ct" || attr.ID == 5:
			setSMARTCounter(&d.ReallocatedSectorCt, &d.reported.ReallocatedSectorCt, count)
		case attr.Name == "Power_Cycle_Count" || attr.ID == 12:
			setSMARTCounter(&d.PowerCycleCount, &d.reported.PowerCycleCount, count)
		case attr.Name == "Load_Cycle_Count" || attr.ID == 193:
			setSMARTCounter(&d.LoadCycleCount, &d.reported.LoadCycleCount, count)
		case attr.Name == "Current_Pending_Sector" || attr.ID == 197:
			setSMARTCounter(&d.PendingSectorCt, &d.reported.PendingSectorCt, count)
		case attr.Name == "Offline_Uncorrectable" || attr.ID == 198:
			setSMARTCounter(&d.UncorrectableSectorCt, &d.reported.UncorrectableSectorCt, count)
		case attr.Name == "UDMA_CRC_Error_Count" || attr.ID == 199:
			setSMARTCounter(&d.UDMACRCErrorCt, &d.reported.UDMACRCErrorCt, count)
		case attr.Name == "Power_On_Hours" || attr.ID == 9:
			if d.reported.PowerOnHours == nil && cntVal < 1_000_000 {
				setSMARTCounter(&d.PowerOnHours, &d.reported.PowerOnHours, count)
			}
		case attr.Name == "Temperature_Celsius" || attr.Name == "Airflow_Temperature_Cel" || attr.ID == 194 || attr.ID == 190:
			if d.reported.TempC == nil && countReported {
				t := float64(cntVal & 0xFF)
				if validSmartTemperature(&t) {
					d.TempC, d.reported.TempC = t, &t
				}
			}
		default:
			// 1. 严格按属性名白名单匹配 SSD 磨损指标；未知属性不再瞎猜 ID 231（温度）/ ID 233（NAND_Writes）
			if d.Kind != "HDD" && attr.Value != nil && *attr.Value >= 0 && *attr.Value <= 100 {
				prio := 0
				switch attr.Name {
				case "Media_Wearout_Indicator", "Wear_Leveling_Count", "Percent_Lifetime_Remain", "Percent_Lifetime_Used", "SSD_Life_Left", "Remaining_Lifetime_Perc", "Percent_Life_Remaining":
					prio = 2
				case "", "Unknown_Attribute":
					if attr.ID == 177 {
						prio = 1
					}
				}
				if prio > wearPriority {
					rem := *attr.Value
					if attr.ID == 202 && cntVal > 0 && cntVal <= 1000 && (attr.Name == "Percent_Lifetime_Used" || (attr.Name == "Percent_Lifetime_Remain" && *attr.Value == 100)) {
						rem = 100 - int(cntVal)
						if rem < 0 {
							rem = 0
						}
					}
					wearRemain = &rem
					wearPriority = prio
				}
			}
			// 2. 精确解析累计写入量单位（带 int64 溢出与物理上界保护）
			isWriteAttr := attr.Name == "Total_LBAs_Written" ||
				attr.Name == "Total_Host_Sector_Writes" ||
				strings.Contains(lowName, "host_writes") ||
				strings.Contains(lowName, "total_writes") ||
				strings.Contains(lowName, "lifetime_writes") ||
				(attr.ID == 241 && lowName != "" && lowName != "unknown_attribute")
			if isWriteAttr && cntVal > 0 && d.TotalWrittenBytes == 0 {
				switch {
				case strings.Contains(lowName, "32mib") || strings.Contains(lowName, "32mb"):
					d.TotalWrittenBytes = safeMulBytes(cntVal, 32*1024*1024)
				case strings.Contains(lowName, "tib"):
					d.TotalWrittenBytes = safeMulBytes(cntVal, 1024*1024*1024*1024)
				case strings.Contains(lowName, "_tb") || strings.HasSuffix(lowName, "tb"):
					d.TotalWrittenBytes = safeMulBytes(cntVal, 1000*1000*1000*1000)
				case strings.Contains(lowName, "gib"):
					d.TotalWrittenBytes = safeMulBytes(cntVal, 1024*1024*1024)
				case strings.Contains(lowName, "_gb") || strings.HasSuffix(lowName, "gb"):
					d.TotalWrittenBytes = safeMulBytes(cntVal, 1000*1000*1000)
				case strings.Contains(lowName, "mib"):
					d.TotalWrittenBytes = safeMulBytes(cntVal, 1024*1024)
				case strings.Contains(lowName, "_mb") || strings.HasSuffix(lowName, "mb"):
					d.TotalWrittenBytes = safeMulBytes(cntVal, 1000*1000)
				case strings.Contains(lowName, "lba") || strings.Contains(lowName, "sector"):
					d.TotalWrittenBytes = safeMulBytes(cntVal, 512)
				}
			}
		}
	}
	if d.UsedPercent == nil && wearRemain != nil {
		used := 100 - *wearRemain
		if used < 0 {
			used = 0
		}
		d.UsedPercent = &used
	}
	if d.Kind == "USB Disk" && d.RPM == 0 && d.UsedPercent != nil {
		d.Kind = "SATA SSD"
	}

	d.HasSMARTAttrs = d.hasSMARTMeasurements()
	if !d.HasSMARTAttrs && d.SMARTPassed == nil {
		d.Available = false
		d.HealthHeadline = "SMART 未返回可用读数"
	}
	EnrichDiskAssessment(&d, opts)
	return d, nil
}

// EnrichDiskAssessment 结合最新 SMART 指标、7 天增量和长期日均写入，统一计算健康评级与分介质寿命评估。
func EnrichDiskAssessment(d *DiskSMART, opts ProbeOptions) {
	if opts.TempWarnHDD <= 0 {
		opts.TempWarnHDD = 52
	}
	if opts.TempWarnNVMe <= 0 {
		opts.TempWarnNVMe = 65
	}
	d.HealthLevel, d.HealthHeadline = evaluateDiskHealth(*d, opts)
	computeDiskLifespan(d)
}

func computeDiskLifespan(d *DiskSMART) {
	if !d.Available {
		d.LifespanConfidence = "n/a"
		return
	}

	// 1. NVMe SSD / SATA SSD：支持剩余寿命时长预估（按实测磨损率与日均写入量交叉校准）
	if d.Kind == "NVMe SSD" || d.Kind == "SATA SSD" {
		if d.UsedPercent == nil {
			d.LifespanSummary = "未上报剩余寿命百分比，请关注温度与读写状态"
			d.LifespanConfidence = "low"
			return
		}
		used := *d.UsedPercent
		if used >= 100 {
			z := 0.0
			d.EstRemainDays = &z
			if d.AvailableSpare != nil && *d.AvailableSpare <= 10 {
				d.LifespanSummary = "已达标称上限且备用块偏低 · 请尽快备份数据"
			} else {
				d.LifespanSummary = "已达标称耐写上限（100%）· 建议结合备用块余量留意备份"
			}
			d.LifespanConfidence = "high"
			return
		}
		if used < 2 {
			d.LifespanSummary = "损耗极低（已用不足 2%）· 寿命余量充沛"
			d.LifespanConfidence = "low"
			return
		}

		remainPct := float64(100 - used)
		var estFromHistory, estFromDaily float64
		if d.PowerOnHours >= 24 {
			daysUsed := float64(d.PowerOnHours) / 24.0
			estFromHistory = daysUsed * (remainPct / float64(used))
		}
		if d.TotalWrittenBytes > 0 {
			impliedTotal := float64(d.TotalWrittenBytes) / (float64(used) / 100.0)
			tbw := roundTo(impliedTotal/1e12, 1)
			d.EstTotalTBW = &tbw
			remainBytes := impliedTotal - float64(d.TotalWrittenBytes)
			if remainBytes > 0 && d.DailyWriteAvgBytes > 1024 && d.TrackedDays >= 3 {
				estFromDaily = remainBytes / d.DailyWriteAvgBytes
			}
		}

		var chosen float64
		var basis string
		switch {
		case estFromDaily > 0 && estFromHistory > 0:
			// 近期长期日均与全周期历史损耗加权，既稳重又反映近期业务变化
			chosen = estFromDaily*0.6 + estFromHistory*0.4
			basis = "结合近期日均写入与历史损耗率"
		case estFromHistory > 0:
			chosen = estFromHistory
			basis = "按历史通电损耗速度推算"
		case estFromDaily > 0:
			chosen = estFromDaily
			basis = "按近期日均写入与推算 TBW"
		}

		if chosen > 0 {
			c := roundTo(chosen, 1)
			d.EstRemainDays = &c
			if used >= 5 || d.TrackedDays >= 7 {
				d.LifespanConfidence = "high"
			} else {
				d.LifespanConfidence = "medium"
			}
			daysStr := formatDaysCN(chosen)
			if strings.HasPrefix(daysStr, "约") {
				d.LifespanSummary = fmt.Sprintf("%s：预计还可服役%s", basis, daysStr)
			} else {
				d.LifespanSummary = fmt.Sprintf("%s：预计还可服役 %s", basis, daysStr)
			}
		} else {
			d.LifespanSummary = fmt.Sprintf("已用 %d%%，等待更多通电或写入记录以推算时长", used)
			d.LifespanConfidence = "low"
		}
		return
	}

	// 2. 机械硬盘（HDD）：不硬算“还剩几年”，改给服役龄段 + 磁头启停/坏道趋势评估
	d.EstRemainDays = nil
	d.LifespanConfidence = "n/a"
	ageStage := "服役龄未知"
	if d.PowerOnHours > 0 {
		ageStr := formatHoursAsAge(d.PowerOnHours)
		switch {
		case d.PowerOnHours < 365*24:
			ageStage = "已服役 " + ageStr + " · 新盘期"
		case d.PowerOnHours < 3*365*24:
			ageStage = "已服役 " + ageStr + " · 黄金服役期"
		case d.PowerOnHours < 5*365*24:
			ageStage = "已服役 " + ageStr + " · 壮年期"
		default:
			ageStage = "已服役 " + ageStr + " · 高龄关注期，建议多副本备份"
		}
	}
	extra := ""
	if d.BaselineDays >= 3 && d.LoadCycleDelta7d > 0 {
		perDay := float64(d.LoadCycleDelta7d) / float64(d.BaselineDays)
		if perDay >= 100 {
			extra = fmt.Sprintf(" · 磁头日均加载 %.0f 次偏频，建议放宽休眠时间", perDay)
		}
	}
	if extra == "" && d.LoadCycleCount >= 300000 {
		extra = fmt.Sprintf(" · 累计磁头加载 %d 次偏高", d.LoadCycleCount)
	}
	d.LifespanSummary = ageStage + extra
}

func formatDaysCN(days float64) string {
	if days <= 0 {
		return "0 天"
	}
	if days < 45 {
		return fmt.Sprintf("约 %.0f 天", days)
	}
	if days < 365 {
		return fmt.Sprintf("约 %.1f 个月", days/30.4375)
	}
	if days <= 36500 {
		return fmt.Sprintf("约 %.1f 年", days/365.25)
	}
	return "> 100 年"
}

func formatHoursAsAge(hours int64) string {
	if hours <= 0 {
		return "0 小时"
	}
	if hours < 24 {
		return fmt.Sprintf("%d 小时", hours)
	}
	days := hours / 24
	if days < 30 {
		return fmt.Sprintf("%d 天", days)
	}
	years := days / 365
	months := (days % 365) / 30
	if months >= 12 {
		years++
		months = 0
	}
	if years == 0 {
		return fmt.Sprintf("%d 个月", months)
	}
	if months == 0 {
		return fmt.Sprintf("%d 年", years)
	}
	return fmt.Sprintf("%d 年 %d 个月", years, months)
}

func evaluateDiskHealth(d DiskSMART, opts ProbeOptions) (level, headline string) {
	if !d.Available {
		return "unknown", d.HealthHeadline
	}
	if d.SMARTPassed != nil && !*d.SMARTPassed {
		return "crit", "SMART 自检未通过（FAILED）· 请立即备份换盘"
	}
	if d.CriticalWarning > 0 && d.MediaErrors > 0 {
		return "crit", fmt.Sprintf("NVMe 严重警告（0x%02x）且存在媒体错误（%d）", d.CriticalWarning, d.MediaErrors)
	}
	if d.CriticalWarning > 0 {
		return "crit", fmt.Sprintf("NVMe 固件报告严重警告（critical_warning 0x%02x）", d.CriticalWarning)
	}
	if d.MediaErrors > 0 {
		return "crit", fmt.Sprintf("NVMe 发现媒体与数据完整性错误（%d 次）", d.MediaErrors)
	}
	if d.UncorrectableSectorCt > 0 {
		if d.UncorrectableDelta7d > 0 {
			return "crit", fmt.Sprintf("近 7 天新增无法修复坏道（C6 = %d，+%d）· 立即备份", d.UncorrectableSectorCt, d.UncorrectableDelta7d)
		}
		return "crit", fmt.Sprintf("存在无法修复坏道（C6 = %d）· 高危", d.UncorrectableSectorCt)
	}
	newBad := d.ReallocatedDelta7d + d.PendingDelta7d
	if newBad >= 3 {
		return "crit", fmt.Sprintf("近 7 天坏扇区持续增长（+%d）· 强烈建议立即备份换盘", newBad)
	}
	if d.AvailableSpare != nil && *d.AvailableSpare <= 10 {
		return "crit", fmt.Sprintf("备用闪存块仅余 %d%% · 高危", *d.AvailableSpare)
	}
	tempWarn := opts.TempWarnHDD
	if tempWarn <= 0 {
		tempWarn = 52
	}
	tempCrit := tempWarn + 10
	if d.Kind == "NVMe SSD" {
		tempWarn = opts.TempWarnNVMe
		if tempWarn <= 0 {
			tempWarn = 65
		}
		tempCrit = tempWarn + 10
	}
	if d.TempC >= tempCrit {
		return "crit", fmt.Sprintf("硬盘温度过高（%.0f °C）· 检查散热风道", d.TempC)
	}
	if newBad > 0 {
		return "warn", fmt.Sprintf("近 7 天出现新增坏扇区（+%d）· 建议尽快备份观察", newBad)
	}
	if d.ReallocatedSectorCt > 0 || d.PendingSectorCt > 0 {
		return "warn", "SMART 发现已替换或待检测的坏扇区"
	}
	if d.UsedPercent != nil && *d.UsedPercent >= 100 {
		return "warn", "SSD 磨损已达标称上限（100%）· 建议结合备用块留意备份"
	}
	if d.UsedPercent != nil && *d.UsedPercent >= 95 {
		return "warn", fmt.Sprintf("SSD 已用寿命达 %d%% · 接近标称上限，建议加强备份", *d.UsedPercent)
	}
	if d.UsedPercent != nil && *d.UsedPercent >= 80 {
		return "warn", fmt.Sprintf("SSD 已用寿命 %d%% · 建议开始留意备份", *d.UsedPercent)
	}
	if d.AvailableSpare != nil && *d.AvailableSpare <= 20 {
		return "warn", fmt.Sprintf("备用闪存块偏低（余 %d%%）", *d.AvailableSpare)
	}
	if d.TempC >= tempWarn {
		return "warn", fmt.Sprintf("硬盘温度偏高（%.0f °C）", d.TempC)
	}
	if d.CRCDelta7d > 0 {
		return "warn", fmt.Sprintf("近 7 天接口校验错误增加（C7 +%d）· 检查硬盘背板或线缆", d.CRCDelta7d)
	}
	if d.SMARTPassed != nil && *d.SMARTPassed {
		return "ok", "SMART 自检通过"
	}
	r := d.Readings()
	if r.CriticalWarning != nil && r.MediaErrors != nil {
		return "ok", "NVMe 健康日志未记录严重告警或媒体错误"
	}
	if r.ReallocatedSectorCt != nil && r.PendingSectorCt != nil && r.UncorrectableSectorCt != nil {
		return "ok", "SMART 未记录 05/C5/C6 坏扇区"
	}
	return "unknown", "SMART 健康判定所需读数不足"
}

func (s *Sampler) attachDiskIO(procRoot string, base []DiskSMART) []DiskSMART {
	if len(base) == 0 {
		return nil
	}
	curStats, err := diskstats.ReadRaw(procRoot)
	sampleAt := time.Now()

	s.mu.Lock()
	prevStats := s.prevDisk
	prevAt := s.prevDiskAt
	if err == nil && (prevAt.IsZero() || sampleAt.After(prevAt)) {
		s.prevDisk = curStats
		s.prevDiskAt = sampleAt
	}
	s.mu.Unlock()

	out := make([]DiskSMART, len(base))
	copy(out, base)
	if err != nil || prevAt.IsZero() {
		return out
	}
	dt := sampleAt.Sub(prevAt).Seconds()
	if dt <= 0.05 {
		return out
	}

	for i := range out {
		short := filepath.Base(out[i].Device)
		cur, ok1 := curStats[short]
		prev, ok2 := prevStats[short]
		if !ok1 || !ok2 {
			continue
		}
		var dReadSec, dWriteSec, dOps uint64
		if cur.SectorsRead >= prev.SectorsRead {
			dReadSec = cur.SectorsRead - prev.SectorsRead
		}
		if cur.SectorsWritten >= prev.SectorsWritten {
			dWriteSec = cur.SectorsWritten - prev.SectorsWritten
		}
		if cur.ReadsCompleted >= prev.ReadsCompleted {
			dOps += cur.ReadsCompleted - prev.ReadsCompleted
		}
		if cur.WritesCompleted >= prev.WritesCompleted {
			dOps += cur.WritesCompleted - prev.WritesCompleted
		}
		out[i].ReadBytesPerSec = roundTo(float64(dReadSec)*512/dt, 1)
		out[i].WriteBytesPerSec = roundTo(float64(dWriteSec)*512/dt, 1)
		out[i].IOPS = roundTo(float64(dOps)/dt, 1)
	}
	return out
}

func roundTo(v float64, decimals int) float64 {
	p := math.Pow10(decimals)
	return math.Round(v*p) / p
}

func boolPtr(b bool) *bool { return &b }
func intPtr(i int) *int    { return &i }

// DemoSystemInfo 返回虚构的系统体检与多盘健康基准快照，用于 -demo 模式。
func DemoSystemInfo() SystemInfo {
	return SystemInfo{
		GeneratedAt:   time.Now(),
		UptimeSeconds: 18*86400 + 6*3600 + 42*60,
		CPU: CPUInfo{
			UsagePercent:  19.7,
			UserPercent:   14.8,
			SystemPercent: 4.9,
			IOWaitPercent: 3.7,
			Cores:         4,
			Load1:         0.68,
			Load5:         0.54,
			Load15:        0.49,
			RunningProcs:  2,
			TotalProcs:    168,
			LoadAvailable: true,
			Available:     true,
		},
		Memory: MemInfo{
			TotalMB:      8192,
			UsedMB:       3640,
			AvailableMB:  4552,
			CachedMB:     2180,
			SwapTotalMB:  2048,
			SwapUsedMB:   112,
			UsagePercent: 44.4,
			Available:    true,
		},
		Network: NetworkInfo{
			RxBytesPerSec: 2840 * 1024,
			TxBytesPerSec: 8420 * 1024,
			Interfaces: []NetInterface{
				{Name: "eth0", RxBps: 2840 * 1024, TxBps: 8420 * 1024},
			},
			Available: true,
		},
		Thermal: ThermalInfo{
			Available: true,
			Zones: []ThermalZone{
				{Name: "coretemp · Package id 0", TempC: 58.0, Source: "hwmon"},
				{Name: "nvme0 · Composite", TempC: 46.5, Source: "hwmon", Chip: "nvme", Label: "Composite", Controller: "nvme0", Device: "/dev/nvme0n1"},
				{Name: "pch_soc", TempC: 44.0, Source: "hwmon"},
				{Name: "it8613 · 主板供电", TempC: 49.2, Source: "hwmon"},
				{Name: "TCPU_PCI", TempC: 59.5, Source: "thermal"},
				{Name: "nvme0 · Sensor 2", TempC: 54.2, Source: "hwmon"},
				{Name: "it8613 · temp2", TempC: 41.0, Source: "hwmon"},
				{Name: "nvme0 · Sensor 1", TempC: 45.0, Source: "hwmon"},
				{Name: "acpitz", TempC: 28.5, Source: "thermal"},
				{Name: "coretemp · Core 0", TempC: 55.0, Source: "hwmon"},
				{Name: "coretemp · Core 1", TempC: 56.0, Source: "hwmon"},
				{Name: "coretemp · Core 2", TempC: 57.0, Source: "hwmon"},
				{Name: "coretemp · Core 3", TempC: 56.5, Source: "hwmon"},
			},
			Fans: []FanSensor{
				{Name: "it8613 · fan2", RPM: 620, HasPWM: true, PWMRaw: 102, PWMPercent: 40},
				{Name: "it8613 · fan3", RPM: 2610, HasPWM: true, PWMRaw: 102, PWMPercent: 40},
			},
		},
		Disks: []DiskSMART{
			func() DiskSMART {
				d := DiskSMART{
					Device:             "/dev/nvme0n1",
					Model:              "DEMO-NVME-512G",
					Kind:               "NVMe SSD",
					CapacityBytes:      512110190592,
					TempC:              46,
					PowerOnHours:       5420,
					PowerCycleCount:    64,
					UnsafeShutdowns:    3,
					SMARTPassed:        boolPtr(true),
					UsedPercent:        intPtr(18),
					AvailableSpare:     intPtr(100),
					TotalWrittenBytes:  28400 * 1000 * 1000 * 1000,
					DailyWriteAvgBytes: 36 * 1000 * 1000 * 1000,
					TrackedDays:        30,
					ReadBytesPerSec:    1240 * 1024,
					WriteBytesPerSec:   340 * 1024,
					IOPS:               64.5,
					Available:          true,
				}
				EnrichDiskAssessment(&d, DefaultProbeOptions())
				return d
			}(),
			func() DiskSMART {
				d := DiskSMART{
					Device:             "/dev/sda",
					Model:              "DEMO-IRONWOLF-4T",
					Kind:               "HDD",
					CapacityBytes:      4000787030016,
					RPM:                7200,
					TempC:              38,
					PowerOnHours:       8760,
					StartStopCount:     412,
					PowerCycleCount:    86,
					LoadCycleCount:     1840,
					LoadCycleDelta7d:   14,
					BaselineDays:       7,
					SMARTPassed:        boolPtr(true),
					TotalWrittenBytes:  14200 * 1000 * 1000 * 1000,
					DailyWriteAvgBytes: 42 * 1000 * 1000 * 1000,
					TrackedDays:        30,
					ReadBytesPerSec:    4820 * 1024,
					WriteBytesPerSec:   2150 * 1024,
					IOPS:               48.2,
					Available:          true,
				}
				EnrichDiskAssessment(&d, DefaultProbeOptions())
				return d
			}(),
			func() DiskSMART {
				d := DiskSMART{
					Device:              "/dev/sdb",
					Model:               "DEMO-REDPLUS-4T",
					Kind:                "HDD",
					CapacityBytes:       4000787030016,
					RPM:                 5400,
					TempC:               43,
					PowerOnHours:        31240,
					StartStopCount:      2180,
					PowerCycleCount:     214,
					LoadCycleCount:      48200,
					LoadCycleDelta7d:    920,
					ReallocatedSectorCt: 2,
					PendingSectorCt:     1,
					ReallocatedDelta7d:  1,
					BaselineDays:        7,
					SMARTPassed:         boolPtr(true),
					DailyWriteAvgBytes:  18 * 1000 * 1000 * 1000,
					TrackedDays:         30,
					ReadBytesPerSec:     920 * 1024,
					WriteBytesPerSec:    610 * 1024,
					IOPS:                14.8,
					Available:           true,
				}
				EnrichDiskAssessment(&d, DefaultProbeOptions())
				return d
			}(),
			{
				Device:             "/dev/sdc",
				Model:              "DEMO-ARCHIVE-8T",
				Kind:               "HDD",
				CapacityBytes:      8001563222016,
				HealthLevel:        "unknown",
				HealthHeadline:     "仅基础信息（SMART 未授权）",
				LifespanConfidence: "n/a",
				ReadBytesPerSec:    120 * 1024,
				WriteBytesPerSec:   45 * 1024,
				IOPS:               2.4,
				Available:          false,
				Note:               "演示场景：模拟无 privileged 权限时仍可读取容量与实时读写速率",
			},
		},
	}
}
