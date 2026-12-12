package server

import (
	"log"
	"os"
	"path/filepath"
	"strings"
)

// normalizeRoots 兼容旧版部署配置：当 Compose 里仍保留 EMMCGUARD_SYSROOT=/host/sys
// 或 EMMCGUARD_PROCROOT=/host/proc，而容器并未挂载对应目录时，回退到容器自带视图。
// 仅当配置路径整体不存在时回退；路径存在但内容不完整时保持严格，由上层显示缺测。
func normalizeRoots(sysRoot, procRoot string) (string, string) {
	sysRoot = fallbackRoot("EMMCGUARD_SYSROOT / -sysroot", sysRoot, "/sys", "block")
	procRoot = fallbackRoot("EMMCGUARD_PROCROOT / -procroot", procRoot, "/proc", "diskstats")
	return sysRoot, procRoot
}

func fallbackRoot(option, root, fallback, marker string) string {
	root = strings.TrimSpace(root)
	if root == "" || filepath.Clean(root) == filepath.Clean(fallback) {
		return fallback
	}
	if _, err := os.Stat(root); err == nil || !os.IsNotExist(err) {
		return root
	}
	log.Printf("%s 指定的路径 %s 不存在（缺少 %s），已回退到容器自带 %s；如需读取宿主机数据请挂载该目录，或从 Compose 删除对应变量", option, root, marker, fallback)
	return fallback
}
