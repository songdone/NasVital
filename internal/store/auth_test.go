package store

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestAuthStoreLifecycleAndSentinelReset(t *testing.T) {
	dir := t.TempDir()

	// 1. 全新部署：Initialized=false, Enabled=false
	as, err := OpenAuth(dir, false)
	if err != nil {
		t.Fatalf("OpenAuth: %v", err)
	}
	needsSetup, enabled := as.NeedsGate()
	if !needsSetup || enabled {
		t.Fatalf("fresh deploy expected needsSetup=true enabled=false, got %v %v", needsSetup, enabled)
	}

	// 2. 强化密码策略：8 位以上 + 至少两种字符，拦截含用户名/弱口令/连续顺子/重复字符
	if err := as.Setup("admin", "nas888", false); err != ErrAuthInvalidPassword {
		t.Fatalf("expected ErrAuthInvalidPassword for 6-char pw, got %v", err)
	}
	if err := as.Setup("admin", "12345678", false); err != ErrAuthWeakPassword {
		t.Fatalf("expected ErrAuthWeakPassword for 12345678, got %v", err)
	}
	if err := as.Setup("admin", "admin2026", false); err != ErrAuthWeakPassword {
		t.Fatalf("expected ErrAuthWeakPassword when password contains username, got %v", err)
	}
	if err := as.Setup("admin", "ab123456", false); err != ErrAuthWeakPassword {
		t.Fatalf("expected ErrAuthWeakPassword for sequential run, got %v", err)
	}
	if err := as.Setup("admin", "98765432", false); err != ErrAuthWeakPassword {
		t.Fatalf("expected ErrAuthWeakPassword for descending run, got %v", err)
	}
	if err := as.Setup("admin", "aa11aa11", false); err != ErrAuthWeakPassword {
		t.Fatalf("expected ErrAuthWeakPassword for <4 distinct chars, got %v", err)
	}
	if err := as.Setup("admin", "zspaceok", false); err != ErrAuthInvalidPassword {
		t.Fatalf("expected ErrAuthInvalidPassword for single char class, got %v", err)
	}
	if err := as.Setup("admin", "TestPass2026", false); err != nil {
		t.Fatalf("Setup with strong 8-char alphanumeric pw failed: %v", err)
	}
	needsSetup, enabled = as.NeedsGate()
	if needsSetup || !enabled {
		t.Fatalf("after setup expected needsSetup=false enabled=true, got %v %v", needsSetup, enabled)
	}

	// 3. 登录校验 & 会话签发校验
	if as.Authenticate("admin", "wrong") {
		t.Fatal("wrong password should fail")
	}
	if !as.Authenticate("admin", "TestPass2026") {
		t.Fatal("correct password should succeed")
	}
	tok, err := as.IssueSession(time.Hour)
	if err != nil {
		t.Fatalf("IssueSession: %v", err)
	}
	if u, ok := as.VerifySession(tok); !ok || u != "admin" {
		t.Fatalf("VerifySession failed: u=%q ok=%v", u, ok)
	}

	// 4. 修改密码后旧会话立刻作废
	if err := as.UpdateConfig(true, "wrong", "admin", "DemoPass998"); err != ErrAuthInvalidCredentials {
		t.Fatalf("expected ErrAuthInvalidCredentials on wrong current pw, got %v", err)
	}
	if err := as.UpdateConfig(true, "TestPass2026", "nasuser", "DemoPass998"); err != nil {
		t.Fatalf("UpdateConfig failed: %v", err)
	}
	if _, ok := as.VerifySession(tok); ok {
		t.Fatal("old session token should be invalidated after password/username change")
	}
	if !as.Authenticate("nasuser", "DemoPass998") {
		t.Fatal("new credentials should authenticate")
	}

	// 4b. 一键注销全部设备（旋转签名密钥）
	tok2, err := as.IssueSession(time.Hour)
	if err != nil {
		t.Fatalf("IssueSession 2: %v", err)
	}
	if err := as.RevokeAllSessions(); err != nil {
		t.Fatalf("RevokeAllSessions: %v", err)
	}
	if _, ok := as.VerifySession(tok2); ok {
		t.Fatal("session token should be invalid after RevokeAllSessions")
	}

	// 5. 关闭登录防护需验证当前密码
	if err := as.UpdateConfig(false, "DemoPass998", "", ""); err != nil {
		t.Fatalf("disable auth failed: %v", err)
	}
	needsSetup, enabled = as.NeedsGate()
	if needsSetup || enabled {
		t.Fatalf("disabled auth expected false/false, got %v/%v", needsSetup, enabled)
	}

	// 6. 重新开启无需重输密码（已有密码哈希）
	if err := as.UpdateConfig(true, "", "", ""); err != nil {
		t.Fatalf("re-enable auth failed: %v", err)
	}
	if !as.Authenticate("nasuser", "DemoPass998") {
		t.Fatal("re-enabled auth should preserve credentials")
	}

	// 7. 哨兵文件 RESET_PASSWORD 无需重启即可触发重置
	sentinel := filepath.Join(dir, "RESET_PASSWORD")
	if err := os.WriteFile(sentinel, []byte(""), 0o644); err != nil {
		t.Fatalf("write sentinel: %v", err)
	}
	if !as.CheckExternalReset() {
		t.Fatal("expected CheckExternalReset to trigger on RESET_PASSWORD")
	}
	if _, err := os.Stat(sentinel); !os.IsNotExist(err) {
		t.Fatal("sentinel file should be auto-removed after reset")
	}
	needsSetup, enabled = as.NeedsGate()
	if !needsSetup || enabled {
		t.Fatalf("after sentinel reset expected needsSetup=true enabled=false, got %v/%v", needsSetup, enabled)
	}
}

func TestAuthStoreLegacyUpgradeNotLocked(t *testing.T) {
	dir := t.TempDir()
	// 模拟老版本升级（已有 consent.json / history.jsonl，但还没有 auth.json 和 .auth_managed）
	if err := os.WriteFile(filepath.Join(dir, "history.jsonl"), []byte("{}\n"), 0o644); err != nil {
		t.Fatalf("write legacy history.jsonl: %v", err)
	}
	as, err := OpenAuth(dir, false)
	if err != nil {
		t.Fatalf("OpenAuth legacy: %v", err)
	}
	needsSetup, enabled := as.NeedsGate()
	if needsSetup || enabled {
		t.Fatalf("legacy upgrade expected needsSetup=false enabled=false, got %v/%v", needsSetup, enabled)
	}
	// 老版本无密码升级时若显式配置了环境变量，BootstrapFromEnv 应生效并返回 applied=true
	applied, err := as.BootstrapFromEnv("admin", "LegacyPass88")
	if err != nil || !applied {
		t.Fatalf("expected BootstrapFromEnv applied=true on legacy no-pw upgrade, got applied=%v err=%v", applied, err)
	}
	// 再次重启重复调用应跳过且返回 applied=false
	applied2, err := as.BootstrapFromEnv("admin", "LegacyPass88")
	if err != nil || applied2 {
		t.Fatalf("expected second BootstrapFromEnv applied=false, got applied=%v err=%v", applied2, err)
	}
}

func TestAuthStoreRestartAndDeleteAuthJsonNeverBypassSetup(t *testing.T) {
	dir := t.TempDir()
	// 1. 全新部署后尚未完成 Setup，即使期间写入了 daily_io.json 并重启容器，仍必须停留在首次建号页
	as1, err := OpenAuth(dir, false)
	if err != nil {
		t.Fatalf("OpenAuth fresh: %v", err)
	}
	if ns, en := as1.NeedsGate(); !ns || en {
		t.Fatalf("fresh expected needsSetup=true enabled=false, got %v/%v", ns, en)
	}
	if err := os.WriteFile(filepath.Join(dir, "daily_io.json"), []byte(`{}`), 0o644); err != nil {
		t.Fatalf("write daily_io: %v", err)
	}
	as2, err := OpenAuth(dir, false)
	if err != nil {
		t.Fatalf("OpenAuth after restart before setup: %v", err)
	}
	if ns, en := as2.NeedsGate(); !ns || en {
		t.Fatalf("restart before setup must STILL require setup, got needsSetup=%v enabled=%v", ns, en)
	}

	// 2. 完成 Setup 后，管理员删掉 auth.json 并重启容器，绝不可误判为老版本免密放行，必须回到首次建号页
	if err := as2.Setup("admin", "TestPass2026", false); err != nil {
		t.Fatalf("Setup: %v", err)
	}
	if err := os.Remove(filepath.Join(dir, "auth.json")); err != nil {
		t.Fatalf("remove auth.json: %v", err)
	}
	as3, err := OpenAuth(dir, false)
	if err != nil {
		t.Fatalf("OpenAuth after deleting auth.json: %v", err)
	}
	if ns, en := as3.NeedsGate(); !ns || en {
		t.Fatalf("deleted auth.json + restart must require setup, got needsSetup=%v enabled=%v", ns, en)
	}

	// 3. 0 字节损坏 auth.json 同样回到首次建号页而非免密放行
	if err := os.WriteFile(filepath.Join(dir, "auth.json"), nil, 0o600); err != nil {
		t.Fatalf("write 0-byte auth.json: %v", err)
	}
	as4, err := OpenAuth(dir, false)
	if err != nil {
		t.Fatalf("OpenAuth 0-byte auth.json: %v", err)
	}
	if ns, en := as4.NeedsGate(); !ns || en {
		t.Fatalf("0-byte auth.json must require setup, got needsSetup=%v enabled=%v", ns, en)
	}

	// 4. 支持空目录作为 RESET_PASSWORD 标记（适配 NAS 网页/App 文件管理新建文件夹），且审计日志保留 reset 记录
	if err := as4.Setup("admin", "TestPass2026", false); err != nil {
		t.Fatalf("Setup 4: %v", err)
	}
	tok, err := as4.IssueSessionWithRemember(time.Hour, false)
	if err != nil {
		t.Fatalf("IssueSessionWithRemember: %v", err)
	}
	// 单端退出吊销 JTI
	as4.RevokeSessionToken(tok)
	if _, ok := as4.VerifySession(tok); ok {
		t.Fatal("revoked session token must be rejected server-side")
	}

	sentinelDir := filepath.Join(dir, "RESET_PASSWORD")
	if err := os.Mkdir(sentinelDir, 0o755); err != nil {
		t.Fatalf("mkdir sentinel: %v", err)
	}
	if !as4.CheckExternalReset() {
		t.Fatal("expected CheckExternalReset to trigger on RESET_PASSWORD directory")
	}
	if _, err := os.Stat(sentinelDir); !os.IsNotExist(err) {
		t.Fatal("sentinel directory should be auto-removed after reset")
	}
	st := as4.Status(true)
	if len(st.AuditLog) == 0 || st.AuditLog[0].Action != "reset" {
		t.Fatalf("expected reset audit event recorded, got %+v", st.AuditLog)
	}
}
