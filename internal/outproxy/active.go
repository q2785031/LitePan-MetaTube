package outproxy

import (
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
)

// activeFn 在代理内核运行且用户在后台开启时返回本地 HTTP 代理地址，否则返回空串。
// 由 App 装配阶段注入，供进程内其它出站 HTTP 请求（如刮削图片下载）动态查询。
var (
	activeMu sync.RWMutex
	activeFn func() string
)

// SetActiveResolver 注册当前代理地址查询函数。重复调用会覆盖，传 nil 可清空。
func SetActiveResolver(fn func() string) {
	activeMu.Lock()
	activeFn = fn
	activeMu.Unlock()
}

// ActiveProxyURL 返回当前可用的本地代理地址；代理关闭或内核未运行时返回空串。
// 返回值可直接赋给 http.Transport.Proxy 使用。
func ActiveProxyURL() string {
	activeMu.RLock()
	fn := activeFn
	activeMu.RUnlock()
	if fn == nil {
		return ""
	}
	raw := fn()
	if raw == "" {
		return ""
	}
	if u, err := url.Parse(raw); err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return ""
	}
	return raw
}

// ActiveProxyFunc 返回一个可用于 http.Transport.Proxy 的函数：
// 代理开启时把请求发往本地 mihomo，关闭时走直连（nil proxy）。
// 本地地址（MetaTube/mihomo 自身在 127.0.0.1 上）必须直连，否则会把
// 本机 API 请求也塞进代理，导致 mihomo 返回 502。
func ActiveProxyFunc() func(*http.Request) (*url.URL, error) {
	return func(req *http.Request) (*url.URL, error) {
		if req != nil && req.URL != nil && isLocalHost(req.URL.Hostname()) {
			return nil, nil
		}
		raw := ActiveProxyURL()
		if raw == "" {
			return nil, nil
		}
		return url.Parse(raw)
	}
}

func isLocalHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "localhost" || h == "::1" || h == "ip6-localhost" {
		return true
	}
	if ip := net.ParseIP(h); ip != nil {
		return ip.IsLoopback()
	}
	return false
}
