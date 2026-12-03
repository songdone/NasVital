package store

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// Settings 是持久化在 /data/settings.json 的服务端轻量配置，跨设备/跨浏览器同步。
type Settings struct {
	ShowLifespanEstimate bool     `json:"show_lifespan_estimate"`        // 是否开启系统盘/固态盘剩余寿命年限估算（默认关闭，需在设置页确认后启用）
	EnduranceFactor      int      `json:"endurance_factor"`              // 系统盘主机等效耐写参考倍率（已折算 WAF）：500 | 1000 | 1500 | 3000
	TempWarnHDD          float64  `json:"temp_warn_hdd"`                 // 机械/SATA 盘高温关注线（℃）
	TempWarnNVMe         float64  `json:"temp_warn_nvme"`                // NVMe 固态盘高温关注线（℃）
	SpikeMultiplier      float64  `json:"spike_multiplier"`              // 单日写入高于均值多少倍标为异常尖峰
	DailyWriteWarnGB     float64  `json:"daily_write_warn_gb"`           // 单日写入超过多少 GB 标为高写提示
	RespectStandby       bool     `json:"respect_standby"`               // 机械盘 SMART 探测启用 -n standby 休眠避让
	SkipUSBSmart         bool     `json:"skip_usb_smart"`                // 默认开启：跳过 USB 外接盘 SMART 轮询，防 UAS/NVMe 桥接芯片被命令超时触发整盘 USB 复位
	SmartExcludeDisks    []string `json:"smart_exclude_disks,omitempty"` // 手动排除 SMART 轮询的盘符（如 sda）或型号/VID:PID 关键词
	ReportMaskHostname   bool     `json:"report_mask_hostname"`          // 导出体检报告时隐藏主机名
	ReportMaskModelTail  bool     `json:"report_mask_model_tail"`        // 导出体检报告时隐藏型号尾段编号

	// 数据保存时长与轻量化运行控制
	RetentionDays    int  `json:"retention_days"`     // 历史数据保留天数：30 | 90 | 180 | 365
	FlushIntervalMin int  `json:"flush_interval_min"` // 每日写入历史落盘合并间隔（分钟）：5 | 15 | 30
	IdlePowerSave    bool `json:"idle_power_save"`    // 无人访问页面时自动降频省电（暂停 iotop 遍历）
	EnableProcessIO  bool `json:"enable_process_io"`  // 是否开启宿主机写入进程排行追踪（iotop）
	QuietAccessLog   bool `json:"quiet_access_log"`   // 静默常规轮询 GET 日志，避免容器日志写爆系统盘
}

// DefaultSettings 返回开箱即用的稳妥默认配置。
func DefaultSettings() Settings {
	return Settings{
		ShowLifespanEstimate: false,
		EnduranceFactor:      1000,
		TempWarnHDD:          52,
		TempWarnNVMe:         65,
		SpikeMultiplier:      2.5,
		DailyWriteWarnGB:     20,
		RespectStandby:       true,
		SkipUSBSmart:         true,
		ReportMaskHostname:   true,
		ReportMaskModelTail:  true,
		RetentionDays:        180,
		FlushIntervalMin:     5,
		IdlePowerSave:        true,
		EnableProcessIO:      true,
		QuietAccessLog:       true,
	}
}

// Normalize 规范化越界配置值，避免脏输入破坏显示与探测逻辑。
func (st Settings) Normalize() Settings {
	def := DefaultSettings()
	if st.EnduranceFactor != 500 && st.EnduranceFactor != 1000 && st.EnduranceFactor != 1500 && st.EnduranceFactor != 3000 {
		st.EnduranceFactor = def.EnduranceFactor
	}
	// 使用正向区间取反，同时拦截 NaN、±Inf 与越界值
	if !(st.TempWarnHDD >= 35 && st.TempWarnHDD <= 70) {
		st.TempWarnHDD = def.TempWarnHDD
	}
	if !(st.TempWarnNVMe >= 45 && st.TempWarnNVMe <= 85) {
		st.TempWarnNVMe = def.TempWarnNVMe
	}
	if !(st.SpikeMultiplier >= 1.5 && st.SpikeMultiplier <= 10) {
		st.SpikeMultiplier = def.SpikeMultiplier
	}
	if !(st.DailyWriteWarnGB >= 1 && st.DailyWriteWarnGB <= 2000) {
		st.DailyWriteWarnGB = def.DailyWriteWarnGB
	}
	if st.RetentionDays != 30 && st.RetentionDays != 90 && st.RetentionDays != 180 && st.RetentionDays != 365 {
		st.RetentionDays = def.RetentionDays
	}
	if st.FlushIntervalMin != 5 && st.FlushIntervalMin != 15 && st.FlushIntervalMin != 30 {
		st.FlushIntervalMin = def.FlushIntervalMin
	}
	if len(st.SmartExcludeDisks) > 0 {
		seen := make(map[string]struct{}, len(st.SmartExcludeDisks))
		cleaned := make([]string, 0, len(st.SmartExcludeDisks))
		for _, raw := range st.SmartExcludeDisks {
			s := strings.TrimSpace(raw)
			s = strings.TrimPrefix(s, "/dev/")
			s = strings.TrimSpace(s)
			if s == "" {
				continue
			}
			runes := []rune(s)
			if len(runes) > 64 {
				s = string(runes[:64])
			}
			key := strings.ToLower(s)
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			cleaned = append(cleaned, s)
			if len(cleaned) >= 32 {
				break
			}
		}
		if len(cleaned) > 0 {
			st.SmartExcludeDisks = cleaned
		} else {
			st.SmartExcludeDisks = nil
		}
	} else {
		st.SmartExcludeDisks = nil
	}
	return st
}

// SettingsStore 管理 /data/settings.json 读写。
type SettingsStore struct {
	mu      sync.RWMutex
	path    string
	cur     Settings
	existed bool
}

// ExistedOnBoot 返回启动加载时 settings.json 是否已存在（用于决定是否用环境变量初始化首次默认值）。
func (ss *SettingsStore) ExistedOnBoot() bool {
	ss.mu.RLock()
	defer ss.mu.RUnlock()
	return ss.existed
}

// OpenSettings 加载或初始化服务端配置存储。
func OpenSettings(dataDir string) (*SettingsStore, error) {
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, fmt.Errorf("创建数据目录失败：%w", err)
	}
	ss := &SettingsStore{
		path: filepath.Join(dataDir, "settings.json"),
		cur:  DefaultSettings(),
	}
	b, err := os.ReadFile(ss.path)
	if err != nil {
		if os.IsNotExist(err) {
			return ss, nil
		}
		return nil, fmt.Errorf("读取配置 %s 失败：%w", ss.path, err)
	}
	if len(b) > 0 {
		loaded := DefaultSettings()
		if err := json.Unmarshal(b, &loaded); err == nil {
			ss.cur = loaded.Normalize()
			ss.existed = true
		} else {
			backupCorruptFile(ss.path)
		}
	}
	return ss, nil
}

func cloneSettings(s Settings) Settings {
	if len(s.SmartExcludeDisks) > 0 {
		s.SmartExcludeDisks = append([]string(nil), s.SmartExcludeDisks...)
	}
	return s
}

// Get 返回当前配置副本。
func (ss *SettingsStore) Get() Settings {
	ss.mu.RLock()
	defer ss.mu.RUnlock()
	return cloneSettings(ss.cur)
}

// Save 规范化并原子保存新配置。
func (ss *SettingsStore) Save(next Settings) (Settings, error) {
	norm := next.Normalize()
	b, err := json.MarshalIndent(norm, "", "  ")
	if err != nil {
		return cloneSettings(norm), err
	}
	ss.mu.Lock()
	defer ss.mu.Unlock()
	if err := atomicWriteFile(ss.path, b, 0o644); err != nil {
		return cloneSettings(ss.cur), err
	}
	ss.cur = cloneSettings(norm)
	return cloneSettings(ss.cur), nil
}

// Update 在持锁下执行读-改-写原子更新，防止并发请求相互覆盖。
func (ss *SettingsStore) Update(fn func(prev Settings) (Settings, error)) (prev Settings, saved Settings, err error) {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	prev = cloneSettings(ss.cur)
	next, err := fn(cloneSettings(ss.cur))
	if err != nil {
		return prev, prev, err
	}
	norm := next.Normalize()
	b, err := json.MarshalIndent(norm, "", "  ")
	if err != nil {
		return prev, prev, err
	}
	if err := atomicWriteFile(ss.path, b, 0o644); err != nil {
		return prev, prev, err
	}
	ss.cur = cloneSettings(norm)
	return prev, cloneSettings(ss.cur), nil
}
