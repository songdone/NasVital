// EmmcGuard：极空间等 NAS 的 eMMC 系统盘寿命实时监控面板。
// 把内核暴露的 life_time / pre_eol_info 寄存器翻译成普通用户能看懂的健康状态，
// 并保留历史趋势，方便在芯片真正报废前发现劣化信号。
package main

import (
	"context"
	"flag"
	"log"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"emmcguard/internal/server"
	webui "emmcguard/web"
)

var version = "0.4.3"

func main() {
	listen := flag.String("listen", envOr("EMMCGUARD_LISTEN", ":5000"), "监听地址")
	sysRoot := flag.String("sysroot", envOr("EMMCGUARD_SYSROOT", "/host/sys"), "主机 /sys 的挂载路径")
	procRoot := flag.String("procroot", envOr("EMMCGUARD_PROCROOT", "/host/proc"), "主机 /proc 的挂载路径（用于实时写入速率/IOPS 统计）")
	dataDir := flag.String("data", envOr("EMMCGUARD_DATA", "/data"), "历史数据存放目录")
	interval := flag.Duration("interval", envDurationOr("EMMCGUARD_INTERVAL", 5*time.Minute), "后台扫描间隔")
	retain := flag.Duration("retain", envDurationOr("EMMCGUARD_RETAIN", 180*24*time.Hour), "历史数据保留时长")
	minGap := flag.Duration("mingap", envDurationOr("EMMCGUARD_MINGAP", time.Hour), "同设备两次落盘最小间隔")
	demo := flag.Bool("demo", envBoolOr("EMMCGUARD_DEMO", false), "演示模式：用虚构数据展示界面效果，不读取真实硬件（仅用于预览/开发，生产部署不要开启）")
	resetAuth := flag.Bool("reset-auth", envBoolOr("EMMCGUARD_RESET_AUTH", false), "重置面板登录密码并回到首次部署设置页面（重置一次后请关闭该选项）")
	flag.Parse()

	cfg := server.Config{
		Listen:       *listen,
		SysRoot:      *sysRoot,
		ProcRoot:     *procRoot,
		DataDir:      *dataDir,
		ScanInterval: *interval,
		Retain:       *retain,
		MinGap:       *minGap,
		WebFS:        webui.Files,
		Version:      version,
		Demo:         *demo,
		ResetAuth:    *resetAuth,
		InitAuthUser: envOr("EMMCGUARD_AUTH_USER", ""),
		InitAuthPass: envOr("EMMCGUARD_AUTH_PASS", ""),
	}

	srv, err := server.New(cfg)
	if err != nil {
		log.Fatalf("初始化失败：%v", err)
	}

	// 监听 SIGINT/SIGTERM 信号，容器停止前优雅排空在途 HTTP 请求并刷盘保存当日累计写入记录
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	shutdownDone := make(chan struct{})
	go func() {
		defer close(shutdownDone)
		sig := <-sigCh
		log.Printf("收到退出信号 %v，正在排空请求并刷盘保存历史统计…", sig)
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		if err := srv.Shutdown(ctx); err != nil {
			log.Printf("优雅关闭返回：%v", err)
		}
	}()

	if err := srv.Run(); err != nil {
		srv.Close()
		log.Fatalf("服务退出：%v", err)
	}
	// 等待 Shutdown 完整排空在途 HTTP 处理器并完成后台协程与持久化落盘
	<-shutdownDone
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func envDurationOr(key string, def time.Duration) time.Duration {
	if v := os.Getenv(key); v != "" {
		d, err := time.ParseDuration(v)
		if err == nil {
			return d
		}
		log.Printf("环境变量 %s=%q 无法解析为时长（需使用 Go 时长格式如 4320h / 5m），已回退默认 %s：%v", key, v, def, err)
	}
	return def
}

func envBoolOr(key string, def bool) bool {
	if v := os.Getenv(key); v != "" {
		b, err := strconv.ParseBool(v)
		if err == nil {
			return b
		}
		log.Printf("环境变量 %s=%q 无法解析为布尔值，已回退默认 %v：%v", key, v, def, err)
	}
	return def
}
