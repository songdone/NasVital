package health

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLiveHostNetworkUsesVerifiedNamespaceAndCounters(t *testing.T) {
	proc, sys := t.TempDir(), t.TempDir()
	writeFixture(t, proc, "net/dev", "eth0: 9921 0 0 0 0 0 0 0 420\n")
	sampler := NewSampler()
	var seen hostObservation
	if data := sampler.sampleNetwork(sys, proc, &seen); data.Available || !seen.networkAt.IsZero() {
		t.Fatalf("process-local namespace presented as host traffic: %+v", data)
	}
	writeFixture(t, proc, "1/net/dev", "eth0: 12 0 0 0 0 0 0 0 40\n")
	writeFixture(t, sys, "class/net/eth0/ifindex", "1\n")
	if data := sampler.sampleNetwork(sys, proc, &seen); data.Available || !seen.networkAt.IsZero() {
		t.Fatalf("unverified interface identity admitted: %+v", data)
	}
	path := "1/root/sys/class/net/eth0/ifindex"
	writeFixture(t, proc, path, "3\n")
	if data := sampler.sampleNetwork(sys, proc, nil); data.Available {
		t.Fatalf("first reading is no rate: %+v", data)
	}
	sampler.prevNetTime = time.Now().Add(-time.Second)
	if data := sampler.sampleNetwork(sys, proc, nil); !data.Available || data.RxBytesPerSec != 0 || data.TxBytesPerSec != 0 {
		t.Fatalf("measured idle should be zero: %+v", data)
	}
	writeFixture(t, proc, path, "4\n")
	writeFixture(t, proc, "1/net/dev", "eth0: 1012 0 0 0 0 0 0 0 2040\n")
	sampler.prevNetTime = time.Now().Add(-time.Second)
	if data := sampler.sampleNetwork(sys, proc, nil); data.Available {
		t.Fatalf("counted a replacement interface's pre-existing bytes: %+v", data)
	}
	if err := os.Remove(filepath.Join(proc, "1/net/dev")); err != nil {
		t.Fatal(err)
	}
	if data := sampler.sampleNetwork(sys, proc, nil); data.Available || !sampler.prevNetTime.IsZero() {
		t.Fatalf("host read failure did not clear continuity: %+v", data)
	}
}

func TestLiveCPUAndLoadHaveIndependentValidity(t *testing.T) {
	proc := t.TempDir()
	writeFixture(t, proc, "loadavg", "0.00 0.00 0.00 0/5 7\n")
	sampler := NewSampler()
	if info := sampler.sampleCPU(proc, nil); info.Available || !info.LoadAvailable || info.Load1 != 0 {
		t.Fatalf("valid zero load must survive missing CPU tick counts: %+v", info)
	}
	writeFixture(t, proc, "stat", "cpu 10 0 30 100 0 0 0 0\ncpu0 0 0 0 0\n")
	if info := sampler.sampleCPU(proc, nil); info.Available {
		t.Fatalf("first stat sample is no rate: %+v", info)
	}
	writeFixture(t, proc, "loadavg", "NaN 0.00 0.00 0/5 7\n")
	writeFixture(t, proc, "stat", "cpu 10 0 30 200 0 0 0 0\ncpu0 0 0 0 0\n")
	sampler.prevStatAt = time.Now().Add(-time.Second)
	if info := sampler.sampleCPU(proc, nil); !info.Available || info.LoadAvailable || info.UsagePercent != 0 {
		t.Fatalf("idle CPU interval and invalid load must stay distinct: %+v", info)
	}
	writeFixture(t, proc, "stat", "cpu 9 0 30 400 0 0 0 0\ncpu0 0 0 0 0\n")
	if info := sampler.sampleCPU(proc, nil); info.Available {
		t.Fatalf("regressed component must reject the interval: %+v", info)
	}
}
