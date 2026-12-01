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
	"sync"
	"syscall"
	"time"

	"litepan/internal/app"
	"litepan/internal/config"
	"litepan/internal/embedded"
	"litepan/internal/logx"
	"litepan/internal/outproxy"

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

	// 内置出站代理（mihomo）：为刮削/元数据请求提供可后台配置的代理出口。
	// 启动失败不影响主服务，仅退化为直连。
	proxyMgr := outproxy.New(cfg.DataDir, logs.Root().With("module", "outproxy"))
	if err := proxyMgr.Start(context.Background()); err != nil {
		logs.Root().Warn("内置出站代理启动失败，刮削将走直连", "err", err)
	} else if proxyMgr.Status().Running {
		// MetaTube 子进程的境外请求（演员搜索/影片刮削/封面下载）走内嵌代理。
		// NO_PROXY 保证其访问本机 litepan 与内嵌 DB 时不经代理。
		embedded.SetChildEnv(map[string]string{
			"HTTP_PROXY":  outproxy.ProxyURL(),
			"HTTPS_PROXY": outproxy.ProxyURL(),
			"http_proxy":  outproxy.ProxyURL(),
			"https_proxy": outproxy.ProxyURL(),
			"NO_PROXY":    "127.0.0.1,localhost,::1",
			"no_proxy":    "127.0.0.1,localhost,::1",
		})
	}
	defer proxyMgr.Stop()

	// 内置 MetaTube 服务：默认自动拉起，用户可用 LITEPAN_METATUBE_EXTERNAL=1 关闭。
	// 端口可用 LITEPAN_METATUBE_PORT 指定；地址通过环境变量告知刮削模块。
	//
	// 关键：MetaTube 解压 + 子进程健康检查可能耗时数秒（fly.io 冷启动尤甚），若同步等待会
	// 阻塞 HTTP 监听，导致反代在 8s 内连不上、客户端报"网络异常/尝试连接时发生错误"。
	// 因此放到后台异步启动，主 HTTP（含 Emby 兼容层）先监听；刮削请求若早于就绪，
	// strmscrape 侧已有超时重试，不影响 Emby 播放/浏览。
	metaPort := embedded.DefaultPort
	if raw := strings.TrimSpace(os.Getenv("LITEPAN_METATUBE_PORT")); raw != "" {
		if n, aerr := strconv.Atoi(raw); aerr == nil && n > 0 {
			metaPort = n
		}
	}
	var embeddedMeta *embedded.Server
	var metaMu sync.Mutex
	metaReady := make(chan struct{})
	metaCtx, metaCancel := context.WithCancel(context.Background())
	if strings.ToLower(strings.TrimSpace(os.Getenv("LITEPAN_METATUBE_EXTERNAL"))) != "1" {
		go func() {
			defer close(metaReady)
			// 启动失败后台重试：trial 机器冷启动/SQLite 迁移慢时，首次 Start 可能超时
			// 并把子进程杀掉。一次失败就放弃会导致头像/刮削长期不可用，因此持续重试。
			const maxAttempts = 40
			for attempt := 1; attempt <= maxAttempts; attempt++ {
				if metaCtx.Err() != nil {
					return
				}
				srv, serr := embedded.Start(metaCtx, cfg.DataDir, metaPort)
				if serr == nil {
					embedded.ApplyEnv(srv.BaseURL())
					metaMu.Lock()
					embeddedMeta = srv
					metaMu.Unlock()
					logs.Root().Info("内置 MetaTube 服务已就绪", "url", srv.BaseURL(), "attempt", attempt)
					return
				}
				logs.Root().Warn("内置 MetaTube 启动失败，稍后重试", "err", serr, "attempt", attempt)
				select {
				case <-metaCtx.Done():
					return
				case <-time.After(10 * time.Second):
				}
			}
			logs.Root().Warn("内置 MetaTube 多次启动失败，回退到外部服务地址")
		}()
	} else {
		close(metaReady)
	}
	defer func() {
		metaCancel()
		select {
		case <-metaReady:
		case <-time.After(2 * time.Second):
		}
		metaMu.Lock()
		srv := embeddedMeta
		metaMu.Unlock()
		if srv != nil {
			if serr := srv.Stop(); serr != nil {
				logs.Root().Warn("内置 MetaTube 服务停止异常", "err", serr)
			}
		}
	}()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	a, err := app.New(ctx, app.Options{Config: cfg, Logs: logs, OutProxy: proxyMgr})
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
