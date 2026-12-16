// Package server 提供 EmmcGuard 的 HTTP 接口：实时健康数据、历史趋势、静态前端。
package server

import (
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"log"
	"math"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"emmcguard/internal/containertraffic"
	"emmcguard/internal/diskstats"
	"emmcguard/internal/emmc"
	"emmcguard/internal/health"
	"emmcguard/internal/iotop"
	"emmcguard/internal/store"
)

// Config 是启动服务所需的配置。
type Config struct {
	Listen       string        // 监听地址，如 ":5000"
	SysRoot      string        // 挂载进容器的主机 /sys 路径，如 "/host/sys"
	ProcRoot     string        // 挂载进容器的主机 /proc 路径，如 "/host/proc"（用于实时写入速率/IOPS 统计）
	DataDir      string        // 历史数据落盘目录
	ScanInterval time.Duration // 后台扫描间隔
	Retain       time.Duration // 历史保留时长
	MinGap       time.Duration // 同设备落盘最小间隔
	WebFS        fs.FS         // 内嵌的前端静态文件
	Version      string
	Demo         bool   // 演示模式：用虚构数据展示界面，不读取真实硬件（预览/开发用，生产不要开启）
	ResetAuth    bool   // 启动时强制重置登录密码并回到首次部署账号初始化页
	InitAuthUser string // 可选：首次部署时通过环境变量直接预置登录用户名（防止公网部署初始化空窗）
	InitAuthPass string // 可选：首次部署时通过环境变量直接预置登录密码
}

// Server 持有运行时状态：最近一次扫描结果的缓存，以及历史存储。
type Server struct {
	cfg             Config
	hist            *store.History
	dailyIO         *store.DailyIOStore
	smartDaily      *store.DiskSmartStore
	writersDaily    *store.WritersDailyStore
	writersWindow   *store.WriterWindowStore
	archiveIsolated bool
	settings        *store.SettingsStore
	auth            *store.AuthStore
	loginLimiter    *loginRateLimiter
	authSem         chan struct{}
	mu              sync.RWMutex
	last            []emmc.Device
	lastErr         string
	lastAt          time.Time

	// 实时写入统计（独立于上面的寿命寄存器扫描，采样频率更高）。
	ioMu            sync.Mutex
	ioLastRaw       map[string]diskstats.RawStat
	ioLastDisk      map[string]diskstats.DiskMetadata
	ioLastAt        time.Time
	blockWrites     *store.BlockWriteStore
	blockWriteDisks map[string]blockWriteDiskSample
	blockWritesAt   time.Time
	ioSeries        map[string][]ioPoint  // 设备名 -> 最近若干个采样点（用于画速率/IOPS 折线图）
	ioCum           map[string][]cumPoint // 分区名 -> 最近 24 小时的累计写入字节数快照

	iotopSampler     *iotop.Sampler
	writersSampleMu  sync.Mutex
	containerTraffic *containertraffic.Sampler

	hostHistory *store.HostHistoryStore
	sysSampler  *health.Sampler
	sysMu       sync.RWMutex
	sysLast     health.SystemInfo
	sysSeries   []health.SystemPoint
	lastSMARTAt time.Time
	lastRoles   map[string]sysDiskRole

	ext4Cache *ext4Cache

	startedAt       time.Time
	lastWebHit      atomic.Int64 // Unix 秒：最近一次前端请求时间，用于无人访问自动降频省电
	lastWritersHit  atomic.Int64 // Unix 秒：最近一次请求含实时信息的 /api/writers 时间
	smartMu         sync.Mutex
	smartRunning    bool
	smartNeedRerun  bool
	lastManualSMART time.Time
	settingsApplyMu sync.Mutex
	appliedRetain   int
	ctx             context.Context
	cancel          context.CancelFunc
	stopCh          chan struct{}
	stopOnce        sync.Once
	bgWG            sync.WaitGroup
	srvMu           sync.Mutex
	httpSrv         *http.Server
	closed          bool

	consentMu sync.Mutex
}

type ioPoint struct {
	Time     time.Time
	Bps      float64 // 写入速率，字节/秒
	Iops     float64 // 写入操作/秒
	ReadBps  float64
	ReadIops float64
}

func latestDiskIOPoint(points []ioPoint, now time.Time) (ioPoint, bool) {
	if len(points) == 0 {
		return ioPoint{}, false
	}
	last := points[len(points)-1]
	age := now.Sub(last.Time)
	return last, age >= 0 && age <= store.BlockWriteLiveFreshness
}

type cumPoint struct {
	Time  time.Time
	Bytes uint64
}

func diskFingerprint(model, serial string) string {
	s := strings.TrimSpace(serial)
	m := strings.TrimSpace(model)
	if s == "" && m == "" {
		return ""
	}
	if s != "" {
		sum := sha256.Sum256([]byte(s))
		return "sn_" + hex.EncodeToString(sum[:6])
	}
	sum := sha256.Sum256([]byte(m + "|"))
	return "mdl_" + hex.EncodeToString(sum[:6])
}

func nearestRetainDays(d time.Duration) int {
	days := int(math.Round(d.Hours() / 24.0))
	switch {
	case days <= 45:
		return 30
	case days <= 135:
		return 90
	case days <= 270:
		return 180
	default:
		return 365
	}
}

// New 构造并立即执行一次扫描，确保启动后第一个请求就有数据可用。
func New(cfg Config) (*Server, error) {
	if cfg.ScanInterval < 10*time.Second {
		if cfg.ScanInterval > 0 {
			log.Printf("扫描间隔 %s 低于安全下限 10s，已自动重置为 5m", cfg.ScanInterval)
		}
		cfg.ScanInterval = 5 * time.Minute
	}
	// 兼容旧版 Compose 里残留的 /host/sys、/host/proc：未挂载时回退到容器自带视图。
	cfg.SysRoot, cfg.ProcRoot = normalizeRoots(cfg.SysRoot, cfg.ProcRoot)
	// 先打开 AuthStore（在写入 settings.json 之前，以免首次启动写出 settings.json 被误判为老版本升级）
	authStore, err := store.OpenAuth(cfg.DataDir, cfg.ResetAuth)
	if err != nil {
		return nil, err
	}
	if cfg.InitAuthUser != "" && cfg.InitAuthPass != "" {
		applied, bErr := authStore.BootstrapFromEnv(cfg.InitAuthUser, cfg.InitAuthPass)
		if bErr != nil {
			if needsSetup, _ := authStore.NeedsGate(); needsSetup {
				return nil, fmt.Errorf("通过环境变量 EMMCGUARD_AUTH_USER / EMMCGUARD_AUTH_PASS 预置初始登录账号失败（拒绝以未保护状态启动）：%w", bErr)
			}
			log.Printf("通过环境变量预置登录账号未生效：%v", bErr)
		} else if applied {
			log.Printf("已通过环境变量完成首次登录账号预置（用户名：%s），后续建议从 Compose 移除明文密码变量", cfg.InitAuthUser)
		}
	} else if cfg.InitAuthUser != "" || cfg.InitAuthPass != "" {
		log.Printf("警告：仅设置了 EMMCGUARD_AUTH_USER 或 EMMCGUARD_AUTH_PASS 中的一项，环境变量预置未生效（需同时配置两项）")
	}
	settingsStore, err := store.OpenSettings(cfg.DataDir)
	if err != nil {
		return nil, err
	}
	st := settingsStore.Get()
	// 首次启动尚无 settings.json 时，尊重用户通过 EMMCGUARD_RETAIN / -retain 传入的保留时长
	if cfg.Retain > 0 {
		rd := nearestRetainDays(cfg.Retain)
		if !settingsStore.ExistedOnBoot() {
			if rd != st.RetentionDays {
				log.Printf("首次初始化：按 EMMCGUARD_RETAIN=%s 匹配并保存保留时长为 %d 天（可选档位 30/90/180/365 天）", cfg.Retain, rd)
				st.RetentionDays = rd
				if saved, err := settingsStore.Save(st); err == nil {
					st = saved
				}
			}
		} else if rd != st.RetentionDays {
			log.Printf("提示：/data/settings.json 已存在（保留 %d 天），优先采用界面配置而非 EMMCGUARD_RETAIN=%s；如需调整请在页面「设置」中修改", st.RetentionDays, cfg.Retain)
		}
	}
	retainDays := st.RetentionDays
	if retainDays <= 0 {
		retainDays = 180
	}
	retainDur := time.Duration(retainDays) * 24 * time.Hour

	archiveDir, archiveIsolated, err := statisticsArchiveDir(cfg)
	if err != nil {
		return nil, err
	}
	h, err := store.Open(archiveDir, retainDur, cfg.MinGap)
	if err != nil {
		return nil, err
	}
	dailyIO, err := store.OpenDailyIO(archiveDir, retainDays)
	if err != nil {
		return nil, err
	}
	if archiveIsolated && archiveDir != cfg.DataDir {
		// Old archives could mix real eMMC rows with demo fixtures. The
		// original file stays untouched; bring back only unambiguous eMMC
		// history into the isolated real archive.
		n, importErr := dailyIO.ImportLegacyEMMCOnce(filepath.Join(cfg.DataDir, "daily_io.json"))
		if importErr != nil {
			log.Printf("恢复旧版 eMMC 每日写入记录失败：%v", importErr)
		} else if n > 0 {
			log.Printf("已从旧数据归档恢复 %d 条 eMMC 每日写入记录", n)
		}
	}
	dailyIO.SetFlushInterval(time.Duration(st.FlushIntervalMin) * time.Minute)

	smartDaily, err := store.OpenDiskSmart(archiveDir, retainDays)
	if err != nil {
		return nil, err
	}
	smartDaily.SetFlushInterval(time.Duration(st.FlushIntervalMin) * time.Minute)
	writersDaily, err := store.OpenWritersDaily(archiveDir, retainDays)
	if err != nil {
		return nil, err
	}
	writersDaily.SetFlushInterval(time.Duration(st.FlushIntervalMin) * time.Minute)
	var writersWindow *store.WriterWindowStore
	if !cfg.Demo {
		writersWindow, err = store.OpenWriterWindow(cfg.DataDir)
		if err != nil {
			return nil, fmt.Errorf("读取进程写入历史：%w", err)
		}
		writersWindow.SetFlushInterval(time.Duration(st.FlushIntervalMin) * time.Minute)
	}
	var blockWrites *store.BlockWriteStore
	var hostHistory *store.HostHistoryStore
	if !cfg.Demo {
		hostHistory, err = store.OpenHostHistory(cfg.DataDir)
		if err != nil {
			return nil, fmt.Errorf("读取主机资源历史：%w", err)
		}
		hostHistory.SetFlushInterval(time.Duration(st.FlushIntervalMin) * time.Minute)
		blockWrites, err = store.OpenBlockWrites(cfg.DataDir)
		if err != nil {
			return nil, fmt.Errorf("读取块设备写入历史：%w", err)
		}
		blockWrites.SetFlushInterval(time.Duration(st.FlushIntervalMin) * time.Minute)
	}
	rootCtx, rootCancel := context.WithCancel(context.Background())
	s := &Server{
		cfg:              cfg,
		hist:             h,
		dailyIO:          dailyIO,
		smartDaily:       smartDaily,
		writersDaily:     writersDaily,
		writersWindow:    writersWindow,
		archiveIsolated:  archiveIsolated,
		settings:         settingsStore,
		auth:             authStore,
		loginLimiter:     newLoginRateLimiter(),
		authSem:          make(chan struct{}, 4),
		ioLastRaw:        make(map[string]diskstats.RawStat),
		ioSeries:         make(map[string][]ioPoint),
		ioCum:            make(map[string][]cumPoint),
		iotopSampler:     iotop.NewSampler(),
		containerTraffic: containertraffic.New(os.Getenv("EMMCGUARD_DOCKER_STATS_SOCKET"), cfg.DataDir, cfg.Demo),
		hostHistory:      hostHistory,
		blockWrites:      blockWrites,
		sysSampler:       health.NewSampler(),
		ext4Cache:        newExt4Cache(),
		startedAt:        time.Now(),
		appliedRetain:    retainDays,
		ctx:              rootCtx,
		cancel:           rootCancel,
		stopCh:           make(chan struct{}),
	}
	if cfg.Demo {
		s.seedDemoHistory()
		s.seedDemoDailyIO()
		writersDaily.SeedDemo(time.Now())
	} else {
		allMounts := iotop.ResolveAllMounts(cfg.ProcRoot)
		writersDaily.Reconcile(
			iotop.SanitizeCmdline,
			iotop.SanitizeText,
			iotop.IsNoiseFile,
			func(name, cmd, container string, files []string) (string, bool) {
				if len(allMounts) == 0 {
					return "", false
				}
				return iotop.ClassifyWriterTargetForReconcile(name, cmd, container, files, allMounts)
			},
		)
		s.sampleSystem(true)
	}
	s.scanOnce()
	return s, nil
}

// applyStorageSettings 将设置中的保存时长与落盘合并周期实时应用到持久化存储。
func (s *Server) applyStorageSettings(st store.Settings, pruneNow bool) {
	days := st.RetentionDays
	if days <= 0 {
		days = 180
	}
	if s.hist != nil {
		s.hist.SetRetain(time.Duration(days) * 24 * time.Hour)
	}
	if s.dailyIO != nil {
		s.dailyIO.SetRetainDays(days)
		s.dailyIO.SetFlushInterval(time.Duration(st.FlushIntervalMin) * time.Minute)
	}
	if s.smartDaily != nil {
		s.smartDaily.SetRetainDays(days)
		s.smartDaily.SetFlushInterval(time.Duration(st.FlushIntervalMin) * time.Minute)
	}
	if s.writersDaily != nil {
		s.writersDaily.SetRetainDays(days)
		s.writersDaily.SetFlushInterval(time.Duration(st.FlushIntervalMin) * time.Minute)
	}
	if s.writersWindow != nil {
		s.writersWindow.SetFlushInterval(time.Duration(st.FlushIntervalMin) * time.Minute)
	}
	if s.hostHistory != nil {
		s.hostHistory.SetFlushInterval(time.Duration(st.FlushIntervalMin) * time.Minute)
	}
	if s.blockWrites != nil {
		s.blockWrites.SetFlushInterval(time.Duration(st.FlushIntervalMin) * time.Minute)
	}
	if !st.EnableProcessIO && s.iotopSampler != nil {
		s.resetWriterSampler()
	}
	if pruneNow {
		s.pruneAll()
	}
}

func (s *Server) pruneAll() {
	if s.hist != nil {
		if err := s.hist.Prune(); err != nil {
			log.Printf("清理 eMMC 历史失败：%v", err)
		}
	}
	if s.dailyIO != nil {
		if err := s.dailyIO.Prune(); err != nil {
			log.Printf("清理日写入记录失败：%v", err)
		}
	}
	if s.smartDaily != nil {
		if err := s.smartDaily.Prune(); err != nil {
			log.Printf("清理物理盘 SMART 历史失败：%v", err)
		}
	}
	if s.writersDaily != nil {
		if err := s.writersDaily.Prune(); err != nil {
			log.Printf("清理进程写入排行历史失败：%v", err)
		}
	}
	if s.writersWindow != nil {
		if err := s.writersWindow.Flush(time.Now()); err != nil {
			log.Printf("清理进程写入观测失败：%v", err)
		}
	}
}

// Close 优雅停止后台循环、取消在途 smartctl 探测并限时等待后台协程退出后立即刷盘，防止被 Docker 10s SIGKILL 强杀丢数据。
func (s *Server) Close() {
	s.closeWithTimeout(5 * time.Second)
}

func (s *Server) closeWithTimeout(waitBudget time.Duration) {
	s.srvMu.Lock()
	s.closed = true
	s.srvMu.Unlock()

	s.stopOnce.Do(func() {
		if s.cancel != nil {
			s.cancel()
		}
		close(s.stopCh)
	})

	done := make(chan struct{})
	go func() {
		s.bgWG.Wait()
		close(done)
	}()
	if waitBudget > 0 {
		select {
		case <-done:
		case <-time.After(waitBudget):
			log.Printf("提示：部分后台探测未在 %s 内返回，优先刷盘持久化历史数据", waitBudget)
		}
	} else {
		<-done
	}

	if s.dailyIO != nil {
		_ = s.dailyIO.Flush()
	}
	if s.writersDaily != nil {
		_ = s.writersDaily.Flush()
	}
	if s.writersWindow != nil {
		if err := s.writersWindow.Flush(time.Now()); err != nil {
			log.Printf("保存进程写入观测失败：%v", err)
		}
	}
	if s.smartDaily != nil {
		_ = s.smartDaily.Flush()
	}
	s.flushHostHistory(time.Now(), true)
	s.flushBlockWrites(time.Now(), true)
}

// Shutdown 优雅排空在途 HTTP 请求、立即取消在途 smartctl 探测并按剩余预算等待后台退出与刷盘。
func (s *Server) Shutdown(ctx context.Context) error {
	s.srvMu.Lock()
	s.closed = true
	srv := s.httpSrv
	s.srvMu.Unlock()

	// 先触发 stopCh 与 s.cancel()，让正在执行的 smartctl 与后台循环并行中止，不必苦等 HTTP 排空后才开始取消
	s.stopOnce.Do(func() {
		if s.cancel != nil {
			s.cancel()
		}
		close(s.stopCh)
	})

	var err error
	if srv != nil {
		err = srv.Shutdown(ctx)
	}
	waitBudget := 4 * time.Second
	if dl, ok := ctx.Deadline(); ok {
		if rem := time.Until(dl) - time.Second; rem > 500*time.Millisecond && rem < waitBudget {
			waitBudget = rem
		} else if rem <= 500*time.Millisecond {
			waitBudget = 500 * time.Millisecond
		}
	}
	s.closeWithTimeout(waitBudget)
	return err
}

func (s *Server) markWebActivity() {
	s.lastWebHit.Store(time.Now().Unix())
}

func (s *Server) isIdlePowerSave(windowSec int64) bool {
	if s.settings != nil && !s.settings.Get().IdlePowerSave {
		return false
	}
	last := s.lastWebHit.Load()
	if last == 0 {
		return true
	}
	return time.Now().Unix()-last > windowSec
}

// Handler 返回完整挂载了认证中间件、路由与日志中间件的 HTTP 处理器（便于运行与集成测试复用）。
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/auth/status", s.handleAuthStatus)
	mux.HandleFunc("/api/auth/setup", s.handleAuthSetup)
	mux.HandleFunc("/api/auth/login", s.handleAuthLogin)
	mux.HandleFunc("/api/auth/logout", s.handleAuthLogout)
	mux.HandleFunc("/api/auth/config", s.handleAuthConfig)
	mux.HandleFunc("/api/auth/revoke-all", s.handleAuthRevokeAll)
	mux.HandleFunc("/api/health", s.handleHealth)
	mux.HandleFunc("/api/scan", s.handleScan)
	mux.HandleFunc("/api/consent", s.handleConsent)
	mux.HandleFunc("/api/settings", s.handleSettings)
	mux.HandleFunc("/api/runtime", s.handleRuntime)
	mux.HandleFunc("/api/maintenance/prune", s.handleMaintenancePrune)
	mux.HandleFunc("/api/history", s.handleHistory)
	mux.HandleFunc("/api/version", s.handleVersion)
	mux.HandleFunc("/api/stats/daily", s.handleStatsDaily)
	mux.HandleFunc("/api/stats/monthly", s.handleStatsMonthly)
	mux.HandleFunc("/api/events/recent", s.handleEventsRecent)
	mux.HandleFunc("/api/system", s.handleSystem)
	mux.HandleFunc("/api/system-history", s.handleSystemHistory)
	mux.HandleFunc("/api/container-traffic", s.handleContainerTraffic)
	mux.HandleFunc("/api/diskio", s.handleDiskIO)
	mux.HandleFunc("/api/write-window", s.handleWriteWindow)
	mux.HandleFunc("/api/daily-io", s.handleDailyIO)
	mux.HandleFunc("/api/writers", s.handleWriters)
	mux.HandleFunc("/api/report", s.handleReport)
	mux.Handle("/", s.staticHandler(http.FileServer(http.FS(s.cfg.WebFS))))
	return s.logMiddleware(s.securityHeadersMiddleware(s.authMiddleware(mux)))
}

// Run 启动后台扫描循环与 HTTP 服务，阻塞直到出错或优雅关闭。
func (s *Server) Run() error {
	srv := &http.Server{
		Addr:              s.cfg.Listen,
		Handler:           s.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	bgLoops := []func(){s.scanLoop, s.pruneLoop, s.diskIOLoop, s.systemLoop, s.writersLoop}
	bgLoops = s.addContainerTrafficLoop(bgLoops)
	// 在同一把锁下原子检查 s.closed、注册 httpSrv 并完成 bgWG.Add，杜绝与早期 SIGTERM 的 WaitGroup 并发 panic 竞态
	s.srvMu.Lock()
	if s.closed {
		s.srvMu.Unlock()
		return nil
	}
	s.httpSrv = srv
	s.bgWG.Add(len(bgLoops))
	s.srvMu.Unlock()

	for _, fn := range bgLoops {
		loopFn := fn
		go func() {
			defer s.bgWG.Done()
			loopFn()
		}()
	}

	log.Printf("NasVital (EmmcGuard) %s 正在监听 %s", s.cfg.Version, s.cfg.Listen)
	err := srv.ListenAndServe()
	if err == http.ErrServerClosed {
		return nil
	}
	return err
}

func (s *Server) scanLoop() {
	t := time.NewTicker(s.cfg.ScanInterval)
	defer t.Stop()
	for {
		select {
		case <-s.stopCh:
			return
		case <-t.C:
			s.scanOnce()
		}
	}
}

func (s *Server) pruneLoop() {
	t := time.NewTicker(24 * time.Hour)
	defer t.Stop()
	for {
		select {
		case <-s.stopCh:
			return
		case <-t.C:
			s.pruneAll()
		}
	}
}

func (s *Server) scanOnce() {
	var devices []emmc.Device
	var err error
	if s.cfg.Demo {
		devices = emmc.DemoDevices()
	} else {
		var nativeDevices []emmc.Device
		nativeDevices, err = emmc.ScanDevices(s.cfg.SysRoot)
		if err == nil {
			s.sysMu.RLock()
			sysDisks := make([]health.DiskSMART, len(s.sysLast.Disks))
			copy(sysDisks, s.sysLast.Disks)
			s.sysMu.RUnlock()

			allMounts := iotop.ResolveAllMounts(s.cfg.ProcRoot)
			ext4ByDisk := collectExt4ByDiskWithCache(s.cfg.SysRoot, "/dev", iotop.ResolveMounts(s.cfg.ProcRoot), allMounts, time.Now(), s.ext4Cache)
			factor := 1000
			showEst := false
			if s.settings != nil {
				st := s.settings.Get()
				factor = st.EnduranceFactor
				showEst = st.ShowLifespanEstimate
			}
			var roles map[string]sysDiskRole
			devices, roles = classifyAndBuildSystemDevicesWithSettings(nativeDevices, sysDisks, allMounts, ext4ByDisk, factor, s.probeOptions(), showEst)
			s.sysMu.Lock()
			// Copy-on-write 替换切片并无条件提交 roles（含空表），防止启动顺序导致旧系统盘徽章粘滞
			if len(s.sysLast.Disks) > 0 {
				clonedDisks := make([]health.DiskSMART, len(s.sysLast.Disks))
				copy(clonedDisks, s.sysLast.Disks)
				applyRolesToDisks(clonedDisks, roles)
				s.sysLast.Disks = clonedDisks
			}
			s.lastRoles = roles
			s.sysMu.Unlock()
		}
	}
	now := time.Now()

	s.mu.Lock()
	s.lastAt = now
	if err != nil {
		s.last = nil
		s.lastErr = err.Error()
		log.Printf("扫描 eMMC 设备失败：%v", err)
	} else {
		s.lastErr = ""
		s.last = devices
	}
	s.mu.Unlock()

	if err != nil {
		return
	}
	for _, d := range devices {
		samp := store.Sample{
			Time:         now,
			Device:       d.Name,
			LifeTimeTypA: d.LifeTimeTypA,
			LifeTimeTypB: d.LifeTimeTypB,
			PreEOLInfo:   d.PreEOLInfo,
			Level:        d.Health.Level,
		}
		if d.Health.UsedPercent >= 0 {
			u := d.Health.UsedPercent
			samp.UsedPercent = &u
		}
		if err := s.hist.Append(samp); err != nil {
			log.Printf("记录设备 %s 历史失败：%v", d.Name, err)
		}
	}
}

func applyRolesToDisks(disks []health.DiskSMART, roles map[string]sysDiskRole) {
	for i := range disks {
		short := filepath.Base(strings.TrimSpace(disks[i].Device))
		if r, ok := roles[short]; ok {
			disks[i].IsSystemDisk = r.IsSystemDisk
			disks[i].IsBridgedEMMC = r.IsBridgedEMMC
			disks[i].SystemRole = r.RoleLabel
		} else {
			disks[i].IsSystemDisk = false
			disks[i].IsBridgedEMMC = false
			disks[i].SystemRole = ""
		}
	}
}

type healthResponse struct {
	GeneratedAt     time.Time     `json:"generated_at"`
	Devices         []emmc.Device `json:"devices"`
	Error           string        `json:"error,omitempty"`
	Overall         string        `json:"overall"` // 全机汇总等级：ok/warn/crit/unknown
	Demo            bool          `json:"demo"`
	ArchiveIsolated bool          `json:"archive_isolated,omitempty"`
}

func (s *Server) showLifespanEstimate() bool {
	if s.settings == nil {
		return false
	}
	return s.settings.Get().ShowLifespanEstimate
}

// ext4HeadlinePrefix 从 ext4_lifetime 系统盘摘要中安全提取首段原因前缀（不切分全角/半角括号内部的逗号）。
func ext4HeadlinePrefix(headline string) string {
	for _, sep := range []string{"，当前展示", "，已基于", "，按 "} {
		if idx := strings.Index(headline, sep); idx > 0 {
			return headline[:idx]
		}
	}
	depth := 0
	for i, r := range headline {
		switch r {
		case '（', '(':
			depth++
		case '）', ')':
			if depth > 0 {
				depth--
			}
		case '，':
			if depth == 0 && i > 0 {
				return headline[:i]
			}
		}
	}
	return "系统盘"
}

func sanitizeDevicesForLifespan(devices []emmc.Device, showEst bool) []emmc.Device {
	if showEst || len(devices) == 0 {
		return devices
	}
	out := make([]emmc.Device, len(devices))
	copy(out, devices)
	for i := range out {
		out[i].EstRemainDays = nil
		out[i].EstTotalTBW = nil
		out[i].TransportNote = strings.ReplaceAll(out[i].TransportNote, "ext4 超级块估算", "ext4 超级块实测")
		if out[i].Health.Source == "ext4_lifetime" {
			isBreaker := strings.Contains(out[i].Health.Headline, "熔断") || strings.Contains(out[i].Health.LevelLabel, "熔断")
			// 若该设备在估算开启状态下生成了估算百分比或预警等级，仅清洗估算字段并保留 SkipReason 原因前缀；
			// 若处于 SMART 超时熔断状态，仍必须保留 warn / 探测已熔断，不得掩盖磁盘超时告警。
			if out[i].Health.UsedPercent >= 0 || (!isBreaker && out[i].Health.Level != "ok") || strings.Contains(out[i].Health.Headline, "估算") {
				writtenTB := float64(out[i].Ext4TotalWrittenBytes) / 1e12
				ageTxt := ""
				if out[i].Ext4AgeDays >= 1 {
					ageTxt = fmt.Sprintf(" / 分区建盘约 %.0f 天", out[i].Ext4AgeDays)
				}
				prefix := ext4HeadlinePrefix(out[i].Health.Headline)
				if isBreaker {
					out[i].Health.Level = "warn"
					out[i].Health.LevelLabel = "探测已熔断"
				} else {
					out[i].Health.Level = "ok"
					out[i].Health.LevelLabel = "ext4 实测追踪"
				}
				out[i].Health.UsedPercent = -1
				out[i].Health.Headline = fmt.Sprintf("%s，当前展示 ext4 超级块建盘累计写入（%.2f TB%s）。", prefix, writtenTB, ageTxt)
			}
		}
	}
	return out
}

func sanitizeDisksForLifespan(disks []health.DiskSMART, showEst bool) []health.DiskSMART {
	if showEst || len(disks) == 0 {
		return disks
	}
	out := make([]health.DiskSMART, len(disks))
	copy(out, disks)
	for i := range out {
		out[i].EstRemainDays = nil
		out[i].EstTotalTBW = nil
		if out[i].Kind == "NVMe SSD" || out[i].Kind == "SATA SSD" {
			out[i].LifespanConfidence = ""
			out[i].LifespanSummary = ""
		}
	}
	return out
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	s.mu.RLock()
	devices := s.last
	errMsg := s.lastErr
	at := s.lastAt
	s.mu.RUnlock()

	viewDevices := sanitizeDevicesForLifespan(devices, s.showLifespanEstimate())
	resp := healthResponse{GeneratedAt: at, Devices: viewDevices, Error: errMsg, Overall: overallLevel(viewDevices),
		Demo: s.cfg.Demo, ArchiveIsolated: s.archiveIsolated}
	writeJSON(w, http.StatusOK, resp)
}

func canonicalHostPort(rawHost, scheme string) (string, bool) {
	h := strings.TrimSpace(rawHost)
	if h == "" {
		return "", false
	}
	host, port, err := net.SplitHostPort(h)
	if err != nil {
		// 没有端口，可能是裸域名、IPv4 或带括号/不带括号的 IPv6
		host = strings.TrimPrefix(strings.TrimSuffix(h, "]"), "[")
		port = ""
	}
	if addr, ok := parseHostAddr(host); ok {
		host = addr.String()
	} else {
		host = strings.ToLower(strings.TrimSuffix(host, "."))
	}
	if host == "" {
		return "", false
	}
	sch := strings.ToLower(strings.TrimSpace(scheme))
	if (sch == "http" && port == "80") || (sch == "https" && port == "443") {
		port = ""
	}
	if port != "" {
		return net.JoinHostPort(host, port), true
	}
	if strings.Contains(host, ":") {
		return "[" + host + "]", true
	}
	return host, true
}

func requestOriginMatchesAllowedHosts(u *url.URL, r *http.Request) bool {
	if u == nil {
		return false
	}
	sch := strings.ToLower(strings.TrimSpace(u.Scheme))
	if sch != "http" && sch != "https" {
		return false
	}
	if isRequestHTTPS(r) && sch != "https" {
		return false
	}
	origHost, ok := canonicalHostPort(u.Host, sch)
	if !ok {
		return false
	}
	candidates := []string{r.Host}
	if isTrustedProxyAddr(r.RemoteAddr) {
		for _, rawXFH := range r.Header.Values("X-Forwarded-Host") {
			xfh := strings.TrimSpace(rawXFH)
			if xfh == "" {
				continue
			}
			if idx := strings.IndexByte(xfh, ','); idx >= 0 {
				xfh = strings.TrimSpace(xfh[:idx])
			}
			if xfh != "" {
				candidates = append(candidates, xfh)
			}
		}
	}
	for _, cand := range candidates {
		if norm, ok := canonicalHostPort(cand, sch); ok && strings.EqualFold(origHost, norm) {
			return true
		}
	}
	return false
}

// checkSameOriginPost 拦截跨站/跨子域 CSRF 请求：
// 1. 无条件拒绝 Sec-Fetch-Site: cross-site / same-site；
// 2. 非 same-origin 时校验 Origin（无 Origin 时兜底校验 Referer）与 Host / 可信反代 X-Forwarded-Host 一致性（兼容默认端口、IPv6 及 HTTP/HTTPS 反代）；
// 3. requireJSON=true 时强制 Content-Type 媒体类型为精确 application/json，封堵空 Content-Type 与 text/plain 伪装绕过。
func checkSameOriginPost(w http.ResponseWriter, r *http.Request, requireJSON bool) bool {
	sfs := strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")))
	if sfs == "cross-site" || sfs == "same-site" {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "禁止跨站或跨子域修改请求"})
		return false
	}
	if sfs != "same-origin" {
		if orig := strings.TrimSpace(r.Header.Get("Origin")); orig != "" {
			u, err := url.Parse(orig)
			if err != nil || !requestOriginMatchesAllowedHosts(u, r) {
				writeJSON(w, http.StatusForbidden, map[string]string{"error": "Origin 来源不匹配"})
				return false
			}
		} else if sfs == "" {
			if ref := strings.TrimSpace(r.Header.Get("Referer")); ref != "" {
				u, err := url.Parse(ref)
				if err != nil || !requestOriginMatchesAllowedHosts(u, r) {
					writeJSON(w, http.StatusForbidden, map[string]string{"error": "Referer 来源不匹配"})
					return false
				}
			}
		}
	}
	if requireJSON {
		ct := strings.TrimSpace(r.Header.Get("Content-Type"))
		mediaType, _, err := mime.ParseMediaType(ct)
		if err != nil || !strings.EqualFold(mediaType, "application/json") {
			writeJSON(w, http.StatusUnsupportedMediaType, map[string]string{"error": "仅接受 application/json 请求体"})
			return false
		}
	}
	return true
}

func (s *Server) triggerAsyncSystemSample(forceRerun bool) {
	s.smartMu.Lock()
	if s.smartRunning {
		if forceRerun {
			s.smartNeedRerun = true
		}
		s.smartMu.Unlock()
		return
	}
	s.smartMu.Unlock()

	s.srvMu.Lock()
	if s.closed {
		s.srvMu.Unlock()
		return
	}
	s.bgWG.Add(1)
	s.srvMu.Unlock()
	go func() {
		defer s.bgWG.Done()
		s.sampleSystemWithOpts(true, forceRerun)
	}()
}

func (s *Server) handleScan(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持 POST"})
		return
	}
	if !checkSameOriginPost(w, r, false) {
		return
	}
	s.mu.RLock()
	tooSoon := !s.lastAt.IsZero() && time.Since(s.lastAt) < 3*time.Second
	s.mu.RUnlock()
	if !tooSoon {
		if !s.cfg.Demo {
			s.mu.RLock()
			needSmartFirst := len(s.last) == 0 || (len(s.last) > 0 && s.last[0].Kind != "" && s.last[0].Kind != "emmc")
			hadPrevScan := !s.lastAt.IsZero()
			s.mu.RUnlock()
			if needSmartFirst {
				// sampleSystem(true) 实际执行 SMART 且已有历史扫描时会自动同步调用 scanOnce()；
				// 若因 smartInFlight 被合并降级或首次尚无扫描，显式补跑 scanOnce() 保证不返回陈旧数据
				didSMART := s.sampleSystem(true)
				if !didSMART || !hadPrevScan {
					s.scanOnce()
				}
			} else {
				s.scanOnce()
				s.triggerAsyncSystemSample(false)
			}
		} else {
			s.scanOnce()
		}
	}
	s.handleHealth(w, r)
}

func (s *Server) staticHandler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/assets/") {
			w.Header().Set("Cache-Control", "no-cache")
		} else {
			w.Header().Set("Cache-Control", "no-store")
		}
		next.ServeHTTP(w, r)
	})
}

func overallLevel(devices []emmc.Device) string {
	rank := map[string]int{"unknown": 0, "ok": 1, "warn": 2, "crit": 3}
	worst := "unknown"
	for _, d := range devices {
		if rank[d.Health.Level] > rank[worst] {
			worst = d.Health.Level
		}
	}
	return worst
}

func (s *Server) handleHistory(w http.ResponseWriter, r *http.Request) {
	device := r.URL.Query().Get("device")
	if device == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "缺少 device 参数"})
		return
	}
	window := 90 * 24 * time.Hour
	if v := r.URL.Query().Get("days"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			if n > 3660 {
				n = 3660
			}
			window = time.Duration(n) * 24 * time.Hour
		}
	}
	samples := s.hist.Recent(device, window)
	writeJSON(w, http.StatusOK, map[string]any{"device": device, "samples": samples})
}

func (s *Server) handleVersion(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"version": s.cfg.Version})
}

type consentState struct {
	Accepted   bool   `json:"accepted"`
	AcceptedAt string `json:"accepted_at,omitempty"`
	Version    string `json:"version"`
}

func (s *Server) handleConsent(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持 GET / POST"})
		return
	}
	const consentVer = "1"
	p := filepath.Join(s.cfg.DataDir, "consent.json")

	s.consentMu.Lock()
	defer s.consentMu.Unlock()

	if r.Method == http.MethodPost {
		if !checkSameOriginPost(w, r, false) {
			return
		}
		st := consentState{
			Accepted:   true,
			AcceptedAt: time.Now().Format(time.RFC3339),
			Version:    consentVer,
		}
		b, _ := json.MarshalIndent(st, "", "  ")
		if err := store.AtomicWriteFile(p, b, 0o644); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, st)
		return
	}

	b, err := os.ReadFile(p)
	if err != nil {
		writeJSON(w, http.StatusOK, consentState{Accepted: false, Version: consentVer})
		return
	}
	var st consentState
	if err := json.Unmarshal(b, &st); err != nil || st.Version != consentVer {
		writeJSON(w, http.StatusOK, consentState{Accepted: false, Version: consentVer})
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

// logMiddleware 在开启 QuietAccessLog 时屏蔽常规 GET 2xx/3xx 轮询日志，避免容器日志刷爆系统盘；
// 始终保留错误响应（>=400）与非 GET 操作日志。
func (s *Server) logMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		quiet := true
		if s.settings != nil {
			quiet = s.settings.Get().QuietAccessLog
		}
		if quiet && r.Method == http.MethodGet && rec.status < 400 {
			return
		}
		log.Printf("%s %s %d %s", r.Method, r.URL.Path, rec.status, time.Since(start))
	})
}

func (s *Server) handleStatsDaily(w http.ResponseWriter, r *http.Request) {
	device := r.URL.Query().Get("device")
	if device == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "缺少 device 参数"})
		return
	}
	days := 90
	if v := r.URL.Query().Get("days"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			if n > 3660 {
				n = 3660
			}
			days = n
		}
	}
	stats := s.hist.DailyStats(device, days)
	writeJSON(w, http.StatusOK, map[string]any{"device": device, "stats": stats})
}

func (s *Server) handleStatsMonthly(w http.ResponseWriter, r *http.Request) {
	device := r.URL.Query().Get("device")
	if device == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "缺少 device 参数"})
		return
	}
	months := 12
	if v := r.URL.Query().Get("months"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			if n > 120 {
				n = 120
			}
			months = n
		}
	}
	stats := s.hist.MonthlyStats(device, months)
	writeJSON(w, http.StatusOK, map[string]any{"device": device, "stats": stats})
}

// recentEvent 是 /api/events/recent 返回给前端的扁平结构，字段名与前端 app.js 的渲染逻辑保持一致。
type recentEvent struct {
	Time         time.Time `json:"time"`
	Device       string    `json:"device"`
	Level        string    `json:"level"`
	LifeTimeTypA int       `json:"life_time_typ_a"`
	LifeTimeTypB int       `json:"life_time_typ_b"`
	PreEOLInfo   int       `json:"pre_eol_info"`
	UsedPercent  *int      `json:"used_percent,omitempty"`
}

func (s *Server) handleEventsRecent(w http.ResponseWriter, r *http.Request) {
	device := r.URL.Query().Get("device")
	limit := 20
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			if n > 500 {
				n = 500
			}
			limit = n
		}
	}
	var samples []store.Sample
	if device == "" || device == "all" {
		samples = s.hist.RecentAll(limit)
		device = "all"
	} else {
		samples = s.hist.RecentN(device, limit)
	}
	events := make([]recentEvent, 0, len(samples))
	for _, smp := range samples {
		events = append(events, recentEvent{
			Time:         smp.Time,
			Device:       smp.Device,
			Level:        smp.Level,
			LifeTimeTypA: smp.LifeTimeTypA,
			LifeTimeTypB: smp.LifeTimeTypB,
			PreEOLInfo:   smp.PreEOLInfo,
			UsedPercent:  smp.UsedPercent,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"device": device, "events": events})
}

// handleSystem 返回实时主机系统负载、历史负载曲线、温湿度风扇传感器及物理磁盘 SMART 健康度。
func (s *Server) handleSystem(w http.ResponseWriter, r *http.Request) {
	s.markWebActivity()
	showEst := s.showLifespanEstimate()
	if s.cfg.Demo {
		snap := demoSystemSnapshot()
		snap.Disks = sanitizeDisksForLifespan(snap.Disks, showEst)
		writeJSON(w, http.StatusOK, snap)
		return
	}
	wantRefresh := r.URL.Query().Get("refresh") == "1"
	s.sysMu.RLock()
	hasSample := !s.sysLast.GeneratedAt.IsZero()
	info := s.sysLast
	if len(s.sysLast.Disks) > 0 {
		info.Disks = make([]health.DiskSMART, len(s.sysLast.Disks))
		copy(info.Disks, s.sysLast.Disks)
	}
	series := make([]health.SystemPoint, len(s.sysSeries))
	copy(series, s.sysSeries)
	s.sysMu.RUnlock()

	doRefresh := !hasSample
	if wantRefresh && hasSample {
		s.smartMu.Lock()
		if !s.smartRunning && (s.lastManualSMART.IsZero() || time.Since(s.lastManualSMART) >= 3*time.Second) {
			s.lastManualSMART = time.Now()
			doRefresh = true
		}
		s.smartMu.Unlock()
	}
	if doRefresh {
		s.sampleSystem(true)
		s.sysMu.RLock()
		info = s.sysLast
		if len(s.sysLast.Disks) > 0 {
			info.Disks = make([]health.DiskSMART, len(s.sysLast.Disks))
			copy(info.Disks, s.sysLast.Disks)
		}
		series = make([]health.SystemPoint, len(s.sysSeries))
		copy(series, s.sysSeries)
		s.sysMu.RUnlock()
	}
	info.Disks = sanitizeDisksForLifespan(info.Disks, showEst)
	s.attachLivePhysicalDiskIO(info.Disks)
	info.Series = series
	writeJSON(w, http.StatusOK, info)
}

func (s *Server) attachLivePhysicalDiskIO(disks []health.DiskSMART) {
	s.ioMu.Lock()
	defer s.ioMu.Unlock()
	now := time.Now()
	for i := range disks {
		disk := &disks[i]
		point, available := latestDiskIOPoint(s.ioSeries[filepath.Base(disk.Device)], now)
		if !available {
			point = ioPoint{}
		}
		disk.IORateAvailable = available
		disk.ReadBytesPerSec = math.Round(point.ReadBps*10) / 10
		disk.WriteBytesPerSec = math.Round(point.Bps*10) / 10
		disk.IOPS = math.Round((point.ReadIops+point.Iops)*10) / 10
	}
}

func (s *Server) systemLoop() {
	if s.cfg.Demo {
		return
	}
	smartGap := s.cfg.ScanInterval
	if smartGap < time.Minute {
		smartGap = time.Minute
	}
	t := time.NewTicker(2 * time.Second)
	defer t.Stop()
	var lastTick time.Time
	for {
		select {
		case <-s.stopCh:
			return
		case now := <-t.C:
			s.flushHostHistory(now, false)
			s.sysMu.RLock()
			withSMART := s.lastSMARTAt.IsZero() || time.Since(s.lastSMARTAt) >= smartGap
			s.sysMu.RUnlock()
			// 无人查看页面超 60 秒且无需刷 SMART 时，自动降频至 30 秒采样以节省 CPU
			if !withSMART && s.isIdlePowerSave(60) && !lastTick.IsZero() && now.Sub(lastTick) < 30*time.Second {
				continue
			}
			lastTick = now
			s.sampleSystem(withSMART)
		}
	}
}

func (s *Server) probeOptions() health.ProbeOptions {
	st := store.DefaultSettings()
	if s.settings != nil {
		st = s.settings.Get()
	}
	return health.ProbeOptions{
		RespectStandby:    st.RespectStandby,
		SkipUSBSmart:      st.SkipUSBSmart,
		SmartExcludeDisks: st.SmartExcludeDisks,
		TempWarnHDD:       st.TempWarnHDD,
		TempWarnNVMe:      st.TempWarnNVMe,
	}
}

func observedMetric(value float64, available bool) *float64 {
	if !available {
		return nil
	}
	return &value
}

func (s *Server) sampleSystem(withSMART bool) bool {
	return s.sampleSystemWithOpts(withSMART, false)
}

func (s *Server) sampleSystemWithOpts(withSMART bool, forceRerun bool) bool {
	if s.sysSampler == nil {
		s.sysSampler = health.NewSampler()
	}
	smartOwned := false
	if withSMART {
		s.smartMu.Lock()
		if s.smartRunning {
			// 若已有在途 SMART 扫描：配置变更触发的 forceRerun 登记补扫标记；普通并发刷新直接退出，避免放大 smartctl 与扭曲 sysSeries 采样间隔
			if forceRerun {
				s.smartNeedRerun = true
			}
			s.smartMu.Unlock()
			return false
		}
		s.smartRunning = true
		s.smartNeedRerun = false
		smartOwned = true
		s.smartMu.Unlock()
		defer func() {
			if smartOwned {
				s.smartMu.Lock()
				s.smartRunning = false
				s.smartNeedRerun = false
				s.smartMu.Unlock()
			}
		}()
	}

	parentCtx := s.ctx
	if parentCtx == nil {
		parentCtx = context.Background()
	}

	for pass := 0; pass < 3; pass++ {
		if parentCtx.Err() != nil {
			return false
		}
		opts := s.probeOptions()
		info := s.sysSampler.SampleWithTelemetry(parentCtx, s.cfg.SysRoot, s.cfg.ProcRoot, withSMART, opts, s.recordHostTelemetry)
		if parentCtx.Err() != nil {
			return false
		}

		// 持久化每日磁盘 SMART 快照并附加 7 天增量 + 长期日均写入 + 寿命预估
		today := info.GeneratedAt.Local().Format("2006-01-02")
		for i := range info.Disks {
			d := &info.Disks[i]
			short := filepath.Base(d.Device)
			if s.dailyIO != nil {
				sum := s.dailyIO.Summary(short, 30, nil)
				d.DailyWriteAvgBytes = sum.StableDailyBytes
				d.TrackedDays = sum.TrackedDays
			}
			if d.Available && s.smartDaily != nil {
				snap := store.DiskSmartDay{
					Date:                  today,
					Device:                d.Device,
					DiskID:                diskFingerprint(d.Model, d.Serial),
					Model:                 d.Model,
					TempMaxC:              d.TempC,
					PowerOnHours:          d.PowerOnHours,
					UsedPercent:           d.UsedPercent,
					AvailableSpare:        d.AvailableSpare,
					TotalWrittenBytes:     d.TotalWrittenBytes,
					ReallocatedSectorCt:   d.ReallocatedSectorCt,
					PendingSectorCt:       d.PendingSectorCt,
					UncorrectableSectorCt: d.UncorrectableSectorCt,
					UDMACRCErrorCt:        d.UDMACRCErrorCt,
					StartStopCount:        d.StartStopCount,
					PowerCycleCount:       d.PowerCycleCount,
					LoadCycleCount:        d.LoadCycleCount,
					HasAttrData:           d.HasSMARTAttrs,
				}
				readings := d.Readings()
				snap.ObservedCounters = store.SmartCountersObserved
				for _, counter := range []struct {
					value *int64
					flag  store.SmartCounters
				}{
					{readings.ReallocatedSectorCt, store.SmartReallocated},
					{readings.PendingSectorCt, store.SmartPending},
					{readings.UncorrectableSectorCt, store.SmartUncorrectable},
					{readings.UDMACRCErrorCt, store.SmartCRC},
					{readings.StartStopCount, store.SmartStartStop},
					{readings.LoadCycleCount, store.SmartLoadCycle},
				} {
					if counter.value != nil {
						snap.ObservedCounters |= counter.flag
					}
				}
				if withSMART {
					_ = s.smartDaily.Record(snap)
				}
				delta := s.smartDaily.Delta(d.Device, snap, 7)
				d.BaselineDays = delta.BaselineDays
				d.ReallocatedDelta7d = delta.ReallocatedDelta
				d.PendingDelta7d = delta.PendingDelta
				d.UncorrectableDelta7d = delta.UncorrectableDelta
				d.CRCDelta7d = delta.CRCDelta
				d.LoadCycleDelta7d = delta.LoadCycleDelta
				health.EnrichDiskAssessment(d, opts)
			}
		}

		// 同步标注物理盘中的系统盘 / BayHub / Z425 桥接 eMMC 徽章：
		// 非 SMART 周期复用最近一次含 ext4 扫描得到的角色表，避免每 2 秒把 Z425 / 无 pid:host 角色徽章擦空
		var roles map[string]sysDiskRole
		if withSMART {
			s.mu.RLock()
			var nativeHint []emmc.Device
			for _, d := range s.last {
				if d.Kind == "" || d.Kind == "emmc" {
					nativeHint = append(nativeHint, d)
				}
			}
			s.mu.RUnlock()
			allMounts := iotop.ResolveAllMounts(s.cfg.ProcRoot)
			ext4ByDisk := collectExt4ByDiskWithCache(s.cfg.SysRoot, "/dev", iotop.ResolveMounts(s.cfg.ProcRoot), allMounts, info.GeneratedAt, s.ext4Cache)
			_, roles = classifyAndBuildSystemDevicesWithSettings(nativeHint, info.Disks, allMounts, ext4ByDisk, 1000, opts, s.showLifespanEstimate())
		} else {
			s.sysMu.RLock()
			roles = s.lastRoles
			s.sysMu.RUnlock()
			if len(roles) == 0 {
				s.mu.RLock()
				var nativeHint []emmc.Device
				for _, d := range s.last {
					if d.Kind == "" || d.Kind == "emmc" {
						nativeHint = append(nativeHint, d)
					}
				}
				s.mu.RUnlock()
				_, roles = classifyAndBuildSystemDevicesWithSettings(nativeHint, info.Disks, iotop.ResolveAllMounts(s.cfg.ProcRoot), nil, 1000, opts, s.showLifespanEstimate())
			}
		}
		applyRolesToDisks(info.Disks, roles)

		s.sysMu.Lock()
		s.sysLast = info
		if withSMART {
			s.lastRoles = roles
			s.lastSMARTAt = info.GeneratedAt
		}
		pt := health.SystemPoint{
			Time:          info.GeneratedAt,
			CPUPercent:    observedMetric(info.CPU.UsagePercent, info.CPU.Available),
			UserPercent:   observedMetric(info.CPU.UserPercent, info.CPU.Available),
			SystemPercent: observedMetric(info.CPU.SystemPercent, info.CPU.Available),
			IOWaitPercent: observedMetric(info.CPU.IOWaitPercent, info.CPU.Available),
			MemPercent:    observedMetric(info.Memory.UsagePercent, info.Memory.Available),
			RxBps:         observedMetric(info.Network.RxBytesPerSec, info.Network.Available),
			TxBps:         observedMetric(info.Network.TxBytesPerSec, info.Network.Available),
			Load1:         observedMetric(info.CPU.Load1, info.CPU.LoadAvailable),
		}
		const maxSysSeries = 120
		if len(s.sysSeries) < maxSysSeries {
			s.sysSeries = append(s.sysSeries, pt)
		} else {
			// 原地前移覆盖，彻底杜绝 Go 切片底层数组头部滞留增长
			copy(s.sysSeries, s.sysSeries[1:])
			s.sysSeries[maxSysSeries-1] = pt
		}
		s.sysMu.Unlock()

		// 若当前处于桥接 eMMC 或 NVMe/SATA 系统盘模式，SMART 刷新完成后立即同步顶部驾驶舱数据
		if withSMART && !s.cfg.Demo {
			s.mu.RLock()
			shouldSyncTop := !s.lastAt.IsZero() && (len(s.last) == 0 || (len(s.last) > 0 && s.last[0].Kind != "" && s.last[0].Kind != "emmc"))
			s.mu.RUnlock()
			if shouldSyncTop {
				s.scanOnce()
			}
		}
		if !withSMART {
			return false
		}
		// 原子检查并释放 smartRunning，彻底消除 lost-wakeup 竞态，同时每次完成扫描都已提交最新快照不丢弃结果
		s.smartMu.Lock()
		if s.smartNeedRerun && pass < 2 && parentCtx.Err() == nil {
			s.smartNeedRerun = false
			s.smartMu.Unlock()
			continue
		}
		s.smartRunning = false
		s.smartNeedRerun = false
		smartOwned = false
		s.smartMu.Unlock()
		return true
	}
	return withSMART
}

func (s *Server) sampleWritersAndRecord(inspectFiles bool) iotop.Snapshot {
	s.writersSampleMu.Lock()
	defer s.writersSampleMu.Unlock()
	if s.settings != nil && !s.settings.Get().EnableProcessIO {
		return iotop.Snapshot{GeneratedAt: time.Now(), Writers: []iotop.WriterProc{}}
	}
	// 防止并发/错相调用在 <1s 内二次遍历 /proc/<pid>/io 导致 dt<=0.1s 速率归零闪烁
	if prev := s.iotopSampler.Last(); !prev.GeneratedAt.IsZero() && time.Since(prev.GeneratedAt) < time.Second && (prev.HasInspectedFiles || !inspectFiles) {
		return prev
	}
	snap, deltas := s.iotopSampler.SampleWithDeltas(s.cfg.ProcRoot, inspectFiles)
	s.recordWriterWindow(snap, deltas)
	if s.writersDaily != nil && len(deltas) > 0 {
		storeDeltas := make([]store.WriterDelta, 0, len(deltas))
		for _, d := range deltas {
			storeDeltas = append(storeDeltas, store.WriterDelta{
				Key:             d.Key,
				Name:            d.Name,
				Container:       d.Container,
				Category:        d.Category,
				Target:          d.Target,
				Command:         d.Command,
				ActiveFiles:     d.ActiveFiles,
				HasFileEvidence: d.HasFileEvidence,
				DateTarget:      d.DateScopeHint,
				DateUnknown:     d.DateScopeUnknown,
				DeltaBytes:      d.DeltaBytes,
				BootTotal:       d.BootTotal,
			})
		}
		s.writersDaily.RecordDeltas(snap.GeneratedAt, storeDeltas)
	}
	return snap
}

func (s *Server) writersLoop() {
	if s.cfg.Demo {
		return
	}
	// 启动时先建立一次基线（不扫 fd），避免首分钟丢失进程写入增量
	if s.settings == nil || s.settings.Get().EnableProcessIO {
		s.sampleWritersAndRecord(false)
	}
	t := time.NewTicker(3 * time.Second)
	defer t.Stop()
	var lastIdleTick time.Time
	for {
		select {
		case <-s.stopCh:
			return
		case now := <-t.C:
			st := store.DefaultSettings()
			if s.settings != nil {
				st = s.settings.Get()
			}
			if !st.EnableProcessIO {
				s.resetWriterSampler()
				continue
			}
			// 无人查看页面超 30 秒时自动降频为每 60 秒低耗采样（且跳过 /proc/<pid>/fd 扫描），
			// 既极省 CPU，又能 24 小时持续累计「今日 / 本月 / 总累计」进程写入排行不丢数。
			if st.IdlePowerSave {
				lastW := s.lastWritersHit.Load()
				if lastW == 0 || now.Unix()-lastW > 30 {
					if !lastIdleTick.IsZero() && now.Sub(lastIdleTick) < 60*time.Second {
						continue
					}
					lastIdleTick = now
					s.sampleWritersAndRecord(false)
					continue
				}
			}
			if prev := s.iotopSampler.Last(); !prev.GeneratedAt.IsZero() && prev.HasInspectedFiles && now.Sub(prev.GeneratedAt) < 2*time.Second {
				continue
			}
			lastIdleTick = now
			s.sampleWritersAndRecord(true)
		}
	}
}

func (s *Server) handleWriters(w http.ResponseWriter, r *http.Request) {
	query, queryErr := url.ParseQuery(r.URL.RawQuery)
	period := strings.ToLower(strings.TrimSpace(query.Get("period")))
	if queryErr != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "写入排行查询参数格式无效"})
		return
	}
	if query.Has("date") && period != "date" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "日期参数需要 period=date"})
		return
	}
	switch period {
	case "today", "24h", "7d", "30d":
		if len(query["period"]) != 1 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "写入时段查询参数格式无效"})
			return
		}
		s.handleWritersWindow(w, period, time.Now())
		return
	case "date":
		if len(query["period"]) != 1 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "日期查询参数格式无效"})
			return
		}
		s.handleWritersDate(w, query["date"])
		return
	case "day", "month", "total":
	default:
		period = "live"
	}
	s.markWebActivity()
	s.lastWritersHit.Store(time.Now().Unix())

	if s.settings != nil && !s.settings.Get().EnableProcessIO {
		writeJSON(w, http.StatusOK, iotop.Snapshot{
			GeneratedAt: time.Now(),
			Available:   false,
			Demo:        s.cfg.Demo,
			Period:      period,
			Note:        "已在「设置」中关闭进程写入排行追踪以节省 CPU，如需排查写入元凶请重新开启",
		})
		return
	}

	var liveSnap iotop.Snapshot
	if s.cfg.Demo {
		liveSnap = iotop.DemoSnapshot()
		for i := range liveSnap.Writers {
			liveSnap.Writers[i].ScopeHint = store.WriterScopesFromHint(liveSnap.Writers[i].Target, false).Hint()
			liveSnap.Writers[i].ObservedFiles = liveSnap.Writers[i].ActiveFiles
		}
	} else {
		liveSnap = s.iotopSampler.Last()
		if liveSnap.GeneratedAt.IsZero() || !liveSnap.HasInspectedFiles || time.Since(liveSnap.GeneratedAt) > 10*time.Second {
			liveSnap = s.sampleWritersAndRecord(true)
		}
	}

	if period == "live" {
		liveSnap.Period = "live"
		liveSnap.PeriodLabel = "实时写入速率"
		writeJSON(w, http.StatusOK, liveSnap)
		return
	}

	// 今日 / 本月 / 总累计排行：从 writersDaily 读取持久化榜单，并叠加当前运行中进程的实时速率与活跃文件
	liveByKey := make(map[string]iotop.WriterProc, len(liveSnap.Writers))
	liveBootTotals := make(map[string]store.WriterDayRecord, len(liveSnap.Writers))
	for _, wp := range liveSnap.Writers {
		k := wp.Name + "|" + wp.Container
		if prev, ok := liveByKey[k]; ok {
			prev.WriteBytesPerSec += wp.WriteBytesPerSec
			prev.TotalWriteBytes += wp.TotalWriteBytes
			prev.Target = store.MergeWriterTarget(prev.Target, wp.Target)
			if len(prev.ActiveFiles) == 0 && len(wp.ActiveFiles) > 0 {
				prev.ActiveFiles = wp.ActiveFiles
			}
			liveByKey[k] = prev
		} else {
			liveByKey[k] = wp
		}
		bt := liveBootTotals[k]
		bt.Key = k
		bt.Name = wp.Name
		bt.Container = wp.Container
		bt.Category = wp.Category
		bt.Target = store.MergeWriterTarget(bt.Target, wp.Target)
		bt.Command = wp.Command
		bt.WrittenBytes += wp.TotalWriteBytes
		liveBootTotals[k] = bt
	}

	var entries []store.WriterRankEntry
	var periodLabel string
	var trackedDays int
	if s.writersDaily != nil {
		// 扩大全局抓取上限至 64 条（而非 24 条），防止前端按「系统盘 / 用户硬盘」分桶过滤后尾部条目因其他进程进出 Top 24 而反复跳动
		entries, periodLabel, trackedDays = s.writersDaily.Top(period, time.Now(), liveBootTotals, 64)
	}

	writers := make([]iotop.WriterProc, 0, len(entries))
	for _, e := range entries {
		files := e.ActiveFiles
		target := e.Target
		hasEv := len(files) > 0
		if !s.cfg.Demo && s.iotopSampler != nil {
			if cTarget, cFiles, cEv := s.iotopSampler.CachedWriterMeta(e.Key); cTarget != "" || len(cFiles) > 0 {
				if len(cFiles) > 0 {
					files = cFiles
				}
				if strings.HasPrefix(strings.ToLower(e.Name), "jbd2/") && cTarget != "" && cTarget != "other" {
					target = cTarget
					hasEv = cEv
				} else if cEv && cTarget != "" && cTarget != "other" {
					if hasEv {
						target = store.MergeWriterTarget(target, cTarget)
					} else {
						target = cTarget
					}
					hasEv = true
				} else if !hasEv {
					target = store.MergeWriterTarget(target, cTarget)
				}
			}
		}
		if strings.HasPrefix(strings.ToLower(e.Name), "jbd2/") {
			if mt, _ := iotop.ClassifyWriterTargetDetailed(e.Name, e.Command, e.Container, files, liveSnap.AllMounts); mt != "" && mt != "other" {
				target = mt
			}
		} else if target == "" || target == "other" {
			target, _ = iotop.ClassifyWriterTargetDetailed(e.Name, e.Command, e.Container, files, liveSnap.AllMounts)
		}
		wp := iotop.WriterProc{
			Name:             e.Name,
			Command:          e.Command,
			Container:        e.Container,
			Category:         e.Category,
			Target:           target,
			ScopeHint:        store.WriterScopesFromHint(target, e.ScopeUnknown).Hint(),
			ScopeUnknown:     e.ScopeUnknown,
			PeriodWriteBytes: e.PeriodBytes,
			TotalWriteBytes:  e.AllTimeBytes,
			ActiveFiles:      files,
		}
		if live, ok := liveByKey[e.Key]; ok {
			wp.PID = live.PID
			wp.WriteBytesPerSec = math.Round(live.WriteBytesPerSec*10) / 10
			if len(live.ActiveFiles) > 0 {
				wp.ActiveFiles = live.ActiveFiles
			}
			if !strings.HasPrefix(strings.ToLower(e.Name), "jbd2/") {
				if len(live.ActiveFiles) > 0 && !hasEv && live.Target != "" && live.Target != "other" {
					wp.Target = live.Target
				} else {
					wp.Target = store.MergeWriterTarget(wp.Target, live.Target)
				}
			}
		}
		writers = append(writers, wp)
	}

	resp := iotop.Snapshot{
		GeneratedAt: time.Now(),
		Available:   liveSnap.Available || len(writers) > 0,
		Demo:        s.cfg.Demo || liveSnap.Demo,
		Period:      period,
		PeriodLabel: periodLabel,
		TrackedDays: trackedDays,
		Mounts:      liveSnap.Mounts,
		AllMounts:   liveSnap.AllMounts,
		Writers:     writers,
	}
	if !resp.Available {
		resp.Note = liveSnap.Note
	} else if len(writers) == 0 {
		resp.Note = "当前周期刚启动累计，持续运行几分钟后将自动呈现该周期写入排行"
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleWritersDate(w http.ResponseWriter, dates []string) {
	now := time.Now()
	if len(dates) != 1 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请提供一个 YYYY-MM-DD 格式的日期"})
		return
	}
	date := dates[0]
	parsed, err := time.Parse(time.DateOnly, date)
	if err != nil || parsed.Year() < 1 || parsed.Format(time.DateOnly) != date {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "日期必须是有效的 YYYY-MM-DD"})
		return
	}
	if date > now.Local().Format(time.DateOnly) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "日期不能晚于今天"})
		return
	}

	resp := iotop.Snapshot{
		GeneratedAt: now,
		Period:      "date",
		PeriodLabel: "写入排行（" + date + "）",
		Demo:        s.cfg.Demo,
		Writers:     []iotop.WriterProc{},
	}
	if s.writersDaily != nil {
		for _, e := range s.writersDaily.TopDate(date, 64) {
			resp.Writers = append(resp.Writers, iotop.WriterProc{
				Name:             e.Name,
				Command:          e.Command,
				Container:        e.Container,
				Category:         e.Category,
				Target:           e.Target,
				ScopeHint:        store.WriterScopesFromHint(e.Target, e.ScopeUnknown).Hint(),
				ScopeUnknown:     e.ScopeUnknown,
				PeriodWriteBytes: e.PeriodBytes,
				ActiveFiles:      e.ActiveFiles,
			})
		}
	}

	trackingDisabled := s.settings != nil && !s.settings.Get().EnableProcessIO
	if len(resp.Writers) > 0 {
		resp.Available = true
		resp.TrackedDays = 1
		resp.Note = "仅展示部分进程。日期归档沿用可读进程计数的写入量，扣除已取消写入后按采样结束日入账。盘组为当日保存的线索。"
	} else {
		resp.Available = s.writersDaily != nil && !trackingDisabled
		resp.Note = "该日期暂无已记录的进程写入来源。"
	}
	if trackingDisabled {
		resp.Note = "当前进程写入追踪已关闭。" + resp.Note
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleSettings(w http.ResponseWriter, r *http.Request) {
	s.markWebActivity()
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持 GET / POST"})
		return
	}
	if s.settings == nil {
		writeJSON(w, http.StatusOK, store.DefaultSettings())
		return
	}
	if r.Method == http.MethodPost {
		if !checkSameOriginPost(w, r, true) {
			return
		}
		// 先在锁外完整读完有界网络请求体，严禁持有 SettingsStore 写锁等待客户端网络 I/O 导致全服卡死
		rawBody, readErr := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
		if readErr != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "读取配置请求失败：" + readErr.Error()})
			return
		}
		var decodeErr error
		prev, saved, err := s.settings.Update(func(cur store.Settings) (store.Settings, error) {
			req := cur
			if err := json.Unmarshal(rawBody, &req); err != nil {
				decodeErr = err
				return cur, err
			}
			return req, nil
		})
		if decodeErr != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "配置格式无效：" + decodeErr.Error()})
			return
		}
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "保存配置失败：" + err.Error()})
			return
		}
		s.settingsApplyMu.Lock()
		curLatest := s.settings.Get()
		shouldPrune := s.appliedRetain > 0 && curLatest.RetentionDays < s.appliedRetain
		s.applyStorageSettings(curLatest, shouldPrune)
		s.appliedRetain = curLatest.RetentionDays
		s.settingsApplyMu.Unlock()
		if !s.cfg.Demo {
			smartOptsChanged := saved.RespectStandby != prev.RespectStandby ||
				saved.SkipUSBSmart != prev.SkipUSBSmart ||
				!slices.Equal(saved.SmartExcludeDisks, prev.SmartExcludeDisks) ||
				saved.TempWarnHDD != prev.TempWarnHDD ||
				saved.TempWarnNVMe != prev.TempWarnNVMe
			if smartOptsChanged {
				if s.sysSampler != nil && (saved.RespectStandby != prev.RespectStandby || saved.SkipUSBSmart != prev.SkipUSBSmart || !slices.Equal(saved.SmartExcludeDisks, prev.SmartExcludeDisks)) {
					s.sysSampler.ResetSMARTBreaker()
				}
				s.triggerAsyncSystemSample(true)
			}
			if saved.EnduranceFactor != prev.EnduranceFactor || saved.ShowLifespanEstimate != prev.ShowLifespanEstimate {
				s.scanOnce()
			}
		}
		writeJSON(w, http.StatusOK, saved)
		return
	}
	writeJSON(w, http.StatusOK, s.settings.Get())
}

type runtimeFileStat struct {
	Name  string `json:"name"`
	Bytes int64  `json:"bytes"`
}

type runtimeStats struct {
	HeapAllocBytes   uint64            `json:"heap_alloc_bytes"`
	SysBytes         uint64            `json:"sys_bytes"`
	NumGoroutine     int               `json:"num_goroutine"`
	UptimeSeconds    int64             `json:"uptime_seconds"`
	DataDirBytes     int64             `json:"data_dir_bytes"`
	DataSizePartial  bool              `json:"data_size_partial,omitempty"`
	DataFiles        []runtimeFileStat `json:"data_files"`
	SamplingMode     string            `json:"sampling_mode"` // "active" | "idle_powersave"
	RetentionDays    int               `json:"retention_days"`
	FlushIntervalMin int               `json:"flush_interval_min"`
}

func (s *Server) collectRuntimeStats() runtimeStats {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)

	var totalBytes int64
	var files []runtimeFileStat
	var partial bool
	_ = filepath.WalkDir(s.cfg.DataDir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			partial = true
			return nil
		}
		if !entry.Type().IsRegular() {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			partial = true
			return nil
		}
		name, err := filepath.Rel(s.cfg.DataDir, path)
		if err != nil {
			partial = true
			return nil
		}
		totalBytes += info.Size()
		files = append(files, runtimeFileStat{Name: name, Bytes: info.Size()})
		return nil
	})
	sort.Slice(files, func(i, j int) bool { return files[i].Bytes > files[j].Bytes })

	st := store.DefaultSettings()
	if s.settings != nil {
		st = s.settings.Get()
	}
	mode := "active"
	if s.isIdlePowerSave(60) {
		mode = "idle_powersave"
	}
	return runtimeStats{
		HeapAllocBytes:   ms.HeapAlloc,
		SysBytes:         ms.Sys,
		NumGoroutine:     runtime.NumGoroutine(),
		UptimeSeconds:    int64(time.Since(s.startedAt).Seconds()),
		DataDirBytes:     totalBytes,
		DataSizePartial:  partial,
		DataFiles:        files,
		SamplingMode:     mode,
		RetentionDays:    st.RetentionDays,
		FlushIntervalMin: st.FlushIntervalMin,
	}
}

func (s *Server) handleRuntime(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.collectRuntimeStats())
}

func (s *Server) handleMaintenancePrune(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持 POST"})
		return
	}
	if !checkSameOriginPost(w, r, false) {
		return
	}
	s.pruneAll()
	runtime.GC()
	writeJSON(w, http.StatusOK, s.collectRuntimeStats())
}

func (s *Server) handleDailyIO(w http.ResponseWriter, r *http.Request) {
	s.markWebActivity()
	device := strings.TrimSpace(r.URL.Query().Get("device"))
	// 物理盘前端可能传 /dev/nvme0n1 或 /dev/sda，自动提取 basename 与 diskstats 键保持一致
	if strings.HasPrefix(device, "/dev/") {
		device = filepath.Base(device)
	}
	if device == "" {
		s.mu.RLock()
		if len(s.last) > 0 {
			device = s.last[0].Name
		}
		s.mu.RUnlock()
	}
	if device == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "缺少 device 参数"})
		return
	}
	days := 30
	if v := r.URL.Query().Get("days"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= 365 {
			days = n
		}
	}
	var devSize int64
	s.mu.RLock()
	for _, d := range s.last {
		if d.Name == device {
			devSize = d.SizeBytes
			break
		}
	}
	s.mu.RUnlock()
	sum := s.dailyIO.Summary(device, days, s.hist, devSize)
	s.applyDemoDailySummary(&sum, device)
	writeJSON(w, http.StatusOK, sum)
}

func (s *Server) applyDemoDailySummary(sum *store.DailyIOSummary, device string) {
	if !s.cfg.Demo || sum == nil {
		return
	}
	sum.Demo = true
	sum.Rolling24hWrittenBytes, sum.Rolling24hTrackedSeconds = demoRollingDiskIO(device)
}

// These fixtures simulate a separate 24-hour window for the demo devices.
func demoRollingDiskIO(device string) (uint64, int64) {
	const fullDay = 24 * 60 * 60
	switch device {
	case "mmcblk0（演示数据）":
		return 2_100_000_000, fullDay
	case "mmcblk1（演示·超标称）":
		return 6_800_000_000, fullDay
	case "sda（演示·Z425桥接）":
		return 32_100_000_000, fullDay
	case "nvme0n1":
		return 39_000_000_000, fullDay
	case "sda":
		return 46_200_000_000, fullDay
	case "sdb":
		return 19_400_000_000, fullDay
	case "sdc":
		return 5_000_000_000, fullDay
	default:
		return 0, 0
	}
}

func (s *Server) seedDemoDailyIO() {
	if s.dailyIO == nil {
		return
	}
	now := time.Now()
	seedDev := func(dev string, totalDays int, baseGB float64, spikes map[int]float64) {
		if s.dailyIO.HasDevice(dev) {
			return
		}
		for i := totalDays - 1; i >= 0; i-- {
			d := now.AddDate(0, 0, -i).Local().Format("2006-01-02")
			gb := baseGB * (0.78 + 0.42*math.Abs(math.Sin(float64(i)*0.73+0.5)))
			if sp, ok := spikes[i]; ok {
				gb = sp
			}
			secs := int64(86400)
			if i == 0 {
				secs = int64(now.Sub(time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())).Seconds())
				gb = gb * (float64(secs) / 86400.0)
			}
			s.dailyIO.SeedDay(dev, d, uint64(gb*1e9), secs)
		}
	}
	// 为 3 台典型演示系统盘与物理盘全部写入近 180 天记录，方便在前端切换验证
	seedDev("mmcblk0（演示数据）", 180, 1.85, map[int]float64{8: 6.9, 44: 5.8, 112: 7.4})
	seedDev("mmcblk1（演示·超标称）", 180, 6.2, map[int]float64{5: 18.4, 52: 19.6})
	seedDev("sda（演示·Z425桥接）", 180, 31.2, map[int]float64{4: 58.6, 39: 64.2})
	seedDev("nvme0n1", 180, 36.0, map[int]float64{12: 118.0, 68: 142.0})
	seedDev("sda", 180, 42.0, map[int]float64{6: 165.0, 81: 210.0})
	seedDev("sdb", 180, 18.0, map[int]float64{15: 62.0})
	seedDev("sdc", 180, 4.5, map[int]float64{22: 28.0})
	_ = s.dailyIO.Flush()
}

func demoSystemSnapshot() health.SystemInfo {
	base := health.DemoSystemInfo()
	now := time.Now()
	const n = 90
	series := make([]health.SystemPoint, 0, n)

	for i := n - 1; i >= 0; i-- {
		t := now.Add(-time.Duration(i*2) * time.Second)
		phase := float64(t.Unix()) / 13.0
		user := 15.2 + 5.6*math.Sin(phase) + 2.4*math.Cos(phase*2.1)
		sys := 4.8 + 1.5*math.Cos(phase*1.7)
		ioW := 3.6 + 2.8*math.Max(0, math.Sin(phase*1.3+0.9))
		if user < 3 {
			user = 3
		}
		if sys < 1.5 {
			sys = 1.5
		}
		totalCPU := math.Min(96, user+sys)
		mem := 44.2 + 1.8*math.Sin(phase*0.45) + 0.6*math.Cos(phase*1.9)
		rx := 2.6*1024*1024 + 1.4*1024*1024*math.Sin(phase*1.1+0.4)
		tx := 7.8*1024*1024 + 3.2*1024*1024*math.Cos(phase*0.85)
		if rx < 120*1024 {
			rx = 120 * 1024
		}
		if tx < 250*1024 {
			tx = 250 * 1024
		}
		load1 := math.Max(0.15, 0.62+0.28*math.Sin(phase*0.7))

		series = append(series, health.SystemPoint{
			Time:          t,
			CPUPercent:    observedMetric(math.Round(totalCPU*10)/10, true),
			UserPercent:   observedMetric(math.Round(user*10)/10, true),
			SystemPercent: observedMetric(math.Round(sys*10)/10, true),
			IOWaitPercent: observedMetric(math.Round(ioW*10)/10, true),
			MemPercent:    observedMetric(math.Round(mem*10)/10, true),
			RxBps:         observedMetric(math.Round(rx), true),
			TxBps:         observedMetric(math.Round(tx), true),
			Load1:         observedMetric(math.Round(load1*100)/100, true),
		})
	}

	if len(series) > 0 {
		last := series[len(series)-1]
		base.GeneratedAt = now
		base.UptimeSeconds = 18*86400 + 6*3600 + now.Unix()%3600
		base.CPU.UsagePercent = *last.CPUPercent
		base.CPU.UserPercent = *last.UserPercent
		base.CPU.SystemPercent = *last.SystemPercent
		base.CPU.IOWaitPercent = *last.IOWaitPercent
		base.CPU.Load1 = *last.Load1
		base.CPU.Load5 = math.Round((*last.Load1*0.86)*100) / 100
		base.CPU.Load15 = math.Round((*last.Load1*0.78)*100) / 100

		base.Memory.UsagePercent = *last.MemPercent
		base.Memory.UsedMB = int64(float64(base.Memory.TotalMB) * *last.MemPercent / 100.0)
		base.Memory.AvailableMB = base.Memory.TotalMB - base.Memory.UsedMB

		base.Network.RxBytesPerSec = *last.RxBps
		base.Network.TxBytesPerSec = *last.TxBps
		if len(base.Network.Interfaces) > 0 {
			base.Network.Interfaces[0].RxBps = *last.RxBps
			base.Network.Interfaces[0].TxBps = *last.TxBps
		}

		// 让物理硬盘实时读写、温区与风扇转速也在演示中轻微波动
		phaseNow := float64(now.Unix()) / 9.0
		for i := range base.Disks {
			mult := 0.82 + 0.28*math.Sin(phaseNow+float64(i)*1.3)
			base.Disks[i].IORateAvailable = true
			base.Disks[i].ReadBytesPerSec = math.Round(base.Disks[i].ReadBytesPerSec * mult)
			base.Disks[i].WriteBytesPerSec = math.Round(base.Disks[i].WriteBytesPerSec * (0.85 + 0.25*math.Cos(phaseNow+float64(i))))
			base.Disks[i].IOPS = math.Round(base.Disks[i].IOPS*mult*10) / 10
		}
		for i := range base.Thermal.Zones {
			delta := 0.5 * math.Sin(phaseNow*0.6+float64(i)*1.1)
			base.Thermal.Zones[i].TempC = math.Round((base.Thermal.Zones[i].TempC+delta)*10) / 10
		}
		for i := range base.Thermal.Fans {
			delta := int64(math.Round(28 * math.Sin(phaseNow*0.5+float64(i)*1.6)))
			if base.Thermal.Fans[i].RPM+delta > 300 {
				base.Thermal.Fans[i].RPM += delta
			}
		}
	}
	base.Series = series
	return base
}

// seedDemoHistory 为演示模式的虚构设备写入 90 天的历史样本，这样热力图/月度趋势/最近事件
// 在演示模式下打开就能看到完整效果，而不是一片空白。只在该设备尚无历史数据时写入一次，
// 避免每次重启服务都重复追加。
func (s *Server) seedDemoHistory() {
	now := time.Now()
	seed := func(device string, days int, typAFn, typBFn func(idx int) int) {
		if len(s.hist.Recent(device, 100000*time.Hour)) > 0 {
			return
		}
		for idx := 0; idx < days; idx++ {
			t := now.AddDate(0, 0, -(days - 1 - idx))
			typA := typAFn(idx)
			typB := typBFn(idx)
			worst := typA
			if typB > worst {
				worst = typB
			}
			lvl := "ok"
			preEOL := 1
			switch {
			case worst >= 11:
				lvl = "warn"
				preEOL = 1
			case worst >= 9:
				lvl = "warn"
				preEOL = 1
			case worst == 0:
				lvl = "unknown"
			}
			_ = s.hist.Append(store.Sample{Time: t, Device: device, LifeTimeTypA: typA, LifeTimeTypB: typB, PreEOLInfo: preEOL, Level: lvl})
		}
	}
	// mmcblk0：近 90 天缓慢磨损至 A=3、B=4。
	seed("mmcblk0（演示数据）", 90,
		func(idx int) int { return 2 + idx/55 },
		func(idx int) int { return 2 + idx/40 },
	)
	// mmcblk1：近 90 天升至 11 档（超出标称但 EOL 仍 0x01 正常）。
	seed("mmcblk1（演示·超标称）", 90,
		func(idx int) int { return 7 + idx*4/89 },
		func(idx int) int { return 8 + idx*3/89 },
	)
	// sda（Z425 桥接 ext4 估算）：近 90 天百分比由 38% 平缓增至 46%
	if len(s.hist.Recent("sda（演示·Z425桥接）", 100000*time.Hour)) == 0 {
		for idx := 0; idx < 90; idx++ {
			t := now.AddDate(0, 0, -(89 - idx))
			u := 38 + idx*8/89
			_ = s.hist.Append(store.Sample{Time: t, Device: "sda（演示·Z425桥接）", LifeTimeTypA: -1, LifeTimeTypB: -1, PreEOLInfo: -1, UsedPercent: &u, Level: "ok"})
		}
	}
}

// ---------- 实时写入统计（/proc/diskstats） ----------

// diskIOLoop 周期性采样 /proc/diskstats，计算写入速率/IOPS 增量。无人访问页面时降频至 10 秒，兼顾日写入精确与低功耗。
func (s *Server) diskIOLoop() {
	if s.cfg.Demo {
		return
	}
	s.sampleDiskIO()
	t := time.NewTicker(2 * time.Second)
	defer t.Stop()
	var lastTick time.Time
	for {
		select {
		case <-s.stopCh:
			return
		case now := <-t.C:
			if s.isIdlePowerSave(60) && !lastTick.IsZero() && now.Sub(lastTick) < 10*time.Second {
				continue
			}
			lastTick = now
			s.sampleDiskIO()
			s.flushBlockWrites(now, false)
		}
	}
}

func diffUint64(cur, prev uint64) uint64 {
	if cur < prev {
		return 0
	}
	return cur - prev
}

var dailyIOWholeDiskRe = regexp.MustCompile(`^(sd[a-z]+|nvme\d+n\d+)$`)

func (s *Server) sampleDiskIO() {
	s.mu.RLock()
	mainDevices := make([]string, 0, len(s.last))
	for _, d := range s.last {
		mainDevices = append(mainDevices, d.Name)
	}
	s.mu.RUnlock()

	s.ioMu.Lock()
	defer s.ioMu.Unlock()

	raw, err := diskstats.ReadRaw(s.cfg.ProcRoot)
	if err != nil {
		s.blockWritesAt = time.Time{}
		s.ioLastAt = time.Time{}
		clear(s.ioLastRaw)
		clear(s.ioSeries)
		log.Printf("读取 /proc/diskstats 失败：%v", err)
		return
	}

	// Daily histories include physical disks as well as the system disk.
	boot := diskstats.ReadBootID(s.cfg.ProcRoot)
	disks := make(map[string]diskstats.DiskMetadata)
	identities := make(map[string]int)
	for name, cur := range raw {
		if !dailyIOWholeDiskRe.MatchString(name) && !containsStr(mainDevices, name) && (s.blockWrites == nil || !writeWindowDiskName.MatchString(name)) {
			continue
		}
		current, metadata, ok := diskstats.ReadDiskSample(s.cfg.SysRoot, boot, cur, s.ioLastDisk[name])
		if !ok {
			// A device changed between procfs and sysfs reads; retry next sample.
			delete(raw, name)
			continue
		}
		raw[name] = current
		disks[name] = metadata
		identities[metadata.Identity]++
	}

	now := time.Now()
	s.sampleBlockWrites(now, raw, disks, identities)
	validInterval := validDiskSampleInterval(s.ioLastAt, now)
	if !validInterval {
		clear(s.ioSeries)
	}
	dtSec := 0.0
	if !s.ioLastAt.IsZero() {
		dtSec = now.Sub(s.ioLastAt).Seconds()
	}

	for name, metadata := range disks {
		if s.dailyIO != nil && (dailyIOWholeDiskRe.MatchString(name) || containsStr(mainDevices, name)) {
			_, present := s.ioLastDisk[name]
			metadata.Reappeared = s.ioLastDisk != nil && !present
			metadata.AmbiguousIdentity = identities[metadata.Identity] > 1
			s.dailyIO.RecordDisk(name, metadata, raw[name].SectorsWritten*512, dtSec, now)
		}
	}

	for name := range s.ioLastRaw {
		if _, ok := raw[name]; !ok {
			delete(s.ioLastRaw, name)
			delete(s.ioSeries, name)
			delete(s.ioCum, name)
		}
	}
	for name, cur := range raw {
		main := ""
		for _, md := range mainDevices {
			if name == md || isPartitionOf(name, md) {
				main = md
				break
			}
		}
		if main == "" {
			if _, physical := disks[name]; !physical {
				continue
			}
			main = name
		}
		previous, hadPrevious := s.ioLastDisk[main]
		current, hasCurrent := disks[main]
		prev, hadCounter := s.ioLastRaw[name]
		diskChanged := hadPrevious && (!hasCurrent || previous.Epoch != current.Epoch ||
			(previous.Identity != "" && current.Identity != "" && previous.Identity != current.Identity))
		counterChanged := hadCounter && (prev.DeviceNumber != cur.DeviceNumber || cur.SectorsWritten < prev.SectorsWritten ||
			cur.SectorsRead < prev.SectorsRead || cur.ReadsCompleted < prev.ReadsCompleted || cur.WritesCompleted < prev.WritesCompleted)
		if diskChanged || counterChanged {
			delete(s.ioLastRaw, name)
			delete(s.ioSeries, name)
			delete(s.ioCum, name)
		}
		if !hasCurrent {
			continue
		}

		if prev, ok := s.ioLastRaw[name]; ok && validInterval {
			point := ioPoint{
				Time:     now,
				Bps:      float64(cur.SectorsWritten-prev.SectorsWritten) * 512 / dtSec,
				Iops:     float64(cur.WritesCompleted-prev.WritesCompleted) / dtSec,
				ReadBps:  float64(cur.SectorsRead-prev.SectorsRead) * 512 / dtSec,
				ReadIops: float64(cur.ReadsCompleted-prev.ReadsCompleted) / dtSec,
			}
			const maxIOSeries = 360
			pts := s.ioSeries[name]
			if len(pts) < maxIOSeries {
				s.ioSeries[name] = append(pts, point)
			} else {
				// 原地前移，固定内存不泄漏旧底层数组
				copy(pts, pts[1:])
				pts[maxIOSeries-1] = point
				s.ioSeries[name] = pts
			}
		}

		s.ioLastRaw[name] = cur
		if name == main {
			continue
		}

		// 分区的旧版 24 小时累计窗口按分钟保留计数快照。
		curBytes := cur.SectorsWritten * 512
		cum := s.ioCum[name]
		if len(cum) > 0 && curBytes < cum[len(cum)-1].Bytes {
			// 宿主机重启导致内核块设备写入计数器归零，重置累计窗口避免减法下溢
			cum = cum[:0]
		}
		switch {
		case len(cum) == 0:
			cum = append(cum, cumPoint{Time: now, Bytes: curBytes})
		case len(cum) == 1:
			cum = append(cum, cumPoint{Time: now, Bytes: curBytes})
		case now.Sub(cum[len(cum)-2].Time) >= time.Minute:
			cum = append(cum, cumPoint{Time: now, Bytes: curBytes})
		default:
			cum[len(cum)-1] = cumPoint{Time: now, Bytes: curBytes}
		}
		cutoff := now.Add(-24 * time.Hour)
		drop := 0
		for drop < len(cum)-1 && cum[drop].Time.Before(cutoff) {
			drop++
		}
		if drop > 0 {
			kept := copy(cum, cum[drop:])
			cum = cum[:kept]
		}
		s.ioCum[name] = cum
	}
	s.ioLastDisk = disks
	s.ioLastAt = now
}

type diskIOPoint struct {
	Time time.Time `json:"t"`
	Bps  float64   `json:"bps"`
	Iops float64   `json:"iops"`
}

type diskIODevice struct {
	Device              string        `json:"device"`
	Label               string        `json:"label"`
	Kind                string        `json:"kind"`
	MountPoint          string        `json:"mount_point,omitempty"`
	WriteBps            float64       `json:"write_bytes_per_sec"`
	IOPS                float64       `json:"iops"`
	Write24hMiB         float64       `json:"write_mib_24h"`
	SampleWindowSeconds float64       `json:"sample_window_seconds"`
	DWPD24h             *float64      `json:"dwpd_24h,omitempty"`
	DWPDExtrapolated    bool          `json:"dwpd_extrapolated,omitempty"`
	StableDailyBytes    float64       `json:"stable_daily_bytes,omitempty"`
	AvgDailyBytes7d     float64       `json:"avg_daily_bytes_7d,omitempty"`
	AvgDailyBytes30d    float64       `json:"avg_daily_bytes_30d,omitempty"`
	TodayWrittenBytes   uint64        `json:"today_written_bytes,omitempty"`
	TrackedDays         int           `json:"tracked_days,omitempty"`
	TrackedSeconds      int64         `json:"tracked_seconds,omitempty"`
	Confidence          string        `json:"confidence,omitempty"`
	ConfidenceLabel     string        `json:"confidence_label,omitempty"`
	BasisLabel          string        `json:"basis_label,omitempty"`
	SpikeFilteredDays   int           `json:"spike_filtered_days,omitempty"`
	CalibratedTierBytes float64       `json:"calibrated_tier_bytes,omitempty"`
	CalibratedNote      string        `json:"calibrated_note,omitempty"`
	Series              []diskIOPoint `json:"series"`
}

func labelFor(name, main string) string {
	if name == main {
		return "整盘 " + name
	}
	return "分区 " + name
}

func containsStr(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}

func (s *Server) handleDiskIO(w http.ResponseWriter, r *http.Request) {
	s.markWebActivity()
	if s.cfg.Demo {
		writeJSON(w, http.StatusOK, s.demoDiskIO())
		return
	}

	mounts := iotop.ResolveMounts(s.cfg.ProcRoot)

	s.mu.RLock()
	mainDevices := make([]string, 0, len(s.last))
	capacity := map[string]int64{}
	for _, d := range s.last {
		mainDevices = append(mainDevices, d.Name)
		capacity[d.Name] = d.SizeBytes
	}
	s.mu.RUnlock()

	// Capture measurements with the sampled disk binding, then release ioMu before computing wear estimates.
	type rawSnapshot struct {
		name       string
		main       string
		kind       string
		lastBps    float64
		lastIops   float64
		series     []diskIOPoint
		deltaBytes uint64
		winSec     float64
	}
	var snaps []rawSnapshot

	s.ioMu.Lock()
	now := time.Now()
	for _, main := range mainDevices {
		parts := make([]string, 0)
		for name := range s.ioSeries {
			if isPartitionOf(name, main) && !containsStr(parts, name) {
				parts = append(parts, name)
			}
		}
		for name := range s.ioCum {
			if isPartitionOf(name, main) && !containsStr(parts, name) {
				parts = append(parts, name)
			}
		}
		sort.Strings(parts)
		names := append([]string{main}, parts...)

		for _, name := range names {
			kind := "partition"
			if name == main {
				kind = "disk"
			}
			var lastBps, lastIops float64
			series := make([]diskIOPoint, 0)
			pts := s.ioSeries[name]
			if last, fresh := latestDiskIOPoint(pts, now); fresh {
				lastBps, lastIops = last.Bps, last.Iops
				start := 0
				if len(pts) > 120 {
					start = len(pts) - 120
				}
				for _, p := range pts[start:] {
					series = append(series, diskIOPoint{Time: p.Time, Bps: p.Bps, Iops: p.Iops})
				}
			}
			var deltaBytes uint64
			var winSec float64
			if kind == "disk" {
				metrics := s.blockWrites.Rolling24h(s.blockWriteDisks[name].key, now)
				deltaBytes, winSec = metrics.WrittenBytes, metrics.TrackedSeconds
			} else if cum := s.ioCum[name]; len(cum) >= 2 {
				deltaBytes = diffUint64(cum[len(cum)-1].Bytes, cum[0].Bytes)
				winSec = cum[len(cum)-1].Time.Sub(cum[0].Time).Seconds()
			}
			snaps = append(snaps, rawSnapshot{
				name: name, main: main, kind: kind,
				lastBps: lastBps, lastIops: lastIops, series: series,
				deltaBytes: deltaBytes, winSec: winSec,
			})
		}
	}
	s.ioMu.Unlock()

	devices := make([]diskIODevice, 0, len(snaps))
	for _, sn := range snaps {
		deltaBytes := sn.deltaBytes
		winSec := sn.winSec
		dev := diskIODevice{
			Device: sn.name, Label: labelFor(sn.name, sn.main), Kind: sn.kind, MountPoint: mounts[sn.name],
			WriteBps: sn.lastBps, IOPS: sn.lastIops,
			Write24hMiB: float64(deltaBytes) / (1024 * 1024), SampleWindowSeconds: winSec, Series: sn.series,
		}
		if sn.kind == "disk" {
			var sum store.DailyIOSummary
			if s.dailyIO != nil {
				sum = s.dailyIO.Summary(sn.main, 30, s.hist, capacity[sn.main])
				dev.StableDailyBytes = sum.StableDailyBytes
				dev.AvgDailyBytes7d = sum.AvgDailyBytes7d
				dev.AvgDailyBytes30d = sum.AvgDailyBytes30d
				dev.TodayWrittenBytes = sum.TodayWrittenBytes
				dev.TrackedDays = sum.TrackedDays
				dev.TrackedSeconds = sum.TrackedSeconds
				dev.Confidence = sum.Confidence
				dev.ConfidenceLabel = sum.ConfidenceLabel
				dev.BasisLabel = sum.BasisLabel
				dev.SpikeFilteredDays = sum.SpikeFilteredDays
				dev.CalibratedTierBytes = sum.CalibratedTierBytes
				dev.CalibratedNote = sum.CalibratedNote
			}
			if capVal := capacity[sn.main]; capVal > 0 {
				var dailyForDWPD float64
				hasDWPD := false
				if winSec >= 20*3600 {
					dailyForDWPD = float64(deltaBytes)
					if winSec < 86400 {
						// 20h~24h 平滑归一化到 24h，消除跨过 20h 瞬间的阶跃跌落
						dailyForDWPD = dailyForDWPD * (86400.0 / winSec)
						dev.DWPDExtrapolated = true
					}
					hasDWPD = true
				} else if sum.StableDailyBytes > 0 || sum.Confidence == "high" || sum.Confidence == "medium" {
					dailyForDWPD = sum.StableDailyBytes
					dev.DWPDExtrapolated = true
					hasDWPD = true
				} else if winSec >= 60 {
					dailyForDWPD = float64(deltaBytes) * (86400.0 / winSec)
					dev.DWPDExtrapolated = true
					hasDWPD = true
				}
				if hasDWPD {
					dwpd := dailyForDWPD / float64(capVal)
					dev.DWPD24h = &dwpd
				}
			}
		}
		devices = append(devices, dev)
	}

	writeJSON(w, http.StatusOK, map[string]any{"generated_at": time.Now(), "devices": devices})
}

// demoDiskIO 为演示模式即时生成一组看起来会"实时波动"的虚构写入数据，同时附上挂载点与长期稳定日均写入统计。
func (s *Server) demoDiskIO() map[string]any {
	now := time.Now()
	demoMounts := iotop.DemoSnapshot().Mounts
	mkSeries := func(baseBps, baseIops, amp, shift float64, n int) []diskIOPoint {
		pts := make([]diskIOPoint, 0, n)
		for i := n - 1; i >= 0; i-- {
			t := now.Add(-time.Duration(i*2) * time.Second)
			phase := float64(t.Unix())/11.0 + shift
			wave := 0.55*math.Sin(phase) + 0.30*math.Cos(phase*2.3+shift) + 0.15*math.Sin(phase*5.1)
			bps := baseBps + amp*wave
			if bps < 0 {
				bps = 0
			}
			iopsWave := 0.55*math.Sin(phase+0.8) + 0.30*math.Cos(phase*2.7) + 0.15*math.Sin(phase*4.3)
			iops := baseIops + (baseIops*0.42)*iopsWave
			if iops < 0 {
				iops = 0
			}
			pts = append(pts, diskIOPoint{Time: t, Bps: bps, Iops: iops})
		}
		return pts
	}

	mk := func(device, label, kind string, baseBps, baseIops, amp, shift, write24h, capBytes float64, withDwpd bool) diskIODevice {
		d := diskIODevice{
			Device: device, Label: label, Kind: kind, MountPoint: demoMounts[device],
			Series: mkSeries(baseBps, baseIops, amp, shift, 120), Write24hMiB: write24h, SampleWindowSeconds: 86400,
		}
		if len(d.Series) > 0 {
			last := d.Series[len(d.Series)-1]
			d.WriteBps, d.IOPS = last.Bps, last.Iops
		}
		if withDwpd && capBytes > 0 {
			dwpd := write24h * 1024 * 1024 / capBytes
			d.DWPD24h = &dwpd
		}
		if kind == "disk" && s.dailyIO != nil {
			sum := s.dailyIO.Summary(device, 30, s.hist, int64(capBytes))
			d.StableDailyBytes = sum.StableDailyBytes
			d.AvgDailyBytes7d = sum.AvgDailyBytes7d
			d.AvgDailyBytes30d = sum.AvgDailyBytes30d
			d.TodayWrittenBytes = sum.TodayWrittenBytes
			d.TrackedDays = sum.TrackedDays
			d.TrackedSeconds = sum.TrackedSeconds
			d.Confidence = sum.Confidence
			d.ConfidenceLabel = sum.ConfidenceLabel
			d.BasisLabel = sum.BasisLabel
			d.SpikeFilteredDays = sum.SpikeFilteredDays
			d.CalibratedTierBytes = sum.CalibratedTierBytes
			d.CalibratedNote = sum.CalibratedNote
		}
		return d
	}

	devices := []diskIODevice{
		mk("mmcblk0（演示数据）", "整盘 mmcblk0（演示数据）", "disk", 24800, 2.6, 8600, 0.0, 1780.0, 32*1e9, true),
		mk("mmcblk0p1（演示数据）", "分区 mmcblk0p1（演示数据）", "partition", 0, 0.0, 0, 0.4, 0.0, 32*1e9, false),
		mk("mmcblk0p2（演示数据）", "分区 mmcblk0p2（演示数据）", "partition", 0, 0.0, 0, 0.8, 0.0, 32*1e9, false),
		mk("mmcblk0p3（演示数据）", "分区 mmcblk0p3（演示数据）", "partition", 2100, 0.4, 950, 1.3, 126.0, 32*1e9, false),
		mk("mmcblk0p4（演示数据）", "分区 mmcblk0p4（演示数据）", "partition", 9400, 1.2, 4100, 2.1, 610.0, 32*1e9, false),
		mk("mmcblk0p5（演示数据）", "分区 mmcblk0p5（演示数据）", "partition", 13300, 1.0, 4800, 3.4, 1044.0, 32*1e9, false),
		mk("mmcblk0p6（演示数据）", "分区 mmcblk0p6（演示数据）", "partition", 0, 0.0, 0, 4.0, 0.0, 32*1e9, false),
		mk("mmcblk1（演示·超标称）", "整盘 mmcblk1（演示·超标称）", "disk", 88000, 6.4, 24000, 0.5, 4260.0, 32*1e9, true),
		mk("mmcblk1p3（演示数据）", "分区 mmcblk1p3（演示数据）", "partition", 4200, 0.6, 1400, 1.7, 220.0, 32*1e9, false),
		mk("mmcblk1p4（演示数据）", "分区 mmcblk1p4（演示数据）", "partition", 52000, 3.6, 15000, 2.9, 2860.0, 32*1e9, false),
		mk("mmcblk1p5（演示数据）", "分区 mmcblk1p5（演示数据）", "partition", 31800, 2.2, 8000, 4.1, 1180.0, 32*1e9, false),
		mk("sda（演示·Z425桥接）", "整盘 sda（演示·Z425桥接）", "disk", 360000, 14.2, 82000, 0.3, 31900.0, 32*1e9, true),
		mk("sda5（演示数据）", "分区 sda5（演示数据）", "partition", 6400, 0.8, 2200, 1.1, 410.0, 32*1e9, false),
		mk("sda6（演示数据）", "分区 sda6（演示数据）", "partition", 286000, 9.6, 62000, 2.2, 28900.0, 32*1e9, false),
		mk("sda7（演示数据）", "分区 sda7（演示数据）", "partition", 67600, 3.8, 18000, 3.3, 2590.0, 32*1e9, false),
	}
	return map[string]any{"generated_at": now, "devices": devices}
}

// EmbeddedWebFS 由 cmd/emmcguard 包传入真正的 embed.FS；这里只是类型别名方便引用。
var _ = embed.FS{}
