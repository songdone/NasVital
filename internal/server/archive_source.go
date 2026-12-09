package server

import (
	"bytes"
	"fmt"
	"log"
	"os"
	"path/filepath"
)

// Keep fixtures out of production archives even when the same volume is reused.
// Old demo builds wrote to the main volume. If a known fixture is present,
// preserve the original files and start a separate real archive: old physical
// disk names and writer rows do not carry enough provenance to split safely.
func statisticsArchiveDir(cfg Config) (dir string, isolated bool, err error) {
	if cfg.Demo {
		return filepath.Join(cfg.DataDir, "demo-history"), false, nil
	}
	cleanDir := filepath.Join(cfg.DataDir, "collected-history")
	if _, err := os.Stat(cleanDir); err == nil {
		return cleanDir, true, nil
	} else if !os.IsNotExist(err) {
		return "", false, fmt.Errorf("检查采集归档目录：%w", err)
	}
	data, err := os.ReadFile(filepath.Join(cfg.DataDir, "daily_io.json"))
	if os.IsNotExist(err) {
		return cfg.DataDir, false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("检查每日写入归档来源：%w", err)
	}
	for _, device := range [...]string{`"mmcblk0（演示数据）"`, `"mmcblk1（演示·超标称）"`, `"sda（演示·Z425桥接）"`} {
		if bytes.Contains(data, []byte(device)) {
			log.Print("发现旧版演示写入归档；保留原文件，真实采集写入 collected-history")
			return cleanDir, true, nil
		}
	}
	return cfg.DataDir, false, nil
}
