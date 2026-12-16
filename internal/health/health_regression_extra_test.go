package health

import (
	"os"
	"path/filepath"
	"testing"
)

func TestThermalRangeKeepsZeroAndNegativeTemperatures(t *testing.T) {
	sys := t.TempDir()
	write := func(rel, content string) {
		t.Helper()
		p := filepath.Join(sys, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("class/thermal/thermal_zone0/type", "test_zone\n")
	write("class/thermal/thermal_zone0/temp", "0\n")
	write("class/hwmon/hwmon0/name", "it8613\n")
	write("class/hwmon/hwmon0/temp1_input", "-5000\n")
	write("class/hwmon/hwmon0/temp2_input", "150000\n")
	th := collectThermalAndFans(sys, true)
	values := map[string]float64{}
	for _, z := range th.Zones {
		values[z.Name] = z.TempC
	}
	if v, ok := values["test_zone"]; !ok || v != 0 {
		t.Fatalf("0°C thermal zone was dropped: %+v", th.Zones)
	}
	if v, ok := values["it8613"]; !ok || v != -5 {
		t.Fatalf("-5°C hwmon input was dropped: %+v", th.Zones)
	}
	for _, z := range th.Zones {
		if z.TempC >= 140 {
			t.Fatalf("out-of-range temperature admitted: %+v", z)
		}
	}
}

func TestMemoryMissingSwapFreeDoesNotFabricateFullSwapUsed(t *testing.T) {
	proc := t.TempDir()
	if err := os.WriteFile(filepath.Join(proc, "meminfo"), []byte("MemTotal: 8192000 kB\nMemAvailable: 4096000 kB\nBuffers: 102400 kB\nCached: 204800 kB\nSwapTotal: 2097152 kB\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	m := collectMemory(proc, nil)
	if !m.Available || m.TotalMB != 8000 || m.UsedMB != 4000 {
		t.Fatalf("primary memory fields wrong: %+v", m)
	}
	if m.SwapTotalMB != 0 || m.SwapUsedMB != 0 {
		t.Fatalf("missing SwapFree fabricated swap usage: %+v", m)
	}
	if m.CachedMB != 300 {
		t.Fatalf("present cache fields lost: %+v", m)
	}
}

func TestLoadAvgMalformedProcessCountsAreNotFabricated(t *testing.T) {
	proc := t.TempDir()
	if err := os.WriteFile(filepath.Join(proc, "loadavg"), []byte("0.50 0.40 0.30 1/x 100\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	l1, l5, l15, run, total, ok := readLoadAvg(proc)
	if !ok || l1 != 0.5 || l5 != 0.4 || l15 != 0.3 {
		t.Fatalf("valid load values rejected: %v %v %v ok=%v", l1, l5, l15, ok)
	}
	if run != 0 || total != 0 {
		t.Fatalf("malformed process counts became values: run=%d total=%d", run, total)
	}
}
