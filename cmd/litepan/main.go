package main

import (
	"context"
	"errors"
	"flag"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"litepan/internal/app"
	"litepan/internal/config"
	"litepan/internal/embedded"
	"litepan/internal/logx"

	_ "litepan/drivers" //
)

const shutdownBudget = 25 * time.Second

func main() {
	cfg := config.Load()

	// 双击 exe 运行时，把默认相对目录固定到 exe 所在目录，避免依赖当前工作目录。
	if exePath, err := os.Executable(); err == nil {
		base := filepath.Dir(exePath)
		abs := func(p string) string {
			if p == "" || filepath.IsAbs(p) {
				return p
			}
			return filepath.Join(base, p)
		}
		cfg.DataDir = abs(cfg.DataDir)
		cfg.DBPath = abs(cfg.DBPath)
		cfg.StrmDir = abs(cfg.StrmDir)
	}

	listen := flag.String("listen", cfg.ListenAddr, "HTTP 监听地址")
	dataDir := flag.String("data-dir", cfg.DataDir, "数据目录")
	strmDir := flag.String("strm-dir", "", "STRM 输出根目录（默认在数据目录同级）")
	flag.Parse()

	cfg.ListenAddr = *listen
	if *dataDir != cfg.DataDir {
		cfg.DataDir = *dataDir
		cfg.DBPath = filepath.Join(*dataDir, "litepan.db")
		if strings.TrimSpace(os.Getenv("LITEPAN_STRM_DIR")) == "" {
			cfg.StrmDir = config.StrmDirForData(*dataDir)
		}
	}
	if strings.TrimSpace(*strmDir) != "" {
		cfg.StrmDir = *strmDir
	}

	logs, err := logx.New(logx.Options{
		Dir:   filepath.Join(cfg.DataDir, "log"),
		Level: cfg.LogLevel,
	})
	if err != nil {
		panic(err)
	}

	// 内置 MetaTube 服务：默认自动拉起，用户可用 LITEPAN_METATUBE_EXTERNAL=1 关闭。
	// 端口可用 LITEPAN_METATUBE_PORT 指定；地址通过环境变量告知刮削模块。
	var embeddedMeta *embedded.Server
	if strings.ToLower(strings.TrimSpace(os.Getenv("LITEPAN_METATUBE_EXTERNAL"))) != "1" {
		port := embedded.DefaultPort
		if raw := strings.TrimSpace(os.Getenv("LITEPAN_METATUBE_PORT")); raw != "" {
			if n, aerr := strconv.Atoi(raw); aerr == nil && n > 0 {
				port = n
			}
		}
		embeddedMeta, err = embedded.Start(context.Background(), cfg.DataDir, port)
		if err != nil {
			logs.Root().Warn("内置 MetaTube 启动失败，将回退到外部服务地址", "err", err)
			embeddedMeta = nil
		} else {
			embedded.ApplyEnv(embeddedMeta.BaseURL())
			logs.Root().Info("内置 MetaTube 服务已就绪", "url", embeddedMeta.BaseURL())
		}
	}
	defer func() {
		if embeddedMeta != nil {
			if serr := embeddedMeta.Stop(); serr != nil {
				logs.Root().Warn("内置 MetaTube 服务停止异常", "err", serr)
			}
		}
	}()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	a, err := app.New(ctx, app.Options{Config: cfg, Logs: logs})
	if err != nil {
		logs.Root().Error("启动失败", "err", err)
		os.Exit(1)
	}

	runErr := a.Run(ctx)
	restarting := errors.Is(runErr, app.ErrRestartRequested)
	stop()

	shCtx, cancel := context.WithTimeout(context.Background(), shutdownBudget)
	defer cancel()
	if err := a.Shutdown(shCtx); err != nil {
		logs.Root().Error("关闭出错", "err", err)
		os.Exit(1)
	}
	if runErr != nil && !restarting {
		logs.Root().Error("运行出错", "err", runErr)
		os.Exit(1)
	}
}
