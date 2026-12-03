package store

import (
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// AtomicWriteFile 通过唯一临时文件 + fsync + 原子重命名 + 目录 fsync 落盘，
// 防止并发重启覆盖临时文件以及 NAS 意外断电导致的 0 字节损坏。
func AtomicWriteFile(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	cleanup := func() {
		_ = f.Close()
		_ = os.Remove(tmp)
	}
	if err := f.Chmod(perm); err != nil {
		cleanup()
		return err
	}
	if _, err := f.Write(data); err != nil {
		cleanup()
		return err
	}
	if err := f.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	fsyncDir(dir)
	return nil
}

func atomicWriteFile(path string, data []byte, perm os.FileMode) error {
	return AtomicWriteFile(path, data, perm)
}

// fsyncDir 尽力同步父目录元数据，确保重命名在 Linux ext4/xfs/btrfs 断电场景下持久生效。
func fsyncDir(dir string) {
	d, err := os.Open(dir)
	if err != nil {
		return
	}
	_ = d.Sync()
	_ = d.Close()
}

// backupCorruptFile 将无法解析的损坏 JSON 文件改名留存，防止后续正常落盘静默覆盖原始历史。
func backupCorruptFile(path string) {
	bak := fmt.Sprintf("%s.corrupt.%d", path, time.Now().Unix())
	_ = os.Rename(path, bak)
}
