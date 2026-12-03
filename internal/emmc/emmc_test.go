package emmc

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLookupManufacturerFormats(t *testing.T) {
	cases := []struct {
		raw  string
		want string
	}{
		{"0x000015", "Samsung"},
		{"0x00000015", "Samsung"},
		{"0x15", "Samsung"},
		{"0x000090", "SK Hynix"},
		{"0x000011", "Toshiba / Kioxia"},
		{"0x000013", "Micron"},
		{"0x0000fe", "Micron"},
		{"0x000045", "SanDisk / Western Digital"},
		{"0x000088", "FORESEE / Longsys"},
		{"0x0000d6", "FORESEE / Longsys"},
		{"0x00009b", "YMTC"},
		{"0x0000f4", "BIWIN"},
		{"0x000077", ""},
	}
	for _, tc := range cases {
		if got := LookupManufacturer(tc.raw); got != tc.want {
			t.Errorf("LookupManufacturer(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}
}

func TestLookupFlashRef(t *testing.T) {
	ref := LookupFlashRef("0x000015", "Samsung", "BJTD4R")
	if ref == nil || ref.NANDType != "MLC" || ref.PartNumber != "KLMBG2JETD-B041" {
		t.Fatalf("expected Samsung BJTD4R -> MLC KLMBG2JETD-B041, got %+v", ref)
	}

	// BayHub 桥接型号字符串提取
	bridged := LookupFlashRef("", "Samsung", "BAYHUB Samsung-BJTD4R-0x0003-32GB")
	if bridged == nil || bridged.NANDType != "MLC" {
		t.Fatalf("expected BayHub bridged BJTD4R -> MLC, got %+v", bridged)
	}

	// 2-bit MLC
	mlc := LookupFlashRef("0x000015", "Samsung", "BGND3R")
	if mlc == nil || mlc.NANDType != "MLC" {
		t.Fatalf("expected Samsung BGND3R -> MLC, got %+v", mlc)
	}

	// SanDisk iNAND 7232 TLC
	tlc := LookupFlashRef("0x000045", "SanDisk / Western Digital", "DF4032")
	if tlc == nil || tlc.NANDType != "TLC" || tlc.PartNumber != "SDINADF4-32G" {
		t.Fatalf("expected SanDisk DF4032 -> TLC SDINADF4-32G, got %+v", tlc)
	}

	// 跨厂商 manfid 不一致时必须拒绝误匹配
	if bad := LookupFlashRef("0x000090", "SK Hynix", "BJTD4R"); bad != nil {
		t.Fatalf("expected nil on vendor mismatch, got %+v", bad)
	}

	// 未知型号必须老实返回 nil，绝不臆测
	if unk := LookupFlashRef("0x000088", "FORESEE / Longsys", "F032G-CUSTOM"); unk != nil {
		t.Fatalf("expected nil for unknown PNM, got %+v", unk)
	}
}

func TestScanDevicesReadsRealSixDigitManfidAndFwrev(t *testing.T) {
	sysRoot := t.TempDir()
	devDir := filepath.Join(sysRoot, "block", "mmcblk0", "device")
	if err := os.MkdirAll(devDir, 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(rel, content string) {
		if err := os.WriteFile(filepath.Join(sysRoot, rel), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("block/mmcblk0/size", "62500000\n")
	write("block/mmcblk0/device/name", "BJTD4R\n")
	write("block/mmcblk0/device/manfid", "0x000015\n")
	write("block/mmcblk0/device/fwrev", "0x06\n")
	write("block/mmcblk0/device/date", "08/2024\n")
	write("block/mmcblk0/device/life_time", "0x0b 0x0b\n")
	write("block/mmcblk0/device/pre_eol_info", "0x01\n")

	devs, err := ScanDevices(sysRoot)
	if err != nil {
		t.Fatalf("ScanDevices failed: %v", err)
	}
	if len(devs) != 1 {
		t.Fatalf("expected 1 device, got %d", len(devs))
	}
	d := devs[0]
	if d.ManufacturerName != "Samsung" {
		t.Fatalf("expected ManufacturerName Samsung for 0x000015, got %q", d.ManufacturerName)
	}
	if d.FirmwareRev != "0x06" {
		t.Fatalf("expected FirmwareRev 0x06, got %q", d.FirmwareRev)
	}
	if d.FlashRef == nil || d.FlashRef.NANDType != "MLC" {
		t.Fatalf("expected FlashRef MLC, got %+v", d.FlashRef)
	}
	if d.Health.Level != "warn" {
		t.Fatalf("expected calm warn level for 0x0b + EOL 0x01, got %q", d.Health.Level)
	}
}

func TestScanDevicesSkipsSDCardAndHandlesZeroLifeTimeWithEOLWarn(t *testing.T) {
	sysRoot := t.TempDir()
	write := func(rel, content string) {
		p := filepath.Join(sysRoot, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// SD 卡必须跳过，不能冒充板载 eMMC
	write("block/mmcblk1/size", "124735488\n")
	write("block/mmcblk1/device/type", "SD\n")
	write("block/mmcblk1/device/name", "SC64G\n")
	write("block/mmcblk1/device/life_time", "0x01 0x01\n")

	// eMMC 上报 life_time=0x00 但 pre_eol_info=0x02 时绝不能被掩盖为 unknown
	write("block/mmcblk0/size", "62500000\n")
	write("block/mmcblk0/device/type", "MMC\n")
	write("block/mmcblk0/device/name", "BJTD4R\n")
	write("block/mmcblk0/device/manfid", "0x000015\n")
	write("block/mmcblk0/device/life_time", "0x00 0x00\n")
	write("block/mmcblk0/device/pre_eol_info", "0x02\n")

	devs, err := ScanDevices(sysRoot)
	if err != nil {
		t.Fatalf("ScanDevices failed: %v", err)
	}
	if len(devs) != 1 || devs[0].Name != "mmcblk0" {
		t.Fatalf("expected only mmcblk0 (SD card skipped), got %+v", devs)
	}
	if devs[0].Health.Level != "warn" {
		t.Fatalf("expected warn when life_time=0x00 and pre_eol_info=0x02, got %q (%s)", devs[0].Health.Level, devs[0].Health.Headline)
	}
}

func TestRound2EmmcReservedAndEOLFallback(t *testing.T) {
	sysRoot := t.TempDir()
	write := func(rel, content string) {
		p := filepath.Join(sysRoot, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// 1. life_time=0x00 + pre_eol_info=0x01：未知精确磨损百分比时 UsedPercent 必须保持 -1（而非误报 0% / 剩余 100%）
	write("block/mmcblk0/size", "62500000\n")
	write("block/mmcblk0/device/type", "MMC\n")
	write("block/mmcblk0/device/name", "BJTD4R\n")
	write("block/mmcblk0/device/life_time", "0x00 0x00\n")
	write("block/mmcblk0/device/pre_eol_info", "0x01\n")

	// 2. life_time=0x0c 0x0c（JEDEC 保留值 > 0x0B）+ pre_eol_info=0x01：绝不能误判为 0x0B 超出标称或 100% 磨损
	write("block/mmcblk1/size", "62500000\n")
	write("block/mmcblk1/device/type", "MMC\n")
	write("block/mmcblk1/device/name", "AJTD4R\n")
	write("block/mmcblk1/device/life_time", "0x0c 0x0c\n")
	write("block/mmcblk1/device/pre_eol_info", "0x01\n")

	devs, err := ScanDevices(sysRoot)
	if err != nil {
		t.Fatalf("ScanDevices failed: %v", err)
	}
	if len(devs) != 2 {
		t.Fatalf("expected 2 devices, got %d", len(devs))
	}
	for _, d := range devs {
		if d.Health.Level != "ok" {
			t.Fatalf("%s: expected ok level under pre_eol_info=0x01 fallback, got %q (%s)", d.Name, d.Health.Level, d.Health.Headline)
		}
		if d.Health.UsedPercent != -1 {
			t.Fatalf("%s: expected UsedPercent=-1 when life_time is 0 or reserved, got %d", d.Name, d.Health.UsedPercent)
		}
	}
}

func TestV043MixedValidAndReservedLifeTimeDoesNotFallBackToOK(t *testing.T) {
	sysRoot := t.TempDir()
	write := func(rel, content string) {
		p := filepath.Join(sysRoot, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("block/mmcblk0/size", "62500000\n")
	write("block/mmcblk0/device/type", "MMC\n")
	write("block/mmcblk0/device/name", "BJTD4R\n")
	write("block/mmcblk0/device/life_time", "0x0b 0xff\n")
	write("block/mmcblk0/device/pre_eol_info", "0x01\n")

	devs, err := ScanDevices(sysRoot)
	if err != nil || len(devs) != 1 {
		t.Fatalf("ScanDevices failed: devs=%+v err=%v", devs, err)
	}
	if devs[0].Health.Level != "warn" || devs[0].Health.UsedPercent != 100 {
		t.Fatalf("0x0b 0xff must stay warn / 100%% instead of falling back to ok via pre_eol_info=1, got %+v", devs[0].Health)
	}
}
