package health

import (
	"encoding/json"
	"strings"
)

// DiskReadings distinguishes an absent SMART reading from a reported zero.
// The report reuses the same representation as the system API.
type DiskReadings struct {
	TempC                 *float64 `json:"temp_c"`
	PowerOnHours          *int64   `json:"power_on_hours"`
	ReallocatedSectorCt   *int64   `json:"reallocated_sector_ct"`
	PendingSectorCt       *int64   `json:"pending_sector_ct"`
	UncorrectableSectorCt *int64   `json:"uncorrectable_sector_ct"`
	MediaErrors           *int64   `json:"media_errors"`
	CriticalWarning       *int64   `json:"critical_warning"`
	UDMACRCErrorCt        *int64   `json:"udma_crc_error_ct,omitempty"`
	StartStopCount        *int64   `json:"start_stop_count,omitempty"`
	PowerCycleCount       *int64   `json:"power_cycle_count,omitempty"`
	LoadCycleCount        *int64   `json:"load_cycle_count,omitempty"`
	UnsafeShutdowns       *int64   `json:"unsafe_shutdowns,omitempty"`
}

func (d DiskSMART) Readings() DiskReadings {
	var r DiskReadings
	if d.TempSource == "hwmon" || d.Available {
		r.TempC = reportedReading(d.TempC, d.reported.TempC)
	}
	if d.Available {
		r.PowerOnHours = reportedReading(d.PowerOnHours, d.reported.PowerOnHours)
		r.ReallocatedSectorCt = reportedReading(d.ReallocatedSectorCt, d.reported.ReallocatedSectorCt)
		r.PendingSectorCt = reportedReading(d.PendingSectorCt, d.reported.PendingSectorCt)
		r.UncorrectableSectorCt = reportedReading(d.UncorrectableSectorCt, d.reported.UncorrectableSectorCt)
		r.MediaErrors = reportedReading(d.MediaErrors, d.reported.MediaErrors)
		r.CriticalWarning = reportedReading(d.CriticalWarning, d.reported.CriticalWarning)
		r.UDMACRCErrorCt = reportedReading(d.UDMACRCErrorCt, d.reported.UDMACRCErrorCt)
		r.StartStopCount = reportedReading(d.StartStopCount, d.reported.StartStopCount)
		r.PowerCycleCount = reportedReading(d.PowerCycleCount, d.reported.PowerCycleCount)
		r.LoadCycleCount = reportedReading(d.LoadCycleCount, d.reported.LoadCycleCount)
		r.UnsafeShutdowns = reportedReading(d.UnsafeShutdowns, d.reported.UnsafeShutdowns)
	}
	return r
}

func reportedReading[T int64 | float64](value T, reported *T) *T {
	if value != 0 || reported != nil {
		return &value
	}
	return nil
}

func (d DiskSMART) MarshalJSON() ([]byte, error) {
	// Keep ordinary DiskSMART fields and let the presence-aware fields shadow
	// their scalar equivalents in the JSON output.
	type diskFields DiskSMART
	type otherFields struct{ diskFields }
	return json.Marshal(struct {
		otherFields
		DiskReadings
	}{otherFields{diskFields(d)}, d.Readings()})
}

func (d *DiskSMART) UnmarshalJSON(data []byte) error {
	type diskFields DiskSMART
	var fields diskFields
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	if err := json.Unmarshal(data, &fields.reported); err != nil {
		return err
	}
	*d = DiskSMART(fields)
	return nil
}

func (d DiskSMART) hasSMARTMeasurements() bool {
	r := d.reported
	return d.UsedPercent != nil || d.AvailableSpare != nil || d.TotalWrittenBytes > 0 ||
		r.TempC != nil || r.PowerOnHours != nil || r.MediaErrors != nil || r.CriticalWarning != nil ||
		r.ReallocatedSectorCt != nil || r.PendingSectorCt != nil || r.UncorrectableSectorCt != nil ||
		r.StartStopCount != nil || r.PowerCycleCount != nil || r.LoadCycleCount != nil ||
		r.UDMACRCErrorCt != nil || r.UnsafeShutdowns != nil
}

func validSmartTemperature(temp *float64) bool {
	return temp != nil && validTemperatureCelsius(*temp)
}

func setSMARTCounter(value *int64, reported **int64, incoming *int64) {
	if incoming != nil && *incoming >= 0 {
		*value, *reported = *incoming, incoming
	}
}

func attachDiskTemperatures(disks []DiskSMART, thermal *ThermalInfo) {
	skipped := make(map[string]bool)
	for _, disk := range disks {
		switch disk.SkipReason {
		case "standby", "excluded", "usb_skipped", "breaker_timeout", "breaker_unsupported":
			skipped[disk.Device] = true
		}
	}
	primary := make(map[string]ThermalZone)
	zones := thermal.Zones[:0]
	for _, zone := range thermal.Zones {
		if skipped[zone.Device] {
			continue
		}
		zones = append(zones, zone)
		if zone.Source != "hwmon" || zone.Device == "" {
			continue
		}
		primaryChannel := strings.HasSuffix(zone.Channel, "/temp1_input")
		composite := zone.Chip == "nvme" && strings.EqualFold(zone.Label, "Composite")
		if !composite && !(primaryChannel && (zone.Chip == "nvme" || zone.Chip == "drivetemp")) {
			continue
		}
		if _, exists := primary[zone.Device]; !exists || composite {
			primary[zone.Device] = zone
		}
	}
	thermal.Zones = zones
	for i := range disks {
		disk := &disks[i]
		if skipped[disk.Device] {
			disk.TempC, disk.reported.TempC, disk.TempSampledAt = 0, nil, nil
			disk.TempSource, disk.TempChannel = "", ""
			continue
		}
		if disk.Readings().TempC != nil {
			if disk.TempSource == "" {
				disk.TempSource = "smart"
			}
			continue
		}
		if zone, ok := primary[disk.Device]; ok {
			disk.TempC, disk.reported.TempC = zone.TempC, &zone.TempC
			disk.TempSource, disk.TempChannel = zone.Source, zone.Channel
			disk.TempSampledAt = thermal.SampledAt
		}
	}
}
