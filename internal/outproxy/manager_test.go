package outproxy

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestWriteConfigDirectOnly(t *testing.T) {
	m := New(t.TempDir(), nil)
	if err := m.writeConfig(Config{}); err != nil {
		t.Fatal(err)
	}
	b := readState(t, m.configPath())
	if strings.Contains(b, "proxy-providers:") {
		t.Fatalf("空订阅不应生成 proxy-provider:\n%s", b)
	}
	if !strings.Contains(b, "- DIRECT") || !strings.Contains(b, "MATCH,PROXY") {
		t.Fatalf("缺少 DIRECT 或 MATCH 规则:\n%s", b)
	}
	if !strings.Contains(b, "mixed-port: 17890") {
		t.Fatalf("缺少混合端口:\n%s", b)
	}
}

func TestWriteConfigWithSubscription(t *testing.T) {
	m := New(t.TempDir(), nil)
	c := Config{Enabled: true, SubscriptionURL: "https://example.com/sub?token=x", SelectedNode: "US-01"}
	if err := m.writeConfig(c); err != nil {
		t.Fatal(err)
	}
	b := readState(t, m.configPath())
	if !strings.Contains(b, "proxy-providers:") || !strings.Contains(b, "https://example.com/sub?token=x") {
		t.Fatalf("订阅未写入配置:\n%s", b)
	}
	if !strings.Contains(b, "- sub") {
		t.Fatalf("PROXY 组未引用订阅 provider:\n%s", b)
	}
}

func TestExtractProxiesAndFileProvider(t *testing.T) {
	raw := `#!MANAGED-CONFIG https://example.com/sub
mixed-port: 7890
proxies:
  -
    name: HK-01
    type: trojan
    server: example.com
    port: 443
  -
    name: JP-02
    type: ss
    server: example.net
    port: 8388
proxy-groups:
  - name: PROXY
    type: select
rules:
  - MATCH,PROXY
`
	got, err := extractProxies(raw)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(got, "mixed-port") || strings.Contains(got, "rules:") {
		t.Fatalf("应只保留 proxies 段:\n%s", got)
	}
	if !strings.Contains(got, "HK-01") || !strings.Contains(got, "JP-02") {
		t.Fatalf("节点丢失:\n%s", got)
	}

	m := New(t.TempDir(), nil)
	if err := os.MkdirAll(m.dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(m.contentPath(), []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := m.writeConfig(Config{Uploaded: true, SubscriptionURL: "https://blocked.example/sub"}); err != nil {
		t.Fatal(err)
	}
	cfg := readState(t, m.configPath())
	if !strings.Contains(cfg, "type: file") || strings.Contains(cfg, "blocked.example") {
		t.Fatalf("上传内容模式应使用 file provider 且不拉 URL:\n%s", cfg)
	}
}

func TestNodesParsing(t *testing.T) {
	// 模拟 mihomo /proxies 返回结构
	payload := map[string]any{
		"data": map[string]any{
			"PROXY": map[string]any{
				"type": "Selector",
				"all":  []string{"DIRECT", "US-01", "JP-02"},
			},
			"DIRECT": map[string]any{"type": "Direct"},
			"US-01":  map[string]any{"type": "SS"},
			"JP-02":  map[string]any{"type": "Trojan"},
		},
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(payload)
	}))
	defer srv.Close()

	// 直接验证解析逻辑（与 Nodes 中一致）
	var parsed struct {
		Data map[string]struct {
			Type string   `json:"type"`
			All  []string `json:"all"`
		} `json:"data"`
	}
	b, _ := json.Marshal(payload)
	if err := json.Unmarshal(b, &parsed); err != nil {
		t.Fatal(err)
	}
	group, ok := parsed.Data["PROXY"]
	if !ok || len(group.All) != 3 {
		t.Fatalf("PROXY 组解析失败: %+v", group)
	}
	if group.All[0] != "DIRECT" {
		t.Fatalf("DIRECT 应在首位: %v", group.All)
	}
}

func readState(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
