package containertraffic

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestDockerStats(t *testing.T) {
	owner, peer, bridge := strings.Repeat("a", 64), strings.Repeat("b", 64), strings.Repeat("c", 64)
	host, noNetwork, unreadable, restarting := strings.Repeat("d", 64), strings.Repeat("e", 64), strings.Repeat("f", 64), strings.Repeat("1", 64)
	missingStatsID := strings.Repeat("2", 64)
	containers := []struct{ id, name, mode, sandbox string }{
		{owner, "vpn", "bridge", "owner-sandbox"},
		{peer, "client", "container:" + owner, ""},
		{bridge, "photos", "custom", "photos-sandbox"},
		{host, "discovery", "host", "host-sandbox"},
		{noNetwork, "offline", "none", "offline-sandbox"},
		{unreadable, "unreadable", "bridge", "unreadable-sandbox"},
		{restarting, "restarting", "bridge", "restarting-sandbox"},
		{missingStatsID, "missing-id", "bridge", "missing-id-sandbox"},
	}
	var mu sync.Mutex
	var statsIDs []string
	restartInspections := 0
	socket := filepath.Join(t.TempDir(), "s")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	fake := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("unexpected Docker method: %s", r.Method)
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		switch r.URL.Path {
		case "/version":
			fmt.Fprint(w, `{"ApiVersion":"1.52"}`)
			return
		case "/v1.52/containers/json":
			entries := make([]string, 0, len(containers))
			for _, c := range containers {
				entries = append(entries, fmt.Sprintf(`{"Id":%q,"Names":[%q],"HostConfig":{"NetworkMode":%q}}`, c.id, "/"+c.name, c.mode))
			}
			fmt.Fprint(w, "["+strings.Join(entries, ",")+"]")
			return
		}
		for _, c := range containers {
			prefix := "/v1.52/containers/" + c.id
			switch r.URL.Path {
			case prefix + "/json":
				started := "2026-12-08T01:00:00Z"
				if c.id == restarting {
					mu.Lock()
					restartInspections++
					if restartInspections > 1 {
						started = "2026-12-08T02:00:00Z"
					}
					mu.Unlock()
				}
				fmt.Fprintf(w, `{"Id":%q,"Name":%q,"HostConfig":{"NetworkMode":%q},"State":{"Running":true,"StartedAt":%q},"NetworkSettings":{"SandboxID":%q,"Networks":{"custom":{"NetworkID":"network","EndpointID":"endpoint"}}}}`, c.id, "/"+c.name, c.mode, started, c.sandbox)
				return
			case prefix + "/stats":
				if r.URL.Query().Get("stream") != "false" || r.URL.Query().Get("one-shot") != "true" {
					t.Errorf("Docker stats must be one-shot: %s", r.URL)
				}
				mu.Lock()
				statsIDs = append(statsIDs, c.id)
				mu.Unlock()
				switch c.id {
				case unreadable:
					fmt.Fprintf(w, `{"id":%q,"networks":{"eth0":{"rx_bytes":12}}}`, c.id)
				case missingStatsID:
					fmt.Fprint(w, `{"networks":{"eth0":{"rx_bytes":150,"tx_bytes":420}}}`)
				default:
					fmt.Fprintf(w, `{"id":%q,"networks":{"eth0":{"rx_bytes":150,"tx_bytes":420},"eth1":{"rx_bytes":0,"tx_bytes":9}}}`, c.id)
				}
				return
			}
		}
		http.NotFound(w, r)
	})}
	go fake.Serve(listener)
	t.Cleanup(func() { _ = fake.Close() })
	docker := newDockerReader(socket)
	t.Cleanup(docker.client.CloseIdleConnections)
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	samples, excluded, err := docker.collect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(samples) != 1 || samples[0].container.ID != bridge || samples[0].interfaces["eth0"] != (byteCounters{150, 420}) || samples[0].interfaces["eth1"] != (byteCounters{0, 9}) {
		t.Fatalf("bad samples: %#v", samples)
	}
	want := []Excluded{{"vpn", "shared_network"}, {"client", "shared_network"}, {"discovery", "host_network"}, {"offline", "no_network"}, {"unreadable", "stats_unavailable"}, {"restarting", "stats_unavailable"}, {"missing-id", "stats_unavailable"}}
	if !reflect.DeepEqual(excluded, want) {
		t.Fatalf("excluded = %#v, want %#v", excluded, want)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(statsIDs) != 4 {
		t.Fatalf("expected stats requests for only independently attributed containers, got %v", statsIDs)
	}
}

func TestClassifyRequiresVerifiedNamespaceOwner(t *testing.T) {
	ownerID := strings.Repeat("a", 64)
	otherID := strings.Repeat("b", 64)
	peerID := strings.Repeat("c", 64)
	containers := []container{{ID: otherID, Name: ownerID, HostsPath: "/docker/other/hosts"}, {ID: ownerID, Name: "owner", HostsPath: "/docker/owner/hosts"}, {ID: peerID, Name: "peer"}}
	for i := range containers {
		c := &containers[i]
		c.HostConfig.NetworkMode = "bridge"
		c.State.StartedAt = time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
		c.NetworkSettings.SandboxID = c.Name + "-sandbox"
		c.NetworkSettings.Networks = map[string]endpoint{"bridge": {"network", "endpoint"}}
	}
	containers[2].HostConfig.NetworkMode = "container:" + ownerID
	if got, want := classify(containers), []string{"", "shared_network", "shared_network"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("stable target ID should exclude the owner: got %v, want %v", got, want)
	}

	containers[0].Name = "owner"
	containers[1].Name = "renamed"
	containers[2].HostsPath = containers[1].HostsPath
	containers[2].HostConfig.NetworkMode = "container:owner"
	if got, want := classify(containers), []string{"", "shared_network", "shared_network"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("a reused name should not change the actual owner: got %v, want %v", got, want)
	}

	containers[2].HostsPath = ""
	if got, want := classify(containers), []string{"stats_unavailable", "stats_unavailable", "shared_network"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("unverified owner with a distinct sandbox: got %v, want %v", got, want)
	}

	containers[2].NetworkSettings.SandboxID = containers[1].NetworkSettings.SandboxID
	if got, want := classify(containers), []string{"", "shared_network", "shared_network"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("shared sandbox establishes the owner: got %v, want %v", got, want)
	}
}

func TestMeasureRequiresCompatibleConsecutiveCounters(t *testing.T) {
	baseline := observation{at: time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC), interfaces: map[string]byteCounters{"eth0": {500, 710}, "eth1": {210, 320}}}
	baseline.container.ID, baseline.container.Name = strings.Repeat("a", 64), "photos"
	baseline.container.State.StartedAt = baseline.at.Add(-time.Hour)
	baseline.container.NetworkSettings.SandboxID = "sandbox"
	baseline.container.NetworkSettings.Networks = map[string]endpoint{"bridge": {"net-id", "endpoint-id"}}
	next := baseline
	next.at = baseline.at.Add(pollInterval)
	next.interfaces = map[string]byteCounters{"eth0": {513, 727}, "eth1": {228, 320}}
	if record, ok := measure(baseline, next); !ok || record.ID != baseline.container.ID || record.RX != 31 || record.TX != 17 || record.End-record.Start != 300 {
		t.Fatalf("raw delta = %+v, %v", record, ok)
	}
	renamed := next
	renamed.container.Name = "new-name"
	if record, ok := measure(baseline, renamed); !ok || record.ID != baseline.container.ID || record.Name != renamed.container.Name {
		t.Fatalf("renamed delta = %+v, %v", record, ok)
	}
	for label, change := range map[string]func(*observation){
		"recreated":         func(o *observation) { o.container.ID = strings.Repeat("b", 64) },
		"restarted":         func(o *observation) { o.container.State.StartedAt = o.at },
		"changed namespace": func(o *observation) { o.container.NetworkSettings.SandboxID = "new-sandbox" },
		"changed endpoint": func(o *observation) {
			o.container.NetworkSettings.Networks["bridge"] = endpoint{"net-id", "new-endpoint"}
		},
		"changed interface": func(o *observation) { delete(o.interfaces, "eth0") },
		"counter reset":     func(o *observation) { o.interfaces["eth0"] = byteCounters{1, 2} },
		"missed interval":   func(o *observation) { o.at = baseline.at.Add(2 * pollInterval) },
	} {
		t.Run(label, func(t *testing.T) {
			changed := next
			changed.interfaces = maps.Clone(next.interfaces)
			changed.container.NetworkSettings.Networks = maps.Clone(next.container.NetworkSettings.Networks)
			change(&changed)
			if record, ok := measure(baseline, changed); ok {
				t.Fatalf("untracked interval credited: %+v", record)
			}
		})
	}
}

func TestContainerHistoryRestartAndCoverage(t *testing.T) {
	dir := historyDir(t.TempDir())
	local := time.FixedZone("UTC+05:30", (5*3600 + 30*60))
	midnight := time.Date(2026, 12, 8, 0, 0, 0, 0, local).Unix()
	day := dayKey(midnight)
	id := strings.Repeat("a", 64)
	first := delta{ID: id, Name: "photos", Start: midnight - 100, End: midnight + 100, RX: 205, TX: 400}
	second := delta{ID: id, Name: "photos", Start: midnight + 600, End: midnight + 900, RX: 60, TX: 120}
	veryOld := delta{ID: id, Name: "photos", Start: midnight - int64(31*dayLength/time.Second) - 100, End: midnight - int64(31*dayLength/time.Second), RX: 1, TX: 2}
	if saved, err := appendHistory(dir, []delta{first, veryOld}); err != nil || len(saved) != 2 {
		t.Fatalf("first append = %v, %v", saved, err)
	}
	f, err := os.OpenFile(filepath.Join(dir, day+".jsonl"), os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(`[{"n":"unterminated`); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if saved, err := appendHistory(dir, []delta{second}); err != nil || len(saved) != 1 {
		t.Fatalf("append after partial write = %v, %v", saved, err)
	}
	now := time.Unix(midnight+1000, 0).In(local)
	if err := pruneHistory(dir, now); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, dayKey(veryOld.End)+".jsonl")); !os.IsNotExist(err) {
		t.Fatalf("out-of-window day still present: %v", err)
	}
	days, err := loadHistory(dir, now)
	if err == nil {
		t.Fatal("expected the interrupted append to be reported while recovering valid batches")
	}
	s := New("/socket", "", false)
	s.history = days
	today, err := s.Report("today", now)
	if want := []Row{{Name: "photos", RXBytes: 60, TXBytes: 120, TrackedSeconds: 300}}; err != nil || !today.BoundarySkipped || !reflect.DeepEqual(today.Rows, want) {
		t.Fatalf("today report = %+v, %v, want %+v and skipped boundary", today, err, want)
	}
	for _, period := range []string{"24h", "7d", "30d"} {
		report, err := s.Report(period, now)
		if want := []Row{{"photos", 265, 520, 500}}; err != nil || report.BoundarySkipped || !reflect.DeepEqual(report.Rows, want) {
			t.Fatalf("%s rows = %+v, %v, want %+v", period, report.Rows, err, want)
		}
	}
}

func TestClockRollbackDoesNotRegressCoverageAfterRestart(t *testing.T) {
	dir := historyDir(t.TempDir())
	midnight := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
	last := delta{ID: strings.Repeat("a", 64), Name: "photos", Start: midnight.Unix() - 180, End: midnight.Unix() + 120, RX: 30}
	if _, err := appendHistory(dir, []delta{last}); err != nil {
		t.Fatal(err)
	}
	// The restarted process's clock is back on yesterday's date.
	days, err := loadHistory(dir, midnight.Add(-2*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	ends := days.coverageEnds()
	if ends.accept(delta{ID: last.ID, Name: "renamed", Start: last.Start - 60, End: last.End - 60}) {
		t.Fatal("a renamed container with overlapping persisted coverage after a clock rollback was accepted")
	}
	if !ends.accept(delta{ID: strings.Repeat("b", 64), Name: last.Name, Start: last.Start - 60, End: last.End - 60}) {
		t.Fatal("a different container was blocked by persisted coverage for the same name")
	}
	if !ends.accept(delta{ID: last.ID, Name: last.Name, Start: last.End, End: last.End + 300}) {
		t.Fatal("a sample starting at the end of the latest interval was rejected")
	}
}

func TestHistorySeparatesReusedNamesAndContinuesRenamedContainers(t *testing.T) {
	dir := historyDir(t.TempDir())
	midnight := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC).Unix()
	firstID := strings.Repeat("a", 64)
	secondID := firstID[:12] + strings.Repeat("b", 52)
	records := []delta{
		{ID: firstID, Name: "previous", Start: midnight - 360, End: midnight - 60, RX: 100, TX: 50},
		{ID: firstID, Name: "photos", Start: midnight + 60, End: midnight + 360, RX: 200, TX: 150},
		{ID: secondID, Name: "photos", Start: midnight + 420, End: midnight + 720, RX: 50, TX: 30},
		{Name: "photos", Start: midnight - 720, End: midnight - 420, RX: 25, TX: 5},
	}
	if saved, err := appendHistory(dir, records); err != nil || len(saved) != len(records) {
		t.Fatalf("append = %v, %v", saved, err)
	}
	now := time.Unix(midnight+900, 0).UTC()
	days, err := loadHistory(dir, now)
	if err != nil {
		t.Fatal(err)
	}
	s := New("/socket", "", false)
	s.history = days
	report, err := s.Report("24h", now)
	want := []Row{
		{"photos (aaaaaaaaaaaaa)", 300, 200, 600},
		{"photos (aaaaaaaaaaaab)", 50, 30, 300},
		{"photos（旧版按名称统计）", 25, 5, 300},
	}
	if err != nil || report.BoundarySkipped || !reflect.DeepEqual(report.Rows, want) {
		t.Fatalf("24h report = %+v, %v, want %+v", report, err, want)
	}
	payload, err := json.Marshal(report)
	if err != nil || strings.Contains(string(payload), firstID) || strings.Contains(string(payload), secondID) {
		t.Fatalf("unexpected report payload: %s, %v", payload, err)
	}

	rows, _ := days.rows(midnight-800, midnight)
	if want := []Row{{"previous", 100, 50, 300}, {"photos（旧版按名称统计）", 25, 5, 300}}; !reflect.DeepEqual(rows, want) {
		t.Fatalf("older rows = %+v, want %+v", rows, want)
	}
	if ends := days.coverageEnds(); !ends.accept(delta{ID: strings.Repeat("c", 64), Name: "photos", Start: midnight - 600, End: midnight - 300}) {
		t.Fatal("legacy name-only coverage should not block an identified container")
	}
}
