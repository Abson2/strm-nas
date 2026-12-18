// Command strm-nas 是面向 NAS 本地 .strm 影视库的常驻刮削守护进程。
// 启动后扫描 STRM_ROOT，监听目录变化做增量刮削，并在 .strm 被删除时同步清理刮削产物；
// 同时提供内嵌 Web 面板用于查看状态、手动改匹配与调整设置。
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"strm-nas/internal/config"
	"strm-nas/internal/logbuf"
	"strm-nas/internal/scraper"
	"strm-nas/internal/settings"
	"strm-nas/internal/web"
)

// version 由构建时 -ldflags "-X main.version=..." 注入。
var version = "dev"

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "strm-nas 启动失败：%v\n", err)
		os.Exit(1)
	}
}

func run() error {
	var (
		flagRoot     = flag.String("root", "", "影视库根目录（覆盖环境变量 STRM_ROOT）")
		flagData     = flag.String("data", "", "数据目录（覆盖环境变量 DATA_DIR，默认 /app/data）")
		flagPort     = flag.Int("port", 0, "Web 面板端口（覆盖环境变量 PORT，默认 8666）")
		flagLogLevel = flag.String("log-level", "", "日志级别 debug|info|warn|error（覆盖环境变量 LOG_LEVEL）")
		flagVersion  = flag.Bool("version", false, "打印版本号后退出")
	)
	flag.Usage = func() {
		fmt.Fprintf(flag.CommandLine.Output(), "STRM-nas %s — 本地 .strm 影视库自动刮削守护进程\n\n用法：strm-nas [参数]\n\n参数：\n", version)
		flag.PrintDefaults()
		fmt.Fprintf(flag.CommandLine.Output(), "\n常用环境变量：STRM_ROOT（必填）、DATA_DIR、PORT、LOG_LEVEL、TMDB_API_KEY 等。\n")
	}
	flag.Parse()

	if *flagVersion {
		fmt.Println("strm-nas", version)
		return nil
	}

	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if strings.TrimSpace(*flagRoot) != "" {
		cfg.Root = *flagRoot
	}
	if strings.TrimSpace(*flagData) != "" {
		cfg.DataDir = *flagData
	}
	if *flagPort > 0 {
		if *flagPort > 65535 {
			return fmt.Errorf("port 无效：%d", *flagPort)
		}
		cfg.Port = *flagPort
	}
	if strings.TrimSpace(*flagLogLevel) != "" {
		cfg.LogLevel = strings.ToLower(strings.TrimSpace(*flagLogLevel))
	}
	if err := cfg.Validate(); err != nil {
		return err
	}

	logger := logbuf.New(cfg.LogLevel)
	logger.Infof("STRM-nas %s 启动：媒体根目录=%s，数据目录=%s，端口=%d", version, cfg.Root, cfg.DataDir, cfg.Port)

	st, err := settings.Load(cfg.DataDir)
	if err != nil {
		logger.Warnf("%v", err)
	}
	for _, w := range st.Warnings() {
		logger.Warnf("%s", w)
	}

	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	mgr, err := scraper.NewManager(cfg.Root, cfg.DataDir, st, logger)
	if err != nil {
		return fmt.Errorf("初始化刮削管理器失败：%w", err)
	}
	mgr.Start(ctx)

	cur := st.Get()
	if strings.TrimSpace(cur.TMDBAPIKey) == "" {
		logger.Warnf("尚未配置 TMDB API Key：请打开 Web 面板 → 设置 填写（或在容器环境变量中设置 TMDB_API_KEY），否则无法刮削")
	} else {
		logger.Infof("刮削设置：语言=%s，写入模式=%s，监听=%v，轮询=%ds，背景图=%v，演员=%v，Logo=%v，季/集信息=%v，演练=%v",
			cur.TMDBLanguage, cur.WriteMode, cur.Watch, cur.PollIntervalSec, cur.Fanart, cur.Actors, cur.ClearLogo, cur.EpisodeInfo, cur.DryRun)
	}

	srv := &http.Server{
		Addr:              fmt.Sprintf(":%d", cfg.Port),
		Handler:           web.NewServer(mgr, st, cfg.Root, version).Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	serveErr := make(chan error, 1)
	go func() {
		logger.Infof("Web 面板已启动：http://0.0.0.0:%d", cfg.Port)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serveErr <- err
		}
		close(serveErr)
	}()

	select {
	case <-ctx.Done():
		logger.Infof("收到退出信号，正在停止…")
	case err := <-serveErr:
		if err != nil {
			logger.Errorf("HTTP 服务异常退出：%v", err)
			mgr.Stop()
			return err
		}
	}

	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer shutdownCancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Printf("HTTP 服务关闭异常：%v", err)
	}
	mgr.Stop()
	logger.Infof("STRM-nas 已停止")
	return nil
}
