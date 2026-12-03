package outproxy

import (
	"net/http"
	"testing"
)

func TestActiveProxyURL(t *testing.T) {
	SetActiveResolver(nil)
	t.Cleanup(func() { SetActiveResolver(nil) })
	if got := ActiveProxyURL(); got != "" {
		t.Fatalf("未注册时应为空: %q", got)
	}

	SetActiveResolver(func() string { return "" })
	if got := ActiveProxyURL(); got != "" {
		t.Fatalf("关闭时应为空: %q", got)
	}

	SetActiveResolver(func() string { return ProxyURL() })
	if got := ActiveProxyURL(); got != ProxyURL() {
		t.Fatalf("开启时应返回代理地址: got %q", got)
	}
}

func TestActiveProxyFunc(t *testing.T) {
	SetActiveResolver(func() string { return ProxyURL() })
	t.Cleanup(func() { SetActiveResolver(nil) })

	fn := ActiveProxyFunc()
	u, err := fn(&http.Request{})
	if err != nil {
		t.Fatalf("解析代理地址失败: %v", err)
	}
	if u == nil || u.String() != ProxyURL() {
		t.Fatalf("应返回本地代理: got %v", u)
	}

	SetActiveResolver(nil)
	u, err = fn(&http.Request{})
	if err != nil || u != nil {
		t.Fatalf("关闭时应直连(nil): u=%v err=%v", u, err)
	}
}

func TestActiveProxyFuncLocalBypass(t *testing.T) {
	SetActiveResolver(func() string { return ProxyURL() })
	t.Cleanup(func() { SetActiveResolver(nil) })

	fn := ActiveProxyFunc()
	for _, host := range []string{"127.0.0.1:18080", "localhost:8080", "[::1]:19090"} {
		req, _ := http.NewRequest("GET", "http://"+host+"/v1/movies", nil)
		u, err := fn(req)
		if err != nil || u != nil {
			t.Fatalf("本地地址 %s 应直连: u=%v err=%v", host, u, err)
		}
	}
	req, _ := http.NewRequest("GET", "https://www.javbus.com/", nil)
	u, err := fn(req)
	if err != nil || u == nil {
		t.Fatalf("外部地址应走代理: u=%v err=%v", u, err)
	}
}
