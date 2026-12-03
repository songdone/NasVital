package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"emmcguard/internal/store"
)

func TestAuthMiddlewareSetupLoginToggleAndSentinelReset(t *testing.T) {
	s := newTestServer(t)
	defer s.Close()
	h := s.Handler()

	// 1. 全新部署：/api/version 与 /api/auth/status 公开，安全响应头齐全，/api/health 返回 401
	vRec := httptest.NewRecorder()
	h.ServeHTTP(vRec, httptest.NewRequest(http.MethodGet, "/api/version", nil))
	if vRec.Code != http.StatusOK {
		t.Fatalf("/api/version status = %d, want 200", vRec.Code)
	}
	if vRec.Header().Get("X-Content-Type-Options") != "nosniff" ||
		vRec.Header().Get("X-Frame-Options") != "SAMEORIGIN" ||
		vRec.Header().Get("X-Robots-Tag") != "noindex, nofollow, noarchive" ||
		vRec.Header().Get("Cache-Control") != "no-store" ||
		!strings.Contains(vRec.Header().Get("Content-Security-Policy"), "default-src 'self'") {
		t.Fatalf("missing security headers: %+v", vRec.Header())
	}

	// 跨子域 DDNS CSRF（Sec-Fetch-Site: same-site）必须拦截 403
	ssReq := httptest.NewRequest(http.MethodPost, "/api/auth/setup", strings.NewReader(`{"username":"admin","password":"TestPass2026"}`))
	ssReq.Header.Set("Content-Type", "application/json")
	ssReq.Header.Set("Sec-Fetch-Site", "same-site")
	ssRec := httptest.NewRecorder()
	h.ServeHTTP(ssRec, ssReq)
	if ssRec.Code != http.StatusForbidden {
		t.Fatalf("same-site POST status = %d, want 403", ssRec.Code)
	}

	stRec := httptest.NewRecorder()
	h.ServeHTTP(stRec, httptest.NewRequest(http.MethodGet, "/api/auth/status", nil))
	if stRec.Code != http.StatusOK {
		t.Fatalf("/api/auth/status status = %d", stRec.Code)
	}
	var stBody map[string]any
	if err := json.Unmarshal(stRec.Body.Bytes(), &stBody); err != nil {
		t.Fatalf("decode status: %v", err)
	}
	if stBody["initialized"] != false || stBody["enabled"] != false || stBody["authenticated"] != false {
		t.Fatalf("expected fresh initialized=false enabled=false authenticated=false, got %+v", stBody)
	}

	hRec := httptest.NewRecorder()
	h.ServeHTTP(hRec, httptest.NewRequest(http.MethodGet, "/api/health", nil))
	if hRec.Code != http.StatusUnauthorized {
		t.Fatalf("uninitialized /api/health status = %d, want 401", hRec.Code)
	}

	// 禁止首次部署绕过密码（skip:true 必须拒绝 400）
	skipReq := httptest.NewRequest(http.MethodPost, "/api/auth/setup", strings.NewReader(`{"skip":true}`))
	skipReq.Header.Set("Content-Type", "application/json")
	skipRec := httptest.NewRecorder()
	h.ServeHTTP(skipRec, skipReq)
	if skipRec.Code != http.StatusBadRequest {
		t.Fatalf("setup skip=true status = %d, want 400", skipRec.Code)
	}

	// 2. 首次初始化设置账号密码（8 位以上含字母与数字）
	setupReq := httptest.NewRequest(http.MethodPost, "/api/auth/setup", strings.NewReader(`{"username":"admin","password":"TestPass2026","remember":true}`))
	setupReq.Header.Set("Content-Type", "application/json")
	setupRec := httptest.NewRecorder()
	h.ServeHTTP(setupRec, setupReq)
	if setupRec.Code != http.StatusOK {
		t.Fatalf("setup status = %d body=%s", setupRec.Code, setupRec.Body.String())
	}
	cookies := setupRec.Result().Cookies()
	var sessCookie *http.Cookie
	for _, c := range cookies {
		if c.Name == sessionCookieName {
			sessCookie = c
		}
	}
	if sessCookie == nil || sessCookie.Value == "" || !sessCookie.HttpOnly {
		t.Fatalf("expected HttpOnly session cookie after setup, got %+v", cookies)
	}

	// 重复 setup 必须被拒绝
	dupReq := httptest.NewRequest(http.MethodPost, "/api/auth/setup", strings.NewReader(`{"username":"hacker","password":"9999"}`))
	dupReq.Header.Set("Content-Type", "application/json")
	dupRec := httptest.NewRecorder()
	h.ServeHTTP(dupRec, dupReq)
	if dupRec.Code != http.StatusConflict {
		t.Fatalf("duplicate setup status = %d, want 409", dupRec.Code)
	}

	// 3. 未带 Cookie 访问受保护接口返回 401；带 Cookie 返回 200
	unauthRec := httptest.NewRecorder()
	h.ServeHTTP(unauthRec, httptest.NewRequest(http.MethodGet, "/api/health", nil))
	if unauthRec.Code != http.StatusUnauthorized {
		t.Fatalf("unauth /api/health status = %d, want 401", unauthRec.Code)
	}
	authedReq := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	authedReq.AddCookie(sessCookie)
	authedRec := httptest.NewRecorder()
	h.ServeHTTP(authedRec, authedReq)
	if authedRec.Code != http.StatusOK {
		t.Fatalf("authed /api/health status = %d, want 200", authedRec.Code)
	}

	// 未登录访问 /api/auth/status 不应暴露用户名
	pubStRec := httptest.NewRecorder()
	h.ServeHTTP(pubStRec, httptest.NewRequest(http.MethodGet, "/api/auth/status", nil))
	if strings.Contains(pubStRec.Body.String(), "admin") {
		t.Fatalf("unauthenticated /api/auth/status leaked username: %s", pubStRec.Body.String())
	}

	// 4. 错误密码触发限流：直连公网 IP 伪造不同 X-Forwarded-For 不可绕过单 IP 限流（第 5 次锁定返回 429）
	for i := 0; i < 5; i++ {
		badReq := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(`{"username":"admin","password":"wrong"}`))
		badReq.Header.Set("Content-Type", "application/json")
		badReq.Header.Set("X-Forwarded-For", "198.51.100."+string(rune('1'+i)))
		badReq.RemoteAddr = "203.0.113.99:54321"
		badRec := httptest.NewRecorder()
		h.ServeHTTP(badRec, badReq)
		if i < 4 && badRec.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d status = %d, want 401", i+1, badRec.Code)
		}
		if i == 4 && badRec.Code != http.StatusTooManyRequests {
			t.Fatalf("5th bad attempt with spoofed XFF status = %d, want 429", badRec.Code)
		}
	}

	// 5. 正确登录（从另一个 IP）成功签发新会话，并测试「一键下线其他设备」吊销旧 Cookie
	okLoginReq := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(`{"username":"admin","password":"TestPass2026"}`))
	okLoginReq.Header.Set("Content-Type", "application/json")
	okLoginReq.RemoteAddr = "10.0.0.88:54321"
	okLoginRec := httptest.NewRecorder()
	h.ServeHTTP(okLoginRec, okLoginReq)
	if okLoginRec.Code != http.StatusOK {
		t.Fatalf("valid login status = %d body=%s", okLoginRec.Code, okLoginRec.Body.String())
	}
	var loginCookie *http.Cookie
	for _, c := range okLoginRec.Result().Cookies() {
		if c.Name == sessionCookieName {
			loginCookie = c
		}
	}
	if loginCookie == nil {
		t.Fatal("missing session cookie after login")
	}

	// 吊销所有其他设备会话：旧 sessCookie 立刻失效，新返回 Cookie 仍有效
	revReq := httptest.NewRequest(http.MethodPost, "/api/auth/revoke-all", nil)
	revReq.AddCookie(loginCookie)
	revRec := httptest.NewRecorder()
	h.ServeHTTP(revRec, revReq)
	if revRec.Code != http.StatusOK {
		t.Fatalf("revoke-all status = %d body=%s", revRec.Code, revRec.Body.String())
	}
	oldCheckReq := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	oldCheckReq.AddCookie(sessCookie)
	oldCheckRec := httptest.NewRecorder()
	h.ServeHTTP(oldCheckRec, oldCheckReq)
	if oldCheckRec.Code != http.StatusUnauthorized {
		t.Fatalf("old cookie after revoke-all status = %d, want 401", oldCheckRec.Code)
	}
	var freshCookie *http.Cookie
	for _, c := range revRec.Result().Cookies() {
		if c.Name == sessionCookieName {
			freshCookie = c
		}
	}
	if freshCookie == nil {
		t.Fatal("expected fresh cookie returned by revoke-all")
	}
	sessCookie = freshCookie

	// 6. 设置页关闭密码登录需校验当前密码，关闭后无需 Cookie 即可访问
	badToggleReq := httptest.NewRequest(http.MethodPost, "/api/auth/config", strings.NewReader(`{"enabled":false,"current_password":"wrong"}`))
	badToggleReq.Header.Set("Content-Type", "application/json")
	badToggleReq.AddCookie(sessCookie)
	badToggleRec := httptest.NewRecorder()
	h.ServeHTTP(badToggleRec, badToggleReq)
	if badToggleRec.Code != http.StatusForbidden {
		t.Fatalf("disable auth with wrong pw status = %d, want 403", badToggleRec.Code)
	}

	offReq := httptest.NewRequest(http.MethodPost, "/api/auth/config", strings.NewReader(`{"enabled":false,"current_password":"TestPass2026"}`))
	offReq.Header.Set("Content-Type", "application/json")
	offReq.AddCookie(sessCookie)
	offRec := httptest.NewRecorder()
	h.ServeHTTP(offRec, offReq)
	if offRec.Code != http.StatusOK {
		t.Fatalf("disable auth status = %d body=%s", offRec.Code, offRec.Body.String())
	}

	openRec := httptest.NewRecorder()
	h.ServeHTTP(openRec, httptest.NewRequest(http.MethodGet, "/api/health", nil))
	if openRec.Code != http.StatusOK {
		t.Fatalf("after disable, /api/health status = %d, want 200", openRec.Code)
	}

	// 7. 重新开启密码保护 -> 立即重新拦截未登录请求
	onReq := httptest.NewRequest(http.MethodPost, "/api/auth/config", strings.NewReader(`{"enabled":true}`))
	onReq.Header.Set("Content-Type", "application/json")
	onRec := httptest.NewRecorder()
	h.ServeHTTP(onRec, onReq)
	if onRec.Code != http.StatusOK {
		t.Fatalf("re-enable auth status = %d body=%s", onRec.Code, onRec.Body.String())
	}

	lockedRec := httptest.NewRecorder()
	h.ServeHTTP(lockedRec, httptest.NewRequest(http.MethodGet, "/api/health", nil))
	if lockedRec.Code != http.StatusUnauthorized {
		t.Fatalf("after re-enable, unauth /api/health status = %d, want 401", lockedRec.Code)
	}

	// 8. 放置 RESET_PASSWORD 哨兵文件 -> 无需重启，访问 /api/auth/status 即触发重置回到未初始化状态
	if err := os.WriteFile(filepath.Join(s.cfg.DataDir, "RESET_PASSWORD"), []byte(""), 0o644); err != nil {
		t.Fatalf("write sentinel: %v", err)
	}
	rstRec := httptest.NewRecorder()
	h.ServeHTTP(rstRec, httptest.NewRequest(http.MethodGet, "/api/auth/status", nil))
	if rstRec.Code != http.StatusOK {
		t.Fatalf("status after reset = %d", rstRec.Code)
	}
	var rstBody map[string]any
	if err := json.Unmarshal(rstRec.Body.Bytes(), &rstBody); err != nil {
		t.Fatalf("decode reset status: %v", err)
	}
	if rstBody["reset_triggered"] != true || rstBody["initialized"] != false || rstBody["enabled"] != false {
		t.Fatalf("expected reset_triggered=true initialized=false enabled=false, got %+v", rstBody)
	}
}

func TestAuthHardeningReverseProxyCSRFAndLogoutReplay(t *testing.T) {
	s := newTestServer(t)
	defer s.Close()
	h := s.Handler()

	// 1. 严格拦截空 Content-Type 与 text/plain 伪装 application/json
	for _, ct := range []string{"", "text/plain; x=application/json"} {
		badReq := httptest.NewRequest(http.MethodPost, "/api/auth/setup", strings.NewReader(`{"username":"admin","password":"TestPass2026"}`))
		if ct != "" {
			badReq.Header.Set("Content-Type", ct)
		}
		badRec := httptest.NewRecorder()
		h.ServeHTTP(badRec, badReq)
		if badRec.Code != http.StatusUnsupportedMediaType {
			t.Fatalf("Content-Type %q status = %d, want 415", ct, badRec.Code)
		}
	}

	// 2. 可信反代改写 Host + X-Forwarded-Host + 默认端口 :443 时允许合法同源 POST（即使无 Sec-Fetch-Site）
	rpSetup := httptest.NewRequest(http.MethodPost, "/api/auth/setup", strings.NewReader(`{"username":"admin","password":"TestPass2026","remember":false}`))
	rpSetup.RemoteAddr = "127.0.0.1:54321"
	rpSetup.Host = "127.0.0.1:5000"
	rpSetup.Header.Set("X-Forwarded-Host", "nas.example.com:443")
	rpSetup.Header.Set("X-Forwarded-Proto", "https")
	rpSetup.Header.Set("Origin", "https://nas.example.com")
	rpSetup.Header.Set("Content-Type", "application/json")
	rpRec := httptest.NewRecorder()
	h.ServeHTTP(rpRec, rpSetup)
	if rpRec.Code != http.StatusOK {
		t.Fatalf("trusted reverse-proxy setup status = %d body=%s", rpRec.Code, rpRec.Body.String())
	}
	var sessionC *http.Cookie
	for _, c := range rpRec.Result().Cookies() {
		if c.Name == sessionCookieName {
			sessionC = c
		}
	}
	if sessionC == nil || !sessionC.Secure || sessionC.MaxAge != 0 {
		t.Fatalf("expected Secure session-only cookie (remember=false), got %+v", sessionC)
	}

	// 3. 退出登录后，旧 Cookie 必须在服务端被立刻吊销（防重放）
	outReq := httptest.NewRequest(http.MethodPost, "/api/auth/logout", nil)
	outReq.AddCookie(sessionC)
	outRec := httptest.NewRecorder()
	h.ServeHTTP(outRec, outReq)
	if outRec.Code != http.StatusOK {
		t.Fatalf("logout status = %d", outRec.Code)
	}
	replayReq := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	replayReq.AddCookie(sessionC)
	replayRec := httptest.NewRecorder()
	h.ServeHTTP(replayRec, replayReq)
	if replayRec.Code != http.StatusUnauthorized {
		t.Fatalf("replayed logged-out cookie status = %d, want 401", replayRec.Code)
	}

	// 4. 外网多 IP 爆破触发全局锁定后，局域网直连管理员仍可正常登录（防外网全局 DoS）
	for i := 0; i < 9; i++ {
		fReq := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(`{"username":"admin","password":"badpassword9"}`))
		fReq.RemoteAddr = "198.51.100." + string(rune('1'+i)) + ":40000"
		fReq.Header.Set("Content-Type", "application/json")
		fRec := httptest.NewRecorder()
		h.ServeHTTP(fRec, fReq)
	}
	// 外网新 IP 已被全局锁定 429 + Retry-After
	extReq := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(`{"username":"admin","password":"TestPass2026"}`))
	extReq.RemoteAddr = "203.0.113.77:40000"
	extReq.Header.Set("Content-Type", "application/json")
	extRec := httptest.NewRecorder()
	h.ServeHTTP(extRec, extReq)
	if extRec.Code != http.StatusTooManyRequests || extRec.Header().Get("Retry-After") == "" {
		t.Fatalf("expected external IP globally locked 429 with Retry-After, got %d header=%q", extRec.Code, extRec.Header().Get("Retry-After"))
	}
	// 直连局域网管理员仍可正常登录
	lanReq := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(`{"username":"admin","password":"TestPass2026"}`))
	lanReq.RemoteAddr = "192.168.31.10:51234"
	lanReq.Header.Set("Content-Type", "application/json")
	lanRec := httptest.NewRecorder()
	h.ServeHTTP(lanRec, lanReq)
	if lanRec.Code != http.StatusOK {
		t.Fatalf("direct LAN admin must not be DoS-locked by external brute-force, got %d body=%s", lanRec.Code, lanRec.Body.String())
	}
}

func TestV043AuthProxySpoofCGNATPartialConfigAndPersistedRevoke(t *testing.T) {
	s := newTestServer(t)
	defer s.Close()
	h := s.Handler()

	// 1. 初始化账号密码
	setupReq := httptest.NewRequest(http.MethodPost, "/api/auth/setup", strings.NewReader(`{"username":"admin","password":"TestPass2026"}`))
	setupReq.RemoteAddr = "192.168.31.2:41000"
	setupReq.Header.Set("Content-Type", "application/json")
	setupRec := httptest.NewRecorder()
	h.ServeHTTP(setupRec, setupReq)
	if setupRec.Code != http.StatusOK {
		t.Fatalf("setup failed: %d %s", setupRec.Code, setupRec.Body.String())
	}
	var sessCookie *http.Cookie
	for _, c := range setupRec.Result().Cookies() {
		if c.Name == sessionCookieName {
			sessCookie = c
		}
	}
	if sessCookie == nil {
		t.Fatalf("missing session cookie after setup")
	}

	// 2. 部分 JSON 提交 /api/auth/config（缺省 enabled 字段）绝不能静默关闭密码保护
	partReq := httptest.NewRequest(http.MethodPost, "/api/auth/config", strings.NewReader(`{"username":"admin2","current_password":"TestPass2026"}`))
	partReq.RemoteAddr = "192.168.31.2:41001"
	partReq.Header.Set("Content-Type", "application/json")
	partReq.AddCookie(sessCookie)
	partRec := httptest.NewRecorder()
	h.ServeHTTP(partRec, partReq)
	if partRec.Code != http.StatusOK {
		t.Fatalf("partial config failed: %d %s", partRec.Code, partRec.Body.String())
	}
	if !s.auth.Status(false).Enabled {
		t.Fatalf("partial /api/auth/config without enabled field must preserve Enabled=true")
	}

	// 3. Docker bridge (172.17.0.1) 伪造轮换私网 X-Forwarded-For: 10.0.0.N 不能绕过单 IP 限流与全局锁
	for i := 1; i <= 5; i++ {
		fReq := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(`{"username":"admin2","password":"wrongpass9"}`))
		fReq.RemoteAddr = "172.17.0.1:45000"
		fReq.Header.Set("X-Forwarded-For", fmt.Sprintf("10.0.0.%d", i))
		fReq.Header.Set("Content-Type", "application/json")
		fRec := httptest.NewRecorder()
		h.ServeHTTP(fRec, fReq)
		if i < 5 && fRec.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d expected 401, got %d", i, fRec.Code)
		}
		if i == 5 && fRec.Code != http.StatusTooManyRequests {
			t.Fatalf("5th spoofed bridge XFF attempt must hit 429, got %d body=%s", fRec.Code, fRec.Body.String())
		}
	}
	// 确认带 XFF 的请求不被视为直连局域网（isDirectLocalRequest=false 且已登录状态下 client_is_local=false）
	var freshCookie *http.Cookie
	for _, c := range partRec.Result().Cookies() {
		if c.Name == sessionCookieName {
			freshCookie = c
		}
	}
	if freshCookie == nil {
		freshCookie = sessCookie
	}
	stReq := httptest.NewRequest(http.MethodGet, "/api/auth/status", nil)
	stReq.RemoteAddr = "172.17.0.1:45009"
	stReq.Header.Set("X-Forwarded-For", "10.0.0.99")
	stReq.AddCookie(freshCookie)
	if isDirectLocalRequest(stReq) {
		t.Fatalf("proxied bridge request must not be treated as direct local")
	}
	stRec := httptest.NewRecorder()
	h.ServeHTTP(stRec, stReq)
	var stBody map[string]any
	if err := json.Unmarshal(stRec.Body.Bytes(), &stBody); err != nil {
		t.Fatalf("decode status: %v", err)
	}
	if stBody["client_is_local"] != false {
		t.Fatalf("proxied bridge request must report client_is_local=false, got %+v", stBody)
	}

	// 4. 运营商共享 CGNAT (100.64.x.x) 绝不信任其伪造的 X-Forwarded-For，也不视为本地直连
	cgReq := httptest.NewRequest(http.MethodGet, "/api/auth/status", nil)
	cgReq.RemoteAddr = "100.64.12.34:51234"
	cgReq.Header.Set("X-Forwarded-For", "192.168.1.5")
	if gotKey := clientIPKey(cgReq); gotKey != "100.64.12.34" {
		t.Fatalf("CGNAT peer must not trust spoofed XFF, got clientIPKey=%q", gotKey)
	}
	if isDirectLocalRequest(cgReq) {
		t.Fatalf("CGNAT peer must not be treated as direct local request")
	}

	// 5. 登出吊销的 JTI 必须持久化到 auth.json，重启重新打开 AuthStore 后仍拒绝旧 Cookie 重放
	outReq := httptest.NewRequest(http.MethodPost, "/api/auth/logout", nil)
	outReq.RemoteAddr = "192.168.31.2:41002"
	outReq.AddCookie(freshCookie)
	outRec := httptest.NewRecorder()
	h.ServeHTTP(outRec, outReq)
	if outRec.Code != http.StatusOK {
		t.Fatalf("logout failed: %d", outRec.Code)
	}
	reloaded, err := store.OpenAuth(s.cfg.DataDir, false)
	if err != nil {
		t.Fatalf("reopen AuthStore: %v", err)
	}
	if _, ok := reloaded.VerifySession(freshCookie.Value); ok {
		t.Fatalf("logged-out session token must stay revoked after AuthStore reload")
	}
}

func TestReAuditAuthHeaderSmugglingAndClientLocal(t *testing.T) {
	// 1. 首个值为空的重复反代头（如 X-Forwarded-For: "" + "203.0.113.5"，或 X-Forwarded-Proto: "" + "https"）必须全部识别
	r1 := httptest.NewRequest(http.MethodGet, "/api/auth/status", nil)
	r1.RemoteAddr = "172.17.0.1:41234"
	r1.Header.Add("X-Forwarded-For", "")
	r1.Header.Add("X-Forwarded-For", "203.0.113.5")
	r1.Header.Add("X-Forwarded-Proto", "   ")
	r1.Header.Add("X-Forwarded-Proto", "https")
	if !hasForwardingHeaders(r1) {
		t.Fatalf("hasForwardingHeaders must inspect all header values even when first value is blank")
	}
	if !isRequestHTTPS(r1) {
		t.Fatalf("isRequestHTTPS must inspect all X-Forwarded-Proto values even when first value is blank")
	}
	if isDirectLocalRequest(r1) {
		t.Fatalf("request with blank-first multi-value XFF must not be considered direct local")
	}

	// 2. XFF 仅含私网 IP 且同时携带伪造 X-Real-IP 时，clientIPKey 绝不得落入 X-Real-IP
	r2 := httptest.NewRequest(http.MethodPost, "/api/auth/login", nil)
	r2.RemoteAddr = "172.17.0.1:41235"
	r2.Header.Set("X-Forwarded-For", "10.0.0.5")
	r2.Header.Set("X-Real-IP", "1.2.3.4")
	if got := clientIPKey(r2); got != "172.17.0.1" {
		t.Fatalf("private XFF must not fall through to spoofed X-Real-IP, got %q", got)
	}

	// 3. handleAuthSetup / handleAuthLogin / handleAuthRevokeAll 在反代请求下均返回 client_is_local=false
	s := newTestServer(t)
	defer s.Close()
	h := s.Handler()

	setupReq := httptest.NewRequest(http.MethodPost, "/api/auth/setup", strings.NewReader(`{"username":"admin","password":"TestPassword!2026"}`))
	setupReq.RemoteAddr = "172.17.0.1:41240"
	setupReq.Header.Set("Content-Type", "application/json")
	setupReq.Header.Set("X-Forwarded-For", "198.51.100.7")
	setupRec := httptest.NewRecorder()
	h.ServeHTTP(setupRec, setupReq)
	if setupRec.Code != http.StatusOK {
		t.Fatalf("setup failed: %d %s", setupRec.Code, setupRec.Body.String())
	}
	var setupBody map[string]any
	_ = json.Unmarshal(setupRec.Body.Bytes(), &setupBody)
	if setupBody["client_is_local"] != false {
		t.Fatalf("proxied handleAuthSetup must report client_is_local=false, got %+v", setupBody)
	}

	loginReq := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(`{"username":"admin","password":"TestPassword!2026"}`))
	loginReq.RemoteAddr = "172.17.0.1:41241"
	loginReq.Header.Set("Content-Type", "application/json")
	loginReq.Header.Set("X-Forwarded-For", "198.51.100.7")
	loginRec := httptest.NewRecorder()
	h.ServeHTTP(loginRec, loginReq)
	if loginRec.Code != http.StatusOK {
		t.Fatalf("login failed: %d %s", loginRec.Code, loginRec.Body.String())
	}
	var loginBody map[string]any
	_ = json.Unmarshal(loginRec.Body.Bytes(), &loginBody)
	if loginBody["client_is_local"] != false {
		t.Fatalf("proxied handleAuthLogin must report client_is_local=false, got %+v", loginBody)
	}
	var sessCookie *http.Cookie
	for _, c := range loginRec.Result().Cookies() {
		if c.Name == sessionCookieName {
			sessCookie = c
		}
	}
	if sessCookie == nil {
		t.Fatalf("missing session cookie")
	}

	revReq := httptest.NewRequest(http.MethodPost, "/api/auth/revoke-all", strings.NewReader(`{}`))
	revReq.RemoteAddr = "172.17.0.1:41242"
	revReq.Header.Set("Content-Type", "application/json")
	revReq.Header.Set("X-Forwarded-For", "198.51.100.7")
	revReq.AddCookie(sessCookie)
	revRec := httptest.NewRecorder()
	h.ServeHTTP(revRec, revReq)
	if revRec.Code != http.StatusOK {
		t.Fatalf("revoke-all failed: %d %s", revRec.Code, revRec.Body.String())
	}
	var revBody map[string]any
	_ = json.Unmarshal(revRec.Body.Bytes(), &revBody)
	if revBody["client_is_local"] != false {
		t.Fatalf("proxied handleAuthRevokeAll must report client_is_local=false, got %+v", revBody)
	}

	// 4. X-Forwarded-Ssl: on 触发反代判定；多值 X-Real-IP 从右向左取可信反代追加的末值
	sslReq := httptest.NewRequest(http.MethodGet, "/api/auth/status", nil)
	sslReq.RemoteAddr = "172.17.0.1:41245"
	sslReq.Header.Set("X-Forwarded-Ssl", "on")
	if isDirectLocalRequest(sslReq) {
		t.Fatalf("X-Forwarded-Ssl: on must not be treated as direct local")
	}
	xriReq := httptest.NewRequest(http.MethodPost, "/api/auth/login", nil)
	xriReq.RemoteAddr = "172.17.0.1:41246"
	xriReq.Header.Add("X-Real-IP", "203.0.113.1")  // 客户端伪造在前的头
	xriReq.Header.Add("X-Real-IP", "198.51.100.20") // 反代追加在后的真实公网 IP
	if got := clientIPKey(xriReq); got != "198.51.100.20" {
		t.Fatalf("clientIPKey must take rightmost X-Real-IP value, got %q", got)
	}
}
