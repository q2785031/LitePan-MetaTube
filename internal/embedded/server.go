package embedded

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// DefaultPort 是内嵌 MetaTube 服务的默认端口，避开外部服务常用的 8080。
	DefaultPort   = 18080
	healthTimeout = 2 * time.Second
)

// childEnvExtra 是启动 MetaTube 子进程时附加的环境变量。
// 出站代理模块用它把 HTTP_PROXY 指向内嵌 mihomo，而不污染 litepan 自身进程环境。
var (
	childEnvMu    sync.Mutex
	childEnvExtra []string
)

// SetChildEnv 设置/替换传给 MetaTube 子进程的额外环境变量。
func SetChildEnv(kv map[string]string) {
	childEnvMu.Lock()
	defer childEnvMu.Unlock()
	childEnvExtra = nil
	for k, v := range kv {
		childEnvExtra = append(childEnvExtra, k+"="+v)
	}
}

func childEnv() []string {
	childEnvMu.Lock()
	defer childEnvMu.Unlock()
	return append([]string(nil), childEnvExtra...)
}

// Server 管理由 LitePan 自动拉起的 metatube-server 子进程。
type Server struct {
	cmd      *exec.Cmd
	baseURL  string
	port     int
	mu       sync.Mutex
	stopOnce sync.Once
}

// Available 返回当前平台是否内置了对应二进制。
func Available() bool { return len(metaTubeArchive) > 0 }

// unpackBinary 从内置的官方 zip 中取出可执行文件。
func unpackBinary() ([]byte, error) {
	zr, err := zip.NewReader(bytes.NewReader(metaTubeArchive), int64(len(metaTubeArchive)))
	if err != nil {
		return nil, fmt.Errorf("读取内置 MetaTube 压缩包失败: %w", err)
	}
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		name := filepath.Base(f.Name)
		if name != metaTubeBinaryName && !strings.HasPrefix(name, "metatube-server-") {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return nil, err
		}
		defer rc.Close()
		data, err := io.ReadAll(io.LimitReader(rc, 200<<20))
		if err != nil {
			return nil, err
		}
		return data, nil
	}
	return nil, fmt.Errorf("内置 MetaTube 压缩包中未找到可执行文件")
}

// Start 在 dataDir 下释放二进制并启动服务。
// 如果平台不支持或启动失败，返回 error；调用方可以选择回退到外部服务。
func Start(ctx context.Context, dataDir string, port int) (*Server, error) {
	if !Available() {
		return nil, fmt.Errorf("当前平台 %s/%s 未内置 MetaTube 服务", runtime.GOOS, runtime.GOARCH)
	}
	binary, err := unpackBinary()
	if err != nil {
		return nil, err
	}
	if port <= 0 {
		port = DefaultPort
	}
	binDir := filepath.Join(dataDir, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		return nil, err
	}
	binPath := filepath.Join(binDir, metaTubeBinaryName)

	// 版本变化时覆盖旧文件：用大小判断即可（不同版本大小不同，且这是官方固定二进制）。
	needWrite := true
	if st, err := os.Stat(binPath); err == nil && st.Size() == int64(len(binary)) {
		needWrite = false
	}
	if needWrite {
		tmp := binPath + ".tmp"
		if err := os.WriteFile(tmp, binary, 0o755); err != nil {
			return nil, fmt.Errorf("释放 MetaTube 二进制失败: %w", err)
		}
		if runtime.GOOS != "windows" {
			_ = os.Chmod(tmp, 0o755)
		}
		if err := os.Rename(tmp, binPath); err != nil {
			return nil, err
		}
	}

	// 端口已被占用：说明可能是用户自己启动的 MetaTube，或上一次残留进程，直接复用。
	if isPortOpen(port) {
		return &Server{baseURL: fmt.Sprintf("http://127.0.0.1:%d", port), port: port}, nil
	}

	dsn := filepath.Join(dataDir, "metatube.db")
	args := []string{"-bind", "127.0.0.1", "-port", strconv.Itoa(port), "-dsn", dsn}
	cmd := exec.Command(binPath, args...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if extra := childEnv(); len(extra) > 0 {
		cmd.Env = append(os.Environ(), extra...) // 附加出站代理变量，子进程继承其余环境
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("启动 MetaTube 服务失败: %w", err)
	}
	s := &Server{cmd: cmd, baseURL: fmt.Sprintf("http://127.0.0.1:%d", port), port: port}

	// 等待健康检查通过（最多 90 秒）。trial 机器冷启动 + SQLite 迁移可能很慢，
	// 30 秒窗口容易误判为失败并把子进程杀掉。
	deadline := time.Now().Add(90 * time.Second)
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			_ = s.Stop()
			return nil, ctx.Err()
		}
		if s.cmd.ProcessState != nil && s.cmd.ProcessState.Exited() {
			_ = s.Stop()
			return nil, fmt.Errorf("MetaTube 进程启动后立即退出: %v", s.cmd.ProcessState.ExitCode())
		}
		if err := s.health(ctx); err == nil {
			return s, nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	_ = s.Stop()
	return nil, fmt.Errorf("MetaTube 服务在 30 秒内未就绪（%s）", s.baseURL)
}

func (s *Server) health(ctx context.Context) error {
	reqCtx, cancel := context.WithTimeout(ctx, healthTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, s.baseURL+"/", nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return nil
}

func isPortOpen(port int) bool {
	conn, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), 500*time.Millisecond)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

// BaseURL 返回内嵌服务的根地址。
func (s *Server) BaseURL() string {
	if s == nil {
		return ""
	}
	return s.baseURL
}

// Stop 优雅停止子进程（复用外部端口时不会杀掉别人的进程）。
func (s *Server) Stop() error {
	if s == nil {
		return nil
	}
	var err error
	s.stopOnce.Do(func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.cmd == nil || s.cmd.Process == nil {
			return
		}
		_ = s.cmd.Process.Kill()
		_, _ = s.cmd.Process.Wait()
	})
	return err
}

// EnvKey 是用于告知各模块内嵌服务地址的环境变量名。
const EnvKey = "LITEPAN_EMBEDDED_METATUBE_URL"

// ApplyEnv 把内嵌服务地址写入进程环境变量，供 strmscrape 读取。
func ApplyEnv(baseURL string) {
	if strings.TrimSpace(baseURL) == "" {
		return
	}
	_ = os.Setenv(EnvKey, baseURL)
}

var errNotAvailable = errors.New("embedded metatube not available")

// IsNotAvailable 判断错误是否为平台不支持。
func IsNotAvailable(err error) bool { return errors.Is(err, errNotAvailable) }
