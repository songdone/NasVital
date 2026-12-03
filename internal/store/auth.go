package store

import (
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	authPBKDF2Iter    = 210000
	authSaltBytes     = 16
	authHashBytes     = 32
	authSecretLen     = 32
	authManagedMarker = ".auth_managed"
	maxRevokedJTIs    = 256
)

var (
	ErrAuthAlreadyInitialized = errors.New("账号已初始化，请使用登录或设置页修改")
	ErrAuthInvalidCredentials = errors.New("用户名或密码不正确")
	ErrAuthInvalidUsername    = errors.New("用户名需为 1~32 个可见字符")
	ErrAuthInvalidPassword    = errors.New("密码需为 8~128 位，且至少包含字母和数字（无需强制特殊符号）")
	ErrAuthWeakPassword       = errors.New("该密码过于常见、包含用户名或连续简单序列，公网反代风险较高，请换一个更专属的组合")
	ErrAuthNoPasswordSet      = errors.New("尚未设置账号密码，请先填写用户名与密码")
)

var commonWeakPasswords = map[string]struct{}{
	"12345678":    {},
	"123456789":   {},
	"1234567890":  {},
	"87654321":    {},
	"88888888":    {},
	"66666666":    {},
	"00000000":    {},
	"11111111":    {},
	"12341234":    {},
	"abc12345":    {},
	"abc123456":   {},
	"a1234567":    {},
	"a12345678":   {},
	"admin123":    {},
	"admin1234":   {},
	"admin12345":  {},
	"admin888":    {},
	"admin2025":   {},
	"admin2026":   {},
	"root1234":    {},
	"root123456":  {},
	"password":    {},
	"password1":   {},
	"password123": {},
	"pass1234":    {},
	"pass123456":  {},
	"qwerty12":    {},
	"qwerty123":   {},
	"qwe12345":    {},
	"qwe123456":   {},
	"nas12345":    {},
	"nas123456":   {},
	"zspace123":   {},
	"zspace2026":  {},
	"nasvital123": {},
	"iloveyou":    {},
	"welcome1":    {},
}

var weakSequentialPatterns = []string{
	"01234", "12345", "23456", "34567", "45678", "56789",
	"98765", "87654", "76543", "65432", "54321", "43210",
	"abcde", "bcdef", "qwert", "asdfg", "zxcvb",
}

var resetSentinelLowerNames = map[string]struct{}{
	"reset_password":     {},
	"reset_password.txt": {},
	"reset-password":     {},
	"reset-password.txt": {},
}

// AuthAuditEvent 记录近期关键登录与安全变更事件（仅保留最近 12 条，存于本地 /data/auth.json）。
type AuthAuditEvent struct {
	Time   time.Time `json:"time"`
	IP     string    `json:"ip"`
	Agent  string    `json:"agent,omitempty"`
	Action string    `json:"action"` // login_ok | login_fail | login_locked | setup | config_change | revoke_all | reset
	OK     bool      `json:"ok"`
	Detail string    `json:"detail,omitempty"`
}

// AuthConfig 持久化在 /data/auth.json（0600 权限），仅存 PBKDF2 哈希与随机签名密钥，绝不明文落盘密码。
type AuthConfig struct {
	Enabled      bool             `json:"enabled"`
	Initialized  bool             `json:"initialized"`
	Username     string           `json:"username"`
	PasswordSalt string           `json:"password_salt,omitempty"`
	PasswordHash string           `json:"password_hash,omitempty"`
	SecretKey    string           `json:"secret_key,omitempty"`
	TokenVersion int              `json:"token_version"`
	UpdatedAt    time.Time        `json:"updated_at"`
	AuditLog     []AuthAuditEvent `json:"audit_log,omitempty"`
	RevokedJTIs  map[string]int64 `json:"revoked_jtis,omitempty"`
}

// AuthStatus 是对外安全返回的状态摘要（不暴露哈希或密钥；未登录时不暴露用户名与日志）。
type AuthStatus struct {
	Initialized    bool             `json:"initialized"`
	Enabled        bool             `json:"enabled"`
	HasPassword    bool             `json:"has_password"`
	Username       string           `json:"username,omitempty"`
	ResetTriggered bool             `json:"reset_triggered,omitempty"`
	AuditLog       []AuthAuditEvent `json:"audit_log,omitempty"`
	RecentFail24h  int              `json:"recent_fail_24h,omitempty"`
}

type sessionPayload struct {
	U   string `json:"u"`
	V   int    `json:"v"`
	Exp int64  `json:"exp"`
	Iat int64  `json:"iat"`
	JTI string `json:"jti,omitempty"`
	Rem bool   `json:"rem,omitempty"`
}

// AuthStore 管理面板登录认证状态、密码哈希与会话签名校验。
type AuthStore struct {
	mu                   sync.RWMutex
	dataDir              string
	path                 string
	markerPath           string
	bootAt               time.Time
	cur                  AuthConfig
	persistedOK          bool
	revokedJTI           map[string]int64
	lastAuditFlush       time.Time
	lastExtCheck         atomic.Int64
	unremovableSentinels map[string]int64
}

// OpenAuth 加载或初始化 /data/auth.json。
// - 若 forceReset 为 true（如 EMMCGUARD_RESET_AUTH=true），强制清空密码并回到首次设置模式；
// - 若目录内存在 RESET_PASSWORD 哨兵文件（或空文件夹），同样清空密码并自动删除哨兵；
// - 若为全新部署（无 auth.json 且无 .auth_managed 且无旧版数据文件），立即持久化 Initialized=false 与 .auth_managed，防止重启绕过首登建号；
// - 若为老版本升级（无 auth.json 且无 .auth_managed 但存在旧版数据文件），平滑进入 Initialized=true, Enabled=false 并落盘 .auth_managed；
// - 若已存在 .auth_managed 但管理员删除了 auth.json 后重启容器，明确回到 Initialized=false（首次建号模式）而非关闭认证。
func OpenAuth(dataDir string, forceReset bool) (*AuthStore, error) {
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, fmt.Errorf("创建认证数据目录失败：%w", err)
	}
	as := &AuthStore{
		dataDir:              dataDir,
		path:                 filepath.Join(dataDir, "auth.json"),
		markerPath:           filepath.Join(dataDir, authManagedMarker),
		bootAt:               time.Now(),
		revokedJTI:           make(map[string]int64),
		unremovableSentinels: make(map[string]int64),
		cur: AuthConfig{
			TokenVersion: 1,
		},
	}

	_, markerErr := os.Stat(as.markerPath)
	wasManaged := markerErr == nil

	if forceReset {
		as.removeSentinelsLocked()
		if err := as.resetToSetupLocked("启动参数 EMMCGUARD_RESET_AUTH=true"); err != nil {
			return nil, err
		}
		as.ensureManagedMarkerLocked()
		return as, nil
	}

	b, err := os.ReadFile(as.path)
	if err == nil && len(b) > 0 {
		var loaded AuthConfig
		if jErr := json.Unmarshal(b, &loaded); jErr == nil {
			// 严禁 fail-open：若 auth.json 声称已开启密码防护但缺失用户名或哈希/盐，按损坏备份并回到首次建号模式
			if loaded.Enabled && (loaded.Username == "" || loaded.PasswordHash == "" || loaded.PasswordSalt == "") {
				backupCorruptFile(as.path)
				as.cur = AuthConfig{
					SecretKey:    randomHex(authSecretLen),
					TokenVersion: 1,
				}
				if sErr := as.saveLocked(as.cur); sErr != nil {
					return nil, sErr
				}
			} else {
				needRepairSave := false
				if loaded.TokenVersion < 1 {
					loaded.TokenVersion = 1
					needRepairSave = true
				}
				if loaded.SecretKey == "" {
					loaded.SecretKey = randomHex(authSecretLen)
					needRepairSave = true
				}
				nowUnix := time.Now().UTC().Unix()
				if len(loaded.RevokedJTIs) > 0 {
					pruned := make(map[string]int64, len(loaded.RevokedJTIs))
					for k, exp := range loaded.RevokedJTIs {
						if k != "" && exp > nowUnix {
							pruned[k] = exp
							as.revokedJTI[k] = exp
						}
					}
					if len(pruned) != len(loaded.RevokedJTIs) {
						needRepairSave = true
					}
					if len(pruned) > 0 {
						loaded.RevokedJTIs = pruned
					} else {
						loaded.RevokedJTIs = nil
					}
				}
				as.cur = loaded
				as.persistedOK = true
				if needRepairSave {
					if sErr := as.saveLocked(as.cur); sErr != nil {
						return nil, sErr
					}
				}
			}
		} else {
			backupCorruptFile(as.path)
			as.cur = AuthConfig{
				SecretKey:    randomHex(authSecretLen),
				TokenVersion: 1,
			}
			if sErr := as.saveLocked(as.cur); sErr != nil {
				return nil, sErr
			}
		}
	} else if err == nil && len(b) == 0 {
		// 0 字节损坏文件同样视为异常，回到首次建号模式而非放行免密
		backupCorruptFile(as.path)
		as.cur = AuthConfig{
			SecretKey:    randomHex(authSecretLen),
			TokenVersion: 1,
		}
		if sErr := as.saveLocked(as.cur); sErr != nil {
			return nil, sErr
		}
	} else if !os.IsNotExist(err) {
		return nil, fmt.Errorf("读取 %s 失败：%w", as.path, err)
	} else {
		as.cur.SecretKey = randomHex(authSecretLen)
		// 仅在首次升级自 v0.4.0 及之前版本（无 .auth_managed 且存在旧版数据文件）时保留免密局域网兼容；
		// 若已有 .auth_managed（说明删了 auth.json 重启）或为全新目录，必须强制进入首次建号模式。
		if !wasManaged && hasLegacyDataFiles(dataDir) {
			as.cur.Initialized = true
			as.cur.Enabled = false
		}
		if sErr := as.saveLocked(as.cur); sErr != nil {
			return nil, sErr
		}
	}

	as.ensureManagedMarkerLocked()

	if triggered := as.checkResetSentinelLocked(); triggered {
		return as, nil
	}
	return as, nil
}

func (as *AuthStore) ensureManagedMarkerLocked() {
	if _, err := os.Stat(as.markerPath); err == nil {
		return
	}
	_ = atomicWriteFile(as.markerPath, []byte("v0.4.1\n"), 0o600)
}

func hasLegacyDataFiles(dataDir string) bool {
	for _, name := range []string{
		"consent.json",
		"settings.json",
		"history.jsonl",
		"daily_io.json",
		"writers_daily.json",
		"disk_smart_daily.json",
	} {
		if info, err := os.Stat(filepath.Join(dataDir, name)); err == nil && !info.IsDir() {
			return true
		}
	}
	return false
}

func randomHex(n int) string {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		sum := sha256.Sum256([]byte(fmt.Sprintf("%d", time.Now().UnixNano())))
		return hex.EncodeToString(sum[:])
	}
	return hex.EncodeToString(buf)
}

func randomTokenID() string {
	buf := make([]byte, 12)
	if _, err := rand.Read(buf); err != nil {
		sum := sha256.Sum256([]byte(fmt.Sprintf("jti-%d", time.Now().UnixNano())))
		return base64.RawURLEncoding.EncodeToString(sum[:12])
	}
	return base64.RawURLEncoding.EncodeToString(buf)
}

func validateUsername(raw string) (string, error) {
	u := strings.TrimSpace(raw)
	n := utf8.RuneCountInString(u)
	if n < 1 || n > 32 {
		return "", ErrAuthInvalidUsername
	}
	for _, r := range u {
		if unicode.IsControl(r) {
			return "", ErrAuthInvalidUsername
		}
	}
	return u, nil
}

func validatePassword(username, pw string) error {
	n := utf8.RuneCountInString(pw)
	if n < 8 || len(pw) > 128 {
		return ErrAuthInvalidPassword
	}
	lower := strings.ToLower(strings.TrimSpace(pw))
	if u := strings.ToLower(strings.TrimSpace(username)); u != "" {
		if lower == u || (utf8.RuneCountInString(u) >= 3 && strings.Contains(lower, u)) {
			return ErrAuthWeakPassword
		}
	}
	if _, weak := commonWeakPasswords[lower]; weak {
		return ErrAuthWeakPassword
	}
	// 短于 12 位时拦截 5 位及以上连续键盘/数字顺子（如 12345、qwert）
	if n < 12 {
		for _, seq := range weakSequentialPatterns {
			if strings.Contains(lower, seq) {
				return ErrAuthWeakPassword
			}
		}
	}
	// 统计不同字符与字符种类，拦截全重复字符或单一种类字符
	distinct := make(map[rune]struct{}, n)
	hasLetter, hasDigit, hasOther := false, false, false
	for _, r := range pw {
		distinct[r] = struct{}{}
		switch {
		case unicode.IsLetter(r):
			hasLetter = true
		case unicode.IsDigit(r):
			hasDigit = true
		default:
			hasOther = true
		}
	}
	if len(distinct) < 4 {
		return ErrAuthWeakPassword
	}
	kinds := 0
	if hasLetter {
		kinds++
	}
	if hasDigit {
		kinds++
	}
	if hasOther {
		kinds++
	}
	// 8~11 位需至少包含两种字符（如字母+数字，不强制特殊符号）；12 位以上仍需至少两种字符
	if kinds < 2 {
		return ErrAuthInvalidPassword
	}
	return nil
}

func hashPassword(pw string, saltHex string) (string, error) {
	salt, err := hex.DecodeString(saltHex)
	if err != nil || len(salt) == 0 {
		return "", errors.New("无效盐值")
	}
	dk, err := pbkdf2.Key(sha256.New, pw, salt, authPBKDF2Iter, authHashBytes)
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(dk), nil
}

func verifyPasswordHash(pw, saltHex, expectedHashHex string) bool {
	if saltHex == "" || expectedHashHex == "" {
		return false
	}
	gotHex, err := hashPassword(pw, saltHex)
	if err != nil {
		return false
	}
	got, err1 := hex.DecodeString(gotHex)
	exp, err2 := hex.DecodeString(expectedHashHex)
	if err1 != nil || err2 != nil || len(got) != len(exp) {
		return false
	}
	return subtle.ConstantTimeCompare(got, exp) == 1
}

func prependAudit(existing []AuthAuditEvent, ev AuthAuditEvent) []AuthAuditEvent {
	logs := make([]AuthAuditEvent, 0, 12)
	logs = append(logs, ev)
	for i := 0; i < len(existing) && len(logs) < 12; i++ {
		logs = append(logs, existing[i])
	}
	return logs
}

func (as *AuthStore) saveLocked(next AuthConfig) error {
	if next.SecretKey == "" {
		next.SecretKey = randomHex(authSecretLen)
	}
	if next.TokenVersion < 1 {
		next.TokenVersion = 1
	}
	next.UpdatedAt = time.Now().UTC()
	b, err := json.MarshalIndent(next, "", "  ")
	if err != nil {
		return err
	}
	if err := atomicWriteFile(as.path, b, 0o600); err != nil {
		return err
	}
	as.cur = next
	as.persistedOK = true
	return nil
}

// removeSentinelsLocked 扫描 /data 下的密码重置标记（不区分大小写，同时支持空文件与空文件夹）。
// 仅当标记成功删除（或已不存在）时才返回命中名称，防止权限受限时陷入无限清空密码死循环。
func (as *AuthStore) removeSentinelsLocked() string {
	entries, err := os.ReadDir(as.dataDir)
	if err != nil {
		return ""
	}
	found := ""
	seenNames := make(map[string]struct{})
	for _, entry := range entries {
		name := entry.Name()
		lower := strings.ToLower(name)
		if _, ok := resetSentinelLowerNames[lower]; !ok {
			continue
		}
		seenNames[name] = struct{}{}
		p := filepath.Join(as.dataDir, name)
		var modUnix int64
		if info, sErr := entry.Info(); sErr == nil {
			modUnix = info.ModTime().UnixNano()
		}
		if rmErr := os.Remove(p); rmErr == nil || os.IsNotExist(rmErr) {
			delete(as.unremovableSentinels, name)
			if found == "" {
				found = name
			}
		} else {
			if prev, exists := as.unremovableSentinels[name]; !exists || prev != modUnix {
				as.unremovableSentinels[name] = modUnix
				log.Printf("警告：检测到密码重置标记 %s 但无法自动删除（可能是非空目录或权限受限，请手动移除后再重设密码）：%v", name, rmErr)
			}
		}
	}
	for name := range as.unremovableSentinels {
		if _, ok := seenNames[name]; !ok {
			delete(as.unremovableSentinels, name)
		}
	}
	return found
}

func (as *AuthStore) resetToSetupLocked(reason string) error {
	ev := AuthAuditEvent{
		Time:   time.Now().UTC(),
		IP:     "local",
		Agent:  "系统重置",
		Action: "reset",
		OK:     true,
		Detail: reason,
	}
	next := AuthConfig{
		Enabled:      false,
		Initialized:  false,
		Username:     "",
		PasswordSalt: "",
		PasswordHash: "",
		SecretKey:    randomHex(authSecretLen),
		TokenVersion: as.cur.TokenVersion + 1,
		AuditLog:     prependAudit(as.cur.AuditLog, ev),
	}
	if err := as.saveLocked(next); err != nil {
		return err
	}
	clear(as.revokedJTI)
	log.Printf("安全认证重置：%s，已清空登录密码并恢复至首次设置模式（历史监测数据不受影响）", reason)
	return nil
}

func (as *AuthStore) checkResetSentinelLocked() bool {
	if found := as.removeSentinelsLocked(); found != "" {
		if err := as.resetToSetupLocked("检测到重置标记 " + found); err == nil {
			return true
		}
	}
	// 如果之前已落盘初始化认证，但管理员直接在 NAS 文件管理中手动删除了 /data/auth.json，也视为本机管理员主动重置密码
	if as.persistedOK && as.cur.Initialized {
		if _, err := os.Stat(as.path); os.IsNotExist(err) {
			if err := as.resetToSetupLocked("检测到管理员手动移除 auth.json"); err == nil {
				return true
			}
		}
	}
	return false
}

func (as *AuthStore) monotonicNanos() int64 {
	if as.bootAt.IsZero() {
		return 1
	}
	ns := time.Since(as.bootAt).Nanoseconds()
	if ns < 1 {
		return 1
	}
	return ns
}

// CheckExternalReset 检测 /data 下的密码重置哨兵文件/目录或手动删除 auth.json 操作（无需重启容器即可生效）。
func (as *AuthStore) CheckExternalReset() bool {
	as.lastExtCheck.Store(as.monotonicNanos())
	as.mu.Lock()
	defer as.mu.Unlock()
	return as.checkResetSentinelLocked()
}

// CheckExternalResetThrottled 带 2 秒单调时钟节流的外部重置检测，抗 NTP 回拨且防高频读盘放大。
func (as *AuthStore) CheckExternalResetThrottled() bool {
	now := as.monotonicNanos()
	last := as.lastExtCheck.Load()
	if last > 0 && now >= last && now-last < int64(2*time.Second) {
		return false
	}
	if !as.lastExtCheck.CompareAndSwap(last, now) {
		return false
	}
	as.mu.Lock()
	defer as.mu.Unlock()
	return as.checkResetSentinelLocked()
}

// Status 返回当前安全状态（includeUser=true 时附带用户名与近期安全登录日志，仅供已认证请求使用）。
func (as *AuthStore) Status(includeUser bool) AuthStatus {
	as.mu.RLock()
	defer as.mu.RUnlock()
	hasPw := as.cur.Username != "" && as.cur.PasswordHash != "" && as.cur.PasswordSalt != ""
	st := AuthStatus{
		Initialized: as.cur.Initialized,
		Enabled:     as.cur.Enabled && hasPw,
		HasPassword: hasPw,
	}
	if includeUser {
		if as.cur.Username != "" {
			st.Username = as.cur.Username
		}
		if len(as.cur.AuditLog) > 0 {
			cp := make([]AuthAuditEvent, len(as.cur.AuditLog))
			copy(cp, as.cur.AuditLog)
			st.AuditLog = cp
			cutoff := time.Now().UTC().Add(-24 * time.Hour)
			for _, ev := range cp {
				if !ev.OK && ev.Time.After(cutoff) {
					st.RecentFail24h++
				}
			}
		}
	}
	return st
}

// RecordAudit 追加一条安全审计记录（最多保留最近 12 条，按最新在前存储）。
// 对普通登录失败（login_fail）做 5 秒写盘合并，防止暴力撞库请求放大 eMMC 写入磨损。
func (as *AuthStore) RecordAudit(ip, agent, action string, ok bool, detail string) {
	as.mu.Lock()
	defer as.mu.Unlock()
	now := time.Now().UTC()
	ev := AuthAuditEvent{
		Time:   now,
		IP:     strings.TrimSpace(ip),
		Agent:  strings.TrimSpace(agent),
		Action: action,
		OK:     ok,
		Detail: strings.TrimSpace(detail),
	}
	next := as.cur
	next.AuditLog = prependAudit(as.cur.AuditLog, ev)
	if action == "login_fail" && !as.lastAuditFlush.IsZero() && now.Sub(as.lastAuditFlush) < 5*time.Second {
		as.cur.AuditLog = next.AuditLog
		return
	}
	if err := as.saveLocked(next); err == nil {
		as.lastAuditFlush = now
	}
}

// RevokeAllSessions 旋转签名密钥并递增 TokenVersion，立刻令所有其他已登录设备失效。
func (as *AuthStore) RevokeAllSessions() error {
	as.mu.Lock()
	defer as.mu.Unlock()
	next := as.cur
	next.SecretKey = randomHex(authSecretLen)
	next.TokenVersion++
	next.RevokedJTIs = nil
	if err := as.saveLocked(next); err != nil {
		return err
	}
	clear(as.revokedJTI)
	return nil
}

// BootstrapFromEnv 允许高级用户在首次部署（或老版本尚未设置过密码的升级场景）通过环境变量预置账号密码。
// 返回 applied=true 表示本次启动实际应用了环境变量预置；若此前已设过密码则跳过并返回 applied=false, nil。
func (as *AuthStore) BootstrapFromEnv(username, password string) (bool, error) {
	if strings.TrimSpace(username) == "" || password == "" {
		return false, nil
	}
	as.mu.Lock()
	defer as.mu.Unlock()

	hasPw := as.cur.Username != "" && as.cur.PasswordHash != "" && as.cur.PasswordSalt != ""
	if as.cur.Initialized && (as.cur.Enabled || hasPw) {
		return false, nil
	}
	u, err := validateUsername(username)
	if err != nil {
		return false, err
	}
	if err := validatePassword(u, password); err != nil {
		return false, err
	}
	salt := randomHex(authSaltBytes)
	hash, err := hashPassword(password, salt)
	if err != nil {
		return false, err
	}
	ev := AuthAuditEvent{
		Time:   time.Now().UTC(),
		IP:     "env",
		Agent:  "环境变量预置",
		Action: "setup",
		OK:     true,
		Detail: "通过环境变量预置管理员账号并开启防护",
	}
	next := AuthConfig{
		Enabled:      true,
		Initialized:  true,
		Username:     u,
		PasswordSalt: salt,
		PasswordHash: hash,
		SecretKey:    randomHex(authSecretLen),
		TokenVersion: as.cur.TokenVersion + 1,
		AuditLog:     prependAudit(as.cur.AuditLog, ev),
	}
	if err := as.saveLocked(next); err != nil {
		return false, err
	}
	return true, nil
}

// NeedsGate 返回当前请求是否需要登录拦截或首次初始化拦截。
func (as *AuthStore) NeedsGate() (needsSetup bool, authEnabled bool) {
	as.mu.RLock()
	defer as.mu.RUnlock()
	if !as.cur.Initialized {
		return true, false
	}
	hasPw := as.cur.Username != "" && as.cur.PasswordHash != "" && as.cur.PasswordSalt != ""
	return false, as.cur.Enabled && hasPw
}

// Setup 首次部署初始化：必须设置符合安全策略的用户名与密码并开启防护（禁止首次部署裸奔跳过，后续可在设置页按需关闭）。
// PBKDF2 在锁外执行，避免阻塞并发 HTTP 请求。
func (as *AuthStore) Setup(username, password string, _ bool) error {
	as.mu.RLock()
	alreadyInit := as.cur.Initialized
	as.mu.RUnlock()
	if alreadyInit {
		return ErrAuthAlreadyInitialized
	}
	u, err := validateUsername(username)
	if err != nil {
		return err
	}
	if err := validatePassword(u, password); err != nil {
		return err
	}
	salt := randomHex(authSaltBytes)
	hash, err := hashPassword(password, salt)
	if err != nil {
		return err
	}

	as.mu.Lock()
	defer as.mu.Unlock()
	if as.cur.Initialized {
		return ErrAuthAlreadyInitialized
	}
	next := AuthConfig{
		Enabled:      true,
		Initialized:  true,
		Username:     u,
		PasswordSalt: salt,
		PasswordHash: hash,
		SecretKey:    randomHex(authSecretLen),
		TokenVersion: as.cur.TokenVersion + 1,
		AuditLog:     as.cur.AuditLog,
	}
	if err := as.saveLocked(next); err != nil {
		return err
	}
	clear(as.revokedJTI)
	return nil
}

// Authenticate 校验用户名与密码。
func (as *AuthStore) Authenticate(username, password string) bool {
	as.mu.RLock()
	cur := as.cur
	as.mu.RUnlock()

	if !cur.Enabled || cur.Username == "" || cur.PasswordHash == "" || cur.PasswordSalt == "" {
		return false
	}
	u := strings.TrimSpace(username)
	// 先做完 PBKDF2 计算再合并比较用户名与密码，避免通过耗时推断用户名是否存在
	pwOK := verifyPasswordHash(password, cur.PasswordSalt, cur.PasswordHash)
	userOK := subtle.ConstantTimeCompare([]byte(u), []byte(cur.Username)) == 1
	return pwOK && userOK
}

// IssueSession 签发 HMAC-SHA256 会话令牌。
func (as *AuthStore) IssueSession(ttl time.Duration) (string, error) {
	return as.IssueSessionWithRemember(ttl, ttl > 24*time.Hour)
}

// IssueSessionWithRemember 签发携带 remember 标记与唯一 JTI 的 HMAC-SHA256 会话令牌。
func (as *AuthStore) IssueSessionWithRemember(ttl time.Duration, remember bool) (string, error) {
	as.mu.RLock()
	cur := as.cur
	as.mu.RUnlock()

	if cur.SecretKey == "" || cur.Username == "" {
		return "", errors.New("认证状态未就绪")
	}
	now := time.Now().UTC()
	payload := sessionPayload{
		U:   cur.Username,
		V:   cur.TokenVersion,
		Iat: now.Unix(),
		Exp: now.Add(ttl).Unix(),
		JTI: randomTokenID(),
		Rem: remember,
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	body := base64.RawURLEncoding.EncodeToString(raw)
	sig := signSession(cur.SecretKey, body)
	return body + "." + sig, nil
}

// VerifySession 校验会话 Cookie 是否有效且未过期/未吊销。
func (as *AuthStore) VerifySession(token string) (string, bool) {
	u, _, _, _, ok := as.VerifySessionDetail(token)
	return u, ok
}

// VerifySessionDetail 校验会话令牌并返回用户名、是否勾选记住登录、JTI 与过期时间。
func (as *AuthStore) VerifySessionDetail(token string) (username string, remember bool, jti string, exp int64, ok bool) {
	if token == "" {
		return "", false, "", 0, false
	}
	parts := strings.Split(token, ".")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", false, "", 0, false
	}

	as.mu.RLock()
	cur := as.cur
	as.mu.RUnlock()

	if cur.SecretKey == "" || cur.Username == "" || !cur.Enabled {
		return "", false, "", 0, false
	}
	expectedSig := signSession(cur.SecretKey, parts[0])
	if !hmac.Equal([]byte(parts[1]), []byte(expectedSig)) {
		return "", false, "", 0, false
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return "", false, "", 0, false
	}
	var p sessionPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return "", false, "", 0, false
	}
	if p.V != cur.TokenVersion || p.U != cur.Username {
		return "", false, "", 0, false
	}
	nowUnix := time.Now().UTC().Unix()
	if p.Exp <= nowUnix {
		return "", false, "", 0, false
	}
	as.mu.RLock()
	stillValid := as.cur.Enabled && as.cur.TokenVersion == cur.TokenVersion && as.cur.SecretKey == cur.SecretKey
	_, revoked := as.revokedJTI[p.JTI]
	as.mu.RUnlock()
	if !stillValid || (p.JTI != "" && revoked) {
		return "", false, "", 0, false
	}
	return p.U, p.Rem, p.JTI, p.Exp, true
}

// RevokeSessionToken 服务端主动吊销指定会话令牌并持久化到 auth.json（防容器重启后已登出 Cookie 复活）。
func (as *AuthStore) RevokeSessionToken(token string) {
	_, _, jti, exp, ok := as.VerifySessionDetail(token)
	if !ok || jti == "" {
		return
	}
	nowUnix := time.Now().UTC().Unix()
	as.mu.Lock()
	defer as.mu.Unlock()
	for k, e := range as.revokedJTI {
		if e <= nowUnix {
			delete(as.revokedJTI, k)
		}
	}
	if len(as.revokedJTI) >= maxRevokedJTIs {
		// 驱逐最快过期的记录，保持内存与文件体积有界
		var oldestKey string
		var minExp int64
		for k, e := range as.revokedJTI {
			if oldestKey == "" || e < minExp {
				oldestKey = k
				minExp = e
			}
		}
		if oldestKey != "" {
			delete(as.revokedJTI, oldestKey)
		}
	}
	as.revokedJTI[jti] = exp
	next := as.cur
	persisted := make(map[string]int64, len(as.revokedJTI))
	for k, e := range as.revokedJTI {
		persisted[k] = e
	}
	next.RevokedJTIs = persisted
	_ = as.saveLocked(next)
}

func signSession(secretHex, body string) string {
	key, err := hex.DecodeString(secretHex)
	if err != nil || len(key) == 0 {
		key = []byte(secretHex)
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(body))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// UpdateConfig 用于在设置页开启/关闭密码登录，或修改用户名/密码。
func (as *AuthStore) UpdateConfig(enabled bool, currentPassword, newUsername, newPassword string) error {
	_, err := as.UpdateConfigOptional(&enabled, currentPassword, newUsername, newPassword)
	return err
}

// UpdateConfigOptional 支持缺省 enabled（nil 时在乐观版本校验保护下保持当前状态），并返回生效后的 enabled 值。
// PBKDF2 校验与新密码哈希在锁外完成，仅在最终提交时持写锁并验证版本未并发变更。
func (as *AuthStore) UpdateConfigOptional(enabledOpt *bool, currentPassword, newUsername, newPassword string) (bool, error) {
	as.mu.RLock()
	snap := as.cur
	as.mu.RUnlock()

	enabled := snap.Enabled
	if enabledOpt != nil {
		enabled = *enabledOpt
	}

	trimmedUser := strings.TrimSpace(newUsername)
	changingCreds := (trimmedUser != "" && trimmedUser != snap.Username) || newPassword != ""
	if snap.Enabled && (!enabled || changingCreds) {
		if !verifyPasswordHash(currentPassword, snap.PasswordSalt, snap.PasswordHash) {
			return snap.Enabled, ErrAuthInvalidCredentials
		}
	}

	targetUser := snap.Username
	if trimmedUser != "" {
		u, err := validateUsername(trimmedUser)
		if err != nil {
			return snap.Enabled, err
		}
		targetUser = u
	}

	var newSalt, newHash string
	if newPassword != "" {
		if targetUser == "" {
			return snap.Enabled, ErrAuthInvalidUsername
		}
		if err := validatePassword(targetUser, newPassword); err != nil {
			return snap.Enabled, err
		}
		newSalt = randomHex(authSaltBytes)
		h, err := hashPassword(newPassword, newSalt)
		if err != nil {
			return snap.Enabled, err
		}
		newHash = h
	}

	as.mu.Lock()
	defer as.mu.Unlock()
	cur := as.cur
	// 防止锁外计算期间凭据被并发修改或重置
	if cur.TokenVersion != snap.TokenVersion || cur.PasswordHash != snap.PasswordHash || cur.PasswordSalt != snap.PasswordSalt || cur.Enabled != snap.Enabled {
		return cur.Enabled, errors.New("安全配置已被其他会话更新，请刷新后重试")
	}

	next := cur
	next.Initialized = true
	next.Username = targetUser
	if newPassword != "" {
		next.PasswordSalt = newSalt
		next.PasswordHash = newHash
		next.TokenVersion++
	}

	nextHasPw := next.Username != "" && next.PasswordHash != "" && next.PasswordSalt != ""
	if enabled && !nextHasPw {
		return cur.Enabled, ErrAuthNoPasswordSet
	}

	// 用户名变动或状态关闭时递增 TokenVersion 令旧会话失效
	if next.Username != cur.Username || (!enabled && cur.Enabled) {
		next.TokenVersion++
	}
	if next.TokenVersion != cur.TokenVersion {
		next.RevokedJTIs = nil
	}
	next.Enabled = enabled

	if err := as.saveLocked(next); err != nil {
		return cur.Enabled, err
	}
	if next.TokenVersion != cur.TokenVersion {
		clear(as.revokedJTI)
	}
	return next.Enabled, nil
}
