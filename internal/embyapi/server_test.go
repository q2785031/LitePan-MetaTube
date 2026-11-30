package embyapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"litepan/pkg/security"
)

type memConfig struct{ m map[string]string }

func (c *memConfig) Get(_ context.Context, k string) (string, bool, error) {
	v, ok := c.m[k]
	return v, ok, nil
}
func (c *memConfig) Set(_ context.Context, k, v string) error { c.m[k] = v; return nil }
func (c *memConfig) All(_ context.Context) (map[string]string, error) {
	out := make(map[string]string, len(c.m))
	for k, v := range c.m {
		out[k] = v
	}
	return out, nil
}

func newTestServer(t *testing.T) (*Server, *memConfig, string) {
	t.Helper()
	dir := t.TempDir()
	strm := filepath.Join(dir, "小姐姐")
	if err := os.MkdirAll(strm, 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(name, content string) {
		if err := os.WriteFile(filepath.Join(strm, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("ABP-159.strm", "https://example.com/play/abp159.mp4\n")
	write("ABP-159.nfo", `<?xml version="1.0"?><movie><title>测试影片</title><year>2014</year><plot>剧情</plot><actor><name>演员甲</name></actor></movie>`)
	write("ABP-159-poster.jpg", "fake-jpeg")
	write("ABP-159-fanart.jpg", "fake-backdrop")
	cfg := &memConfig{m: map[string]string{
		configAdminUsername: "q2785031",
		configAdminPassword: "$pbkdf2-test",
	}}
	cfg.m[configAdminPassword] = security.HashPassword("2785031")
	return New(cfg, strm, nil), cfg, dir
}

func request(s *Server, method, path, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	if token != "" {
		req.Header.Set("X-Emby-Token", token)
	}
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	return rec
}

func TestEmbyPublicInfoAndAuth(t *testing.T) {
	s, _, _ := newTestServer(t)
	rec := request(s, http.MethodGet, "/emby/System/Info/Public", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("public info code=%d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "LitePan") {
		t.Fatalf("public info missing name: %s", rec.Body.String())
	}
	// 未认证 items 应 401
	rec = request(s, http.MethodGet, "/emby/Users/u/Items", "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("items without token code=%d", rec.Code)
	}
}

func TestEmbyItemsAndImages(t *testing.T) {
	s, _, _ := newTestServer(t)
	rec := request(s, http.MethodGet, "/emby/Users/u/Items", s.token)
	if rec.Code != http.StatusOK {
		t.Fatalf("items code=%d body=%s", rec.Code, rec.Body.String())
	}
	var res struct {
		Items []struct {
			Id   string
			Name string
		}
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if len(res.Items) != 1 || res.Items[0].Name != "测试影片" {
		t.Fatalf("unexpected items: %+v", res.Items)
	}
	id := res.Items[0].Id

	rec = request(s, http.MethodGet, "/emby/Items/"+id+"/Images/Primary", s.token)
	if rec.Code != http.StatusOK || rec.Body.String() != "fake-jpeg" {
		t.Fatalf("primary image code=%d body=%q", rec.Code, rec.Body.String())
	}
	rec = request(s, http.MethodGet, "/emby/Items/"+id+"/Images/Backdrop", s.token)
	if rec.Code != http.StatusOK || rec.Body.String() != "fake-backdrop" {
		t.Fatalf("backdrop code=%d body=%q", rec.Code, rec.Body.String())
	}

	rec = request(s, http.MethodPost, "/emby/Items/"+id+"/PlaybackInfo", s.token)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "example.com/play") {
		t.Fatalf("playbackinfo code=%d body=%s", rec.Code, rec.Body.String())
	}
}
