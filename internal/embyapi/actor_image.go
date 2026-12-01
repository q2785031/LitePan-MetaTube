package embyapi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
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

// serveActorImage 通过 MetaTube 在线搜索演员头像并代理返回给客户端。
// 爆米花等 Emby 客户端请求 /Items/{personId}/Images/Primary 时调用。
func (s *Server) serveActorImage(w http.ResponseWriter, name string) {
	name = strings.TrimSpace(name)
	if name == "" {
		w.WriteHeader(http.StatusNotFound)
		return
	}

	// 命中缓存（含"确认无头像"的负缓存）。
	if cached, ok := s.actorImages.Load(name); ok {
		writeActorImageResult(w, cached.(*actorImage))
		return
	}

	img := s.fetchActorImage(name)
	// 只缓存成功结果。失败（如 MetaTube 冷启动未就绪/网络抖动）不缓存，
	// 让客户端下次请求可重试——否则一次 transient 失败会被永久负缓存。
	if img != nil && img.ok {
		s.actorImages.Store(name, img)
	}
	writeActorImageResult(w, img)
}

func writeActorImageResult(w http.ResponseWriter, img *actorImage) {
	if img == nil || !img.ok || len(img.data) == 0 {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Content-Length", fmt.Sprintf("%d", len(img.data)))
	w.Header().Set("Cache-Control", "public, max-age=86400")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(img.data)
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

func (s *Server) fetchActorImage(name string) *actorImage {
	client := &http.Client{Timeout: 20 * time.Second}

	q := url.Values{}
	q.Set("q", name)
	searchURL := metaTubeBase() + "/v1/actors/search?" + q.Encode()

	// 1. 搜索演员（MetaTube 冷启动需要几秒，失败时重试最多 4 次）。
	var body []byte
	for attempt := 0; attempt < 4; attempt++ {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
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
			if err == nil && resp.StatusCode >= 200 && resp.StatusCode < 300 {
				break
			}
		} else {
			cancel()
		}
		s.log.Warn("演员头像搜索失败，重试", "name", name, "attempt", attempt+1, "error", err)
		if attempt < 3 {
			time.Sleep(2 * time.Second)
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
		imgCtx, imgCancel := context.WithTimeout(context.Background(), 20*time.Second)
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
