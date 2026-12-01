package embyapi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// metaTubeBase 返回内置 MetaTube 服务地址。
func metaTubeBase() string {
	if v := strings.TrimSpace(os.Getenv("LITEPAN_EMBEDDED_METATUBE_URL")); v != "" {
		return strings.TrimRight(v, "/")
	}
	return "http://127.0.0.1:18080"
}

// actorCacheDir 返回演员头像磁盘缓存目录（位于 volume 内，重启后保留）。
func (s *Server) actorCacheDir() string {
	return filepath.Join(s.lib.root, ".emby-actors")
}

// serveActorImage 返回演员头像。
// 头像来自 MetaTube 在线搜索且较慢（要访问外部数据源），因此采用后台预取策略：
// 缓存未命中时立即返回 404（客户端图片留空但不影响播放），同时后台异步拉取并
// 写入磁盘缓存；爆米花等客户端刷新/重进详情时即可命中缓存秒回。
func (s *Server) serveActorImage(w http.ResponseWriter, name string) {
	name = strings.TrimSpace(name)
	if name == "" {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	pid := personID(name)
	cachePath := filepath.Join(s.actorCacheDir(), pid+".jpg")

	// 1. 磁盘缓存命中（volume 持久，秒回）。
	if data, err := os.ReadFile(cachePath); err == nil && len(data) > 0 {
		writeActorJPEG(w, data)
		return
	}

	// 2. 缓存未命中：触发后台拉取（带去重），本次先返回 404，避免阻塞客户端。
	s.prefetchActorAsync(name, pid, cachePath)
	w.WriteHeader(http.StatusNotFound)
}

// prefetchActorAsync 后台拉取演员头像并写磁盘缓存，同一演员同时只拉一次。
func (s *Server) prefetchActorAsync(name, pid, cachePath string) {
	if _, loading := s.actorLoading.LoadOrStore(pid, struct{}{}); loading {
		return
	}
	go func() {
		defer s.actorLoading.Delete(pid)
		img := s.fetchActorImage(name)
		if img == nil || !img.ok || len(img.data) == 0 {
			return
		}
		_ = os.MkdirAll(s.actorCacheDir(), 0o755)
		_ = os.WriteFile(cachePath, img.data, 0o644)
		s.log.Info("演员头像已缓存", "name", name, "bytes", len(img.data))
	}()
}

func writeActorJPEG(w http.ResponseWriter, data []byte) {
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Content-Length", fmt.Sprintf("%d", len(data)))
	w.Header().Set("Cache-Control", "public, max-age=86400")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

// actorSearchItem 是 MetaTube /v1/actors/search 返回的最小结构。
type actorSearchItem struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Provider string   `json:"provider"`
	Images   []string `json:"images"`
}

type metaActorEnvelope struct {
	Data []actorSearchItem `json:"data"`
}

// 后台预取不阻塞客户端，可给较长超时以适配慢速外部数据源。
const (
	actorRequestTimeout = 45 * time.Second
	actorSearchTimeout  = 15 * time.Second
	actorSearchRetries  = 6
	actorRetryInterval  = 5 * time.Second
)

func (s *Server) fetchActorImage(name string) *actorImage {
	client := &http.Client{Timeout: actorRequestTimeout}

	q := url.Values{}
	q.Set("q", name)
	searchURL := metaTubeBase() + "/v1/actors/search?" + q.Encode()

	// 1. 搜索演员。fly trial 机器反复停机重启，MetaTube 子进程冷启动需十几秒才监听
	// 18080，此窗口内请求必然 connection refused。后台异步不阻塞客户端，因此多次重试
	// 覆盖就绪窗口；一旦某个演员成功缓存到磁盘，重启后即秒回。
	var body []byte
	for attempt := 0; attempt < actorSearchRetries; attempt++ {
		ctx, cancel := context.WithTimeout(context.Background(), actorSearchTimeout)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, searchURL, nil)
		if err != nil {
			cancel()
			return &actorImage{}
		}
		req.Header.Set("Accept", "application/json")
		resp, err := client.Do(req)
		if err == nil {
			body, err = io.ReadAll(io.LimitReader(resp.Body, 4<<20))
			resp.Body.Close()
			cancel()
			if err == nil && resp.StatusCode >= 200 && resp.StatusCode < 300 && len(body) > 0 {
				break
			}
			body = nil
		} else {
			cancel()
		}
		s.log.Warn("演员头像搜索失败，稍后重试", "name", name, "attempt", attempt+1, "error", err)
		if attempt < actorSearchRetries-1 {
			time.Sleep(actorRetryInterval)
		}
	}
	if len(body) == 0 {
		return &actorImage{}
	}
	var env metaActorEnvelope
	if json.Unmarshal(body, &env) != nil || len(env.Data) == 0 {
		return &actorImage{}
	}

	item := env.Data[0]
	provider := item.Provider
	personRef := item.ID
	if provider == "" || personRef == "" || len(item.Images) == 0 {
		return &actorImage{}
	}

	// 2. 逐张尝试，用 MetaTube 图片代理裁剪出头像（primary 2:3）。
	for _, imageURL := range item.Images {
		imageURL = strings.TrimSpace(imageURL)
		if imageURL == "" {
			continue
		}
		iq := url.Values{}
		iq.Set("url", imageURL)
		iq.Set("auto", "true")
		imgPath := "/v1/images/primary/" + url.PathEscape(provider) + "/" + url.PathEscape(personRef) + "?" + iq.Encode()
		imgCtx, imgCancel := context.WithTimeout(context.Background(), actorRequestTimeout)
		imgReq, err := http.NewRequestWithContext(imgCtx, http.MethodGet, metaTubeBase()+imgPath, nil)
		if err != nil {
			imgCancel()
			continue
		}
		imgResp, err := client.Do(imgReq)
		if err != nil {
			imgCancel()
			continue
		}
		data, readErr := io.ReadAll(io.LimitReader(imgResp.Body, 8<<20))
		imgResp.Body.Close()
		imgCancel()
		if readErr != nil || imgResp.StatusCode < 200 || imgResp.StatusCode >= 300 || len(data) == 0 {
			continue
		}
		s.log.Info("演员头像已获取", "name", name, "bytes", len(data))
		return &actorImage{data: data, ok: true}
	}
	return &actorImage{}
}
