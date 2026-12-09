package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"emmcguard/internal/diskstats"
)

func TestDailyDiskRolling24hAPI(t *testing.T) {
	check := func(s *Server, device string, wantBytes uint64, wantSeconds int64) {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/api/daily-io?device=/dev/"+device+"&days=2", nil)
		res := httptest.NewRecorder()
		s.handleDailyIO(res, req)
		if res.Code != http.StatusOK {
			t.Fatalf("daily I/O for %s returned %d: %s", device, res.Code, res.Body.String())
		}
		var got struct {
			Device   string  `json:"device"`
			Bytes    *uint64 `json:"rolling_24h_written_bytes"`
			Seconds  *int64  `json:"rolling_24h_tracked_seconds"`
			Today    *uint64 `json:"today_written_bytes"`
			TodaySec *int64  `json:"today_tracked_seconds"`
		}
		if err := json.Unmarshal(res.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if got.Device != device || got.Bytes == nil || got.Seconds == nil || got.Today == nil || got.TodaySec == nil {
			t.Fatalf("missing per-device summary fields: %s", res.Body.String())
		}
		if *got.Bytes != wantBytes || *got.Seconds != wantSeconds {
			t.Fatalf("rolling stats for %s = %d bytes over %d seconds, want %d bytes over %d seconds", device, *got.Bytes, *got.Seconds, wantBytes, wantSeconds)
		}
	}

	s := newDailyDiskTestServer(t, Config{DataDir: t.TempDir()})
	now := time.Now().Truncate(time.Second)
	meta := diskstats.DiskMetadata{Identity: "drive-a", Epoch: diskstats.CounterEpoch{Boot: "boot", DiskSequence: 1}}
	s.dailyIO.RecordDisk("sda", meta, 5120, 10, now.Add(-10*time.Second))
	s.dailyIO.RecordDisk("sda", meta, 6144, 10, now)
	check(s, "sda", 1024, 10)
	check(s, "sdb", 0, 0)

	demo := newTestServer(t)
	check(demo, "sda", 46_200_000_000, 86400)
	check(demo, "sdb", 19_400_000_000, 86400)
	check(demo, "unavailable", 0, 0)
}
