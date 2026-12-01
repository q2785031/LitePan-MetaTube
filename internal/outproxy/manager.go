// Package outproxy 管理一个内嵌的 mihomo 出站代理内核，为 litepan 的刮削/元数据请求
// 提供可后台配置的代理出口。设计要点：
//   - mihomo 二进制以 gzip 形式 go:embed 进本程序，单一二进制交付；
//   - 配置与订阅状态存 dataDir/outproxy.json，独立于全局 settings；
//   - 通过 mihomo external controller REST API 拉取节点、切换节点、热重载配置；
//   - 开关代理通过 select 组选择 DIRECT 或节点实现，切节点即时生效，无需重启。
package outproxy

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	mixedPort      = 17890
	controllerPort = 19090
	configName     = "config.yaml"
	stateName      = "outproxy.json"
	contentName    = "subscription.yaml"
	providerName   = "sub-provider.yaml"
	testURL        = "https://www.google.com/generate_204"
)

// Config 是出站代理的可配置状态。
type Config struct {
	Enabled         bool   `json:"enabled"`
	SubscriptionURL string `json:"subscription_url"`
	SelectedNode    string `json:"selected_node"`
	// Uploaded 表示节点来自后台上传的订阅内容（文件型 provider）。
	// 订阅站用 Cloudflare 拦截机房 IP 时，URL 方式会 403，此时改用本机拉取后上传。
	Uploaded bool `json:"uploaded"`
}

// Manager 管理 mihomo 子进程与配置。
type Manager struct {
	dataDir string
	dir     string
	log     *slog.Logger

	mu     sync.Mutex
	cmd    *exec.Cmd
	cfg    Config
	client *http.Client
}

// New 创建管理器。此时不启动进程，调用 Start 才拉起。
func New(dataDir string, log *slog.Logger) *Manager {
	if log == nil {
		log = slog.Default()
	}
	dir := filepath.Join(dataDir, "outproxy")
	return &Manager{
		dataDir: dataDir,
		dir:     dir,
		log:     log,
		client:  &http.Client{Timeout: 15 * time.Second},
	}
}

// ProxyURL 返回供 MetaTube 子进程使用的 HTTP 代理地址。
func ProxyURL() string { return fmt.Sprintf("http://127.0.0.1:%d", mixedPort) }

// Available 当前平台是否内置了 mihomo 二进制。
func Available() bool { return len(mihomoArchive) > 0 }

func (m *Manager) statePath() string     { return filepath.Join(m.dir, stateName) }
func (m *Manager) configPath() string    { return filepath.Join(m.dir, configName) }
func (m *Manager) contentPath() string   { return filepath.Join(m.dir, contentName) }
func (m *Manager) providerPath() string  { return filepath.Join(m.dir, providerName) }
func (m *Manager) controllerURL() string { return fmt.Sprintf("http://127.0.0.1:%d", controllerPort) }

func fileExists(path string) bool {
	st, err := os.Stat(path)
	return err == nil && !st.IsDir() && st.Size() > 0
}

// extractProxies 从完整 Clash 订阅 YAML 中裁出 proxies 段。
// mihomo 的 file 型 provider 只需要 proxies 列表，多余的 rules/port 等顶层键应去掉。
func extractProxies(raw string) (string, error) {
	lines := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
	start := -1
	for i, line := range lines {
		if strings.HasPrefix(line, "proxies:") {
			start = i
			break
		}
	}
	if start < 0 {
		return "", errors.New("订阅内容中没有找到 proxies 段")
	}
	end := len(lines)
	for i := start + 1; i < len(lines); i++ {
		line := lines[i]
		if line == "" || strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t") || strings.HasPrefix(line, "#") {
			continue
		}
		end = i
		break
	}
	body := strings.Join(lines[start:end], "\n")
	count := 0
	for _, line := range lines[start+1 : end] {
		if strings.HasPrefix(strings.TrimSpace(line), "- ") || strings.TrimSpace(line) == "-" {
			count++
		}
	}
	if count == 0 {
		return "", errors.New("订阅内容的 proxies 段为空")
	}
	return strings.TrimRight(body, " \t\n") + "\n", nil
}

// loadState 从磁盘读取配置；不存在时返回零值。
func (m *Manager) loadState() Config {
	b, err := os.ReadFile(m.statePath())
	if err != nil {
		return Config{}
	}
	var c Config
	if err := json.Unmarshal(b, &c); err != nil {
		return Config{}
	}
	return c
}

func (m *Manager) saveState(c Config) error {
	if err := os.MkdirAll(m.dir, 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(m.statePath(), b, 0o644)
}

// Start 释放二进制、生成配置并拉起 mihomo，等待控制接口就绪。
func (m *Manager) Start(ctx context.Context) error {
	if !Available() {
		m.log.Info("出站代理：当前平台未内置 mihomo，跳过", "os", runtime.GOOS, "arch", runtime.GOARCH)
		return nil
	}
	if err := os.MkdirAll(m.dir, 0o755); err != nil {
		return err
	}
	bin, err := m.unpackBinary()
	if err != nil {
		return err
	}
	binPath := filepath.Join(m.dir, mihomoBinaryName)
	if st, statErr := os.Stat(binPath); statErr != nil || st.Size() != int64(len(bin)) {
		tmp := binPath + ".tmp"
		if err := os.WriteFile(tmp, bin, 0o755); err != nil {
			return fmt.Errorf("释放 mihomo 二进制失败: %w", err)
		}
		if runtime.GOOS != "windows" {
			_ = os.Chmod(tmp, 0o755)
		}
		if err := os.Rename(tmp, binPath); err != nil {
			return err
		}
	}

	m.mu.Lock()
	m.cfg = m.loadState()
	m.mu.Unlock()
	if m.cfg.Uploaded && fileExists(m.contentPath()) {
		if raw, err := os.ReadFile(m.contentPath()); err == nil {
			if provider, err := extractProxies(string(raw)); err == nil {
				_ = os.WriteFile(m.providerPath(), []byte(provider), 0o644)
			}
		}
	}
	if err := m.writeConfig(m.cfg); err != nil {
		return err
	}
	return m.spawn(ctx)
}

func (m *Manager) unpackBinary() ([]byte, error) {
	zr, err := gzip.NewReader(bytes.NewReader(mihomoArchive))
	if err != nil {
		return nil, fmt.Errorf("读取内置 mihomo 失败: %w", err)
	}
	defer zr.Close()
	data, err := io.ReadAll(zr)
	if err != nil {
		return nil, err
	}
	if len(data) < 1<<20 {
		return nil, fmt.Errorf("内置 mihomo 二进制异常（%d 字节）", len(data))
	}
	return data, nil
}

// writeConfig 根据配置生成 mihomo config.yaml。
// 未配置订阅时不生成 proxy-provider，仅保留 DIRECT，避免启动报错。
func (m *Manager) writeConfig(c Config) error {
	var b strings.Builder
	fmt.Fprintf(&b, "mixed-port: %d\n", mixedPort)
	b.WriteString("bind-address: 127.0.0.1\n")
	b.WriteString("allow-lan: false\n")
	b.WriteString("mode: rule\n")
	b.WriteString("log-level: warning\n")
	fmt.Fprintf(&b, "external-controller: 127.0.0.1:%d\n", controllerPort)
	b.WriteString("external-ui: \"\"\n")

	uploaded := c.Uploaded && fileExists(m.contentPath())
	sub := strings.TrimSpace(c.SubscriptionURL)
	if uploaded || sub != "" {
		b.WriteString("proxy-providers:\n")
		b.WriteString("  sub:\n")
		if uploaded {
			// 本地上传内容优先：订阅站常因机房 IP 被 Cloudflare 403，
			// 文件型 provider 不发起远程拉取，节点固化在服务器上。
			b.WriteString("    type: file\n")
			fmt.Fprintf(&b, "    path: %q\n", providerName)
		} else {
			b.WriteString("    type: http\n")
			fmt.Fprintf(&b, "    url: %q\n", sub)
			b.WriteString("    interval: 3600\n")
			fmt.Fprintf(&b, "    path: %q\n", providerName)
		}
		b.WriteString("    health-check:\n")
		b.WriteString("      enable: true\n")
		b.WriteString("      interval: 600\n")
		b.WriteString("      url: https://www.gstatic.com/generate_204\n")
	}

	b.WriteString("proxy-groups:\n")
	b.WriteString("  - name: PROXY\n")
	b.WriteString("    type: select\n")
	if uploaded || sub != "" {
		b.WriteString("    use:\n")
		b.WriteString("      - sub\n")
	}
	b.WriteString("    proxies:\n")
	b.WriteString("      - DIRECT\n")
	b.WriteString("rules:\n")
	b.WriteString("  - MATCH,PROXY\n")

	if err := os.MkdirAll(m.dir, 0o755); err != nil {
		return fmt.Errorf("创建代理配置目录失败: %w", err)
	}
	if err := os.WriteFile(m.configPath(), []byte(b.String()), 0o644); err != nil {
		return fmt.Errorf("写 mihomo 配置失败: %w", err)
	}
	return nil
}

func (m *Manager) spawn(ctx context.Context) error {
	binPath := filepath.Join(m.dir, mihomoBinaryName)
	cmd := exec.Command(binPath, "-d", m.dir, "-f", m.configPath())
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("启动 mihomo 失败: %w", err)
	}

	m.mu.Lock()
	m.cmd = cmd
	m.mu.Unlock()

	// 等控制接口就绪
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			m.Stop()
			return ctx.Err()
		}
		if cmd.ProcessState != nil && cmd.ProcessState.Exited() {
			m.Stop()
			return fmt.Errorf("mihomo 启动后立即退出: %v", cmd.ProcessState.ExitCode())
		}
		if _, err := m.hello(ctx); err == nil {
			m.log.Info("出站代理 mihomo 已就绪", "mixed", fmt.Sprintf("127.0.0.1:%d", mixedPort))
			m.applySelection(context.Background())
			return nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	m.Stop()
	return fmt.Errorf("mihomo 控制接口 30s 内未就绪")
}

func (m *Manager) hello(ctx context.Context) (map[string]any, error) {
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, m.controllerURL()+"/", nil)
	resp, err := m.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return out, nil
}

// Stop 停止 mihomo 子进程。
func (m *Manager) Stop() {
	m.mu.Lock()
	cmd := m.cmd
	m.cmd = nil
	m.mu.Unlock()
	if cmd == nil || cmd.Process == nil {
		return
	}
	_ = cmd.Process.Kill()
	_, _ = cmd.Process.Wait()
}

func (m *Manager) controllerDo(ctx context.Context, method, path string, body any) ([]byte, error) {
	var rdr io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, m.controllerURL()+path, rdr)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := m.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("mihomo %s %s -> HTTP %d: %s", method, path, resp.StatusCode, string(data))
	}
	return data, nil
}

// Config 返回当前配置快照。
func (m *Manager) Config() Config {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cfg
}

// Update 更新配置：保存状态、重写 mihomo 配置、热重载并应用节点选择。
func (m *Manager) Update(ctx context.Context, c Config) error {
	// 旧版前端不会回传 uploaded；只要本地已有上传内容就保持文件型模式，
	// 避免用户点“保存配置”后又被 Cloudflare 403 打回原形。
	if !c.Uploaded && m.Config().Uploaded && fileExists(m.contentPath()) {
		c.Uploaded = true
	}
	if sub := strings.TrimSpace(c.SubscriptionURL); sub != "" {
		if u, err := url.Parse(sub); err != nil || (u.Scheme != "http" && u.Scheme != "https") {
			return fmt.Errorf("订阅地址必须是 http(s) URL")
		}
	}
	if err := os.MkdirAll(m.dir, 0o755); err != nil {
		return err
	}
	if c.Uploaded && fileExists(m.contentPath()) {
		raw, err := os.ReadFile(m.contentPath())
		if err != nil {
			return err
		}
		provider, err := extractProxies(string(raw))
		if err != nil {
			return err
		}
		if err := os.WriteFile(m.providerPath(), []byte(provider), 0o644); err != nil {
			return err
		}
	}
	if err := m.writeConfig(c); err != nil {
		return err
	}
	if err := m.saveState(c); err != nil {
		return err
	}

	m.mu.Lock()
	m.cfg = c
	m.mu.Unlock()

	if m.isRunning() {
		// 热重载配置（force=true 使已有连接也走新配置）
		if _, err := m.controllerDo(ctx, http.MethodPut, "/configs?force=true", map[string]any{"path": m.configPath()}); err != nil {
			return fmt.Errorf("重载 mihomo 配置失败: %w", err)
		}
		if err := m.applySelection(ctx); err != nil {
			return err
		}
	}
	return nil
}

// SaveSubscriptionContent 把本机拉取到的 Clash 订阅内容固化到服务器。
// 用于订阅站拒绝机房 IP（Cloudflare 403）的场景：本机下载 → 上传 → 节点长驻 ECS。
func (m *Manager) SaveSubscriptionContent(ctx context.Context, raw string) (int, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, errors.New("订阅内容为空")
	}
	if len(raw) > 8<<20 {
		return 0, errors.New("订阅内容超过 8MB")
	}
	provider, err := extractProxies(raw)
	if err != nil {
		return 0, err
	}
	if err := os.MkdirAll(m.dir, 0o755); err != nil {
		return 0, err
	}
	if err := os.WriteFile(m.contentPath(), []byte(raw+"\n"), 0o600); err != nil {
		return 0, err
	}
	if err := os.WriteFile(m.providerPath(), []byte(provider), 0o644); err != nil {
		return 0, err
	}
	c := m.Config()
	c.Uploaded = true
	if err := m.writeConfig(c); err != nil {
		return 0, err
	}
	if err := m.saveState(c); err != nil {
		return 0, err
	}
	m.mu.Lock()
	m.cfg = c
	m.mu.Unlock()
	count := 0
	for _, line := range strings.Split(provider, "\n") {
		if strings.TrimSpace(line) == "-" {
			count++
		}
	}
	if m.isRunning() {
		if _, err := m.controllerDo(ctx, http.MethodPut, "/configs?force=true", map[string]any{"path": m.configPath()}); err != nil {
			return count, fmt.Errorf("重载 mihomo 配置失败: %w", err)
		}
		if err := m.applySelection(ctx); err != nil {
			return count, err
		}
	}
	return count, nil
}

// ClearSubscriptionContent 删除已上传的订阅内容，退回 URL 模式（若配置了 URL）。
func (m *Manager) ClearSubscriptionContent(ctx context.Context) error {
	c := m.Config()
	c.Uploaded = false
	if err := m.writeConfig(c); err != nil {
		return err
	}
	if err := m.saveState(c); err != nil {
		return err
	}
	m.mu.Lock()
	m.cfg = c
	m.mu.Unlock()
	_ = os.Remove(m.contentPath())
	_ = os.Remove(m.providerPath())
	if m.isRunning() {
		if _, err := m.controllerDo(ctx, http.MethodPut, "/configs?force=true", map[string]any{"path": m.configPath()}); err != nil {
			return fmt.Errorf("重载 mihomo 配置失败: %w", err)
		}
		if err := m.applySelection(ctx); err != nil {
			return err
		}
	}
	return nil
}

// isRunning 快速判断子进程是否存活。
func (m *Manager) isRunning() bool {
	m.mu.Lock()
	cmd := m.cmd
	m.mu.Unlock()
	return cmd != nil && cmd.ProcessState == nil
}

// applySelection 按配置选择 DIRECT 或指定节点。
func (m *Manager) applySelection(ctx context.Context) error {
	c := m.Config()
	name := "DIRECT"
	if c.Enabled && strings.TrimSpace(c.SelectedNode) != "" {
		name = strings.TrimSpace(c.SelectedNode)
	}
	_, err := m.controllerDo(ctx, http.MethodPut, "/proxies/PROXY", map[string]string{"name": name})
	if err != nil {
		return fmt.Errorf("选择代理节点 %q 失败: %w", name, err)
	}
	m.log.Info("出站代理节点已切换", "enabled", c.Enabled, "node", name)
	return nil
}

// Enable 便捷开关：开启时若未选节点则选第一个可用节点。
func (m *Manager) Enable(ctx context.Context, enabled bool) error {
	c := m.Config()
	c.Enabled = enabled
	if enabled && strings.TrimSpace(c.SelectedNode) == "" {
		nodes, err := m.Nodes(ctx)
		if err != nil {
			return err
		}
		best := ""
		bestDelay := 0
		for _, n := range nodes {
			if n.Name == "DIRECT" || n.Name == "PROXY" {
				continue
			}
			if best == "" {
				best = n.Name
			}
			if n.Delay > 0 && (bestDelay == 0 || n.Delay < bestDelay) {
				best, bestDelay = n.Name, n.Delay
			}
		}
		c.SelectedNode = best
		if best != "" {
			m.log.Info("自动选择延迟最低的节点", "node", best, "delay_ms", bestDelay)
		}
	}
	return m.Update(ctx, c)
}

// Node 表示一个可选节点。
type Node struct {
	Name    string `json:"name"`
	Type    string `json:"type"`
	Delay   int    `json:"delay"`
	Alive   bool   `json:"alive"`
	Checked bool   `json:"checked"`
}

// nodeHealth 是 mihomo 健康检查返回的单个节点状态。
type nodeHealth struct {
	Delay   int
	Alive   bool
	Checked bool
	Time    string
}

// Nodes 列出 mihomo PROXY 组中的可选节点（含 DIRECT）。
func (m *Manager) Nodes(ctx context.Context) ([]Node, error) {
	data, err := m.controllerDo(ctx, http.MethodGet, "/proxies", nil)
	if err != nil {
		return nil, err
	}
	// mihomo 不同版本 /proxies 的顶层 key 可能是 "proxies" 或 "data"，
	// 也可能直接是 map。逐个尝试解析出 name -> {type, all} 结构。
	type proxyEntry struct {
		Type string   `json:"type"`
		All  []string `json:"all"`
		Now  string   `json:"now"`
	}
	var wrapped struct {
		Proxies map[string]proxyEntry `json:"proxies"`
		Data    map[string]proxyEntry `json:"data"`
	}
	var all map[string]proxyEntry
	if err := json.Unmarshal(data, &wrapped); err == nil {
		if len(wrapped.Proxies) > 0 {
			all = wrapped.Proxies
		} else if len(wrapped.Data) > 0 {
			all = wrapped.Data
		}
	}
	if all == nil {
		if err := json.Unmarshal(data, &all); err != nil {
			return nil, fmt.Errorf("解析节点列表失败: %w", err)
		}
	}
	group, ok := all["PROXY"]
	if !ok || len(group.All) == 0 {
		// 无订阅时 PROXY 组可能只有一个 DIRECT 或不存在；回退到 GLOBAL 组。
		if g, ok2 := all["GLOBAL"]; ok2 && len(g.All) > 0 {
			group = g
		} else {
			return []Node{{Name: "DIRECT", Type: "Direct"}}, nil
		}
	}
	health, _ := m.providerStatus(ctx)
	nodes := make([]Node, 0, len(group.All))
	for _, name := range group.All {
		typ := ""
		if p, ok := all[name]; ok {
			typ = p.Type
		}
		h := health[name]
		if name == "DIRECT" {
			h.Alive = true
		}
		nodes = append(nodes, Node{
			Name: name, Type: typ,
			Delay: h.Delay, Alive: h.Alive, Checked: h.Checked,
		})
	}
	sort.SliceStable(nodes, func(i, j int) bool {
		if nodes[i].Name == "DIRECT" {
			return true
		}
		if nodes[j].Name == "DIRECT" {
			return false
		}
		return nodes[i].Name < nodes[j].Name
	})
	return nodes, nil
}

// providerStatus 读取 mihomo 健康检查状态：delay 为最近一次延迟(ms)，
// alive 为内核判定的存活状态，checked 表示是否已有探测记录（delay=0 即探测失败）。
// 读取失败时返回空表，不影响节点列表本身。
func (m *Manager) providerStatus(ctx context.Context) (map[string]nodeHealth, int) {
	out := map[string]nodeHealth{}
	data, err := m.controllerDo(ctx, http.MethodGet, "/providers/proxies/sub", nil)
	if err != nil {
		return out, 0
	}
	var resp struct {
		Proxies []struct {
			Name    string `json:"name"`
			Alive   bool   `json:"alive"`
			History []struct {
				Delay int    `json:"delay"`
				Time  string `json:"time"`
			} `json:"history"`
		} `json:"proxies"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return out, 0
	}
	for _, p := range resp.Proxies {
		h := nodeHealth{Alive: p.Alive}
		if len(p.History) > 0 {
			last := p.History[len(p.History)-1]
			h.Checked = true
			h.Delay = last.Delay
			h.Time = last.Time
			h.Alive = h.Alive && h.Delay > 0
		}
		out[p.Name] = h
	}
	return out, len(resp.Proxies)
}

// PingAll 触发 mihomo 对订阅 provider 内全部节点并发延迟探测（healthcheck），
// 等待结果写入后返回带 alive/checked/delay 的节点列表。
// mihomo 的 GET /providers/proxies/{name}/healthcheck 就是它的原生 ping 实现。
func (m *Manager) PingAll(ctx context.Context) ([]Node, error) {
	if !m.isRunning() {
		return nil, errors.New("mihomo 未运行")
	}
	// 先记下旧时间戳：mihomo 启动时会自行跑一次健康检查，
	// 若直接读结果会把旧数据当成刚探测的结果。
	before, _ := m.providerStatus(ctx)
	oldTime := make(map[string]string, len(before))
	for name, h := range before {
		oldTime[name] = h.Time
	}

	if _, err := m.controllerDo(ctx, http.MethodGet, "/providers/proxies/sub/healthcheck", nil); err != nil {
		return nil, fmt.Errorf("触发节点探测失败: %w", err)
	}

	// healthcheck 是异步并发执行，等至少半数节点的探测时间刷新后才返回；最多 40 秒。
	deadline := time.Now().Add(40 * time.Second)
	last, stable := -1, 0
	for time.Now().Before(deadline) {
		status, total := m.providerStatus(ctx)
		fresh := 0
		for name, h := range status {
			if h.Time != "" && h.Time != oldTime[name] {
				fresh++
			}
		}
		if total > 0 && fresh >= (total+1)/2 {
			break
		}
		if fresh == last {
			stable++
		} else {
			stable, last = 0, fresh
		}
		if stable >= 6 && fresh > 0 {
			break
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(400 * time.Millisecond):
		}
	}
	return m.Nodes(ctx)
}

// TestNode 探测单个 provider 节点（毫秒）。
// mihomo 的 /proxies/{name}/delay 只接受 config 里直接定义的代理，
// 对 provider 节点要用 /providers/proxies/sub/healthcheck?proxy=<name>。
func (m *Manager) TestNode(ctx context.Context, name string) (int, error) {
	if !m.isRunning() {
		return 0, errors.New("mihomo 未运行")
	}
	status, _ := m.providerStatus(ctx)
	before := status[name].Time

	path := fmt.Sprintf("/providers/proxies/sub/healthcheck?proxy=%s", url.QueryEscape(name))
	if _, err := m.controllerDo(ctx, http.MethodGet, path, nil); err != nil {
		return 0, fmt.Errorf("触发单节点探测失败: %w", err)
	}

	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		status, _ := m.providerStatus(ctx)
		h, ok := status[name]
		if ok && h.Checked && h.Time != before {
			return h.Delay, nil
		}
		select {
		case <-ctx.Done():
			return 0, ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
	return 0, fmt.Errorf("节点 %q 探测结果未返回", name)
}

// Status 返回运行状态摘要，供后台页面展示。
type Status struct {
	Available bool   `json:"available"`
	Running   bool   `json:"running"`
	Enabled   bool   `json:"enabled"`
	Node      string `json:"node"`
	ProxyURL  string `json:"proxy_url"`
	Uploaded  bool   `json:"uploaded"`
}

func (m *Manager) Status() Status {
	c := m.Config()
	return Status{
		Available: Available(),
		Running:   m.isRunning(),
		Enabled:   c.Enabled,
		Node:      c.SelectedNode,
		ProxyURL:  ProxyURL(),
		Uploaded:  c.Uploaded && fileExists(m.contentPath()),
	}
}

// Test 通过 mihomo 混合端口访问境外站点，验证代理出口可用。
func (m *Manager) Test(ctx context.Context) (bool, string, error) {
	if !m.isRunning() {
		return false, "", errors.New("mihomo 未运行")
	}
	proxy, _ := url.Parse(ProxyURL())
	tr := &http.Transport{Proxy: http.ProxyURL(proxy)}
	client := &http.Client{Transport: tr, Timeout: 20 * time.Second}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, testURL, nil)
	resp, err := client.Do(req)
	if err != nil {
		return false, "", err
	}
	defer resp.Body.Close()
	// openai / google generate_204 返回 204 或 200 均视为通
	if resp.StatusCode < 500 {
		return true, fmt.Sprintf("HTTP %d via %s", resp.StatusCode, proxy.Host), nil
	}
	return false, fmt.Sprintf("HTTP %d", resp.StatusCode), nil
}

// RefreshSubscription 强制 mihomo 更新订阅 provider。
func (m *Manager) RefreshSubscription(ctx context.Context) error {
	if !m.isRunning() {
		return errors.New("mihomo 未运行")
	}
	c := m.Config()
	if c.Uploaded {
		raw, err := os.ReadFile(m.contentPath())
		if err != nil {
			return fmt.Errorf("读取已上传订阅内容失败: %w", err)
		}
		provider, err := extractProxies(string(raw))
		if err != nil {
			return err
		}
		if err := os.WriteFile(m.providerPath(), []byte(provider), 0o644); err != nil {
			return err
		}
	}
	_, err := m.controllerDo(ctx, http.MethodPut, "/providers/proxies/sub", map[string]string{"name": "sub"})
	return err
}

// ensure net imported for interface assertions in tests/build
var _ = net.JoinHostPort
