package store

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestOpenSettingsLegacyDefaultsSkipUSBSmart(t *testing.T) {
	dir := t.TempDir()
	// 模拟 v0.4.1 及更早版本的 settings.json（不含 skip_usb_smart / smart_exclude_disks 字段）
	legacyJSON := `{
  "show_lifespan_estimate": false,
  "endurance_factor": 1000,
  "temp_warn_hdd": 50,
  "temp_warn_nvme": 65,
  "spike_multiplier": 2.5,
  "daily_write_warn_gb": 20,
  "respect_standby": true,
  "report_mask_hostname": true,
  "report_mask_model_tail": true,
  "retention_days": 180,
  "flush_interval_min": 5,
  "idle_power_save": true,
  "enable_process_io": true,
  "quiet_access_log": true
}`
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(legacyJSON), 0o644); err != nil {
		t.Fatalf("write legacy settings: %v", err)
	}

	ss, err := OpenSettings(dir)
	if err != nil {
		t.Fatalf("OpenSettings: %v", err)
	}
	if !ss.ExistedOnBoot() {
		t.Fatalf("expected ExistedOnBoot() == true")
	}
	got := ss.Get()
	if !got.SkipUSBSmart {
		t.Fatalf("expected legacy settings upgrade to default SkipUSBSmart=true, got false")
	}
	if got.TempWarnHDD != 50 {
		t.Fatalf("expected TempWarnHDD=50 preserved, got %v", got.TempWarnHDD)
	}
	if len(got.SmartExcludeDisks) != 0 {
		t.Fatalf("expected empty SmartExcludeDisks, got %v", got.SmartExcludeDisks)
	}
}

func TestSettingsNormalizeSmartExcludeDisks(t *testing.T) {
	longName := strings.Repeat("a", 80)
	in := DefaultSettings()
	in.SkipUSBSmart = false
	in.SmartExcludeDisks = []string{
		"  /dev/sda ",
		"SDA",
		"",
		"  ",
		"0781:55ae",
		" Extreme 55AE ",
		longName,
	}

	got := in.Normalize()
	want := []string{
		"sda",
		"0781:55ae",
		"Extreme 55AE",
		strings.Repeat("a", 64),
	}
	if !reflect.DeepEqual(got.SmartExcludeDisks, want) {
		t.Fatalf("SmartExcludeDisks normalize mismatch:\ngot:  %#v\nwant: %#v", got.SmartExcludeDisks, want)
	}
	if got.SkipUSBSmart {
		t.Fatalf("expected explicit SkipUSBSmart=false to be preserved")
	}

	// 验证超过 32 条时截断
	many := DefaultSettings()
	for i := 0; i < 40; i++ {
		many.SmartExcludeDisks = append(many.SmartExcludeDisks, "disk-"+string(rune('a'+(i%26)))+string(rune('0'+(i/26))))
	}
	if n := len(many.Normalize().SmartExcludeDisks); n != 32 {
		t.Fatalf("expected cap at 32 items, got %d", n)
	}

	// 验证 Get/Update 返回副本不共享底层切片
	ss, err := OpenSettings(t.TempDir())
	if err != nil {
		t.Fatalf("OpenSettings: %v", err)
	}
	saved, err := ss.Save(got)
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	saved.SmartExcludeDisks[0] = "mutated"
	again := ss.Get()
	if again.SmartExcludeDisks[0] != "sda" {
		t.Fatalf("returned slice mutated internal store state: %v", again.SmartExcludeDisks)
	}
}
