package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"emmcguard/internal/containertraffic"
	"emmcguard/internal/health"
	"emmcguard/internal/iotop"
	"emmcguard/internal/store"
)

func TestRealModeWithUnavailableSourcesDoesNotInventData(t *testing.T) {
	t.Setenv("EMMCGUARD_DOCKER_STATS_SOCKET", "")
	cfg := Config{DataDir: t.TempDir(), SysRoot: t.TempDir(), ProcRoot: t.TempDir(),
		InitAuthUser: "local-audit", InitAuthPass: "SourceAuditTest-59"}
	s, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	app := s.Handler()
	credentials, err := json.Marshal(map[string]string{"username": cfg.InitAuthUser, "password": cfg.InitAuthPass})
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/api/auth/login", bytes.NewReader(credentials))
	request.Header.Set("Content-Type", "application/json")
	login := httptest.NewRecorder()
	app.ServeHTTP(login, request)
	if login.Code != http.StatusOK || len(login.Result().Cookies()) == 0 {
		t.Fatalf("could not authenticate test session: HTTP %d", login.Code)
	}
	read := func(path string, target any) {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		for _, cookie := range login.Result().Cookies() {
			req.AddCookie(cookie)
		}
		res := httptest.NewRecorder()
		app.ServeHTTP(res, req)
		if err := json.Unmarshal(res.Body.Bytes(), target); res.Code != http.StatusOK || err != nil {
			t.Fatalf("%s HTTP %d decode=%v: %s", path, res.Code, err, res.Body.String())
		}
	}
	var hardware healthResponse
	read("/api/health", &hardware)
	if hardware.Demo || hardware.Overall != "unknown" || hardware.Error == "" || len(hardware.Devices) != 0 {
		t.Fatalf("unavailable sysfs reported hardware: %+v", hardware)
	}
	var live health.SystemInfo
	read("/api/system", &live)
	if live.CPU.Available || live.CPU.LoadAvailable || live.Memory.Available || live.Network.Available ||
		live.Thermal.Available || len(live.Thermal.Zones) != 0 || len(live.Thermal.Fans) != 0 || len(live.Disks) != 0 {
		t.Fatalf("unavailable procfs/sysfs reported resources: %+v", live)
	}
	for _, sample := range live.Series {
		if sample.CPUPercent != nil || sample.MemPercent != nil || sample.RxBps != nil || sample.TxBps != nil {
			t.Fatalf("missing sample became a chart measurement: %+v", sample)
		}
	}
	var hostHistory store.HostHistoryReport
	read("/api/system-history?period=24h", &hostHistory)
	if hostHistory.Demo || hostHistory.Summary.CPUSeconds != 0 || hostHistory.Summary.MemSeconds != 0 || hostHistory.Summary.NetworkSeconds != 0 {
		t.Fatalf("unavailable host source generated historical coverage: %+v", hostHistory.Summary)
	}
	var block store.BlockWriteReport
	read("/api/write-window?device=sda&period=24h", &block)
	if block.Demo || block.Disk.TrackedSeconds != 0 || block.PartitionComparable || len(block.Partitions) != 0 {
		t.Fatalf("unknown disk has fictitious measurements: %+v", block)
	}
	var writers iotop.Snapshot
	read("/api/writers?period=24h", &writers)
	if writers.Demo || writers.Available || len(writers.Writers) != 0 {
		t.Fatalf("missing process monitoring yielded a ranking: %+v", writers)
	}
	var docker containertraffic.Report
	read("/api/container-traffic?period=24h", &docker)
	if docker.Demo || docker.Enabled || len(docker.Rows) != 0 {
		t.Fatalf("disabled Docker source generated traffic: %+v", docker)
	}
	var export SanitizedReport
	read("/api/report", &export)
	if export.Demo || export.OverallLevel != "unknown" || export.System.MaxTempC != nil || export.System.RxBytesPerSec != nil || export.System.TxBytesPerSec != nil {
		t.Fatalf("missing hardware or network promoted to measured data: %+v", export)
	}
}
