package diskstats

import (
	"os"
	"path/filepath"
	"testing"
)

func writeIdentityFixture(t *testing.T, dir, attribute, value string) {
	t.Helper()
	path := filepath.Join(dir, attribute)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(value), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestReadDiskSamplePairsCounterWithSysfsInstance(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "block", "sda")
	writeIdentityFixture(t, dir, "dev", "8:0\n")
	writeIdentityFixture(t, dir, "diskseq", "21\n")
	writeIdentityFixture(t, dir, "stat", "4 0 64 800 18 0 987 500 0 300 500\n")
	writeIdentityFixture(t, dir, "device/wwid", "naa.50012300000000ab\n")
	input := RawStat{Device: "sda", DeviceNumber: "8:0", SectorsWritten: 100}
	raw, metadata, ok := ReadDiskSample(root, "boot-hash", input, DiskMetadata{})
	if !ok || raw.SectorsWritten != 987 || raw.WritesCompleted != 18 || metadata.Identity == "" || metadata.Epoch.DiskSequence != 21 {
		t.Fatalf("unexpected disk sample: %+v %+v (%v)", raw, metadata, ok)
	}
	input.DeviceNumber = "8:16"
	if _, _, ok := ReadDiskSample(root, "boot-hash", input, metadata); ok {
		t.Fatal("accepted counters paired with a different major:minor")
	}
	input.DeviceNumber = "8:0"
	writeIdentityFixture(t, dir, "diskseq", "22\n")
	if err := os.Remove(filepath.Join(dir, "stat")); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := ReadDiskSample(root, "boot-hash", input, metadata); ok {
		t.Fatal("paired a stale proc counter with a new diskseq")
	}
	if err := os.Remove(filepath.Join(dir, "diskseq")); err != nil {
		t.Fatal(err)
	}
	if raw, _, ok := ReadDiskSample(root, "boot-hash", input, metadata); !ok || raw.SectorsWritten != 100 {
		t.Fatalf("expected proc-only fallback without diskseq, got %+v (%v)", raw, ok)
	}
}

func TestDiskIdentityUsesNamespaceOrMediumIdentifiers(t *testing.T) {
	t.Run("NVMe namespaces", func(t *testing.T) {
		first, second := t.TempDir(), t.TempDir()
		for _, dir := range []string{first, second} {
			writeIdentityFixture(t, dir, "device/serial", "controller-serial-42\n")
		}
		writeIdentityFixture(t, first, "nsid", "1\n")
		writeIdentityFixture(t, second, "nsid", "2\n")
		a, b := readDiskIdentity(first, "nvme0n1"), readDiskIdentity(second, "nvme0n2")
		if a == "" || b == "" || a == b || a != readDiskIdentity(first, "nvme1n1") {
			t.Fatalf("namespace digests should differ and ignore controller enumeration: %q %q", a, b)
		}
	})
	t.Run("SATA serial from cached VPD", func(t *testing.T) {
		dir := t.TempDir()
		writeIdentityFixture(t, dir, "device/model", "model-only\n")
		writeIdentityFixture(t, dir, "device/wwid", "naa.0000000000000000\n")
		if id := readDiskIdentity(dir, "sda"); id != "" {
			t.Fatalf("model and placeholder WWID should not identify the disk: %q", id)
		}
		writeIdentityFixture(t, dir, "device/vpd_pg80", "\x00\x80\x00\x08SP3CT47Y")
		if id := readDiskIdentity(dir, "sda"); id == "" || id != readDiskIdentity(dir, "sdb") {
			t.Fatalf("cached serial should identify the disk across names: %q", id)
		}
	})
	t.Run("USB bridge does not identify removable media", func(t *testing.T) {
		root := t.TempDir()
		dir := filepath.Join(root, "block", "sda")
		usb := filepath.Join(root, "devices", "usb3", "3-2", "0:0:0:0")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		writeIdentityFixture(t, usb, "wwid", "t10.bridge-serial\n")
		writeIdentityFixture(t, usb, "serial", "bridge-serial\n")
		if err := os.Symlink(usb, filepath.Join(dir, "device")); err != nil {
			t.Fatal(err)
		}
		if id := readDiskIdentity(dir, "sda"); id != "" {
			t.Fatalf("bridge information should not identify removable media: %q", id)
		}
		writeIdentityFixture(t, usb, "wwid", "naa.50012300000000ab\n")
		if id := readDiskIdentity(dir, "sda"); id == "" {
			t.Fatal("expected usable device-provided WWID behind USB")
		}
	})
}
