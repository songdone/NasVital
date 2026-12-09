package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"emmcguard/internal/containertraffic"
	webui "emmcguard/web"
)

func TestContainerTrafficRoute(t *testing.T) {
	for _, tc := range []struct {
		name, socket, status string
		demo, enabled        bool
	}{
		{name: "production defaults", status: "disabled"},
		{name: "demo ignores socket", socket: "/unused/socket", status: "demo", demo: true, enabled: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("EMMCGUARD_DOCKER_STATS_SOCKET", tc.socket)
			dir := t.TempDir()
			server, err := New(Config{
				DataDir: dir, WebFS: webui.Files, Demo: tc.demo,
				SysRoot: t.TempDir(), ProcRoot: t.TempDir(), ScanInterval: time.Minute,
			})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(server.Close)
			h := server.Handler()
			unauth := httptest.NewRecorder()
			h.ServeHTTP(unauth, httptest.NewRequest(http.MethodGet, "/api/container-traffic", nil))
			if unauth.Code != http.StatusUnauthorized {
				t.Fatalf("expected standard API auth gate, got %d", unauth.Code)
			}
			// The route and its JSON contract can now be checked independent of session setup.
			server.auth = nil
			for _, period := range []string{"today", "24h", "7d", "30d"} {
				res := httptest.NewRecorder()
				h.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/api/container-traffic?period="+period, nil))
				var payload containertraffic.Report
				if err := json.Unmarshal(res.Body.Bytes(), &payload); res.Code != http.StatusOK || err != nil {
					t.Fatalf("%s: status %d, decode error %v, body %s", period, res.Code, err, res.Body)
				}
				if payload.Enabled != tc.enabled || payload.Demo != tc.demo || payload.Status != tc.status || payload.Period != period || payload.Rows == nil || payload.Excluded == nil {
					t.Fatalf("%s: unexpected payload %+v", period, payload)
				}
				if period != "today" && (len(payload.Rows) > 0) != tc.demo {
					t.Fatalf("%s: unexpected rows %+v", period, payload.Rows)
				}
			}
			if server.containerTraffic.CollectsDocker() {
				t.Fatal("default or demo mode registered a Docker collector")
			}
			if _, err := os.Stat(filepath.Join(dir, "container-traffic")); !os.IsNotExist(err) {
				t.Fatalf("default or demo mode touched container traffic history: %v", err)
			}
			invalid := httptest.NewRecorder()
			h.ServeHTTP(invalid, httptest.NewRequest(http.MethodGet, "/api/container-traffic?period=1h", nil))
			if invalid.Code != http.StatusBadRequest {
				t.Fatalf("invalid period returned %d", invalid.Code)
			}
			post := httptest.NewRecorder()
			h.ServeHTTP(post, httptest.NewRequest(http.MethodPost, "/api/container-traffic", nil))
			if post.Code != http.StatusMethodNotAllowed {
				t.Fatalf("POST returned %d", post.Code)
			}
		})
	}
}
