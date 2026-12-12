package server

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNormalizeRootsFallsBackOnlyWhenConfiguredPathMissing(t *testing.T) {
	sysRoot, procRoot := normalizeRoots("/host/sys", "/host/proc")
	if sysRoot != "/sys" || procRoot != "/proc" {
		t.Fatalf("legacy unmounted roots should fall back, got sys=%q proc=%q", sysRoot, procRoot)
	}

	sysRoot, procRoot = normalizeRoots("", "")
	if sysRoot != "/sys" || procRoot != "/proc" {
		t.Fatalf("empty roots should use container defaults, got sys=%q proc=%q", sysRoot, procRoot)
	}

	existing := t.TempDir()
	if sysRoot, procRoot = normalizeRoots(existing, existing); sysRoot != existing || procRoot != existing {
		t.Fatalf("existing explicit roots must be preserved, got sys=%q proc=%q", sysRoot, procRoot)
	}

	// 路径存在但内容不完整时保持严格，交由上层显示缺测，不能悄悄切换数据源。
	partial := t.TempDir()
	if err := os.MkdirAll(filepath.Join(partial, "class"), 0o755); err != nil {
		t.Fatal(err)
	}
	if sysRoot, _ = normalizeRoots(partial, partial); sysRoot != partial {
		t.Fatalf("partial sysfs root should stay strict, got %q", sysRoot)
	}
}
