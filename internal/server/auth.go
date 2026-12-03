package server

import (
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"

	"emmcguard/internal/store"
)

const (
	sessionCookieName  = "nasvital_session"
	sessionRememberTTL = 7 * 24 * time.Hour // 公网反代更稳妥的 7 天免登上限
	sessionDefaultTTL  = 12 * time.Hour

	loginWindow       = 15 * time.Minute
	loginTier1Fails   = 5  // 5 次失败 -> 锁定 60 秒
	loginTier2Fails   = 8  // 8 次失败 -> 锁定 5 分钟
	loginTier3Fails   = 12 // 12+ 次失败 -> 锁定 15 分钟
	loginLockTier1    = 60 * time.Second
	loginLockTier2    = 5 * time.Minute
	loginLockTier3    = 15 * time.Minute
	loginFailMinDelay = 280 * time.Millisecond
)

var cgnatPrefix = netip.MustParsePrefix("100.64.0.0/10")

type loginAttemptState struct {
	fails       int
	firstFailAt time.Time
	lockedUntil time.Time
}

// loginRateLimiter 同时维护「单 IP 退避」与「全局账号退避」两道防线：
// 外网请求即使轮换代理 IP 也会触发全局指数级锁定；同时局域网直连管理员免受外网触发的全局锁定 DoS，仍保留单 IP 防护。
type loginRateLimiter struct {
	mu      sync.Mutex
	records map[string]*loginAttemptState
	global  loginAttemptState
}

func newLoginRateLimiter() *loginRateLimiter {
	return &loginRateLimiter{
		records: make(map[string]*loginAttemptState),
	}
}

func parseHostAddr(raw string) (netip.Addr, bool) {
	host := strings.TrimSpace(raw)
	if host == "" {
		return netip.Addr{}, false
	}
	if h, _, err := net.SplitHostPort(host); err == nil && h != "" {
		host = h
	}
	host = strings.TrimPrefix(strings.TrimSuffix(host, "]"), "[")
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Addr{}, false
	}
	// 剥离 IPv6 zone（如 fe80::1%eth0），防止通过轮换 zone 名绕过限流桶
	return addr.Unmap().WithZone(""), true
}

func isPrivateOrSpecialAddr(addr netip.Addr) bool {
	return addr.IsLoopback() || addr.IsPrivate() || addr.IsLinkLocalUnicast() || addr.IsUnspecified() || cgnatPrefix.Contains(addr)
}

func isTrustedProxyAddr(remoteAddr string) bool {
	addr, ok := parseHostAddr(remoteAddr)
	if !ok {
		return false
	}
	// 严禁把运营商共享 CGNAT（100.64.0.0/10）视为可信反代，仅允许本机/私网反代网关
	return addr.IsLoopback() || addr.IsPrivate() || addr.IsLinkLocalUnicast()
}

func hasForwardingHeaders(r *http.Request) bool {
	for _, hdr := range []string{"X-Forwarded-For", "X-Real-IP", "Forwarded", "CF-Connecting-IP", "X-Forwarded-Host", "X-Forwarded-Proto", "X-Forwarded-Ssl"} {
		for _, v := range r.Header.Values(hdr) {
			if strings.TrimSpace(v) != "" {
				return true
			}
		}
	}
	return false
}

// isLocalClientIP 判断最终客户端 IP 是否属于局域网/本机（不含运营商 CGNAT 100.64.0.0/10，更审慎地提醒公网关闭密码风险）。
func isLocalClientIP(ipStr string) bool {
	addr, ok := parseHostAddr(ipStr)
	if !ok {
		return false
	}
	return addr.IsLoopback() || addr.IsPrivate() || addr.IsLinkLocalUnicast()
}

// isDirectLocalRequest 仅在直连来源于本机/局域网且未携带任何代理转发头时返回 true，用于免除公网爆破对局域网管理员的全局锁定 DoS。
// 凡携带 X-Forwarded-For / X-Real-IP / Forwarded 等转发头一律视为代理流量，防止通过 Docker bridge 伪造私网 XFF 绕过全局锁。
func isDirectLocalRequest(r *http.Request) bool {
	if hasForwardingHeaders(r) {
		return false
	}
	remoteAddr, ok := parseHostAddr(r.RemoteAddr)
	if !ok || !(remoteAddr.IsLoopback() || remoteAddr.IsPrivate() || remoteAddr.IsLinkLocalUnicast()) {
		return false
	}
	return isLocalClientIP(clientIPKey(r))
}

func clientIPKey(r *http.Request) string {
	remoteHost := strings.TrimSpace(r.RemoteAddr)
	if h, _, err := net.SplitHostPort(remoteHost); err == nil && h != "" {
		remoteHost = h
	}
	canonicalRemote := remoteHost
	if addr, ok := parseHostAddr(remoteHost); ok {
		canonicalRemote = addr.String()
	}

	// 仅当直连来源属于本机/内网反代网关时，才从右向左逐跳剥离可信私网代理跳，
	// 停在第一个非私网/非回环跳（含公网 IP 与 CGNAT 100.64.x.x，绝不越过 CGNAT 读取左侧攻击者伪造 IP）；
	// 若整条 XFF 均为私网地址（例如公网客户端经 Docker bridge 伪造 X-Forwarded-For: 10.0.0.N），拒绝采信伪造私网地址而保留真实连接对端 IP。
	if isTrustedProxyAddr(remoteHost) {
		xffVals := r.Header.Values("X-Forwarded-For")
		hasNonEmptyXFF := false
		for _, v := range xffVals {
			if strings.TrimSpace(v) != "" {
				hasNonEmptyXFF = true
				break
			}
		}
		if hasNonEmptyXFF {
			joined := strings.Join(xffVals, ",")
			parts := strings.Split(joined, ",")
			for i := len(parts) - 1; i >= 0; i-- {
				addr, ok := parseHostAddr(parts[i])
				if !ok || addr.IsUnspecified() {
					break
				}
				if !(addr.IsLoopback() || addr.IsPrivate() || addr.IsLinkLocalUnicast()) {
					return addr.String()
				}
			}
		} else {
			xriVals := r.Header.Values("X-Real-IP")
			for i := len(xriVals) - 1; i >= 0; i-- {
				if xri := strings.TrimSpace(xriVals[i]); xri != "" {
					if addr, ok := parseHostAddr(xri); ok && !addr.IsUnspecified() && !(addr.IsLoopback() || addr.IsPrivate() || addr.IsLinkLocalUnicast()) {
						return addr.String()
					}
					break
				}
			}
		}
	}
	return canonicalRemote
}

func shortUserAgent(ua string) string {
	low := strings.ToLower(ua)
	osName := "未知设备"
	switch {
	case strings.Contains(low, "iphone"):
		osName = "iPhone"
	case strings.Contains(low, "ipad"):
		osName = "iPad"
	case strings.Contains(low, "android"):
		osName = "Android"
	case strings.Contains(low, "mac os") || strings.Contains(low, "macintosh"):
		osName = "macOS"
	case strings.Contains(low, "windows"):
		osName = "Windows"
	case strings.Contains(low, "linux"):
		osName = "Linux"
	}
	browser := "浏览器"
	switch {
	case strings.Contains(low, "edg/"):
		browser = "Edge"
	case strings.Contains(low, "firefox/"):
		browser = "Firefox"
	case strings.Contains(low, "chrome/") || strings.Contains(low, "crios/"):
		browser = "Chrome"
	case strings.Contains(low, "safari/"):
		browser = "Safari"
	case strings.Contains(low, "curl") || strings.Contains(low, "wget"):
		browser = "CLI"
	}
	return osName + " · " + browser
}

func lockDurationForFails(fails int) time.Duration {
	switch {
	case fails >= loginTier3Fails:
		return loginLockTier3
	case fails >= loginTier2Fails:
		return loginLockTier2
	case fails >= loginTier1Fails:
		return loginLockTier1
	default:
		return 0
	}
}

func (l *loginRateLimiter) check(ip string, skipGlobal bool, now time.Time) (blocked bool, retryAfterSec int) {
	l.mu.Lock()
	defer l.mu.Unlock()

	maxRetry := 0
	if !skipGlobal {
		if now.Before(l.global.lockedUntil) {
			sec := int(l.global.lockedUntil.Sub(now).Seconds()) + 1
			if sec > maxRetry {
				maxRetry = sec
			}
		} else if !l.global.firstFailAt.IsZero() && now.Sub(l.global.firstFailAt) > loginWindow {
			l.global = loginAttemptState{}
		}
	}

	if rec := l.records[ip]; rec != nil {
		if now.Before(rec.lockedUntil) {
			sec := int(rec.lockedUntil.Sub(now).Seconds()) + 1
			if sec > maxRetry {
				maxRetry = sec
			}
		} else if !rec.firstFailAt.IsZero() && now.Sub(rec.firstFailAt) > loginWindow {
			delete(l.records, ip)
		}
	}
	if maxRetry > 0 {
		return true, maxRetry
	}
	return false, 0
}

func (l *loginRateLimiter) recordFailure(ip string, skipGlobal bool, now time.Time) (locked bool, retryAfterSec int, remainAttempts int) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if len(l.records) > 512 {
		for k, v := range l.records {
			if now.After(v.lockedUntil) && now.Sub(v.firstFailAt) > loginWindow {
				delete(l.records, k)
			}
		}
		// 仅淘汰最老的未锁定条目，绝不整表清空活跃封禁记录
		for len(l.records) > 1024 {
			var oldestKey string
			var oldestTime time.Time
			for k, v := range l.records {
				if now.Before(v.lockedUntil) {
					continue
				}
				if oldestKey == "" || v.firstFailAt.Before(oldestTime) {
					oldestKey = k
					oldestTime = v.firstFailAt
				}
			}
			if oldestKey == "" {
				// 极端情况下全是活跃封禁，淘汰最快解封的一条以维持内存上限
				var soonestKey string
				var soonestUntil time.Time
				for k, v := range l.records {
					if soonestKey == "" || v.lockedUntil.Before(soonestUntil) {
						soonestKey = k
						soonestUntil = v.lockedUntil
					}
				}
				if soonestKey == "" {
					break
				}
				delete(l.records, soonestKey)
			} else {
				delete(l.records, oldestKey)
			}
		}
	}

	// 1. 单 IP 计数与指数退避
	rec := l.records[ip]
	if rec == nil || now.Sub(rec.firstFailAt) > loginWindow {
		rec = &loginAttemptState{firstFailAt: now}
		l.records[ip] = rec
	}
	rec.fails++
	ipLock := lockDurationForFails(rec.fails)
	if ipLock > 0 {
		rec.lockedUntil = now.Add(ipLock)
	}

	// 2. 全局账号退避（防止外网多 IP 轮换绕过；直连局域网管理员不受外网全局锁定阻塞）
	var globalLock time.Duration
	if !skipGlobal {
		if l.global.firstFailAt.IsZero() || now.Sub(l.global.firstFailAt) > loginWindow {
			l.global = loginAttemptState{firstFailAt: now}
		}
		l.global.fails++
		switch {
		case l.global.fails >= 18:
			globalLock = loginLockTier3
		case l.global.fails >= 12:
			globalLock = loginLockTier2
		case l.global.fails >= 8:
			globalLock = loginLockTier1
		}
		if globalLock > 0 {
			l.global.lockedUntil = now.Add(globalLock)
		}
	}

	effectiveLock := ipLock
	if globalLock > effectiveLock {
		effectiveLock = globalLock
	}
	if effectiveLock > 0 {
		return true, int(effectiveLock.Seconds()), 0
	}
	rem := loginTier1Fails - rec.fails
	if rem < 0 {
		rem = 0
	}
	return false, 0, rem
}

func (l *loginRateLimiter) clear(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.records, ip)
	l.global = loginAttemptState{}
}

func (l *loginRateLimiter) resetAll() {
	l.mu.Lock()
	defer l.mu.Unlock()
	clear(l.records)
	l.global = loginAttemptState{}
}

func isRequestHTTPS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	if !isTrustedProxyAddr(r.RemoteAddr) {
		return false
	}
	for _, raw := range r.Header.Values("X-Forwarded-Proto") {
		for _, part := range strings.Split(raw, ",") {
			if strings.EqualFold(strings.TrimSpace(part), "https") {
				return true
			}
		}
	}
	for _, raw := range r.Header.Values("X-Forwarded-Ssl") {
		if strings.EqualFold(strings.TrimSpace(raw), "on") {
			return true
		}
	}
	return false
}

func setSessionCookie(w http.ResponseWriter, r *http.Request, token string, remember bool) {
	c := &http.Cookie{
		Name:     sessionCookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   isRequestHTTPS(r),
	}
	if remember {
		c.MaxAge = int(sessionRememberTTL.Seconds())
		c.Expires = time.Now().UTC().Add(sessionRememberTTL)
	}
	http.SetCookie(w, c)
}

func clearSessionCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		Expires:  time.Unix(0, 0),
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   isRequestHTTPS(r),
	})
}

func (s *Server) sessionUsername(r *http.Request) (string, bool) {
	if s.auth == nil {
		return "", false
	}
	c, err := r.Cookie(sessionCookieName)
	if err != nil || c == nil || c.Value == "" {
		return "", false
	}
	return s.auth.VerifySession(c.Value)
}

func (s *Server) sessionRememberPreference(r *http.Request, defaultRemember bool) bool {
	if s.auth == nil {
		return defaultRemember
	}
	c, err := r.Cookie(sessionCookieName)
	if err != nil || c == nil || c.Value == "" {
		return defaultRemember
	}
	if _, rem, _, _, ok := s.auth.VerifySessionDetail(c.Value); ok {
		return rem
	}
	return defaultRemember
}

func (s *Server) acquireAuthSlot(w http.ResponseWriter) (release func(), ok bool) {
	if s.authSem == nil {
		return func() {}, true
	}
	select {
	case s.authSem <- struct{}{}:
		return func() { <-s.authSem }, true
	case <-time.After(1500 * time.Millisecond):
		w.Header().Set("Retry-After", "3")
		writeJSON(w, http.StatusTooManyRequests, map[string]any{
			"error":       "当前认证请求过于密集，请稍后再试",
			"retry_after": 3,
		})
		return nil, false
	}
}

func isPublicAPIPath(path string) bool {
	switch path {
	case "/api/version",
		"/api/auth/status",
		"/api/auth/setup",
		"/api/auth/login",
		"/api/auth/logout":
		return true
	default:
		return false
	}
}

// securityHeadersMiddleware 为全站响应注入防御性安全响应头，降低公网反代时的点击劫持、XSS、嗅探与爬虫收录风险。
func (s *Server) securityHeadersMiddleware(next http.Handler) http.Handler {
	const csp = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; font-src 'self' data:; connect-src 'self'; object-src 'none'; base-uri 'self'; form-action 'self'; frame-ancestors 'self'"
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "SAMEORIGIN")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=(), usb=()")
		h.Set("X-Robots-Tag", "noindex, nofollow, noarchive")
		h.Set("Content-Security-Policy", csp)
		if isRequestHTTPS(r) {
			h.Set("Cross-Origin-Opener-Policy", "same-origin")
		}
		if strings.HasPrefix(r.URL.Path, "/api/") {
			h.Set("Cache-Control", "no-store")
			h.Set("Pragma", "no-cache")
		}
		next.ServeHTTP(w, r)
	})
}

// authMiddleware 保护所有受控 /api/* 接口：首次部署未初始化或开启密码登录后，未登录请求一律返回 401。
// 同时对已登录会话执行节流式外部重置检测，确保管理员放入 RESET_PASSWORD 或删除 auth.json 后现存会话即时失效。
func (s *Server) authMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.auth == nil || !strings.HasPrefix(r.URL.Path, "/api/") || isPublicAPIPath(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		if s.auth.CheckExternalResetThrottled() {
			clearSessionCookie(w, r)
			if s.loginLimiter != nil {
				s.loginLimiter.resetAll()
			}
			writeJSON(w, http.StatusUnauthorized, map[string]any{
				"error":           "密码已重置，请重新设置访问账号",
				"needs_setup":     true,
				"auth_required":   true,
				"reset_triggered": true,
			})
			return
		}
		needsSetup, enabled := s.auth.NeedsGate()
		if needsSetup {
			writeJSON(w, http.StatusUnauthorized, map[string]any{
				"error":         "请先完成首次部署账号初始化",
				"needs_setup":   true,
				"auth_required": true,
			})
			return
		}
		if enabled {
			if _, ok := s.sessionUsername(r); !ok {
				writeJSON(w, http.StatusUnauthorized, map[string]any{
					"error":         "请先登录后再访问面板数据",
					"auth_required": true,
				})
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) handleAuthStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持 GET"})
		return
	}
	if s.auth == nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"initialized":   true,
			"enabled":       false,
			"has_password":  false,
			"authenticated": true,
			"version":       s.cfg.Version,
			"demo":          s.cfg.Demo,
		})
		return
	}
	resetTriggered := s.auth.CheckExternalReset()
	if resetTriggered {
		clearSessionCookie(w, r)
		if s.loginLimiter != nil {
			s.loginLimiter.resetAll()
		}
	}
	_, authed := s.sessionUsername(r)
	base := s.auth.Status(false)
	includeSensitive := authed || (base.Initialized && !base.Enabled)
	st := s.auth.Status(includeSensitive)
	resp := map[string]any{
		"initialized":     st.Initialized,
		"enabled":         st.Enabled,
		"has_password":    st.HasPassword,
		"authenticated":   st.Initialized && (!st.Enabled || authed),
		"username":        st.Username,
		"reset_triggered": resetTriggered,
		"version":         s.cfg.Version,
		"demo":            s.cfg.Demo,
	}
	if includeSensitive {
		resp["audit_log"] = st.AuditLog
		resp["recent_fail_24h"] = st.RecentFail24h
		resp["client_is_local"] = isDirectLocalRequest(r)
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleAuthSetup(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持 POST"})
		return
	}
	if !checkSameOriginPost(w, r, true) {
		return
	}
	if s.auth == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "认证模块未就绪"})
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 16<<10))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "读取请求体失败"})
		return
	}
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
		Skip     bool   `json:"skip"`
		Remember *bool  `json:"remember"`
	}
	if err := json.Unmarshal(raw, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求格式无效"})
		return
	}
	if req.Skip {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "首次部署必须创建访问账号以确保安全；进入面板后如仅限内网，可在「设置 → 访问安全」关闭"})
		return
	}
	release, ok := s.acquireAuthSlot(w)
	if !ok {
		return
	}
	defer release()

	if err := s.auth.Setup(req.Username, req.Password, false); err != nil {
		code := http.StatusBadRequest
		if errors.Is(err, store.ErrAuthAlreadyInitialized) {
			code = http.StatusConflict
		}
		writeJSON(w, code, map[string]string{"error": err.Error()})
		return
	}
	ip := clientIPKey(r)
	ua := shortUserAgent(r.UserAgent())
	remember := true
	if req.Remember != nil {
		remember = *req.Remember
	}
	ttl := sessionDefaultTTL
	if remember {
		ttl = sessionRememberTTL
	}
	if tok, err := s.auth.IssueSessionWithRemember(ttl, remember); err == nil {
		setSessionCookie(w, r, tok, remember)
	}
	s.auth.RecordAudit(ip, ua, "setup", true, "首次初始化并开启密码防护")
	st := s.auth.Status(true)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":              true,
		"initialized":     st.Initialized,
		"enabled":         st.Enabled,
		"has_password":    st.HasPassword,
		"authenticated":   true,
		"username":        st.Username,
		"audit_log":       st.AuditLog,
		"recent_fail_24h": st.RecentFail24h,
		"client_is_local": isDirectLocalRequest(r),
	})
}

func (s *Server) handleAuthLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持 POST"})
		return
	}
	if !checkSameOriginPost(w, r, true) {
		return
	}
	if s.auth == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "认证模块未就绪"})
		return
	}
	ip := clientIPKey(r)
	ua := shortUserAgent(r.UserAgent())
	directLocal := isDirectLocalRequest(r)

	if s.auth.CheckExternalResetThrottled() {
		clearSessionCookie(w, r)
		if s.loginLimiter != nil {
			s.loginLimiter.resetAll()
		}
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":           "检测到密码重置标记，已恢复至重新设置账号密码界面",
			"needs_setup":     true,
			"reset_triggered": true,
		})
		return
	}

	started := time.Now()
	if s.loginLimiter != nil {
		if blocked, retryAfter := s.loginLimiter.check(ip, directLocal, started); blocked {
			w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
			writeJSON(w, http.StatusTooManyRequests, map[string]any{
				"error":       "密码连续输错次数过多，已进入防爆破冷却期，请稍后再试",
				"retry_after": retryAfter,
			})
			return
		}
	}

	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 16<<10))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "读取请求体失败"})
		return
	}
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
		Remember *bool  `json:"remember"`
	}
	if err := json.Unmarshal(raw, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求格式无效"})
		return
	}

	release, ok := s.acquireAuthSlot(w)
	if !ok {
		return
	}
	defer release()

	// 拿到并发槽位后再次校验限流，避免并发突发请求绕过单 IP 次数上限
	if s.loginLimiter != nil {
		if blocked, retryAfter := s.loginLimiter.check(ip, directLocal, time.Now()); blocked {
			w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
			writeJSON(w, http.StatusTooManyRequests, map[string]any{
				"error":       "密码连续输错次数过多，已进入防爆破冷却期，请稍后再试",
				"retry_after": retryAfter,
			})
			return
		}
	}

	if !s.auth.Authenticate(req.Username, req.Password) {
		// 统一失败耗时下限，进一步压低暴力撞库速度并平滑计时侧信道
		if elapsed := time.Since(started); elapsed < loginFailMinDelay {
			time.Sleep(loginFailMinDelay - elapsed)
		}
		if s.loginLimiter != nil {
			locked, retryAfter, remain := s.loginLimiter.recordFailure(ip, directLocal, time.Now())
			if locked {
				s.auth.RecordAudit(ip, ua, "login_locked", false, "连续输错触发防爆破锁定")
				w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
				writeJSON(w, http.StatusTooManyRequests, map[string]any{
					"error":       "连续输错次数过多，已触发指数级防爆破锁定",
					"retry_after": retryAfter,
				})
				return
			}
			s.auth.RecordAudit(ip, ua, "login_fail", false, "用户名或密码错误")
			writeJSON(w, http.StatusUnauthorized, map[string]any{
				"error":           "用户名或密码不正确",
				"remain_attempts": remain,
			})
			return
		}
		s.auth.RecordAudit(ip, ua, "login_fail", false, "用户名或密码错误")
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "用户名或密码不正确"})
		return
	}

	if s.loginLimiter != nil {
		s.loginLimiter.clear(ip)
	}
	remember := true
	if req.Remember != nil {
		remember = *req.Remember
	}
	ttl := sessionDefaultTTL
	if remember {
		ttl = sessionRememberTTL
	}
	tok, err := s.auth.IssueSessionWithRemember(ttl, remember)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "签发登录会话失败"})
		return
	}
	setSessionCookie(w, r, tok, remember)
	s.auth.RecordAudit(ip, ua, "login_ok", true, "登录成功")
	st := s.auth.Status(true)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":              true,
		"initialized":     st.Initialized,
		"enabled":         st.Enabled,
		"has_password":    st.HasPassword,
		"authenticated":   true,
		"username":        st.Username,
		"audit_log":       st.AuditLog,
		"recent_fail_24h": st.RecentFail24h,
		"client_is_local": isDirectLocalRequest(r),
	})
}

func (s *Server) handleAuthLogout(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持 POST"})
		return
	}
	if !checkSameOriginPost(w, r, false) {
		return
	}
	if s.auth != nil {
		if c, err := r.Cookie(sessionCookieName); err == nil && c != nil && c.Value != "" {
			s.auth.RevokeSessionToken(c.Value)
		}
	}
	clearSessionCookie(w, r)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAuthRevokeAll(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持 POST"})
		return
	}
	if !checkSameOriginPost(w, r, false) {
		return
	}
	if s.auth == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "认证模块未就绪"})
		return
	}
	remember := s.sessionRememberPreference(r, true)
	if err := s.auth.RevokeAllSessions(); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "吊销会话失败：" + err.Error()})
		return
	}
	ip := clientIPKey(r)
	ua := shortUserAgent(r.UserAgent())
	s.auth.RecordAudit(ip, ua, "revoke_all", true, "已下线其他全部已登录设备")
	st := s.auth.Status(true)
	if st.Enabled {
		// 保持当前浏览器的 remember 时长偏好并签发全新密钥会话，避免误升级为 7 天持久 Cookie
		ttl := sessionDefaultTTL
		if remember {
			ttl = sessionRememberTTL
		}
		if tok, err := s.auth.IssueSessionWithRemember(ttl, remember); err == nil {
			setSessionCookie(w, r, tok, remember)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":              true,
		"initialized":     st.Initialized,
		"enabled":         st.Enabled,
		"has_password":    st.HasPassword,
		"authenticated":   true,
		"username":        st.Username,
		"audit_log":       st.AuditLog,
		"recent_fail_24h": st.RecentFail24h,
		"client_is_local": isDirectLocalRequest(r),
	})
}

func (s *Server) handleAuthConfig(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "仅支持 POST"})
		return
	}
	if !checkSameOriginPost(w, r, true) {
		return
	}
	if s.auth == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "认证模块未就绪"})
		return
	}
	ip := clientIPKey(r)
	ua := shortUserAgent(r.UserAgent())
	directLocal := isDirectLocalRequest(r)
	remember := s.sessionRememberPreference(r, true)

	started := time.Now()
	if s.loginLimiter != nil {
		if blocked, retryAfter := s.loginLimiter.check(ip, directLocal, started); blocked {
			w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
			writeJSON(w, http.StatusTooManyRequests, map[string]any{
				"error":       "密码校验连续失败次数过多，请稍后再试",
				"retry_after": retryAfter,
			})
			return
		}
	}

	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 16<<10))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "读取请求体失败"})
		return
	}
	var req struct {
		Enabled         *bool  `json:"enabled"`
		CurrentPassword string `json:"current_password"`
		NewUsername     string `json:"new_username"`
		NewPassword     string `json:"new_password"`
	}
	if err := json.Unmarshal(raw, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求格式无效"})
		return
	}
	release, ok := s.acquireAuthSlot(w)
	if !ok {
		return
	}
	defer release()

	// 拿到并发槽位后再次校验限流，避免并发突发请求绕过当前密码爆破次数上限
	if s.loginLimiter != nil {
		if blocked, retryAfter := s.loginLimiter.check(ip, directLocal, time.Now()); blocked {
			w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
			writeJSON(w, http.StatusTooManyRequests, map[string]any{
				"error":       "密码校验连续失败次数过多，请稍后再试",
				"retry_after": retryAfter,
			})
			return
		}
	}

	targetEnabled, err := s.auth.UpdateConfigOptional(req.Enabled, req.CurrentPassword, req.NewUsername, req.NewPassword)
	if err != nil {
		if errors.Is(err, store.ErrAuthInvalidCredentials) {
			if elapsed := time.Since(started); elapsed < loginFailMinDelay {
				time.Sleep(loginFailMinDelay - elapsed)
			}
			if s.loginLimiter != nil {
				locked, retryAfter, _ := s.loginLimiter.recordFailure(ip, directLocal, time.Now())
				if locked {
					s.auth.RecordAudit(ip, ua, "login_locked", false, "修改安全配置连续输错当前密码触发锁定")
					w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
					writeJSON(w, http.StatusTooManyRequests, map[string]any{
						"error":       "当前密码连续输错次数过多，已临时锁定",
						"retry_after": retryAfter,
					})
					return
				}
			}
			s.auth.RecordAudit(ip, ua, "config_change", false, "修改安全配置时当前密码错误")
			writeJSON(w, http.StatusForbidden, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if s.loginLimiter != nil {
		s.loginLimiter.clear(ip)
	}
	if !targetEnabled {
		clearSessionCookie(w, r)
		s.auth.RecordAudit(ip, ua, "config_change", true, "已关闭密码登录访问防护")
	} else {
		ttl := sessionDefaultTTL
		if remember {
			ttl = sessionRememberTTL
		}
		if tok, err := s.auth.IssueSessionWithRemember(ttl, remember); err == nil {
			setSessionCookie(w, r, tok, remember)
		}
		detail := "已开启密码登录访问防护"
		if req.NewPassword != "" || strings.TrimSpace(req.NewUsername) != "" {
			detail = "已更新访问账号与安全设置"
		}
		s.auth.RecordAudit(ip, ua, "config_change", true, detail)
	}
	st := s.auth.Status(true)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":              true,
		"initialized":     st.Initialized,
		"enabled":         st.Enabled,
		"has_password":    st.HasPassword,
		"authenticated":   true,
		"username":        st.Username,
		"audit_log":       st.AuditLog,
		"recent_fail_24h": st.RecentFail24h,
		"client_is_local": isDirectLocalRequest(r),
	})
}
