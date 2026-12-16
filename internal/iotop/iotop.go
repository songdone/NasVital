// Package iotop 以严格只读方式读取宿主机 /proc：
// 1. 解析 /proc/1/mountinfo，把底层块分区名（如 mmcblk0p5、sda1）翻译为可读挂载点；
// 2. 差值采样 /proc/<pid>/io + comm + cmdline + cgroup，实时找出写入 Top 10 进程/容器；
// 3. 仅针对写入前 3 名活跃进程，扫描 /proc/<pid>/fd 与 fdinfo，提取正在以写模式打开的文件路径。
// 无需额外挂载宿主机根目录，完全兼容极空间 pid: host（开启 privileged 时可完整读取进程 I/O）。
package iotop

import (
	"bufio"
	"errors"
	"math"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// WriterProc 描述一个活跃写入进程或容器。
type WriterProc struct {
	PID              int      `json:"pid"`
	Name             string   `json:"name"`
	Command          string   `json:"command,omitempty"`
	Container        string   `json:"container,omitempty"`      // 容器短 ID 或 systemd 服务名
	Category         string   `json:"category"`                 // "docker" | "system" | "app"
	Target           string   `json:"target,omitempty"`         // 兼容旧版的来源分类
	ScopeHint        string   `json:"scope_hint,omitempty"`     // 本次或本窗口观测到的来源线索
	ScopeUnknown     bool     `json:"scope_unknown,omitempty"`  // 至少一次有效观测没有来源线索
	WriteBytesPerSec float64  `json:"write_bytes_per_sec"`      // 实时物理落盘写入速率（B/s）
	TotalWriteBytes  uint64   `json:"total_write_bytes"`        // 进程启动至今累计落盘写入字节
	PeriodWriteBytes uint64   `json:"period_write_bytes"`       // 当日/指定日期/本月/总累计榜单写入字节
	ActiveFiles      []string `json:"active_files,omitempty"`   // 活跃写入文件路径
	ObservedFiles    []string `json:"observed_files,omitempty"` // 本轮查到的以写模式打开的文件
}

// ProcDelta 描述单次采样周期内单个进程/容器身份产生的新增写入增量与开机累计值。
type ProcDelta struct {
	Key              string
	Name             string
	Container        string
	Category         string
	Target           string
	Command          string
	ActiveFiles      []string
	HasFileEvidence  bool // 标记 Target 是否由真实 /proc/<pid>/fd 活跃文件或 jbd2 块设备精确判定
	DeltaBytes       uint64
	BootTotal        uint64
	MeasuredBytes    uint64 // 同一个可验证 PID 的 write_bytes 差值，不扣除 cancelled_write_bytes
	ScopeHint        string
	ScopeUnknown     bool
	DateScopeHint    string // clues from PIDs that contributed to DeltaBytes
	DateScopeUnknown bool
}

// Snapshot 是 /api/writers 返回的写入追踪快照。
type Snapshot struct {
	GeneratedAt       time.Time           `json:"generated_at"`
	Available         bool                `json:"available"`
	Period            string              `json:"period,omitempty"`       // "live" | "day" | "month" | "total" | "date"
	PeriodLabel       string              `json:"period_label,omitempty"` // 周期中文标签
	TrackedDays       int                 `json:"tracked_days,omitempty"`
	TrackedSeconds    *int64              `json:"tracked_seconds,omitempty"`
	BoundarySkipped   bool                `json:"boundary_skipped,omitempty"`
	RankingTruncated  bool                `json:"ranking_truncated,omitempty"`
	Demo              bool                `json:"demo,omitempty"`
	MeasuredSince     time.Time           `json:"-"` // 已验证的计数差分区间起点
	Note              string              `json:"note,omitempty"`
	Mounts            map[string]string   `json:"mounts,omitempty"`     // dev base name -> primary readable mount point
	AllMounts         map[string][]string `json:"all_mounts,omitempty"` // dev base name -> all mount points
	Writers           []WriterProc        `json:"writers"`
	HasInspectedFiles bool                `json:"-"` // 标记本次快照是否已执行过 /proc/<pid>/fd 活跃文件巡检
}

type procSample struct {
	writeBytes     uint64
	cancelledBytes uint64
	startTime      uint64
	at             time.Time
}

type cachedWriterMeta struct {
	target          string
	files           []string
	hasFileEvidence bool
	hasMntEvidence  bool
	updatedAt       time.Time
}

// Sampler 维护上一次各 PID 的 write_bytes 计数器，用于无阻塞差值计算速率与周期增量。
type Sampler struct {
	mu           sync.Mutex
	prev         map[int]procSample
	metaCache    map[string]cachedWriterMeta // 粘性缓存每个进程键已识别的目标盘与活跃文件，避免退出实时 Top 12 后反复闪烁跳动
	seeded       bool
	lastSampleAt time.Time
	last         Snapshot
}

// NewSampler 构造写入进程追踪采样器。
func NewSampler() *Sampler {
	return &Sampler{
		prev:      make(map[int]procSample),
		metaCache: make(map[string]cachedWriterMeta),
	}
}

// CachedWriterMeta 返回指定聚合键（name|container）最近已确认的落盘目标、活跃文件路径副本及是否具备真实 FD 证据。
func (s *Sampler) CachedWriterMeta(key string) (target string, files []string, hasFileEvidence bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, ok := s.metaCache[key]
	if !ok {
		return "", nil, false
	}
	if len(m.files) > 0 {
		files = append([]string(nil), m.files...)
	}
	return m.target, files, m.hasFileEvidence
}

// Last 返回最近一次快照。
func (s *Sampler) Last() Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.last
}

// Reset 清空上一次采样 PID 计数器缓存（在关闭进程追踪时调用，避免残留退出 PID 占内存）。
func (s *Sampler) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.prev) > 0 {
		s.prev = make(map[int]procSample)
	}
	if len(s.metaCache) > 0 {
		s.metaCache = make(map[string]cachedWriterMeta)
	}
	s.seeded = false
	s.lastSampleAt = time.Time{}
	s.last = Snapshot{}
}

func resolveProcRoot(procRoot string) string {
	if procRoot == "" {
		return "/proc"
	}
	return procRoot
}

// ResolveMounts 读取 /proc/1/mountinfo（回退 /proc/self/mountinfo）建立 块设备名 -> 可读挂载点 映射。
func ResolveMounts(procRoot string) map[string]string {
	procRoot = resolveProcRoot(procRoot)
	candidates := []string{
		filepath.Join(procRoot, "1", "mountinfo"),
		filepath.Join(procRoot, "self", "mountinfo"),
	}
	for _, p := range candidates {
		if m := parseMountInfoFile(p); len(m) > 0 {
			return m
		}
	}
	return nil
}

// ResolveAllMounts 读取宿主机 mountinfo，返回每个块设备对应的全部挂载点（用于精准反查 /、/boot/efi、/zspace 等系统盘分区）。
func ResolveAllMounts(procRoot string) map[string][]string {
	procRoot = resolveProcRoot(procRoot)
	candidates := []string{
		filepath.Join(procRoot, "1", "mountinfo"),
		filepath.Join(procRoot, "self", "mountinfo"),
	}
	for _, p := range candidates {
		f, err := os.Open(p)
		if err != nil {
			continue
		}
		m := ParseMountInfoAll(f)
		f.Close()
		if len(m) > 0 {
			return m
		}
	}
	return nil
}

var stdBlockNameRe = regexp.MustCompile(`^(?:mmcblk\d+(?:p\d+)?|nvme\d+n\d+(?:p\d+)?|sd[a-z]+\d*|vd[a-z]+\d*|xvd[a-z]+\d*|hd[a-z]+\d*|md\d+(?:p\d+)?|dm-\d+)$`)

// resolveMountDevName 将 mountinfo 的 source（可能是 /dev/disk/by-uuid/...、btrfs UUID 或 /dev/root）和 major:minor 还原为真实内核块设备名。
func resolveMountDevName(source, majMin string, fsType ...string) string {
	base := filepath.Base(source)
	if stdBlockNameRe.MatchString(base) {
		return base
	}
	if realPath, err := filepath.EvalSymlinks(source); err == nil {
		if rb := filepath.Base(realPath); stdBlockNameRe.MatchString(rb) {
			return rb
		}
	}
	if majMin != "" && strings.Contains(majMin, ":") && !strings.HasPrefix(majMin, "0:") {
		for _, root := range []string{"/host/sys", "/sys"} {
			if target, err := os.Readlink(filepath.Join(root, "dev", "block", majMin)); err == nil {
				if rb := filepath.Base(target); rb != "" && rb != "." {
					return rb
				}
			}
		}
	}
	// 容器内 Btrfs 挂载常表现为 /dev/disk/by-uuid/<uuid> + 匿名 major:minor 0:XX，通过 sysfs /sys/fs/btrfs/<uuid>/devices/ 还原真实块设备
	ft := ""
	if len(fsType) > 0 {
		ft = fsType[0]
	}
	if strings.HasPrefix(source, "/dev/disk/by-uuid/") && (ft == "btrfs" || strings.HasPrefix(majMin, "0:")) && base != "" {
		for _, root := range []string{"/host/sys", "/sys"} {
			if devs, err := os.ReadDir(filepath.Join(root, "fs", "btrfs", base, "devices")); err == nil {
				for _, de := range devs {
					if dn := de.Name(); stdBlockNameRe.MatchString(dn) {
						return dn
					}
				}
			}
		}
	}
	return base
}

// ParseMountInfoAll 解析 Linux mountinfo 内容，保留每个块设备名（及 ZFS 存储池）对应的全部去重挂载点。
func ParseMountInfoAll(r interface{ Read([]byte) (int, error) }) map[string][]string {
	out := make(map[string][]string)
	seen := make(map[string]map[string]bool)

	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 16*1024), 512*1024)
	for sc.Scan() {
		line := sc.Text()
		sepIdx := strings.Index(line, " - ")
		if sepIdx < 0 {
			continue
		}
		left := strings.Fields(line[:sepIdx])
		right := strings.Fields(line[sepIdx+3:])
		if len(left) < 5 || len(right) < 2 {
			continue
		}
		mountPoint := sanitizeMountLabel(unescapeMountPath(left[4]))
		fsType := right[0]
		source := right[1]
		var devName string
		if strings.HasPrefix(source, "/dev/") {
			devName = resolveMountDevName(source, left[2], fsType)
			if devName == "" || devName == "." || strings.HasPrefix(devName, "loop") {
				continue
			}
		} else if fsType == "zfs" && source != "" {
			// ZFS 数据集不走 /dev/ 前缀，单独标记为 zfs:<dataset> 以便按真实挂载点区分系统池与用户数据池
			devName = "zfs:" + source
		} else if isUserNetOrFuseFS(fsType) {
			// 网络存储/用户态 FUSE（NFS/SMB/mergerfs/rclone 等）归入非系统盘，避免后续被 / 根挂载兜底误判为 eMMC 写入
			devName = "netfs:" + fsType
		} else {
			continue
		}
		if seen[devName] == nil {
			seen[devName] = make(map[string]bool)
		}
		if !seen[devName][mountPoint] {
			seen[devName][mountPoint] = true
			out[devName] = append(out[devName], mountPoint)
		}
	}
	return out
}

func parseMountInfoFile(path string) map[string]string {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	return ParseMountInfo(f)
}

// ParseMountInfo 解析 Linux mountinfo 内容（导出方便单元测试）。
func ParseMountInfo(r interface{ Read([]byte) (int, error) }) map[string]string {
	out := make(map[string]string)
	scores := make(map[string]int)

	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 16*1024), 512*1024)
	for sc.Scan() {
		line := sc.Text()
		sepIdx := strings.Index(line, " - ")
		if sepIdx < 0 {
			continue
		}
		left := strings.Fields(line[:sepIdx])
		right := strings.Fields(line[sepIdx+3:])
		if len(left) < 5 || len(right) < 2 {
			continue
		}
		mountPoint := unescapeMountPath(left[4])
		fsType := right[0]
		source := right[1]
		if !strings.HasPrefix(source, "/dev/") {
			continue
		}
		devName := resolveMountDevName(source, left[2], fsType)
		if devName == "" || devName == "." || strings.HasPrefix(devName, "loop") {
			continue
		}
		scVal := mountScore(mountPoint)
		if prev, ok := scores[devName]; !ok || scVal > prev {
			scores[devName] = scVal
			out[devName] = sanitizeMountLabel(mountPoint)
		}
	}
	return out
}

func unescapeMountPath(s string) string {
	s = strings.ReplaceAll(s, `\040`, " ")
	s = strings.ReplaceAll(s, `\011`, "\t")
	s = strings.ReplaceAll(s, `\012`, "\n")
	s = strings.ReplaceAll(s, `\134`, `\`)
	return s
}

func mountScore(mp string) int {
	switch {
	case mp == "/var/log" || strings.HasPrefix(mp, "/var/log/") || mp == "/zspace/applications/logs" || strings.HasPrefix(mp, "/zspace/applications/logs/") || mp == "/logs" || strings.HasPrefix(mp, "/logs/"):
		return 100
	case mp == "/overlay" || strings.HasPrefix(mp, "/overlay"):
		return 95
	case mp == "/var/lib/docker" || strings.HasPrefix(mp, "/var/lib/docker"):
		return 90
	case mp == "/zspace":
		return 88
	case mp == "/boot/efi":
		return 86
	case mp == "/data" || mp == "/etc" || mp == "/var" || mp == "/boot":
		return 85
	case mp == "/":
		return 80
	case strings.HasPrefix(mp, "/tmp/zfsv3/") || strings.HasPrefix(mp, "/vol"):
		return 70
	case strings.HasPrefix(mp, "/proc") || strings.HasPrefix(mp, "/sys") || strings.HasPrefix(mp, "/dev"):
		return 10
	default:
		// 越短的常规挂载点优先级越高
		return 60 - minInt(len(mp), 45)
	}
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

var (
	phoneSegRe        = regexp.MustCompile(`/(1[3-9][0-9]{9})(/|$)`)
	phoneAnyRe        = regexp.MustCompile(`(^|[^0-9])(1[3-9][0-9]{9})([^0-9]|$)`)
	ipv4AnyRe         = regexp.MustCompile(`\b(?:\d{1,3}\.){3}\d{1,3}\b`)
	macAddrRe         = regexp.MustCompile(`(?i)(^|[^0-9a-f])((?:[0-9a-f]{2}[:-]){5}[0-9a-f]{2})([^0-9a-f]|$)`)
	zidAnyRe          = regexp.MustCompile(`(?i)(^|[^a-z0-9])(Z[0-9]{8,})([^a-z0-9]|$)`)
	urlCredRe         = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://[^/\s:@]+:)([^/\s@]+)(@)`)
	cliSecretRe       = regexp.MustCompile(`(?i)((?:--?[a-z0-9_-]*(?:pass(?:word)?|pwd|token|secret|key|cookie|auth))\s*[= ]\s*)(\S+)`)
	cliHostIDRe       = regexp.MustCompile(`(?i)((?:^|\s)--?(?:hosts?|hostname|macid|mac|serial|sn)\s*[= ]\s*)(\S+)`)
	cliSecretArgKeyRe = regexp.MustCompile(`(?i)^--?(?:[a-z0-9_-]*(?:pass(?:word)?|pwd|token|secret|key|cookie|auth)|hosts?|hostname|macid|mac|serial|sn)$`)
	cliSecretArgEqRe  = regexp.MustCompile(`(?i)^(--?(?:[a-z0-9_-]*(?:pass(?:word)?|pwd|token|secret|key|cookie|auth)|hosts?|hostname|macid|mac|serial|sn)=)(.*)$`)
	cliShortPwRe      = regexp.MustCompile(`((?:^|\s)-(?:p|a)\s+)(\S+)`)
	cliShortEqRe      = regexp.MustCompile(`((?:^|\s)-p)([^\s-]\S+)`)
	curlUserRe        = regexp.MustCompile(`((?:^|\s)(?:-u|--user)\s+[^:\s]+:)(\S+)`)
	envSecretRe       = regexp.MustCompile(`(?i)((?:^|[\s?&])(?:[a-z0-9_-]*(?:pass(?:word)?|pwd|token|secret|api[_-]?key|access[_-]?key|cookie)|key|auth)\s*=\s*)([^\s&]+)`)
	authHeaderRe      = regexp.MustCompile(`(?i)((?:bearer|basic)\s+)(\S+)`)
)

// harmlessPFlags 列出常见合法 CLI 参数名，防止 mysql -p<密码> 短参规则误伤 -port / -programdata / -pid 等正常标志。
var harmlessPFlags = map[string]bool{
	"-port": true, "-programdata": true, "-pid": true, "-pidfile": true,
	"-prefix": true, "-path": true, "-profile": true, "-pkg": true,
	"-pool": true, "-proxy": true, "-plugin": true, "-platform": true,
	"-proto": true, "-publish": true, "-print": true, "-preserve": true,
	"-progress": true, "-peers": true, "-parent": true, "-perm": true,
}

func redactShortEqPassword(s string) string {
	return cliShortEqRe.ReplaceAllStringFunc(s, func(match string) string {
		trimmed := strings.TrimSpace(match)
		if harmlessPFlags[strings.ToLower(trimmed)] {
			return match
		}
		if idx := strings.Index(match, "-p"); idx >= 0 {
			return match[:idx+2] + "***"
		}
		return match
	})
}

func isIPv6ZoneByte(b byte) bool {
	return (b >= '0' && b <= '9') || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || b == '_' || b == '-' || b == '.'
}

func isASCIIAlphaNum(b byte) bool {
	return (b >= '0' && b <= '9') || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func isValidPortDigits(s string) bool {
	if len(s) == 0 || len(s) > 5 {
		return false
	}
	v := 0
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
		v = v*10 + int(s[i]-'0')
	}
	return v >= 1 && v <= 65535
}

func tryParseIPv6Literal(tok string) bool {
	check := tok
	if pct := strings.IndexByte(check, '%'); pct >= 0 {
		check = check[:pct]
	}
	if strings.Count(check, ":") < 2 {
		return false
	}
	addr, err := netip.ParseAddr(check)
	return err == nil && addr.Is6()
}

// stripNonIPv4DotSuffix 剥离紧贴 IPv6 尾部的非 IPv4 文件后缀（含多段后缀 .db.bak / .db.wal / .conf / 句末 .），
// 同时完整保留 ::ffff:192.168.1.5 的 IPv4 尾段（绝不在 IPv4 第一个点处错切而泄露后三段）。
func stripNonIPv4DotSuffix(tok string) (string, string) {
	if strings.ContainsRune(tok, '%') {
		return tok, ""
	}
	lastColon := strings.LastIndexByte(tok, ':')
	if lastColon < 0 {
		return tok, ""
	}
	tail := tok[lastColon+1:]
	if !strings.ContainsRune(tail, '.') {
		return tok, ""
	}
	if addr, err := netip.ParseAddr(tail); err == nil && addr.Is4() {
		return tok, ""
	}
	for idx := len(tail) - 1; idx > 0; idx-- {
		if tail[idx] == '.' {
			if addr, err := netip.ParseAddr(tail[:idx]); err == nil && addr.Is4() {
				return tok[:lastColon+1+idx], tok[lastColon+1+idx:]
			}
		}
	}
	firstDot := strings.IndexByte(tail, '.')
	return tok[:lastColon+1+firstDot], tok[lastColon+1+firstDot:]
}

func redactParsedIPv6(tok string) (lead, body, trail string, ok bool) {
	if strings.HasPrefix(tok, ":::") || (strings.HasPrefix(tok, ":") && !strings.HasPrefix(tok, "::")) {
		lead = ":"
		tok = tok[1:]
	}
	if strings.HasSuffix(tok, ":") && !strings.HasSuffix(tok, "::") {
		trail = ":"
		tok = tok[:len(tok)-1]
	}
	if tryParseIPv6Literal(tok) {
		return lead, "x:x::x", trail, true
	}
	if strings.Count(tok, ":") >= 3 {
		// 1. 裸 IPv6 + :port（如 240e:390:4a12:5b6c:1:2:3:4:8080）
		if lastColon := strings.LastIndexByte(tok, ':'); lastColon > 0 && isValidPortDigits(tok[lastColon+1:]) && tryParseIPv6Literal(tok[:lastColon]) {
			return lead, "x:x::x", tok[lastColon:] + trail, true
		}
		// 2. 全十六进制前缀 + 冒号 + IPv6（如 deadbeef:240e:390::abcd）
		if firstColon := strings.IndexByte(tok, ':'); firstColon > 0 {
			rest := tok[firstColon+1:]
			restLead := tok[:firstColon+1]
			if strings.HasPrefix(rest, ":::") || (strings.HasPrefix(rest, ":") && !strings.HasPrefix(rest, "::")) {
				restLead += ":"
				rest = rest[1:]
			}
			if tryParseIPv6Literal(rest) {
				return lead + restLead, "x:x::x", trail, true
			}
			if lastColon := strings.LastIndexByte(rest, ':'); lastColon > 0 && isValidPortDigits(rest[lastColon+1:]) && tryParseIPv6Literal(rest[:lastColon]) {
				return lead + restLead, "x:x::x", rest[lastColon:] + trail, true
			}
		}
	}
	return "", "", "", false
}

// RedactIPv6Tokens 使用标准库 netip.ParseAddr 精确识别并脱敏所有合法 IPv6 字面量（含压缩 ::、IPv4 映射、%zone、
// 紧接文件后缀 .db/.conf、前缀 ipv6:/deadbeef:/addr:::、裸 8 段 :port），既不泄露后缀也不误伤时间戳（12:34:56）、
// PCIe 地址（0000:01:00.0）或代码作用域符（std::vector / app::db）。
func RedactIPv6Tokens(s string) string {
	if !strings.Contains(s, ":") {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	n := len(s)
	i := 0
	for i < n {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F') || c == ':') {
			b.WriteByte(c)
			i++
			continue
		}
		start := i
		for i < n {
			ch := s[i]
			if (ch >= '0' && ch <= '9') || (ch >= 'a' && ch <= 'f') || (ch >= 'A' && ch <= 'F') || ch == ':' || ch == '.' {
				i++
				continue
			}
			if ch == '%' {
				i++
				for i < n && isIPv6ZoneByte(s[i]) {
					i++
				}
				break
			}
			break
		}
		tok := s[start:i]
		leadIdent := ""
		// 仅把字母/数字视为标识符粘连（下划线 `_` 为常见文件名分隔符如 backup_240e::1.db，绝不剥离其后的首段 IPv6）
		if start > 0 && isASCIIAlphaNum(s[start-1]) {
			if strings.HasPrefix(tok, ":::") {
				leadIdent = ":"
				tok = tok[1:]
			} else if strings.HasPrefix(tok, "::") {
				// 标识符紧接双冒号（如 app::db / std::vector），属于作用域符而非 IPv6
				b.WriteString(s[start:i])
				continue
			} else if firstColon := strings.IndexByte(tok, ':'); firstColon >= 0 {
				// 标识符尾部十六进制字符 + 冒号（如 ipv6:240e:... 中的 "6:"），保留前缀仅脱敏冒号后的 IPv6
				leadIdent = tok[:firstColon+1]
				tok = tok[firstColon+1:]
			} else {
				b.WriteString(s[start:i])
				continue
			}
		}
		tok, trailExt := stripNonIPv4DotSuffix(tok)
		// 若尾部以单冒号结尾（如 240e:390::1:timeout），单冒号本身已是分隔符，不因紧随字母跳过脱敏；
		// 若尾部是 ":<hex前缀>" 紧接非十六进制字母（如 240e:390::1:error / :failed / :auth / :8080ms），尝试剥离末段 ":<hex>" 仅脱敏左侧 IPv6
		endsSingleColon := strings.HasSuffix(tok, ":") && !strings.HasSuffix(tok, "::")
		if trailExt == "" && !endsSingleColon && i < n && isASCIIAlphaNum(s[i]) {
			if lastColon := strings.LastIndexByte(tok, ':'); lastColon > 0 && tok[lastColon-1] != ':' {
				if lead, body, trail, ok := redactParsedIPv6(tok[:lastColon]); ok {
					b.WriteString(leadIdent)
					b.WriteString(lead)
					b.WriteString(body)
					b.WriteString(trail)
					b.WriteString(tok[lastColon:])
					continue
				}
			}
			b.WriteString(s[start:i])
			continue
		}
		if lead, body, trail, ok := redactParsedIPv6(tok); ok {
			b.WriteString(leadIdent)
			b.WriteString(lead)
			b.WriteString(body)
			b.WriteString(trail)
			b.WriteString(trailExt)
			continue
		}
		b.WriteString(s[start:i])
	}
	return b.String()
}

// SanitizeText 对任意路径、容器名或标签执行脱敏（手机号、IPv4/IPv6、MAC 地址与极空间 ZID）。
func SanitizeText(s string) string {
	return sanitizeMountLabel(s)
}

// SanitizeCmdline 对完整命令行字符串执行凭证与隐私脱敏（供历史持久化数据升级清洗使用）。
func SanitizeCmdline(s string) string {
	return sanitizeCmdline(s)
}

// sanitizeMountLabel 隐去挂载点/文件路径里的个人账号手机号段（含连续相邻手机号）、内网 IPv4/IPv6、MAC 与 ZID。
func sanitizeMountLabel(mp string) string {
	s := phoneSegRe.ReplaceAllString(mp, "/***${2}")
	for i := 0; i < 3; i++ {
		next := phoneAnyRe.ReplaceAllString(s, "${1}***${3}")
		if next == s {
			break
		}
		s = next
	}
	// 必须先于 MAC 正则执行 IPv6 脱敏，避免 240e:390:12:34:56:78:9a:bc 后 6 段被 MAC 截走而泄露前 2 段公网前缀
	s = RedactIPv6Tokens(s)
	s = ipv4AnyRe.ReplaceAllString(s, "x.x.x.x")
	for i := 0; i < 3; i++ {
		next := macAddrRe.ReplaceAllString(s, "${1}xx:xx:xx:xx:xx:xx${3}")
		if next == s {
			break
		}
		s = next
	}
	for i := 0; i < 3; i++ {
		next := zidAnyRe.ReplaceAllString(s, "${1}Z***${3}")
		if next == s {
			break
		}
		s = next
	}
	return s
}

// sanitizeCmdline 对进程命令行执行严格脱敏：隐去 URL 密码、手机号、内网 IPv4、MAC、极空间 ZID、主机/序列号标识及常见密码/Token/Basic Auth 参数值，
// 防止敏感凭证通过 UI 提示或 /data/writers_daily.json 持久化泄露。
func sanitizeCmdline(s string) string {
	s = urlCredRe.ReplaceAllString(s, "${1}***${3}")
	s = curlUserRe.ReplaceAllString(s, "${1}***")
	s = cliSecretRe.ReplaceAllString(s, "${1}***")
	s = cliHostIDRe.ReplaceAllString(s, "${1}***")
	s = cliShortPwRe.ReplaceAllString(s, "${1}***")
	s = redactShortEqPassword(s)
	s = envSecretRe.ReplaceAllString(s, "${1}***")
	s = authHeaderRe.ReplaceAllString(s, "${1}***")
	s = sanitizeMountLabel(s)
	return s
}

func readProcBootTime(procRoot string) int64 {
	f, err := os.Open(filepath.Join(procRoot, "stat"))
	if err != nil {
		return 0
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "btime ") {
			v := strings.TrimSpace(strings.TrimPrefix(line, "btime "))
			if sec, err := strconv.ParseInt(v, 10, 64); err == nil && sec > 0 {
				return sec
			}
			break
		}
	}
	return 0
}

// readProcStartTime 从 /proc/<pid>/stat 解析第 22 列 starttime（自开机以来的 jiffies），用于准确鉴别 PID 复用。
func readProcStartTime(statPath string) uint64 {
	b, err := os.ReadFile(statPath)
	if err != nil || len(b) == 0 {
		return 0
	}
	// comm 字段可能包含空格和括号，因此必须从最后一个 ')' 之后切片（字段 3 起）
	raw := string(b)
	idx := strings.LastIndexByte(raw, ')')
	if idx < 0 || idx+2 >= len(raw) {
		return 0
	}
	fields := strings.Fields(raw[idx+1:])
	// fields[0] 是字段 3 (state)，因此字段 22 (starttime) 对应索引 19
	if len(fields) <= 19 {
		return 0
	}
	v, err := strconv.ParseUint(fields[19], 10, 64)
	if err != nil {
		return 0
	}
	return v
}

// Sample 执行一次完整进程写入采样（含 Top 3 活跃打开文件）并返回快照。
func (s *Sampler) Sample(procRoot string) Snapshot {
	snap, _ := s.SampleWithDeltas(procRoot, true)
	return snap
}

// SampleWithDeltas 执行进程写入采样，同时输出本周期各进程/容器的聚合增量（供日/月/总排行榜持久化）。
// inspectFiles=false 时跳过 /proc/<pid>/fd 扫描，用于无人查看页面时的极低开销后台增量统计。
func (s *Sampler) SampleWithDeltas(procRoot string, inspectFiles bool) (Snapshot, []ProcDelta) {
	procRoot = resolveProcRoot(procRoot)
	now := time.Now()
	mounts := ResolveMounts(procRoot)
	allMounts := ResolveAllMounts(procRoot)

	entries, err := os.ReadDir(procRoot)
	if err != nil {
		snap := Snapshot{
			GeneratedAt: now,
			Available:   false,
			Period:      "live",
			PeriodLabel: "实时写入速率",
			Note:        "无法读取宿主机 /proc 目录：" + err.Error(),
			Mounts:      mounts,
			AllMounts:   allMounts,
		}
		s.Reset()
		s.mu.Lock()
		s.last = snap
		s.mu.Unlock()
		return snap, nil
	}

	s.mu.Lock()
	prevMap := make(map[int]procSample, len(s.prev))
	for k, v := range s.prev {
		prevMap[k] = v
	}
	wasSeeded := s.seeded
	prevAt := s.lastSampleAt
	s.mu.Unlock()

	nextMap := make(map[int]procSample, len(prevMap))
	deltaAgg := make(map[string]*ProcDelta)
	type contribution struct{ measured, dated bool }
	type contributionCounts struct{ measured, dated, datedVerified int }
	contributingPIDs := make(map[int]contribution)
	contributingGroups := make(map[string]contributionCounts)
	var measuredSince time.Time
	var candidates []WriterProc
	var readableIO, deniedIO int
	bootTimeSec := readProcBootTime(procRoot)

	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid <= 0 {
			continue
		}
		pidDir := filepath.Join(procRoot, e.Name())
		statPath := filepath.Join(pidDir, "stat")
		startTime := readProcStartTime(statPath)
		rawWrite, rawCancel, err := readProcIOBytes(filepath.Join(pidDir, "io"))
		if err != nil {
			if os.IsPermission(err) {
				deniedIO++
			}
			continue
		}
		// The PID can be reused between reading stat and io.
		if startTime != 0 && readProcStartTime(statPath) != startTime {
			continue
		}
		var wBytes uint64
		if rawWrite > rawCancel {
			wBytes = rawWrite - rawCancel
		}
		readableIO++
		nextMap[pid] = procSample{writeBytes: rawWrite, cancelledBytes: rawCancel, startTime: startTime, at: now}

		var bps float64
		var deltaBytes, measuredBytes uint64
		if prev, ok := prevMap[pid]; ok {
			if startTime != 0 && startTime == prev.startTime && rawWrite >= prev.writeBytes {
				measuredSince = prev.at
				measuredBytes = rawWrite - prev.writeBytes
			}
			dt := now.Sub(prev.at).Seconds()
			pidReused := startTime > 0 && prev.startTime > 0 && startTime != prev.startTime
			if pidReused {
				deltaBytes = wBytes
				if dt > 0.1 {
					bps = float64(deltaBytes) / dt
				}
			} else {
				// 分别对 write_bytes 与 cancelled_write_bytes 做周期差分，避免跨进程 unlink 脏文件造成长期“负债”吞掉后续真实写入
				var dWrite, dCancel uint64
				if rawWrite >= prev.writeBytes {
					dWrite = rawWrite - prev.writeBytes
				}
				if rawCancel >= prev.cancelledBytes {
					dCancel = rawCancel - prev.cancelledBytes
				}
				if dWrite > dCancel {
					deltaBytes = dWrite - dCancel
					if dt > 0.1 {
						bps = float64(deltaBytes) / dt
					}
				}
			}
		} else if wasSeeded && !prevAt.IsZero() && wBytes > 0 {
			// 优先按 /proc/<pid>/stat starttime 精准判断是否上次采样后新启进程（避免 dcache 淘汰导致 /proc/<pid> mtime 误判）
			isNewProc := false
			if startTime > 0 && bootTimeSec > 0 {
				// starttime/100 精度为整秒，与 prevAt.Truncate(time.Second) 比较避免同一秒内新启短命进程突发写入被丢弃
				procStart := time.Unix(bootTimeSec+int64(startTime/100), 0)
				isNewProc = !procStart.Before(prevAt.Truncate(time.Second))
			} else if fi, statErr := os.Stat(pidDir); statErr == nil {
				isNewProc = fi.ModTime().After(prevAt)
			}
			if isNewProc {
				deltaBytes = wBytes
				if dt := now.Sub(prevAt).Seconds(); dt > 0.1 {
					bps = float64(deltaBytes) / dt
				}
			}
		}

		if bps < 1 && deltaBytes == 0 && measuredBytes == 0 && wBytes < 64*1024 {
			continue
		}

		name := sanitizeMountLabel(readTrimmed(filepath.Join(pidDir, "comm")))
		if name == "" {
			continue
		}
		cmd := readCmdline(filepath.Join(pidDir, "cmdline"), name)
		container, cat := detectContainerOrService(filepath.Join(pidDir, "cgroup"), name, cmd)
		if startTime != 0 && readProcStartTime(statPath) != startTime {
			continue
		}

		key := name + "|" + container
		if measuredBytes > 0 || deltaBytes > 0 {
			counts := contributingGroups[key]
			if measuredBytes > 0 {
				counts.measured++
			}
			if deltaBytes > 0 {
				counts.dated++
				if measuredBytes > 0 {
					counts.datedVerified++
				}
			}
			contributingGroups[key] = counts
			contributingPIDs[pid] = contribution{measuredBytes > 0, deltaBytes > 0}
		}
		if agg, ok := deltaAgg[key]; ok {
			agg.DeltaBytes += deltaBytes
			agg.BootTotal += wBytes
			agg.MeasuredBytes += measuredBytes
		} else {
			deltaAgg[key] = &ProcDelta{
				Key:           key,
				Name:          name,
				Container:     container,
				Category:      cat,
				Command:       cmd,
				DeltaBytes:    deltaBytes,
				BootTotal:     wBytes,
				MeasuredBytes: measuredBytes,
			}
		}

		candidates = append(candidates, WriterProc{
			PID:              pid,
			Name:             name,
			Command:          cmd,
			Container:        container,
			Category:         cat,
			WriteBytesPerSec: math.Round(bps*10) / 10,
			TotalWriteBytes:  wBytes,
		})
	}

	s.mu.Lock()
	s.prev = nextMap
	if readableIO > 0 {
		s.seeded = true
		s.lastSampleAt = now
	}
	s.mu.Unlock()

	if readableIO == 0 {
		note := "暂无可读的进程写入计数"
		if deniedIO > 0 {
			note = "需开启 privileged: true 与 pid: host 才能读取宿主机各进程的 /proc/<pid>/io 实时写入排行"
		}
		snap := Snapshot{
			GeneratedAt: now,
			Available:   false,
			Period:      "live",
			PeriodLabel: "实时写入速率",
			Note:        note,
			Mounts:      mounts,
			AllMounts:   allMounts,
		}
		s.mu.Lock()
		s.last = snap
		s.mu.Unlock()
		return snap, nil
	}

	// 按聚合键 name|container 归并多工作进程（如 php-fpm/postgres/smbd/python3），杜绝实时榜与体检报告出现重复行或互相覆盖活跃文件
	type keyGroup struct {
		key  string
		proc WriterProc
		pids []int // 按写入速率与累计量排序的前 2 个代表 PID，供 FD 巡检合并
	}
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].WriteBytesPerSec != candidates[j].WriteBytesPerSec {
			return candidates[i].WriteBytesPerSec > candidates[j].WriteBytesPerSec
		}
		if a, b := contributingPIDs[candidates[i].PID], contributingPIDs[candidates[j].PID]; a.measured != b.measured {
			return a.measured
		}
		if candidates[i].TotalWriteBytes != candidates[j].TotalWriteBytes {
			return candidates[i].TotalWriteBytes > candidates[j].TotalWriteBytes
		}
		return candidates[i].PID < candidates[j].PID
	})
	groupMap := make(map[string]*keyGroup, len(candidates))
	groups := make([]*keyGroup, 0, len(candidates))
	for _, wp := range candidates {
		key := wp.Name + "|" + wp.Container
		if g, ok := groupMap[key]; ok {
			g.proc.WriteBytesPerSec = math.Round((g.proc.WriteBytesPerSec+wp.WriteBytesPerSec)*10) / 10
			g.proc.TotalWriteBytes += wp.TotalWriteBytes
			if len(g.pids) < 2 {
				g.pids = append(g.pids, wp.PID)
			}
		} else {
			cp := wp
			g := &keyGroup{key: key, proc: cp, pids: []int{wp.PID}}
			groupMap[key] = g
			groups = append(groups, g)
		}
	}
	sort.Slice(groups, func(i, j int) bool {
		if groups[i].proc.WriteBytesPerSec != groups[j].proc.WriteBytesPerSec {
			return groups[i].proc.WriteBytesPerSec > groups[j].proc.WriteBytesPerSec
		}
		if groups[i].proc.TotalWriteBytes != groups[j].proc.TotalWriteBytes {
			return groups[i].proc.TotalWriteBytes > groups[j].proc.TotalWriteBytes
		}
		return groups[i].key < groups[j].key
	})

	s.mu.Lock()
	cachedSnap := make(map[string]cachedWriterMeta, len(s.metaCache))
	for k, v := range s.metaCache {
		cachedSnap[k] = v
	}
	s.mu.Unlock()

	sysBases := inferSystemDiskBasesAll(allMounts)
	mntInfoCache := make(map[string]map[string]procMountEntry)
	type scopeObservation struct {
		target string
		known  int
	}
	inspectGroupFiles := func(pids []int) (merged []string, mntTarget, liveTarget string, measured, dated scopeObservation) {
		seen := make(map[string]bool)
		for _, pid := range pids {
			pidDir := filepath.Join(procRoot, strconv.Itoa(pid))
			expectedStart := nextMap[pid].startTime
			files, target, _, scope := inspectWritableFilesWithMountTargetCached(pidDir, expectedStart, 4, allMounts, sysBases, mntInfoCache)
			mntTarget = mergeWriterTarget(mntTarget, target)
			if scope != "" {
				liveTarget = mergeWriterTarget(liveTarget, scope)
				c := contributingPIDs[pid]
				if c.measured {
					measured.target = mergeWriterTarget(measured.target, scope)
					measured.known++
					if c.dated {
						dated.target = mergeWriterTarget(dated.target, scope)
						dated.known++
					}
				}
			}
			for _, fp := range files {
				if len(merged) >= 4 {
					break
				}
				if !seen[fp] {
					seen[fp] = true
					merged = append(merged, fp)
				}
			}
		}
		return merged, mntTarget, liveTarget, measured, dated
	}

	// 选取巡检对象：实时 Top 12 聚合键 + 其余键（含原 [12:24] 盲区）中累计写入最高且尚未有 FD 缓存的前 6 个
	inspectSet := make(map[string]bool)
	if inspectFiles {
		for i := 0; i < len(groups) && i < 12; i++ {
			inspectSet[groups[i].key] = true
		}
		if len(groups) > 12 {
			rest := make([]*keyGroup, len(groups)-12)
			copy(rest, groups[12:])
			sort.Slice(rest, func(i, j int) bool {
				if rest[i].proc.TotalWriteBytes != rest[j].proc.TotalWriteBytes {
					return rest[i].proc.TotalWriteBytes > rest[j].proc.TotalWriteBytes
				}
				return rest[i].key < rest[j].key
			})
			added := 0
			for _, g := range rest {
				if added >= 6 {
					break
				}
				if cm, ok := cachedSnap[g.key]; ok && cm.hasFileEvidence && len(cm.files) > 0 {
					continue
				}
				inspectSet[g.key] = true
				added++
			}
		}
	}

	metaUpdates := make(map[string]cachedWriterMeta)
	mergeFiles := func(fresh, prev []string) []string {
		if len(fresh) == 0 {
			return append([]string(nil), prev...)
		}
		// 保留最多 4 条，优先展示本次实测打开文件
		out := make([]string, 0, 4)
		seen := make(map[string]bool, 4)
		for _, fp := range fresh {
			if !seen[fp] {
				seen[fp] = true
				out = append(out, fp)
				if len(out) >= 4 {
					return out
				}
			}
		}
		return out
	}

	mergeMeta := func(key, name, cmd, container string, freshFiles []string, mntTarget string, hasMntTarget bool) (target string, files []string, hasEvidence bool) {
		prev := cachedSnap[key]
		if cur, ok := metaUpdates[key]; ok {
			prev = cur
		}
		isJbd2 := jbd2DevRe.MatchString(strings.ToLower(strings.TrimSpace(name)))
		files = mergeFiles(freshFiles, prev.files)
		hasMntEv := prev.hasMntEvidence
		if isJbd2 {
			computed, computedEvidence := ClassifyWriterTargetDetailed(name, cmd, container, files, allMounts)
			target = computed
			hasEvidence = computedEvidence
		} else if hasMntTarget && mntTarget != "" && mntTarget != "other" {
			// 容器/宿主机进程经由 /proc/<pid>/fdinfo mnt_id + /proc/<pid>/mountinfo 直接确认的真实块设备归属，权威且免疫容器路径重映射
			if prev.hasMntEvidence {
				target = mergeWriterTarget(prev.target, mntTarget)
			} else {
				target = mntTarget
			}
			hasEvidence = true
			hasMntEv = true
		} else if prev.hasMntEvidence && prev.target != "" && prev.target != "other" {
			// 非巡检轮次（inspectFiles=false）保留已由 mnt_id 权威确认的落盘归属，绝不用宿主机路径规则重算容器内相对路径
			target = prev.target
			hasEvidence = true
		} else {
			computed, computedEvidence := ClassifyWriterTargetDetailed(name, cmd, container, files, allMounts)
			if computedEvidence {
				if prev.hasFileEvidence {
					target = mergeWriterTarget(prev.target, computed)
				} else {
					target = computed
				}
				hasEvidence = true
			} else if prev.hasFileEvidence {
				target = prev.target
				hasEvidence = true
			} else {
				target = mergeWriterTarget(prev.target, computed)
				hasEvidence = false
			}
		}

		if len(freshFiles) > 0 || (hasEvidence && !prev.hasFileEvidence) || (hasMntEv && !prev.hasMntEvidence) || (target != "" && target != "other" && target != prev.target) {
			cacheFiles := files
			if len(cacheFiles) > 3 {
				cacheFiles = cacheFiles[:3]
			}
			metaUpdates[key] = cachedWriterMeta{
				target:          target,
				files:           append([]string(nil), cacheFiles...),
				hasFileEvidence: hasEvidence,
				hasMntEvidence:  hasMntEv,
				updatedAt:       now,
			}
		}
		return target, files, hasEvidence
	}

	for _, g := range groups {
		var freshFiles []string
		var mntTarget, liveScope string
		var measured, dated scopeObservation
		counts := contributingGroups[g.key]
		if inspectSet[g.key] {
			freshFiles, mntTarget, liveScope, measured, dated = inspectGroupFiles(g.pids)
		}
		target, files, hasEvidence := mergeMeta(g.key, g.proc.Name, g.proc.Command, g.proc.Container, freshFiles, mntTarget, mntTarget != "")
		if m := jbd2DevRe.FindStringSubmatch(strings.ToLower(g.proc.Name)); len(m) == 2 {
			dev := m[1]
			// 日志线程只有匹配现有设备时才提供来源线索。
			if writerScopeHint(target) != "unknown" && (sysBases[parentDiskBase(dev)] || len(allMounts[dev]) > 0) {
				liveScope = target
				measured = scopeObservation{target, counts.measured}
				dated = scopeObservation{target, counts.datedVerified}
			}
		}
		g.proc.ScopeHint = writerScopeHint(liveScope)
		if counts.dated > 0 {
			g.proc.ScopeHint = writerScopeHint(dated.target)
			g.proc.ScopeUnknown = dated.known < counts.dated
		} else if counts.measured > 0 {
			g.proc.ScopeUnknown = measured.known < counts.measured
		}
		g.proc.ObservedFiles = freshFiles
		g.proc.ActiveFiles = files
		g.proc.Target = target
		if agg, ok := deltaAgg[g.key]; ok {
			agg.Target = target
			agg.HasFileEvidence = hasEvidence
			agg.ScopeHint = writerScopeHint(measured.target)
			agg.ScopeUnknown = measured.known < counts.measured
			agg.DateScopeHint = writerScopeHint(dated.target)
			agg.DateScopeUnknown = dated.known < counts.dated
			if len(files) > 0 {
				if len(files) > 3 {
					agg.ActiveFiles = append([]string(nil), files[:3]...)
				} else {
					agg.ActiveFiles = append([]string(nil), files...)
				}
			}
		}
	}
	for key, agg := range deltaAgg {
		if agg.Target != "" {
			continue
		}
		cm := cachedSnap[key]
		if up, ok := metaUpdates[key]; ok {
			cm = up
		}
		if len(agg.ActiveFiles) == 0 && len(cm.files) > 0 {
			agg.ActiveFiles = append([]string(nil), cm.files...)
		}
		computed, computedEvidence := ClassifyWriterTargetDetailed(agg.Name, agg.Command, agg.Container, agg.ActiveFiles, allMounts)
		if jbd2DevRe.MatchString(strings.ToLower(strings.TrimSpace(agg.Name))) {
			agg.Target = computed
			agg.HasFileEvidence = computedEvidence
		} else if computedEvidence {
			if cm.hasFileEvidence {
				agg.Target = mergeWriterTarget(cm.target, computed)
			} else {
				agg.Target = computed
			}
			agg.HasFileEvidence = true
		} else if cm.hasFileEvidence {
			agg.Target = cm.target
			agg.HasFileEvidence = true
		} else {
			agg.Target = mergeWriterTarget(cm.target, computed)
		}
	}

	// 保留整体前 24、各来源分组前 10，以及报告所需的传统系统盘候选。
	outWriters := make([]WriterProc, 0, minInt(len(groups), 36))
	scopeCounts := make(map[string]int, 4)
	sysExtra := 0
	for i, g := range groups {
		proc := g.proc
		scope := proc.ScopeHint
		if proc.ScopeUnknown {
			scope = "unknown"
		}
		scopeCounts[scope]++
		if i < 24 || scopeCounts[scope] <= 10 {
			outWriters = append(outWriters, proc)
		} else if sysExtra < 12 && (proc.Target == "sysdisk" || proc.Target == "mixed") {
			outWriters = append(outWriters, proc)
			sysExtra++
		}
	}

	snap := Snapshot{
		GeneratedAt:       now,
		Available:         true,
		Period:            "live",
		PeriodLabel:       "实时写入速率",
		Note:              "基于可读进程计数。写入速率扣除已取消写入，盘组为来源线索。",
		Mounts:            mounts,
		AllMounts:         allMounts,
		Writers:           outWriters,
		HasInspectedFiles: inspectFiles,
		MeasuredSince:     measuredSince,
	}
	if len(outWriters) == 0 {
		snap.Note = "当前所有进程写入均处于极低空闲状态"
	}
	s.mu.Lock()
	for k, v := range metaUpdates {
		s.metaCache[k] = v
	}
	// 刷新所有当前存活进程的缓存时间戳，确保长期常驻进程不会在 LRU 淘汰时先于已退出短命容器被清除
	for k := range deltaAgg {
		if cm, ok := s.metaCache[k]; ok {
			cm.updatedAt = now
			s.metaCache[k] = cm
		}
	}
	if len(s.metaCache) > 256 {
		type kv struct {
			k     string
			alive bool
			t     time.Time
		}
		arr := make([]kv, 0, len(s.metaCache))
		for k, v := range s.metaCache {
			_, alive := deltaAgg[k]
			arr = append(arr, kv{k: k, alive: alive, t: v.updatedAt})
		}
		// 优先淘汰已退出进程，再按最久未更新顺序淘汰
		sort.Slice(arr, func(i, j int) bool {
			if arr[i].alive != arr[j].alive {
				return !arr[i].alive
			}
			return arr[i].t.Before(arr[j].t)
		})
		drop := len(s.metaCache) - 256
		for i := 0; i < drop; i++ {
			delete(s.metaCache, arr[i].k)
		}
	}
	s.last = snap
	s.mu.Unlock()

	deltas := make([]ProcDelta, 0, len(deltaAgg))
	for _, d := range deltaAgg {
		deltas = append(deltas, *d)
	}
	return snap, deltas
}

func writerScopeHint(target string) string {
	switch target {
	case "sysdisk", "datadisk", "mixed":
		return target
	default:
		return "unknown"
	}
}

func readProcIOBytes(path string) (writeBytes, cancelled uint64, err error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, 0, err
	}
	defer f.Close()

	var foundWriteBytes bool
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "write_bytes:") {
			v := strings.TrimSpace(strings.TrimPrefix(line, "write_bytes:"))
			writeBytes, err = strconv.ParseUint(v, 10, 64)
			if err != nil {
				return 0, 0, err
			}
			foundWriteBytes = true
		} else if strings.HasPrefix(line, "cancelled_write_bytes:") {
			v := strings.TrimSpace(strings.TrimPrefix(line, "cancelled_write_bytes:"))
			var perr error
			cancelled, perr = strconv.ParseUint(v, 10, 64)
			if perr != nil {
				return 0, 0, perr
			}
		}
	}
	if err := sc.Err(); err != nil {
		return 0, 0, err
	}
	if !foundWriteBytes {
		return 0, 0, errors.New("missing write_bytes counter")
	}
	return writeBytes, cancelled, nil
}

func readProcWriteBytes(path string) (uint64, error) {
	writeBytes, cancelled, err := readProcIOBytes(path)
	if err != nil {
		return 0, err
	}
	if writeBytes > cancelled {
		return writeBytes - cancelled, nil
	}
	return 0, nil
}

func readTrimmed(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func readCmdline(path, fallback string) string {
	b, err := os.ReadFile(path)
	if err != nil || len(b) == 0 {
		return fallback
	}
	parts := strings.Split(strings.TrimRight(string(b), "\x00"), "\x00")
	cleaned := make([]string, 0, len(parts))
	redactNext := false
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		// 逐参数在拼接空格前脱敏，防止含空格的密码/Token（如 --password "two words"）后半段泄露
		if redactNext {
			cleaned = append(cleaned, "***")
			redactNext = false
			continue
		}
		if cliSecretArgKeyRe.MatchString(p) || p == "-p" || p == "-a" {
			cleaned = append(cleaned, p)
			redactNext = true
			continue
		}
		if cliSecretArgEqRe.MatchString(p) {
			cleaned = append(cleaned, cliSecretArgEqRe.ReplaceAllString(p, "${1}***"))
			continue
		}
		cleaned = append(cleaned, sanitizeMountLabel(p))
	}
	if len(cleaned) == 0 {
		return fallback
	}
	s := sanitizeCmdline(strings.Join(cleaned, " "))
	if runes := []rune(s); len(runes) > 120 {
		s = string(runes[:117]) + "..."
	}
	return s
}

var (
	dockerHexRe  = regexp.MustCompile(`(?:docker[-/]|containerd[-/]|cri-containerd-|libpod-)([0-9a-f]{12,64})`)
	lxcRe        = regexp.MustCompile(`(?:/lxc(?:\.payload)?\.|lxc/)([a-zA-Z0-9_.-]+)`)
	systemdSvcRe = regexp.MustCompile(`([a-zA-Z0-9@_.-]+\.service)`)
)

func detectContainerOrService(cgroupPath, name, cmd string) (label, category string) {
	b, err := os.ReadFile(cgroupPath)
	if err == nil && len(b) > 0 {
		text := string(b)
		if m := dockerHexRe.FindStringSubmatch(text); len(m) >= 2 {
			return "容器 " + m[1][:12], "docker"
		}
		if m := lxcRe.FindStringSubmatch(text); len(m) >= 2 {
			return sanitizeMountLabel("LXC " + m[1]), "docker"
		}
		if m := systemdSvcRe.FindStringSubmatch(text); len(m) >= 2 {
			return sanitizeMountLabel(strings.TrimSuffix(m[1], ".service")), "system"
		}
		if strings.Contains(text, "docker") || strings.Contains(text, "containerd") || strings.Contains(text, "podman") || strings.Contains(text, "libpod") {
			return "容器环境", "docker"
		}
	}
	low := strings.ToLower(name + " " + cmd)
	if strings.Contains(low, "docker") || strings.Contains(low, "containerd") || strings.Contains(low, "podman") {
		return "Docker 引擎", "docker"
	}
	if strings.Contains(low, "journald") || strings.Contains(low, "rsyslog") || strings.Contains(low, "kworker") || strings.Contains(low, "jbd2") {
		return "系统服务", "system"
	}
	return "宿主机进程", "app"
}

// IsNoiseFile 判断路径是否属于不应作为落盘活跃文件展示的伪文件系统、内存管道或锁文件。
func IsNoiseFile(target string) bool {
	return target == "" ||
		!strings.HasPrefix(target, "/") ||
		strings.HasPrefix(target, "/dev/") ||
		strings.HasPrefix(target, "/proc/") ||
		strings.HasPrefix(target, "/sys/") ||
		strings.HasPrefix(target, "/run/") ||
		strings.HasPrefix(target, "/var/run/") ||
		strings.HasPrefix(target, "/usr/lib/") ||
		strings.HasPrefix(target, "/lib/") ||
		strings.HasSuffix(target, ".so") ||
		strings.Contains(target, ".so.") ||
		strings.HasSuffix(target, ".pid") ||
		strings.HasSuffix(target, ".lock") ||
		strings.Contains(target, ".lock/") ||
		strings.Contains(target, " (deleted)")
}

type procMountEntry struct {
	majMin     string
	mountPoint string
	fsType     string
	source     string
	superOpts  string
}

func parseProcMountInfoByID(path string) map[string]procMountEntry {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	out := make(map[string]procMountEntry)
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 16*1024), 512*1024)
	for sc.Scan() {
		line := sc.Text()
		sepIdx := strings.Index(line, " - ")
		if sepIdx < 0 {
			continue
		}
		left := strings.Fields(line[:sepIdx])
		right := strings.Fields(line[sepIdx+3:])
		if len(left) < 5 || len(right) < 2 {
			continue
		}
		superOpts := ""
		if len(right) >= 3 {
			superOpts = right[2]
		}
		out[left[0]] = procMountEntry{
			majMin:     left[2],
			mountPoint: unescapeMountPath(left[4]),
			fsType:     right[0],
			source:     right[1],
			superOpts:  superOpts,
		}
	}
	return out
}

func extractOverlayUpperdir(opts string) string {
	for _, part := range strings.Split(opts, ",") {
		if strings.HasPrefix(part, "upperdir=") {
			return unescapeMountPath(strings.TrimPrefix(part, "upperdir="))
		}
	}
	return ""
}

func isVirtualFS(fsType string) bool {
	switch fsType {
	case "tmpfs", "devtmpfs", "proc", "sysfs", "cgroup", "cgroup2", "mqueue", "hugetlbfs", "debugfs", "tracefs", "securityfs", "pstore", "bpf", "nsfs", "pipefs", "sockfs", "ramfs", "autofs", "fusectl", "fuse.lxcfs", "fuse.gvfsd-fuse", "fuse.portal", "fuse.snapfuse", "fuse.fuse-overlayfs", "fuse.overlay":
		return true
	}
	return false
}

func isUserNetOrFuseFS(fsType string) bool {
	if fsType == "" || isVirtualFS(fsType) {
		return false
	}
	switch fsType {
	case "nfs", "nfs4", "cifs", "smb3", "smbfs", "glusterfs", "ceph", "virtiofs", "9p", "fuse":
		return true
	}
	return strings.HasPrefix(fsType, "fuse.")
}

// inspectWritableFiles 检查进程的 /proc/<pid>/fd 与 fdinfo，筛选出以写模式（O_WRONLY / O_RDWR）打开的真实文件路径。
func inspectWritableFiles(pidDir string, limit int) []string {
	files, _, _, _ := inspectWritableFilesWithMountTargetCached(pidDir, 0, limit, nil, nil, nil)
	return files
}

// inspectWritableFilesWithMountTarget 在筛选可写打开文件的同时，校验进程 startTime 防 PID 复用，
// 并按 fdinfo 中的 mnt_id 查表 /proc/<pid>/mountinfo 解析真实底层块设备（免疫 Docker 容器内挂载路径重映射）。
func inspectWritableFilesWithMountTarget(pidDir string, expectedStartTime uint64, limit int, hostAllMounts map[string][]string, hostSysBases map[string]bool) ([]string, string, bool) {
	files, target, evidence, _ := inspectWritableFilesWithMountTargetCached(pidDir, expectedStartTime, limit, hostAllMounts, hostSysBases, nil)
	return files, target, evidence
}

func inspectWritableFilesWithMountTargetCached(pidDir string, expectedStartTime uint64, limit int, hostAllMounts map[string][]string, hostSysBases map[string]bool, mntInfoCache map[string]map[string]procMountEntry) ([]string, string, bool, string) {
	const maxInspectFDs = 512
	statPath := filepath.Join(pidDir, "stat")
	if expectedStartTime > 0 {
		if curStart := readProcStartTime(statPath); curStart == 0 || curStart != expectedStartTime {
			return nil, "", false, ""
		}
	}
	fdDir := filepath.Join(pidDir, "fd")
	entries, err := os.ReadDir(fdDir)
	if err != nil {
		return nil, "", false, ""
	}

	var procMounts map[string]procMountEntry
	mountsLoaded := false
	seen := make(map[string]bool)
	out := make([]string, 0, limit)
	var mntTarget, scope string
	var hasMntTarget bool

	for i, e := range entries {
		if i >= maxInspectFDs {
			break
		}
		fdName := e.Name()
		target, err := os.Readlink(filepath.Join(fdDir, fdName))
		if err != nil || IsNoiseFile(target) {
			continue
		}
		writable, mntID := parseFDInfo(filepath.Join(pidDir, "fdinfo", fdName))
		if !writable {
			continue
		}
		if mntID != "" && len(hostSysBases) > 0 {
			if !mountsLoaded {
				nsKey := ""
				if mntInfoCache != nil {
					if ns, nerr := os.Readlink(filepath.Join(pidDir, "ns/mnt")); nerr == nil && ns != "" {
						nsKey = ns
						if cached, ok := mntInfoCache[nsKey]; ok {
							procMounts = cached
							mountsLoaded = true
						}
					}
				}
				if !mountsLoaded {
					procMounts = parseProcMountInfoByID(filepath.Join(pidDir, "mountinfo"))
					mountsLoaded = true
					if mntInfoCache != nil && nsKey != "" && len(procMounts) > 0 {
						mntInfoCache[nsKey] = procMounts
					}
				}
			}
			if me, ok := procMounts[mntID]; ok {
				if isVirtualFS(me.fsType) {
					continue
				}
				var fdTgt string
				var directMount bool
				switch {
				case me.fsType == "zfs":
					directMount = me.source != ""
					if hostSysBases[parentDiskBase("zfs:"+me.source)] {
						fdTgt = "sysdisk"
					} else {
						fdTgt = "datadisk"
					}
				case isUserNetOrFuseFS(me.fsType):
					fdTgt = "datadisk"
				case me.fsType == "overlay":
					if upper := extractOverlayUpperdir(me.superOpts); upper != "" {
						fdTgt = classifyFilePathWithAllMountsOpts(upper, hostAllMounts, true)
					}
				case strings.HasPrefix(me.source, "/dev/"):
					dev := resolveMountDevName(me.source, me.majMin, me.fsType)
					if dev != "" && dev != "." && !strings.HasPrefix(dev, "loop") {
						directMount = stdBlockNameRe.MatchString(dev) || len(hostAllMounts[dev]) > 0
						if directMount {
							if hostSysBases[parentDiskBase(dev)] {
								fdTgt = "sysdisk"
							} else {
								fdTgt = "datadisk"
							}
						}
					}
				}
				if fdTgt != "" {
					mntTarget = mergeWriterTarget(mntTarget, fdTgt)
					hasMntTarget = true
					if directMount {
						scope = mergeWriterTarget(scope, fdTgt)
					}
				}
			}
		}
		clean := sanitizeMountLabel(target)
		if len(out) >= limit || seen[clean] {
			continue
		}
		seen[clean] = true
		out = append(out, clean)
	}
	if expectedStartTime > 0 {
		if curStart := readProcStartTime(statPath); curStart == 0 || curStart != expectedStartTime {
			return nil, "", false, ""
		}
	}
	return out, mntTarget, hasMntTarget, scope
}

func isFDWritable(fdinfoPath string) bool {
	ok, _ := parseFDInfo(fdinfoPath)
	return ok
}

func parseFDInfo(fdinfoPath string) (writable bool, mntID string) {
	f, err := os.Open(fdinfoPath)
	if err != nil {
		return false, ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	gotFlags := false
	gotMnt := false
	for sc.Scan() {
		line := sc.Text()
		if !gotFlags && strings.HasPrefix(line, "flags:") {
			gotFlags = true
			raw := strings.TrimSpace(strings.TrimPrefix(line, "flags:"))
			flags, err := strconv.ParseUint(raw, 8, 64)
			if err != nil {
				return false, ""
			}
			// Linux open flags 最低两位：0=O_RDONLY, 1=O_WRONLY, 2=O_RDWR
			mode := flags & 0x3
			writable = mode == 1 || mode == 2
			if !writable {
				return false, ""
			}
		} else if !gotMnt && strings.HasPrefix(line, "mnt_id:") {
			gotMnt = true
			mntID = strings.TrimSpace(strings.TrimPrefix(line, "mnt_id:"))
		}
		if gotFlags && gotMnt {
			break
		}
	}
	return writable, mntID
}

var (
	dataPoolPathRe   = regexp.MustCompile(`(?i)^/(?:data_[a-z]\d*|tmp/zfsv\d|vol\d+|volume\d+|mnt/|share/|zpool|pool|storage|data/udata)`)
	sysDiskPathRe    = regexp.MustCompile(`(?i)^/(?:zspace|overlay|logs(?:/|$)|var/log|var/lib/docker|var/lib/containerd|var/cache|var/tmp|etc/|boot/|root/|usr/|tmp/transcode)`)
	cmdDataPoolToken = regexp.MustCompile(`(?i)(?:^|[\s=:/'"])/(?:data_[a-z]\d*|tmp/zfsv\d|vol\d+|volume\d+|mnt/|share/|data/udata)`)
	partDigitBaseRe  = regexp.MustCompile(`^((?:mmcblk|nvme\d+n)\d+)p\d+$`)
	partLetterBaseRe = regexp.MustCompile(`^((?:sd|vd|hd|xvd)[a-z]{1,2})\d+$`)
	// 兼容 Linux 15 字符 TASK_COMM_LEN 截断（如 jbd2/nvme0n1p4-8 被内核截断为 jbd2/nvme0n1p4- 或 jbd2/nvme0n1p12）
	jbd2DevRe = regexp.MustCompile(`^jbd2/([a-z0-9_.-]+?)(?:-\d*)?$`)
)

func parentDiskBase(dev string) string {
	dev = strings.TrimSpace(dev)
	if strings.HasPrefix(dev, "zfs:") {
		rest := strings.TrimPrefix(dev, "zfs:")
		if idx := strings.IndexByte(rest, '/'); idx > 0 {
			rest = rest[:idx]
		}
		return "zfs:" + rest
	}
	if strings.HasPrefix(dev, "netfs:") {
		return dev
	}
	dev = filepath.Base(dev)
	if m := partDigitBaseRe.FindStringSubmatch(dev); len(m) == 2 {
		return m[1]
	}
	if m := partLetterBaseRe.FindStringSubmatch(dev); len(m) == 2 {
		return m[1]
	}
	return dev
}

func toAllMounts(mounts map[string]string) map[string][]string {
	if len(mounts) == 0 {
		return nil
	}
	out := make(map[string][]string, len(mounts))
	for dev, mp := range mounts {
		if mp != "" {
			out[dev] = []string{mp}
		}
	}
	return out
}

func inferSystemDiskBasesAll(allMounts map[string][]string) map[string]bool {
	if len(allMounts) == 0 {
		return nil
	}
	bases := make(map[string]bool)
	for dev, mps := range allMounts {
		if strings.HasPrefix(dev, "netfs:") {
			continue
		}
		base := parentDiskBase(dev)
		if strings.HasPrefix(base, "mmcblk") {
			bases[base] = true
			continue
		}
		for _, mp := range mps {
			switch mp {
			case "/", "/boot", "/boot/efi", "/overlay", "/zspace", "/zspace/applications/logs", "/logs":
				bases[base] = true
			}
		}
	}
	return bases
}

// ClassifyFilePath 判断文件路径落在系统盘（eMMC）还是用户硬盘/存储池（静态规则）。
func ClassifyFilePath(path string) string {
	p := strings.TrimSpace(path)
	if p == "" {
		return ""
	}
	if dataPoolPathRe.MatchString(p) {
		return "datadisk"
	}
	if sysDiskPathRe.MatchString(p) {
		return "sysdisk"
	}
	return ""
}

// ClassifyFilePathWithMounts 优先按真实内核 mountinfo 最长前缀匹配文件所在块设备归属。
func ClassifyFilePathWithMounts(path string, mounts map[string]string) string {
	return ClassifyFilePathWithAllMounts(path, toAllMounts(mounts))
}

// ClassifyFilePathWithAllMounts 遍历每个块设备的全部挂载点（不丢失 bind mount、ZFS 数据池、网络存储或 / 根挂载），
// 按最长前缀匹配精准判定落盘设备属于系统盘还是用户硬盘。
func ClassifyFilePathWithAllMounts(path string, allMounts map[string][]string) string {
	return classifyFilePathWithAllMountsOpts(path, allMounts, true)
}

func classifyFilePathWithAllMountsOpts(path string, allMounts map[string][]string, allowRootFallback bool) string {
	p := strings.TrimSpace(path)
	if p == "" {
		return ""
	}
	if len(allMounts) > 0 {
		sysBases := inferSystemDiskBasesAll(allMounts)
		bestDev := ""
		bestLen := 0
		rootDev := ""
		for dev, mps := range allMounts {
			for _, mp := range mps {
				if mp == "" {
					continue
				}
				if mp == "/" {
					rootDev = dev
					continue
				}
				cleanMP := strings.TrimRight(mp, "/")
				if cleanMP == "" {
					continue
				}
				if p == cleanMP || strings.HasPrefix(p, cleanMP+"/") {
					if len(cleanMP) > bestLen {
						bestLen = len(cleanMP)
						bestDev = dev
					}
				}
			}
		}
		if bestDev != "" && len(sysBases) > 0 {
			if strings.HasPrefix(bestDev, "netfs:") {
				return "datadisk"
			}
			if sysBases[parentDiskBase(bestDev)] {
				return "sysdisk"
			}
			return "datadisk"
		}
		// 仅对明确处于宿主机命名空间的路径启用 / 根挂载兜底，防止把容器内路径（如 /downloads/a.mkv）误判为宿主机系统盘
		if allowRootFallback && rootDev != "" && len(sysBases) > 0 && sysBases[parentDiskBase(rootDev)] &&
			!dataPoolPathRe.MatchString(p) &&
			!strings.HasPrefix(p, "/tmp/") && p != "/tmp" &&
			!strings.HasPrefix(p, "/run/") && !strings.HasPrefix(p, "/dev/") &&
			!strings.HasPrefix(p, "/proc/") && !strings.HasPrefix(p, "/sys/") {
			return "sysdisk"
		}
	}
	return ClassifyFilePath(p)
}

func mergeWriterTarget(a, b string) string {
	if a == "" || a == "other" {
		return b
	}
	if b == "" || b == "other" || a == b {
		return a
	}
	if a == "mixed" || b == "mixed" {
		return "mixed"
	}
	return "mixed"
}

// ClassifyWriterTarget 综合活跃写入文件挂载点与进程特征，将写入进程归类为：
//
//	"sysdisk"  主写系统盘/eMMC
//	"datadisk" 主写用户硬盘/存储池（不直接磨损 eMMC）
//	"mixed"    同时写入系统盘与用户硬盘
//	"other"    暂无法判定落盘位置
func ClassifyWriterTarget(name, cmd, container string, activeFiles []string) string {
	t, _ := ClassifyWriterTargetDetailed(name, cmd, container, activeFiles, nil)
	return t
}

// ClassifyWriterTargetWithMounts 在 ClassifyWriterTarget 基础上结合单映射挂载表判定归属。
func ClassifyWriterTargetWithMounts(name, cmd, container string, activeFiles []string, mounts map[string]string) string {
	t, _ := ClassifyWriterTargetDetailed(name, cmd, container, activeFiles, toAllMounts(mounts))
	return t
}

// ClassifyWriterTargetWithAllMounts 在 ClassifyWriterTarget 基础上结合完整全量挂载表判定归属。
func ClassifyWriterTargetWithAllMounts(name, cmd, container string, activeFiles []string, allMounts map[string][]string) string {
	t, _ := ClassifyWriterTargetDetailed(name, cmd, container, activeFiles, allMounts)
	return t
}

// ClassifyWriterTargetDetailed 返回归属目标及是否基于真实活跃文件 / jbd2 块设备证据（hasFileEvidence=true 时可覆盖启动期纯启发式猜测）。
func ClassifyWriterTargetDetailed(name, cmd, container string, activeFiles []string, allMounts map[string][]string) (target string, hasFileEvidence bool) {
	return classifyWriterTargetDetailedOpts(name, cmd, container, activeFiles, allMounts, true)
}

// ClassifyWriterTargetForReconcile 用于重启后复算持久化 writers_daily 记录：
// 1）对容器进程（Docker/Podman）不根据容器内部 ActiveFiles 覆盖已由 mnt_id 确认的落盘目标；
// 2）对宿主机进程禁用 / 根挂载兜底，仅按明确挂载点与块设备证据纠偏。
func ClassifyWriterTargetForReconcile(name, cmd, container string, activeFiles []string, allMounts map[string][]string) (target string, hasFileEvidence bool) {
	if isContainerProcessTag(container) {
		return "", false
	}
	return classifyWriterTargetDetailedOpts(name, cmd, container, activeFiles, allMounts, false)
}

func isContainerProcessTag(container string) bool {
	c := strings.TrimSpace(container)
	if c == "" {
		return false
	}
	low := strings.ToLower(c)
	// 宿主机守护进程（含 Docker 引擎本身、系统服务及 systemd 宿主机服务）均位于宿主机挂载命名空间，绝不误判为容器进程
	if low == "docker 引擎" || low == "宿主机进程" || low == "系统服务" || low == "host" || low == "nas-service" {
		return false
	}
	return strings.HasPrefix(c, "容器") ||
		strings.HasPrefix(low, "lxc ") ||
		strings.HasPrefix(low, "docker 容器") ||
		strings.HasPrefix(low, "container ") ||
		strings.HasPrefix(low, "podman ")
}

func classifyWriterTargetDetailedOpts(name, cmd, container string, activeFiles []string, allMounts map[string][]string, allowHostRootFallback bool) (target string, hasFileEvidence bool) {
	lowName := strings.ToLower(strings.TrimSpace(name))
	// jbd2/<dev>-<n> 内核日志线程直接绑定具体块设备，按块设备名精准归属（兼容 15 字符截断）
	if m := jbd2DevRe.FindStringSubmatch(lowName); len(m) == 2 {
		dev := m[1]
		sysBases := inferSystemDiskBasesAll(allMounts)
		if len(sysBases) > 0 {
			if sysBases[parentDiskBase(dev)] {
				return "sysdisk", true
			}
			return "datadisk", true
		}
		return "unknown", false
	}

	// 容器进程（Docker/Podman）的 ActiveFiles 为容器挂载命名空间路径，绝不套用宿主机 / 根挂载兜底
	useRootFallback := allowHostRootFallback && !isContainerProcessTag(container)
	var hasSys, hasData bool
	for _, fp := range activeFiles {
		switch classifyFilePathWithAllMountsOpts(fp, allMounts, useRootFallback) {
		case "sysdisk":
			hasSys = true
		case "datadisk":
			hasData = true
		}
	}
	if hasSys && hasData {
		return "mixed", true
	}
	if hasSys {
		return "sysdisk", true
	}
	if hasData {
		return "datadisk", true
	}

	lowCmd := strings.ToLower(cmd)
	// 1. 典型用户数据盘/存储池/下载/网盘/媒体/共享进程优先按业务角色归类，避免因二进制安装目录位于 /zspace/applications/... 被误判为系统盘
	for _, kw := range []string{"zfsv3", "qemu", "qbittorrent", "transmission", "aria2", "emby", "jellyfin", "plex", "smbd", "nmbd", "nfsd", "clouddrive", "xunlei", "syncthing", "baidunas", "p2pclient", "webdav", "minio", "emmcguard"} {
		if strings.Contains(lowName, kw) {
			return "datadisk", false
		}
	}
	// 2. 命令行参数明确指向系统盘/日志/容器引擎目录（剥离 argv[0] 可执行文件路径，避免仅因程序安装在 /zspace/applications/ 下误判）
	cmdArgs := lowCmd
	if sp := strings.IndexAny(lowCmd, " \t"); sp >= 0 {
		cmdArgs = lowCmd[sp+1:]
	} else {
		cmdArgs = ""
	}
	hasSysZSpace := strings.Contains(cmdArgs, "/zspace") ||
		strings.Contains(lowCmd, "/zspace/applications/logs") ||
		strings.Contains(lowCmd, "/zspace/system/")
	if hasSysZSpace && strings.Contains(cmdArgs, "/zspace/zsrp") && ClassifyFilePathWithAllMounts("/zspace/zsrp/x", allMounts) == "datadisk" {
		stripped := strings.ReplaceAll(cmdArgs, "/zspace/zsrp", "")
		hasSysZSpace = strings.Contains(stripped, "/zspace")
	}
	if hasSysZSpace ||
		strings.Contains(lowCmd, "/var/log") ||
		strings.Contains(lowCmd, "/var/lib/docker") ||
		strings.Contains(lowCmd, "/var/lib/containerd") ||
		strings.Contains(lowCmd, "/overlay") ||
		strings.Contains(lowCmd, "/logs/") {
		return "sysdisk", false
	}
	// 3. 命令行已明确指向用户存储池或虚拟机镜像（锚定路径边界）
	if cmdDataPoolToken.MatchString(lowCmd) ||
		strings.Contains(lowCmd, ".qcow2") ||
		strings.Contains(lowCmd, ".vmdk") ||
		strings.Contains(lowCmd, "--pool=") {
		return "datadisk", false
	}
	// 4. 典型系统服务/日志/系统元数据守护进程
	for _, kw := range []string{"zfilev2", "zalbumv2", "zphotoipc", "zmusicv2", "zdocker", "zsvirt", "zfirewall", "zbasic", "logbeat", "journald", "rsyslog", "dockerd", "containerd", "jbd2", "systemd"} {
		if strings.Contains(lowName, kw) {
			return "sysdisk", false
		}
	}
	return "other", false
}

// DemoSnapshot 生成贴近真实 NAS 环境的演示写入排行、挂载点翻译与活跃写入文件路径。
func DemoSnapshot() Snapshot {
	now := time.Now()
	phase := float64(now.Unix()) / 8.0
	wave := func(base, amp, shift float64) float64 {
		v := base + amp*math.Sin(phase+shift)
		if v < 0 {
			return 0
		}
		return math.Round(v*10) / 10
	}

	return Snapshot{
		GeneratedAt: now,
		Available:   true,
		Demo:        true,
		Mounts: map[string]string{
			"mmcblk0p1（演示数据）": "/boot",
			"mmcblk0p2（演示数据）": "/boot/efi",
			"mmcblk0p3（演示数据）": "/overlay",
			"mmcblk0p4（演示数据）": "/zspace",
			"mmcblk0p5（演示数据）": "/zspace/applications/logs",
			"mmcblk0p6（演示数据）": "/recovery",
			"mmcblk1p3（演示数据）": "/overlay",
			"mmcblk1p4（演示数据）": "/zspace",
			"mmcblk1p5（演示数据）": "/zspace/applications/logs",
			"sda5（演示数据）":      "/overlay",
			"sda6（演示数据）":      "/zspace",
			"sda7（演示数据）":      "/zspace/applications/logs",
		},
		Writers: []WriterProc{
			{
				PID:              1428,
				Name:             "zfsv3",
				Command:          "/usr/bin/zfsv3 --pool=/data_n002",
				Container:        "nas-service",
				Category:         "system",
				Target:           "datadisk",
				WriteBytesPerSec: wave(1_680_000, 320_000, 0.2),
				TotalWriteBytes:  632_880_000_000,
				ActiveFiles: []string{
					"/data_n002/data/udata/real/***/Docker/emby/data/displaypreferences.db-wal",
					"/data_n002/data/udata/real/***/Docker/CloudDrive/Config/dir_cache.sqlite",
				},
			},
			{
				PID:              3192,
				Name:             "qemu-system-x86",
				Command:          "qemu-system-x86_64 -drive file=/data_n002/virt/vms/fnOS-vda.qcow2",
				Container:        "宿主机进程",
				Category:         "app",
				Target:           "datadisk",
				WriteBytesPerSec: wave(580_000, 140_000, 1.3),
				TotalWriteBytes:  264_430_000_000,
				ActiveFiles: []string{
					"/data_n002/data/udata/real/virt/vms/fnOS-vda.qcow2",
					"/data_n002/data/udata/real/virt/vms/fnOS-vdb.qcow2",
				},
			},
			{
				PID:              5412,
				Name:             "qbittorrent-nox",
				Command:          "/usr/bin/qbittorrent-nox --save-path=/data_n002/PT",
				Container:        "容器 5e10b7d42c98",
				Category:         "docker",
				Target:           "datadisk",
				WriteBytesPerSec: wave(195_000, 62_000, 2.0),
				TotalWriteBytes:  142_600_000_000,
				ActiveFiles: []string{
					"/data_n002/PT/downloads/demo-movie.mkv",
				},
			},
			{
				PID:              412,
				Name:             "zfilev2",
				Command:          "/zspace/applications/services/zfilev2/zfilev2",
				Container:        "系统服务",
				Category:         "system",
				Target:           "sysdisk",
				WriteBytesPerSec: wave(18_400, 5_200, 2.4),
				TotalWriteBytes:  11_170_000_000,
				ActiveFiles: []string{
					"/zspace/applications/logs/zfilev2/zfilev2.log",
					"/zspace/system/db/event.db-wal",
				},
			},
			{
				PID:              5084,
				Name:             "zdocker",
				Command:          "/usr/bin/dockerd -H fd://",
				Container:        "Docker 引擎",
				Category:         "docker",
				Target:           "sysdisk",
				WriteBytesPerSec: wave(8_600, 2_800, 3.1),
				TotalWriteBytes:  4_260_000_000,
				ActiveFiles: []string{
					"/zspace/applications/logs/zdocker/docker_events.log",
				},
			},
			{
				PID:              1980,
				Name:             "zalbumv2",
				Command:          "/zspace/applications/services/zalbumv2/indexer",
				Container:        "系统服务",
				Category:         "system",
				Target:           "sysdisk",
				WriteBytesPerSec: wave(4_200, 1_500, 4.0),
				TotalWriteBytes:  2_910_000_000,
				ActiveFiles: []string{
					"/zspace/applications/services/zalbumv2/pgvector.wal",
				},
			},
			{
				PID:              688,
				Name:             "systemd-journald",
				Command:          "/lib/systemd/systemd-journald",
				Container:        "系统日志",
				Category:         "system",
				Target:           "sysdisk",
				WriteBytesPerSec: wave(1_650, 520, 4.6),
				TotalWriteBytes:  960_000_000,
				ActiveFiles: []string{
					"/var/log/journal/system.journal",
				},
			},
			{
				PID:              6210,
				Name:             "emmcguard",
				Command:          "/usr/bin/emmcguard -data /data",
				Container:        "容器 21d9f0a871bc",
				Category:         "docker",
				Target:           "datadisk",
				WriteBytesPerSec: wave(42, 18, 5.2),
				TotalWriteBytes:  18_400_000,
			},
		},
	}
}
