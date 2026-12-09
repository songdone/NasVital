package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"emmcguard/internal/store"
	webui "emmcguard/web"
)

func TestSystemHistoryRouteAuthenticatesAndPersistsHostSamples(t *testing.T) {
	proc, sys := t.TempDir(), t.TempDir()
	writeTestFile(t, filepath.Join(proc, "1/root/sys/class/net/eth0/ifindex"), "3\n")
	setCounters := func(user, idle, rx, tx int) {
		writeTestFile(t, filepath.Join(proc, "stat"), fmt.Sprintf("cpu %d 0 20 %d 10 0 0 0\ncpu0 0 0 0 0\n", user, idle))
		writeTestFile(t, filepath.Join(proc, "meminfo"), "MemTotal: 100000 kB\nMemAvailable: 74000 kB\n")
		writeTestFile(t, filepath.Join(proc, "1/net/dev"), fmt.Sprintf("eth0: %d 0 0 0 0 0 0 0 %d 0 0 0 0 0 0 0\n", rx, tx))
	}
	setCounters(100, 400, 1300, 1000)
	cfg := Config{
		DataDir: t.TempDir(), SysRoot: sys, ProcRoot: proc, WebFS: webui.Files,
		InitAuthUser: "host-test", InitAuthPass: "Local-test-credential-39",
	}
	s, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	const endpoint = "/api/system-history?period=24h"
	unauthenticated := httptest.NewRecorder()
	s.Handler().ServeHTTP(unauthenticated, httptest.NewRequest(http.MethodGet, endpoint, nil))
	if unauthenticated.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated route status %d", unauthenticated.Code)
	}
	login := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(`{"username":"host-test","password":"Local-test-credential-39"}`))
	login.Header.Set("Content-Type", "application/json")
	loggedIn := httptest.NewRecorder()
	s.Handler().ServeHTTP(loggedIn, login)
	cookies := loggedIn.Result().Cookies()
	if loggedIn.Code != http.StatusOK || len(cookies) == 0 {
		t.Fatalf("login failed: %d %s", loggedIn.Code, loggedIn.Body.String())
	}
	get := func(server *Server, method, path string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, nil)
		for _, cookie := range cookies {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		server.Handler().ServeHTTP(w, r)
		return w
	}
	report := func(server *Server) store.HostHistoryReport {
		t.Helper()
		w := get(server, http.MethodGet, endpoint)
		var payload store.HostHistoryReport
		if err := json.Unmarshal(w.Body.Bytes(), &payload); w.Code != http.StatusOK || err != nil {
			t.Fatalf("history request: status=%d, decode error=%v, body=%s", w.Code, err, w.Body.String())
		}
		return payload
	}
	empty := report(s)
	if empty.Demo || empty.Summary.CPUAvg != nil || empty.Summary.MemAvg != nil || empty.Summary.NetworkSeconds != 0 || len(empty.Buckets) < 96 {
		t.Fatalf("startup invented history: %+v", empty.Summary)
	}
	bad := get(s, http.MethodGet, "/api/system-history?period=1y")
	if bad.Code != http.StatusBadRequest {
		t.Fatalf("invalid period response = %d", bad.Code)
	}
	bad = get(s, http.MethodPost, endpoint)
	if bad.Code != http.StatusMethodNotAllowed || bad.Header().Get("Allow") != http.MethodGet {
		t.Fatalf("unexpected method response: %d %s", bad.Code, bad.Header())
	}

	setCounters(130, 470, 1423, 1456)
	s.sampleSystem(false)
	sampled := report(s).Summary
	if sampled.CPUAvg == nil || *sampled.CPUAvg != 30 || sampled.MemAvg == nil || *sampled.MemAvg != 26 || sampled.RxBytes != 123 || sampled.TxBytes != 456 || sampled.NetworkSeconds <= 0 {
		t.Fatalf("history sampler failed to capture observed deltas: %+v", sampled)
	}
	s.Close()
	reopened, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	restored := report(reopened).Summary
	if restored.CPUAvg == nil || *restored.CPUAvg != 30 || restored.CPUSeconds != sampled.CPUSeconds || restored.MemSeconds != sampled.MemSeconds || restored.RxBytes != 123 || restored.TxBytes != 456 || restored.NetworkSeconds != sampled.NetworkSeconds {
		t.Fatalf("graceful restart lost history: %+v", restored)
	}
}

func TestSystemHistoryDemoKeepsSyntheticDataOutOfDiskHistory(t *testing.T) {
	s := newTestServer(t)
	defer s.Close()
	w := httptest.NewRecorder()
	s.handleSystemHistory(w, httptest.NewRequest(http.MethodGet, "/api/system-history?period=30d", nil))
	var payload store.HostHistoryReport
	if err := json.Unmarshal(w.Body.Bytes(), &payload); w.Code != http.StatusOK || err != nil || !payload.Demo || payload.Summary.CPUAvg == nil || payload.Summary.RxBytes == 0 {
		t.Fatalf("invalid demo history: status=%d error=%v demo=%v summary=%+v", w.Code, err, payload.Demo, payload.Summary)
	}
	if _, err := os.Stat(filepath.Join(s.cfg.DataDir, "host-telemetry-v2")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("demo wrote host telemetry: %v", err)
	}
}
