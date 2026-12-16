package health

import (
	"testing"
	"time"
)

func TestHostObservationIntervalsAndResets(t *testing.T) {
	base := time.Date(2026, 4, 3, 12, 0, 0, 0, time.UTC)
	prev := hostObservation{
		cpuAt: base, cpu: cpuCounters{user: 100, nice: 10, system: 100, idle: 400, iowait: 25, cores: 4},
		memoryAt: base.Add(time.Second), memory: 37.3,
		networkAt: base.Add(2 * time.Second), netSource: "host",
		network: map[string]hostNetworkCounter{"eth0": {identity: "3", netCounters: netCounters{rxBytes: 300, txBytes: 400}}},
	}
	cur := hostObservation{
		cpuAt: base.Add(25 * time.Second), cpu: cpuCounters{user: 130, nice: 15, system: 110, idle: 450, iowait: 30, cores: 4},
		memoryAt: base.Add(24 * time.Second), memory: 46.1,
		networkAt: base.Add(23 * time.Second), netSource: "host",
		network: map[string]hostNetworkCounter{"eth0": {identity: "3", netCounters: netCounters{rxBytes: 301, txBytes: 400}}},
	}
	got := cur.since(prev)
	if got.CPU.TotalTicks != 100 || got.CPU.BusyTicks != 45 || got.CPU.UserTicks != 35 || got.CPU.SystemTicks != 10 || got.CPU.IOWaitTicks != 5 || got.CPU.End.Sub(got.CPU.Start) != 25*time.Second {
		t.Fatalf("CPU telemetry should preserve raw counters and time: %+v", got.CPU)
	}
	if got.Memory.UsedPercent != 37.3 || got.Memory.End.Sub(got.Memory.Start) != 23*time.Second {
		t.Fatalf("memory telemetry should carry preceding gauge for the observed interval: %+v", got.Memory)
	}
	if got.Network.RxBytes != 1 || got.Network.TxBytes != 0 || got.Network.End.Sub(got.Network.Start) != 21*time.Second {
		t.Fatalf("network telemetry should preserve even a single byte: %+v", got.Network)
	}

	cur.cpu.iowait = 24 // Linux may roll a single counter back while total still rises.
	cur.memoryAt = base.Add(2 * time.Minute)
	cur.network["eth0"] = hostNetworkCounter{identity: "4", netCounters: netCounters{rxBytes: 10000, txBytes: 10000}}
	got = cur.since(prev)
	if !got.CPU.End.IsZero() || !got.Memory.End.IsZero() || !got.Network.End.IsZero() {
		t.Fatalf("counter reset, bounded gap, or interface replacement bridged: %+v", got)
	}

	cur.network["eth0"] = hostNetworkCounter{identity: "3", netCounters: netCounters{rxBytes: 301, txBytes: 399}}
	if got := cur.since(prev); !got.Network.End.IsZero() {
		t.Fatalf("one decreasing counter should invalidate the whole network interval: %+v", got.Network)
	}
	cur.network["eth0"] = prev.network["eth0"]
	if got := cur.since(prev); got.Network.End.IsZero() || got.Network.RxBytes != 0 || got.Network.TxBytes != 0 {
		t.Fatalf("a measured zero-traffic interval is still covered: %+v", got.Network)
	}
	cur.netSource = "self"
	if got := cur.since(prev); !got.Network.End.IsZero() {
		t.Fatalf("source transition should invalidate the network interval: %+v", got.Network)
	}
}

func TestCPUSystemTicksExcludeSteal(t *testing.T) {
	prev := cpuCounters{user: 100, system: 100, idle: 500, irq: 10, softirq: 5, steal: 20, cores: 4}
	cur := cpuCounters{user: 120, system: 130, idle: 540, irq: 15, softirq: 10, steal: 60, cores: 4}
	got := cpuHostInterval(prev, cur, HostInterval{Start: time.Unix(0, 0), End: time.Unix(60, 0)})
	if got.SystemTicks != 40 { // system(+30)+irq(+5)+softirq(+5), excluding steal(+40)
		t.Fatalf("SystemTicks = %d, want 40", got.SystemTicks)
	}
	if got.BusyTicks != 100 || got.UserTicks != 20 || got.TotalTicks != 140 {
		t.Fatalf("unexpected interval: %+v", got)
	}
}
