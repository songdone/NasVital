package health

import (
	"math/bits"
	"time"
)

// HostTelemetry retains independent coverage for the three host measurements.
// A zero End means no interval was observed for that measurement.
type HostTelemetry struct {
	CPU     HostCPUInterval
	Memory  HostMemoryInterval
	Network HostNetworkInterval
}

type HostInterval struct {
	Start time.Time
	End   time.Time
}

type HostCPUInterval struct {
	HostInterval
	TotalTicks  uint64
	BusyTicks   uint64
	UserTicks   uint64
	SystemTicks uint64
	IOWaitTicks uint64
}

type HostMemoryInterval struct {
	HostInterval
	UsedPercent float64
}

type HostNetworkInterval struct {
	HostInterval
	RxBytes uint64
	TxBytes uint64
}

type hostObservation struct {
	cpu       cpuCounters
	cpuAt     time.Time
	memory    float64
	memoryAt  time.Time
	network   map[string]hostNetworkCounter
	networkAt time.Time
	netSource string
}

type hostNetworkCounter struct {
	netCounters
	identity string
}

// HostTelemetryMaxGap bounds intervals between readings in the history store.
// Idle mode normally samples every 30 seconds. Longer interruptions may
// contain suspend time or missing reads and cannot be attributed reliably.
const HostTelemetryMaxGap = 75 * time.Second

func continuousHostInterval(start, end time.Time) bool {
	wallElapsed := end.Round(0).Sub(start.Round(0))
	elapsed := end.Sub(start)
	return !start.IsZero() && wallElapsed > 0 && wallElapsed <= HostTelemetryMaxGap &&
		elapsed > 0 && elapsed <= HostTelemetryMaxGap && elapsed-wallElapsed < time.Second && wallElapsed-elapsed < time.Second
}

func (o hostObservation) since(prev hostObservation) HostTelemetry {
	var result HostTelemetry
	if continuousHostInterval(prev.cpuAt, o.cpuAt) && prev.cpu.cores == o.cpu.cores {
		span := HostInterval{Start: prev.cpuAt, End: o.cpuAt}
		result.CPU = cpuHostInterval(prev.cpu, o.cpu, span)
	}
	if continuousHostInterval(prev.memoryAt, o.memoryAt) {
		result.Memory = HostMemoryInterval{
			HostInterval: HostInterval{Start: prev.memoryAt, End: o.memoryAt},
			UsedPercent:  prev.memory,
		}
	}
	if continuousHostInterval(prev.networkAt, o.networkAt) && prev.netSource == o.netSource {
		span := HostInterval{Start: prev.networkAt, End: o.networkAt}
		result.Network = networkHostInterval(prev.network, o.network, span)
	}
	return result
}

func cpuHostInterval(prev, cur cpuCounters, span HostInterval) HostCPUInterval {
	old := [...]uint64{prev.user, prev.nice, prev.system, prev.idle, prev.iowait, prev.irq, prev.softirq, prev.steal}
	new := [...]uint64{cur.user, cur.nice, cur.system, cur.idle, cur.iowait, cur.irq, cur.softirq, cur.steal}
	var deltas [len(old)]uint64
	var total uint64
	for i := range old {
		if new[i] < old[i] {
			return HostCPUInterval{}
		}
		deltas[i] = new[i] - old[i]
		var overflow uint64
		total, overflow = bits.Add64(total, deltas[i], 0)
		if overflow != 0 {
			return HostCPUInterval{}
		}
	}
	if total == 0 {
		return HostCPUInterval{}
	}
	systemTicks, overflow1 := bits.Add64(deltas[2], deltas[5], 0)
	systemTicks, overflow2 := bits.Add64(systemTicks, deltas[6], 0)
	if overflow1 != 0 || overflow2 != 0 {
		return HostCPUInterval{}
	}
	return HostCPUInterval{
		HostInterval: span,
		TotalTicks:   total,
		BusyTicks:    total - deltas[3] - deltas[4],
		UserTicks:    deltas[0] + deltas[1],
		SystemTicks:  systemTicks,
		IOWaitTicks:  deltas[4],
	}
}

func networkHostInterval(prev, cur map[string]hostNetworkCounter, span HostInterval) HostNetworkInterval {
	if len(cur) == 0 || len(cur) != len(prev) {
		return HostNetworkInterval{}
	}
	result := HostNetworkInterval{HostInterval: span}
	for name, next := range cur {
		last, ok := prev[name]
		if !ok || next.identity != last.identity || next.rxBytes < last.rxBytes || next.txBytes < last.txBytes {
			return HostNetworkInterval{}
		}
		var rxOverflow, txOverflow uint64
		result.RxBytes, rxOverflow = bits.Add64(result.RxBytes, next.rxBytes-last.rxBytes, 0)
		result.TxBytes, txOverflow = bits.Add64(result.TxBytes, next.txBytes-last.txBytes, 0)
		if rxOverflow != 0 || txOverflow != 0 {
			return HostNetworkInterval{}
		}
	}
	return result
}
