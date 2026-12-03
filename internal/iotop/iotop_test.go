package iotop

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseMountInfoAndSanitizePhone(t *testing.T) {
	sample := strings.Join([]string{
		`26 1 179:5 / /var/log rw,relatime shared:12 - ext4 /dev/mmcblk0p5 rw`,
		`31 1 179:4 / /overlay rw,relatime - ext4 /dev/mmcblk0p4 rw`,
		`44 1 8:1 / /tmp/zfsv3/nvme12/13800138000/data rw,relatime - zfs /dev/sda1 rw`,
		`55 1 7:0 / /snap/core ro - squashfs /dev/loop0 ro`,
	}, "\n")

	m := ParseMountInfo(strings.NewReader(sample))
	if m["mmcblk0p5"] != "/var/log" {
		t.Fatalf("expected /var/log for mmcblk0p5, got %q", m["mmcblk0p5"])
	}
	if m["mmcblk0p4"] != "/overlay" {
		t.Fatalf("expected /overlay for mmcblk0p4, got %q", m["mmcblk0p4"])
	}
	if strings.Contains(m["sda1"], "13800138000") {
		t.Fatalf("phone number must be redacted in mount label, got %q", m["sda1"])
	}
	if _, hasLoop := m["loop0"]; hasLoop {
		t.Fatalf("loop devices should be ignored")
	}
}

func TestReadProcWriteBytesCancelledExceedsWrite(t *testing.T) {
	p := filepath.Join(t.TempDir(), "io")
	content := "rchar: 100\nwchar: 200\nwrite_bytes: 4096\ncancelled_write_bytes: 8192\n"
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := readProcWriteBytes(p)
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if got != 0 {
		t.Fatalf("expected net write bytes 0 when cancelled >= write, got %d", got)
	}
}

func TestClassifyWriterTarget(t *testing.T) {
	if got := ClassifyFilePath("/zspace/applications/logs/zfilev2/zfilev2.log"); got != "sysdisk" {
		t.Fatalf("expected sysdisk for zspace log, got %q", got)
	}
	if got := ClassifyFilePath("/data_n002/data/udata/real/virt/vms/fnOS-vda.qcow2"); got != "datadisk" {
		t.Fatalf("expected datadisk for data_n002 vm image, got %q", got)
	}
	if got := ClassifyWriterTarget(
		"syncd", "", "",
		[]string{"/zspace/system/db/event.db-wal", "/data_n002/data/udata/cache.db"},
	); got != "mixed" {
		t.Fatalf("expected mixed for dual-disk open files, got %q", got)
	}
	if got := ClassifyWriterTarget("zfsv3", "zfsv3", "nas-service", nil); got != "datadisk" {
		t.Fatalf("expected datadisk fallback for zfsv3, got %q", got)
	}
	if got := ClassifyWriterTarget("zalbumv2", "/zspace/applications/services/zalbumv2", "系统服务", nil); got != "sysdisk" {
		t.Fatalf("expected sysdisk fallback for zalbumv2, got %q", got)
	}
	if got := ClassifyWriterTarget("qemu-system-x86", "qemu-system-x86_64 -drive file=/data_n002/vm.qcow2", "", nil); got != "datadisk" {
		t.Fatalf("expected datadisk fallback for qemu, got %q", got)
	}
}

func TestSanitizeCmdlineRedactsSecretsAndPII(t *testing.T) {
	raw := "/usr/bin/rclone sync --password=MySuperSecret99 --rpc-secret=Aria2Secret! --token abcdef123456 --user=13800138000 https://admin:WebPass88@192.168.1.88:8080/Z99900012345?api_key=K999"
	got := sanitizeCmdline(raw)
	for _, leaked := range []string{"MySuperSecret99", "Aria2Secret", "abcdef123456", "13800138000", "WebPass88", "192.168.1.88", "Z99900012345", "K999"} {
		if strings.Contains(got, leaked) {
			t.Fatalf("expected %q to be redacted in %q", leaked, got)
		}
	}
	// Docker 数据目录必须归类为系统盘，即使路径含 /volumes/
	if got := ClassifyFilePath("/var/lib/docker/volumes/app_data/_data/app.db"); got != "sysdisk" {
		t.Fatalf("expected /var/lib/docker/volumes/... to be sysdisk, got %q", got)
	}
}

func TestCancelledWriteDecreaseSameStartTimeNotTreatedAsReuse(t *testing.T) {
	procRoot := t.TempDir()
	// resolveProcRoot 需要看到 procRoot/1 才采信自定义 procRoot
	if err := os.MkdirAll(filepath.Join(procRoot, "1"), 0o755); err != nil {
		t.Fatal(err)
	}
	pidDir := filepath.Join(procRoot, "1234")
	if err := os.MkdirAll(pidDir, 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(pidDir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("comm", "sqlite_worker\n")
	write("cmdline", "sqlite_worker\x00--db=/zspace/system/db/event.db\x00")
	// field 22 (starttime) = 98765
	write("stat", "1234 (sqlite_worker) S 1 1234 1234 0 -1 4194304 10 0 0 0 1 1 0 0 20 0 1 0 98765 1000 100 0 0 0 0 0 0 0 0 0 0 0 0 0 17 0 0 0 0 0 0\n")
	write("io", "write_bytes: 50000000000\ncancelled_write_bytes: 0\n")

	s := NewSampler()
	_, _ = s.SampleWithDeltas(procRoot, false)

	// 同一进程因删除临时文件导致 cancelled_write_bytes 上升、净写入回退：绝不能误判为 PID 复用而暴增 49GB
	write("io", "write_bytes: 50000000000\ncancelled_write_bytes: 1000000000\n")
	_, deltas := s.SampleWithDeltas(procRoot, false)
	for _, d := range deltas {
		if d.Name == "sqlite_worker" && d.DeltaBytes > 0 {
			t.Fatalf("expected DeltaBytes=0 when net write decreased with same startTime, got %d", d.DeltaBytes)
		}
	}

	// PID 复用（starttime 变更）时才应按新进程启动后的写入量计入增量
	write("stat", "1234 (sqlite_worker) S 1 1234 1234 0 -1 4194304 10 0 0 0 1 1 0 0 20 0 1 0 99999 1000 100 0 0 0 0 0 0 0 0 0 0 0 0 0 17 0 0 0 0 0 0\n")
	write("io", "write_bytes: 2000000\ncancelled_write_bytes: 0\n")
	_, deltas2 := s.SampleWithDeltas(procRoot, false)
	var reusedDelta uint64
	for _, d := range deltas2 {
		if d.Name == "sqlite_worker" {
			reusedDelta = d.DeltaBytes
		}
	}
	if reusedDelta != 2000000 {
		t.Fatalf("expected reused PID (changed startTime) to report delta 2000000, got %d", reusedDelta)
	}
}

func TestRound1IotopRegressions(t *testing.T) {
	// 1. 相邻手机号路径必须全部脱敏（不漏第二个）
	adj := sanitizeMountLabel("/data_n001/13800138000/13900139000/photos")
	if strings.Contains(adj, "13800138000") || strings.Contains(adj, "13900139000") {
		t.Fatalf("adjacent phone numbers must both be redacted, got %q", adj)
	}

	// 2. 短参数凭证、Basic Auth 与 query key/auth 脱敏
	cmd := sanitizeCmdline("curl -u root:CurlPass9 -H 'Authorization: Basic dXNlcjpwYXNz' mysql -pDbSecret77 redis-cli -a RedisAuth88 http://host/api?key=TopKey1&auth=Tok2")
	for _, secret := range []string{"CurlPass9", "dXNlcjpwYXNz", "DbSecret77", "RedisAuth88", "TopKey1", "Tok2"} {
		if strings.Contains(cmd, secret) {
			t.Fatalf("expected secret %q to be redacted in %q", secret, cmd)
		}
	}

	// 3. Podman 与 LXC cgroup 容器识别
	pDir := t.TempDir()
	podCg := filepath.Join(pDir, "cg_pod")
	_ = os.WriteFile(podCg, []byte("0::/machine.slice/libpod-abcdef1234567890abcdef.scope/container\n"), 0o644)
	if ctr, cat := detectContainerOrService(podCg, "app", ""); cat != "docker" || !strings.Contains(ctr, "abcdef123456") {
		t.Fatalf("expected podman libpod container recognized, got cat=%q ctr=%q", cat, ctr)
	}
	lxcCg := filepath.Join(pDir, "cg_lxc")
	_ = os.WriteFile(lxcCg, []byte("0::/lxc.payload.105/system.slice/nginx.service\n"), 0o644)
	if ctr, cat := detectContainerOrService(lxcCg, "nginx", ""); cat != "docker" || ctr != "LXC 105" {
		t.Fatalf("expected LXC container recognized as LXC 105, got cat=%q ctr=%q", cat, ctr)
	}

	// 4. mountinfo 转义还原（含空格、换行与反斜杠）
	if got := unescapeMountPath(`/mnt/my\040drive\134sub\012end`); got != "/mnt/my drive\\sub\nend" {
		t.Fatalf("unexpected unescapeMountPath result: %q", got)
	}
}

func TestRealZ4ProMountsStickyMetaAndCmdlineSanitize(t *testing.T) {
	// 1. 真实 Z4Pro 挂载表：/zspace/zsrp 实际在 md1（用户盘阵列），/zspace 在 mmcblk0p4（eMMC）
	z4Mounts := map[string]string{
		"bcache0":   "/data_s007",
		"md1":       "/zspace/zsrp",
		"mmcblk0p2": "/boot/efi",
		"mmcblk0p3": "/",
		"mmcblk0p4": "/zspace",
		"mmcblk0p5": "/zspace/applications/logs",
		"nvme0n1p4": "/data_n002",
	}
	if got := ClassifyFilePathWithMounts("/zspace/zsrp/zvideo/manticore/videos/videos.0.spa", z4Mounts); got != "datadisk" {
		t.Fatalf("expected /zspace/zsrp on md1 to be datadisk, got %q", got)
	}
	if got := ClassifyFilePathWithMounts("/zspace/applications/logs/zfilev2/zfilev2.log", z4Mounts); got != "sysdisk" {
		t.Fatalf("expected /zspace/applications/logs on mmcblk0p5 to be sysdisk, got %q", got)
	}
	if got := ClassifyFilePathWithMounts("/data_s007/media/movie.mkv", z4Mounts); got != "datadisk" {
		t.Fatalf("expected /data_s007 on bcache0 to be datadisk, got %q", got)
	}
	if got := ClassifyWriterTargetWithMounts("jbd2/md1-8", "jbd2/md1-8", "系统服务", nil, z4Mounts); got != "datadisk" {
		t.Fatalf("expected jbd2/md1-8 to be datadisk, got %q", got)
	}
	if got := ClassifyWriterTargetWithMounts("jbd2/mmcblk0p5-8", "jbd2/mmcblk0p5-8", "系统服务", nil, z4Mounts); got != "sysdisk" {
		t.Fatalf("expected jbd2/mmcblk0p5-8 to be sysdisk, got %q", got)
	}
	if got := ClassifyFilePath("/logs/zfilev2.log"); got != "sysdisk" {
		t.Fatalf("expected Z425 /logs path to be sysdisk, got %q", got)
	}

	// 2. 命令行脱敏不误伤 -programdata / -port，同时屏蔽 --hosts=Z4Pro-0000 与 -macid
	embyCmd := sanitizeCmdline("/system/EmbyServer -programdata /config -port 8096 -macid 00112233445566778899aabb --hosts=Z4Pro-0000")
	if !strings.Contains(embyCmd, "-programdata /config") || !strings.Contains(embyCmd, "-port 8096") {
		t.Fatalf("harmless -programdata/-port flags must not be mangled, got %q", embyCmd)
	}
	for _, secret := range []string{"00112233445566778899aabb", "Z4Pro-0000"} {
		if strings.Contains(embyCmd, secret) {
			t.Fatalf("expected host/macid %q redacted in %q", secret, embyCmd)
		}
	}

	// 3. 粘性 metaCache：进程首次巡检识别到活跃文件与目标盘，后续轮次即使无 fd 巡检也不闪烁丢弃，且过滤 /run/ tmpfs
	procRoot := t.TempDir()
	if err := os.MkdirAll(filepath.Join(procRoot, "1"), 0o755); err != nil {
		t.Fatal(err)
	}
	pidDir := filepath.Join(procRoot, "500")
	if err := os.MkdirAll(filepath.Join(pidDir, "fd"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(pidDir, "fdinfo"), 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(pidDir, "comm"), []byte("custom_daemon\n"), 0o644)
	_ = os.WriteFile(filepath.Join(pidDir, "cmdline"), []byte("custom_daemon\x00"), 0o644)
	_ = os.WriteFile(filepath.Join(pidDir, "stat"), []byte("500 (custom_daemon) S 1 500 500 0 -1 4194304 10 0 0 0 1 1 0 0 20 0 1 0 12345 1000 100 0 0 0 0 0 0 0 0 0 0 0 0 0 17 0 0 0 0 0 0\n"), 0o644)
	_ = os.WriteFile(filepath.Join(pidDir, "io"), []byte("write_bytes: 5000000\ncancelled_write_bytes: 0\n"), 0o644)
	_ = os.Symlink("/run/dmeventd-server", filepath.Join(pidDir, "fd", "3"))
	_ = os.WriteFile(filepath.Join(pidDir, "fdinfo", "3"), []byte("flags:\t0100002\n"), 0o644)
	_ = os.Symlink("/zspace/applications/logs/custom.log", filepath.Join(pidDir, "fd", "4"))
	_ = os.WriteFile(filepath.Join(pidDir, "fdinfo", "4"), []byte("flags:\t0100001\n"), 0o644)

	smp := NewSampler()
	snap1, _ := smp.SampleWithDeltas(procRoot, true)
	if len(snap1.Writers) != 1 || snap1.Writers[0].Target != "sysdisk" {
		t.Fatalf("expected sysdisk on first inspected tick, got %+v", snap1.Writers)
	}
	if len(snap1.Writers[0].ActiveFiles) != 1 || snap1.Writers[0].ActiveFiles[0] != "/zspace/applications/logs/custom.log" {
		t.Fatalf("expected /run/ filtered and only /zspace log kept, got %+v", snap1.Writers[0].ActiveFiles)
	}

	// 下一轮跳过 fd 扫描（inspectFiles=false），仍须保持粘性 target 与 active_files 不跳变
	snap2, deltas2 := smp.SampleWithDeltas(procRoot, false)
	if len(snap2.Writers) != 1 || snap2.Writers[0].Target != "sysdisk" || len(snap2.Writers[0].ActiveFiles) != 1 {
		t.Fatalf("expected sticky target & active_files preserved on idle tick, got %+v", snap2.Writers)
	}
	if len(deltas2) != 1 || deltas2[0].Target != "sysdisk" || len(deltas2[0].ActiveFiles) != 1 {
		t.Fatalf("expected sticky metadata propagated to ProcDelta, got %+v", deltas2)
	}
	cTarget, cFiles, cEv := smp.CachedWriterMeta("custom_daemon|宿主机进程")
	if cTarget != "sysdisk" || len(cFiles) != 1 || !cEv {
		t.Fatalf("expected CachedWriterMeta to retain sysdisk + file + evidence, got target=%q files=%v ev=%v", cTarget, cFiles, cEv)
	}
}

func TestRound4RealHardwareEdgeCases(t *testing.T) {
	// 1. Linux 15 字符 TASK_COMM_LEN 截断的 jbd2/nvme0n1p4- 与全量多挂载点归属
	allMounts := map[string][]string{
		"mmcblk0p3": {"/var/lib/docker", "/"},
		"mmcblk0p4": {"/zspace"},
		"md1":       {"/tmp/zfsv3/md1", "/zspace/zsrp"},
		"nvme0n1p4": {"/tmp/zfsv3/nvme12", "/data_n002"},
	}
	if got := ClassifyFilePathWithAllMounts("/zspace/zsrp/zvideo/db.spa", allMounts); got != "datadisk" {
		t.Fatalf("expected /zspace/zsrp on multi-mount md1 to be datadisk, got %q", got)
	}
	if got := ClassifyWriterTargetWithAllMounts("jbd2/nvme0n1p4-", "jbd2/nvme0n1p4-", "系统服务", nil, allMounts); got != "datadisk" {
		t.Fatalf("expected 15-char truncated jbd2/nvme0n1p4- to be datadisk, got %q", got)
	}
	if got := ClassifyWriterTargetWithAllMounts("jbd2/nvme0n1p12", "jbd2/nvme0n1p12", "系统服务", nil, allMounts); got != "datadisk" {
		t.Fatalf("expected 15-char truncated jbd2/nvme0n1p12 to be datadisk, got %q", got)
	}

	// 2. 启动期启发式猜测（dockerd->sysdisk）必须被后续真实 FD（/data_n002/...）干净覆盖为 datadisk，绝不污染成 mixed
	procRoot := t.TempDir()
	_ = os.MkdirAll(filepath.Join(procRoot, "1"), 0o755)
	_ = os.WriteFile(filepath.Join(procRoot, "1", "mountinfo"), []byte(
		"26 1 179:3 / / rw - ext4 /dev/mmcblk0p3 rw\n"+
			"27 1 179:4 / /zspace rw - ext4 /dev/mmcblk0p4 rw\n"+
			"28 1 259:4 / /data_n002 rw - btrfs /dev/nvme0n1p4 rw\n",
	), 0o644)
	mkProc := func(pid, comm, cmdline, ioBody, fdTarget string) {
		p := filepath.Join(procRoot, pid)
		_ = os.MkdirAll(filepath.Join(p, "fd"), 0o755)
		_ = os.MkdirAll(filepath.Join(p, "fdinfo"), 0o755)
		_ = os.WriteFile(filepath.Join(p, "comm"), []byte(comm+"\n"), 0o644)
		_ = os.WriteFile(filepath.Join(p, "cmdline"), []byte(cmdline), 0o644)
		_ = os.WriteFile(filepath.Join(p, "stat"), []byte(pid+" ("+comm+") S 1 "+pid+" "+pid+" 0 -1 4194304 10 0 0 0 1 1 0 0 20 0 1 0 100 1000 100 0 0 0 0 0 0 0 0 0 0 0 0 0 17 0 0 0 0 0 0\n"), 0o644)
		_ = os.WriteFile(filepath.Join(p, "io"), []byte(ioBody), 0o644)
		if fdTarget != "" {
			_ = os.Symlink(fdTarget, filepath.Join(p, "fd", "3"))
			_ = os.WriteFile(filepath.Join(p, "fdinfo", "3"), []byte("flags:\t0100002\n"), 0o644)
		}
	}
	mkProc("200", "dockerd", "/usr/bin/dockerd\x00-H\x00fd://\x00", "write_bytes: 9000000\ncancelled_write_bytes: 0\n", "/data_n002/data/udata/real/zdocker/volumes/metadata.db")
	// 同一聚合键两个多进程 worker（验证去重与文件合并）
	mkProc("201", "php-fpm", "php-fpm\x00--password\x00two words\x00--mac\x00AA:BB:CC:DD:EE:FF\x00user_z12345678\x00", "write_bytes: 4000000\ncancelled_write_bytes: 0\n", "/data_n002/a.log")
	mkProc("202", "php-fpm", "php-fpm\x00", "write_bytes: 3000000\ncancelled_write_bytes: 0\n", "/data_n002/b.log")

	smp := NewSampler()
	// 首次不扫 fd -> dockerd 仅命中启发式 sysdisk
	_, _ = smp.SampleWithDeltas(procRoot, false)
	// 二次扫 fd -> dockerd 真实只写 /data_n002，必须纠正为纯 datadisk（非 mixed）
	snap2, _ := smp.SampleWithDeltas(procRoot, true)
	phpCount := 0
	for _, w := range snap2.Writers {
		if w.Name == "dockerd" && w.Target != "datadisk" {
			t.Fatalf("expected dockerd overridden to pure datadisk by real /data_n002 FD, got %q", w.Target)
		}
		if w.Name == "php-fpm" {
			phpCount++
			if strings.Contains(w.Command, "words") || strings.Contains(w.Command, "AA:BB") || strings.Contains(w.Command, "z12345678") {
				t.Fatalf("expected multi-word password, MAC, and lowercase ZID redacted, got %q", w.Command)
			}
			if len(w.ActiveFiles) != 2 {
				t.Fatalf("expected merged active_files from both php-fpm PIDs, got %v", w.ActiveFiles)
			}
		}
	}
	if phpCount != 1 {
		t.Fatalf("expected multi-PID php-fpm deduplicated to 1 WriterProc, got %d", phpCount)
	}
}

func TestReAuditIotopRegressions(t *testing.T) {
	// 1. 容器进程 mnt_id 映射到数据盘：在后续 inspectFiles=false 的轻量轮询中不得被宿主机 `/` 兜底误判为 sysdisk 或 mixed
	procRoot := t.TempDir()
	_ = os.MkdirAll(filepath.Join(procRoot, "1"), 0o755)
	_ = os.WriteFile(filepath.Join(procRoot, "1", "mountinfo"), []byte(
		"26 1 179:3 / / rw - ext4 /dev/mmcblk0p3 rw\n"+
			"28 1 8:17 / /vol1 rw - ext4 /dev/sdb1 rw\n",
	), 0o644)
	p := filepath.Join(procRoot, "500")
	_ = os.MkdirAll(filepath.Join(p, "fd"), 0o755)
	_ = os.MkdirAll(filepath.Join(p, "fdinfo"), 0o755)
	_ = os.WriteFile(filepath.Join(p, "comm"), []byte("qbittorrent-nox\n"), 0o644)
	_ = os.WriteFile(filepath.Join(p, "cmdline"), []byte("qbittorrent-nox\x00"), 0o644)
	_ = os.WriteFile(filepath.Join(p, "cgroup"), []byte("0::/docker/0123456789abcdef0123456789abcdef\n"), 0o644)
	_ = os.WriteFile(filepath.Join(p, "stat"), []byte("500 (qbittorrent-nox) S 1 500 500 0 -1 4194304 10 0 0 0 1 1 0 0 20 0 1 0 100 1000 100 0 0 0 0 0 0 0 0 0 0 0 0 0 17 0 0 0 0 0 0\n"), 0o644)
	_ = os.WriteFile(filepath.Join(p, "io"), []byte("write_bytes: 5000000\ncancelled_write_bytes: 0\n"), 0o644)
	// 容器内挂载点 /downloads 对应 mnt_id=900 -> /dev/sdb1
	_ = os.WriteFile(filepath.Join(p, "mountinfo"), []byte(
		"900 1 8:17 /media /downloads rw - ext4 /dev/sdb1 rw\n",
	), 0o644)
	_ = os.Symlink("/downloads/movie.mkv", filepath.Join(p, "fd", "4"))
	_ = os.WriteFile(filepath.Join(p, "fdinfo", "4"), []byte("flags:\t0100002\nmnt_id:\t900\n"), 0o644)

	smp := NewSampler()
	snap1, _ := smp.SampleWithDeltas(procRoot, true)
	if len(snap1.Writers) != 1 || snap1.Writers[0].Target != "datadisk" {
		t.Fatalf("expected container writer on mnt_id->sdb1 classified as datadisk, got %+v", snap1.Writers)
	}
	// 第二次轻量采样 inspectFiles=false：必须保留 datadisk，不得对容器路径 /downloads/movie.mkv 回退到宿主机 /
	_ = os.WriteFile(filepath.Join(p, "io"), []byte("write_bytes: 9000000\ncancelled_write_bytes: 0\n"), 0o644)
	snap2, _ := smp.SampleWithDeltas(procRoot, false)
	if len(snap2.Writers) != 1 || snap2.Writers[0].Target != "datadisk" {
		t.Fatalf("inspectFiles=false must preserve container datadisk target, got %+v", snap2.Writers)
	}

	// 2. Reconcile 绝不覆盖容器记录，但必须正确纠偏真实宿主机进程（系统服务/宿主机进程/Docker 引擎）；对仅命中 / 的未知宿主机路径仍不兜底
	allMounts := map[string][]string{
		"mmcblk0p3": {"/"},
		"sdb1":      {"/vol1"},
	}
	if _, ok := ClassifyWriterTargetForReconcile("qbittorrent-nox", "qbittorrent-nox", "容器 0123456789ab", []string{"/downloads/movie.mkv"}, allMounts); ok {
		t.Fatalf("ClassifyWriterTargetForReconcile must not reclassify container paths against host /")
	}
	if tgt, ok := ClassifyWriterTargetForReconcile("jbd2/sdb1-8", "jbd2/sdb1-8", "系统服务", nil, allMounts); !ok || tgt != "datadisk" {
		t.Fatalf("ClassifyWriterTargetForReconcile must reclassify host jbd2/sdb1-8 (系统服务) as datadisk, got tgt=%q ok=%v", tgt, ok)
	}
	if tgt, ok := ClassifyWriterTargetForReconcile("zfilev2", "zfilev2", "宿主机进程", []string{"/vol1/media.mkv"}, allMounts); !ok || tgt != "datadisk" {
		t.Fatalf("ClassifyWriterTargetForReconcile must reclassify host 宿主机进程 writing /vol1 as datadisk, got tgt=%q ok=%v", tgt, ok)
	}
	if _, ok := ClassifyWriterTargetForReconcile("customapp", "customapp", "系统服务", []string{"/unknown/path.bin"}, allMounts); ok {
		t.Fatalf("ClassifyWriterTargetForReconcile must not fallback arbitrary path to host / sysdisk")
	}
	if isContainerProcessTag("宿主机进程") || isContainerProcessTag("系统服务") || isContainerProcessTag("Docker 引擎") || isContainerProcessTag("systemd-journald") {
		t.Fatalf("host process tags must NOT be misclassified as containers")
	}
	if !isContainerProcessTag("容器 0123456789ab") || !isContainerProcessTag("容器环境") || !isContainerProcessTag("LXC 101") {
		t.Fatalf("real container tags must be recognized as containers")
	}

	// 3. NFS / CIFS / mergerfs 挂载归类为 datadisk，不回退到宿主机 /
	netMountInfo := "26 1 179:3 / / rw - ext4 /dev/mmcblk0p3 rw\n" +
		"30 1 0:45 / /mnt/nfs rw - nfs4 192.168.1.2:/export/share rw\n" +
		"31 1 0:46 / /mnt/pool rw - fuse.mergerfs /vol1:/vol2 rw\n"
	parsedNet := ParseMountInfoAll(strings.NewReader(netMountInfo))
	if got := ClassifyFilePathWithAllMounts("/mnt/nfs/backup.tar", parsedNet); got != "datadisk" {
		t.Fatalf("expected NFS path classified as datadisk, got %q (mounts=%+v)", got, parsedNet)
	}
	if got := ClassifyFilePathWithAllMounts("/mnt/pool/video.mp4", parsedNet); got != "datadisk" {
		t.Fatalf("expected mergerfs path classified as datadisk, got %q (mounts=%+v)", got, parsedNet)
	}

	// 4. ZFS 根池 vs 数据池区分（含 TrueNAS SCALE 将 tank/.system/syslog 挂在 /var/log 的真实布局）：
	//    boot-pool 归 sysdisk，tank 绝不得因 /var/log 挂载而被污染进 sysdisk！
	zfsMountInfo := "26 1 0:25 / / rw - zfs boot-pool/ROOT/24.04 rw\n" +
		"27 1 0:26 / /var/log rw - zfs tank/.system/syslog-abc rw\n" +
		"28 1 0:27 / /mnt/tank rw - zfs tank/media rw\n" +
		"29 1 0:28 / /etc rw - zfs boot-pool/etc rw\n"
	parsedZFS := ParseMountInfoAll(strings.NewReader(zfsMountInfo))
	if got := ClassifyFilePathWithAllMounts("/etc/hosts", parsedZFS); got != "sysdisk" {
		t.Fatalf("expected ZFS boot-pool dataset classified as sysdisk, got %q (mounts=%+v)", got, parsedZFS)
	}
	if got := ClassifyFilePathWithAllMounts("/mnt/tank/video.mkv", parsedZFS); got != "datadisk" {
		t.Fatalf("expected ZFS tank data pool classified as datadisk even when tank/.system mounted at /var/log, got %q (mounts=%+v)", got, parsedZFS)
	}

	// 5. Z4Pro 真机验证：安装在 /zspace/applications/... 下的下载/同步/网盘进程（迅雷/Syncthing/百度网盘/WebDAV）
	//    在未打开系统盘 FD 时绝不得仅因 argv[0] 含 /zspace 而误归 sysdisk。
	for _, tc := range []struct {
		name string
		cmd  string
	}{
		{"xunlei-pan-cli.", "/zspace/applications/services/thunder/xunlei-pan-cli --daemon"},
		{"syncthing", "/zspace/applications/services/syncthing/syncthing -home /tmp/st"},
		{"baiduNas", "/zspace/applications/services/znetdisk/baiduNas"},
		{"webdav_v3", "/zspace/applications/services/webdav/webdav_v3"},
	} {
		if got := ClassifyWriterTargetWithAllMounts(tc.name, tc.cmd, "nas-service", nil, allMounts); got != "datadisk" {
			t.Fatalf("expected %s installed under /zspace/applications to classify as datadisk, got %q", tc.name, got)
		}
	}

	// 6. iotop.SanitizeText / sanitizeCmdline 必须在 MAC 正则前完整脱敏 IPv6（含 8 段与 MAC 重叠的公网 IPv6），防止 /api/writers 泄露
	rawV6 := "/data/[240e:390:4a12:5b6c::abcd]:8080 /tmp/240e:390:12:34:56:78:9a:bc.db peer 240e:390::a1b2:c3d4 mac AA:BB:CC:DD:EE:FF"
	cleanV6 := SanitizeText(rawV6)
	for _, leak := range []string{"240e", "4a12", "5b6c", "abcd", "a1b2", "c3d4", "AA:BB"} {
		if strings.Contains(cleanV6, leak) {
			t.Fatalf("iotop.SanitizeText leaked IPv6/MAC %q in %q", leak, cleanV6)
		}
	}
	if !strings.Contains(cleanV6, "xx:xx:xx:xx:xx:xx") || !strings.Contains(cleanV6, "[x:x::x]:8080") {
		t.Fatalf("expected masked IPv6 & MAC in %q", cleanV6)
	}
}
