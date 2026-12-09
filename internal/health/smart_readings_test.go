package health

import (
	"encoding/json"
	"testing"
	"time"
)

func TestSMARTReadingPresenceAndAssessment(t *testing.T) {
	testCases := []struct {
		name, payload, level string
		expected             map[string]string
	}{
		{"empty status and NVMe log", `{"smart_status":{},"nvme_smart_health_information_log":{}}`, "unknown", map[string]string{"media_errors": "null", "critical_warning": "null", "temp_c": "null", "power_on_hours": "null"}},
		{"partial ATA readings", `{"ata_smart_attributes":{"table":[{"id":5,"raw":{"value":0}},{"id":197,"raw":{}},{"id":9,"raw":{"string":"0"}}]}}`, "unknown", map[string]string{"reallocated_sector_ct": "0", "pending_sector_ct": "null", "uncorrectable_sector_ct": "null", "power_on_hours": "0"}},
		{"explicit healthy NVMe", `{"nvme_smart_health_information_log":{"critical_warning":0,"media_errors":0,"temperature":0,"power_on_hours":0}}`, "ok", map[string]string{"media_errors": "0", "critical_warning": "0", "temp_c": "0", "power_on_hours": "0"}},
		{"confirmed error in incomplete log", `{"nvme_smart_health_information_log":{"media_errors":2}}`, "crit", map[string]string{"media_errors": "2", "critical_warning": "null"}},
		{"explicit SMART failure", `{"smart_status":{"passed":false}}`, "crit", map[string]string{"smart_passed": "false"}},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			disk, err := ParseSmartJSON(DiskSMART{Device: "/dev/test"}, []byte(tc.payload))
			if err != nil || disk.HealthLevel != tc.level {
				t.Fatalf("got health %q, error %v, want %q", disk.HealthLevel, err, tc.level)
			}
			data, err := json.Marshal(disk)
			if err != nil {
				t.Fatal(err)
			}
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(data, &fields); err != nil {
				t.Fatal(err)
			}
			for key, want := range tc.expected {
				if got := string(fields[key]); got != want {
					t.Errorf("%s = %q, want %q", key, got, want)
				}
			}
		})
	}
}

func TestDiskTemperatureUsesOnlyExactAllowedSensor(t *testing.T) {
	sampled := time.Now()
	disks := []DiskSMART{
		{Device: "/dev/nvme0n1", Available: true},
		{Device: "/dev/nvme0n2", Available: true},
		{Device: "/dev/sda", SkipReason: "standby"},
		{Device: "/dev/sdb", SkipReason: "excluded"},
		{Device: "/dev/sdc", SkipReason: "breaker_timeout"},
	}
	thermal := ThermalInfo{SampledAt: &sampled, Zones: []ThermalZone{
		{Source: "hwmon", Chip: "nvme", Controller: "nvme0", Device: "/dev/nvme0n1", Channel: "hwmon0/temp1_input", Label: "Composite", TempC: 45.5},
		{Source: "hwmon", Chip: "nvme", Controller: "nvme0", TempC: 72},
		{Source: "hwmon", Chip: "drivetemp", Device: "/dev/sda", Channel: "hwmon1/temp1_input", TempC: 38},
		{Source: "hwmon", Chip: "drivetemp", Device: "/dev/sdb", Channel: "hwmon2/temp1_input", TempC: 39},
		{Source: "hwmon", Chip: "drivetemp", Device: "/dev/sdc", Channel: "hwmon3/temp1_input", TempC: 40},
	}}
	attachDiskTemperatures(disks, &thermal)
	if disk := disks[0]; disk.TempC != 45.5 || disk.TempSource != "hwmon" || disk.TempChannel != "hwmon0/temp1_input" || disk.TempSampledAt != &sampled {
		t.Fatalf("exact hwmon reading missing: %+v", disk)
	}
	for _, disk := range disks[1:] {
		if disk.Readings().TempC != nil {
			t.Fatalf("%s unexpectedly got a temperature", disk.Device)
		}
	}
	if len(thermal.Zones) != 2 {
		t.Fatalf("protected disks must not expose exact hwmon readings: %+v", thermal.Zones)
	}
}
