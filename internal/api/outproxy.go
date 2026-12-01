package api

import (
	"fmt"
	"net/http"
	"strings"

	"litepan/internal/domain"
	"litepan/internal/outproxy"
)

func (h *Handler) requireOutProxy(w http.ResponseWriter) bool {
	if !ensureServiceReady(w, h.outProxy != nil) {
		return false
	}
	return true
}

func (h *Handler) getOutProxyStatus(w http.ResponseWriter, r *http.Request) {
	if !h.requireOutProxy(w) {
		return
	}
	writeOK(w, h.outProxy.Status())
}

func (h *Handler) getOutProxyConfig(w http.ResponseWriter, r *http.Request) {
	if !h.requireOutProxy(w) {
		return
	}
	c := h.outProxy.Config()
	// 订阅地址是敏感信息密码的一部分，但用户需要回显以便编辑，原样返回。
	writeOK(w, c)
}

func (h *Handler) updateOutProxyConfig(w http.ResponseWriter, r *http.Request) {
	if !h.requireOutProxy(w) {
		return
	}
	var cfg outproxy.Config
	if err := decodeJSON(r, &cfg); err != nil {
		writeErr(w, err)
		return
	}
	if err := h.outProxy.Update(r.Context(), cfg); err != nil {
		writeErr(w, domain.Errorf(domain.CodeValidation, "保存代理配置失败：%v", err))
		return
	}
	out := map[string]any{
		"config": h.outProxy.Config(),
		"status": h.outProxy.Status(),
	}
	writeOK(w, out)
}

func (h *Handler) listOutProxyNodes(w http.ResponseWriter, r *http.Request) {
	if !h.requireOutProxy(w) {
		return
	}
	nodes, err := h.outProxy.Nodes(r.Context())
	if err != nil {
		writeErr(w, domain.Errorf(domain.CodeDriverError, "获取节点列表失败：%v", err))
		return
	}
	writeOK(w, map[string]any{"nodes": nodes})
}

// pingOutProxyNodes 调用 mihomo 原生 healthcheck 并发探测全部节点。
func (h *Handler) pingOutProxyNodes(w http.ResponseWriter, r *http.Request) {
	if !h.requireOutProxy(w) {
		return
	}
	nodes, err := h.outProxy.PingAll(r.Context())
	if err != nil {
		writeErr(w, domain.Errorf(domain.CodeDriverError, "探测节点失败：%v", err))
		return
	}
	alive, checked := 0, 0
	for _, n := range nodes {
		if n.Checked {
			checked++
		}
		if n.Alive {
			alive++
		}
	}
	writeOK(w, map[string]any{"nodes": nodes, "alive": alive, "checked": checked})
}

func (h *Handler) pingOutProxyNode(w http.ResponseWriter, r *http.Request) {
	if !h.requireOutProxy(w) {
		return
	}
	var req struct {
		Name string `json:"name"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, err)
		return
	}
	delay, err := h.outProxy.TestNode(r.Context(), req.Name)
	if err != nil {
		writeErr(w, domain.Errorf(domain.CodeDriverError, "探测节点 %q 失败：%v", req.Name, err))
		return
	}
	writeOK(w, map[string]any{"name": req.Name, "delay": delay, "alive": delay > 0})
}

func (h *Handler) setOutProxyEnabled(w http.ResponseWriter, r *http.Request) {
	if !h.requireOutProxy(w) {
		return
	}
	var req struct {
		Enabled bool `json:"enabled"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, err)
		return
	}
	if err := h.outProxy.Enable(r.Context(), req.Enabled); err != nil {
		writeErr(w, domain.Errorf(domain.CodeDriverError, "切换代理开关失败：%v", err))
		return
	}
	writeOK(w, h.outProxy.Status())
}

func (h *Handler) testOutProxy(w http.ResponseWriter, r *http.Request) {
	if !h.requireOutProxy(w) {
		return
	}
	ok, detail, err := h.outProxy.Test(r.Context())
	if err != nil {
		writeOK(w, map[string]any{"ok": false, "detail": err.Error()})
		return
	}
	writeOK(w, map[string]any{"ok": ok, "detail": detail})
}

func (h *Handler) refreshOutProxySubscription(w http.ResponseWriter, r *http.Request) {
	if !h.requireOutProxy(w) {
		return
	}
	c := h.outProxy.Config()
	if strings.TrimSpace(c.SubscriptionURL) == "" && !c.Uploaded {
		writeErr(w, domain.Errorf(domain.CodeValidation, "尚未配置订阅地址，也未上传订阅内容"))
		return
	}
	if err := h.outProxy.RefreshSubscription(r.Context()); err != nil {
		msg := fmt.Sprintf("刷新订阅失败：%v", err)
		if strings.Contains(msg, "403 Forbidden") {
			msg += "。订阅站拒绝了服务器 IP（Cloudflare 403），请在能打开订阅的电脑上下载订阅文件，点“上传订阅内容”后即可正常使用。"
		}
		writeErr(w, domain.Errorf(domain.CodeDriverError, "%s", msg))
		return
	}
	writeOK(w, map[string]bool{"ok": true})
}

// uploadOutProxySubscription 接收本机拉取到的 Clash 订阅内容，
// 规避订阅站对服务器机房 IP 的 Cloudflare 拦截。
func (h *Handler) uploadOutProxySubscription(w http.ResponseWriter, r *http.Request) {
	if !h.requireOutProxy(w) {
		return
	}
	var req struct {
		Content string `json:"content"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, err)
		return
	}
	count, err := h.outProxy.SaveSubscriptionContent(r.Context(), req.Content)
	if err != nil {
		writeErr(w, domain.Errorf(domain.CodeValidation, "上传订阅内容失败：%v", err))
		return
	}
	writeOK(w, map[string]any{
		"ok":     true,
		"count":  count,
		"config": h.outProxy.Config(),
		"status": h.outProxy.Status(),
	})
}

func (h *Handler) clearOutProxySubscription(w http.ResponseWriter, r *http.Request) {
	if !h.requireOutProxy(w) {
		return
	}
	if err := h.outProxy.ClearSubscriptionContent(r.Context()); err != nil {
		writeErr(w, domain.Errorf(domain.CodeDriverError, "清除订阅内容失败：%v", err))
		return
	}
	writeOK(w, map[string]any{
		"ok":     true,
		"config": h.outProxy.Config(),
		"status": h.outProxy.Status(),
	})
}
