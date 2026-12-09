package diskstats

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// CounterEpoch identifies one kernel instance of a disk counter. DiskSequence
// comes from block/diskseq and is only unique within a host boot.
type CounterEpoch struct {
	Boot         string `json:"boot,omitempty"`
	DiskSequence uint64 `json:"disk_sequence,omitempty"`
	DeviceNumber string `json:"device_number,omitempty"`
}

// DiskMetadata contains only digests of hardware or boot identifiers.
type DiskMetadata struct {
	Identity          string
	Epoch             CounterEpoch
	AmbiguousIdentity bool // Multiple active device names reported this identity.
	Reappeared        bool // The prior successful scan did not contain this disk.
}

func digest(kind string, values ...string) string {
	hash := sha256.Sum256([]byte(kind + "\x00" + strings.Join(values, "\x00")))
	return hex.EncodeToString(hash[:])
}

func readAttribute(dir, name string) string {
	value, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(value))
}

// ReadBootID uses the same proc mount as the disk counters. btime is a
// fallback for proc mounts which omit sys/kernel/random/boot_id.
func ReadBootID(procRoot string) string {
	procRoot = resolveProcRoot(procRoot)
	if id := readAttribute(procRoot, "sys/kernel/random/boot_id"); id != "" {
		return digest("boot-id", id)
	}
	for _, line := range strings.Split(readAttribute(procRoot, "stat"), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && fields[0] == "btime" {
			return digest("boot-time", fields[1])
		}
	}
	return ""
}

// ReadDiskSample reads cached kernel attributes, without opening the device.
// A sysfs stat sample, when available, is bracketed by diskseq reads to keep
// the sampled counter paired with the same disk instance during hotplug.
func ReadDiskSample(sysRoot, boot string, raw RawStat, previous DiskMetadata) (RawStat, DiskMetadata, bool) {
	if filepath.Base(raw.Device) != raw.Device || raw.Device == "." || raw.Device == ".." {
		return raw, DiskMetadata{}, false
	}
	if sysRoot == "" {
		sysRoot = "/sys"
	}
	dir := filepath.Join(sysRoot, "block", raw.Device)
	epoch := CounterEpoch{Boot: boot, DeviceNumber: raw.DeviceNumber}
	if dev := readAttribute(dir, "dev"); dev != "" && dev != raw.DeviceNumber {
		return raw, DiskMetadata{}, false
	}
	diskseq := readAttribute(dir, "diskseq")
	epoch.DiskSequence, _ = strconv.ParseUint(diskseq, 10, 64)
	metadata := DiskMetadata{Epoch: epoch}
	if epoch.DiskSequence != 0 && boot != "" && previous.Epoch == epoch && previous.Identity != "" {
		metadata.Identity = previous.Identity
	} else {
		metadata.Identity = readDiskIdentity(dir, raw.Device)
	}
	// /sys/block/<disk>/stat shares the counter layout of /proc/diskstats,
	// without its device-number and name columns.
	pairedStat := false
	if fields := strings.Fields(readAttribute(dir, "stat")); len(fields) >= 7 {
		reads, readsErr := strconv.ParseUint(fields[0], 10, 64)
		readSectors, readSectorsErr := strconv.ParseUint(fields[2], 10, 64)
		writes, writesErr := strconv.ParseUint(fields[4], 10, 64)
		writtenSectors, writtenSectorsErr := strconv.ParseUint(fields[6], 10, 64)
		if readsErr == nil && readSectorsErr == nil && writesErr == nil && writtenSectorsErr == nil {
			raw.ReadsCompleted, raw.SectorsRead = reads, readSectors
			raw.WritesCompleted, raw.SectorsWritten = writes, writtenSectors
			pairedStat = true
		}
	}
	if (epoch.DiskSequence != 0 && !pairedStat) || readAttribute(dir, "diskseq") != diskseq {
		// The proc snapshot could belong to the previous instance, so
		// a known diskseq requires the corresponding sysfs counter.
		return raw, DiskMetadata{}, false
	}
	return raw, metadata, true
}

func usableIdentifier(value string) bool {
	value = strings.ToLower(strings.TrimSpace(value))
	switch value {
	case "", "unknown", "none", "n/a", "not specified", "default", "123456789", "0123456789":
		return false
	}
	// Discard the all-zero and all-ones values used by some firmware.
	return strings.Trim(value, "0f.-:_ ") != ""
}

func stableWWID(wwid string) bool {
	prefix, value, found := strings.Cut(wwid, ".")
	return found && (prefix == "naa" || prefix == "eui" || prefix == "uuid") && usableIdentifier(value)
}

func readDiskIdentity(dir, name string) string {
	if strings.HasPrefix(name, "mmcblk") {
		if cid := readAttribute(dir, "device/cid"); usableIdentifier(cid) {
			return digest("mmc-cid", strings.ToLower(cid))
		}
		return ""
	}
	if strings.HasPrefix(name, "nvme") {
		wwid := readAttribute(dir, "wwid")
		if stableWWID(wwid) {
			return digest("nvme-wwid", wwid)
		}
		serial := readAttribute(dir, "device/serial")
		if strings.HasPrefix(wwid, "nvme.") && usableIdentifier(serial) {
			return digest("nvme-wwid", wwid)
		}
		nsid := readAttribute(dir, "nsid")
		if usableIdentifier(serial) && nsid != "" && nsid != "0" {
			return digest("nvme-serial-nsid", serial, nsid)
		}
		return ""
	}
	// USB bridge serials (including serial-based SCSI T10 designators) can
	// identify an enclosure shared by multiple removable drives.
	resolved, _ := filepath.EvalSymlinks(filepath.Join(dir, "device"))
	usb := false
	for _, part := range strings.Split(resolved, string(filepath.Separator)) {
		if strings.HasPrefix(part, "usb") {
			if _, err := strconv.Atoi(strings.TrimPrefix(part, "usb")); err == nil {
				usb = true
				break
			}
		}
	}
	wwid := readAttribute(dir, "device/wwid")
	if stableWWID(wwid) {
		return digest("scsi-wwid", wwid)
	}
	if !usb {
		serial := readAttribute(dir, "device/serial")
		if serial == "" {
			// sysfs exports the cached SCSI Unit Serial Number VPD page.
			if page, err := os.ReadFile(filepath.Join(dir, "device/vpd_pg80")); err == nil && len(page) >= 4 && page[1] == 0x80 {
				length := int(page[2])<<8 | int(page[3])
				if length <= len(page)-4 {
					serial = strings.TrimSpace(string(page[4 : 4+length]))
				}
			}
		}
		if usableIdentifier(serial) {
			return digest("scsi-serial", readAttribute(dir, "device/vendor"), serial)
		}
	}
	return ""
}
