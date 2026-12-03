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
	// 只读 items 无 token 也放行（避免爆米花丢 token 时被判连接失败）
	rec = request(s, http.MethodGet, "/emby/Users/u/Items", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("items without token code=%d", rec.Code)
	}
}

func TestEmbyUserDetailAndResume(t *testing.T) {
	s, _, _ := newTestServer(t)
	// /Users/{id} 必须返回用户对象（含 Id/Name），否则爆米花判定服务断开
	rec := request(s, http.MethodGet, "/emby/Users/"+userID, s.token)
	if rec.Code != http.StatusOK {
		t.Fatalf("user detail code=%d body=%s", rec.Code, rec.Body.String())
	}
	var u struct {
		Id   string
		Name string
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &u); err != nil {
		t.Fatal(err)
	}
	if u.Id != userID || u.Name == "" {
		t.Fatalf("user detail missing Id/Name: %s", rec.Body.String())
	}
	// /Users/{id}/Items/Resume 应返回空列表而非 404
	rec = request(s, http.MethodGet, "/emby/Users/"+userID+"/Items/Resume", s.token)
	if rec.Code != http.StatusOK {
		t.Fatalf("resume code=%d body=%s", rec.Code, rec.Body.String())
	}
	// /Users/{id}/Items 仍须返回影片列表
	rec = request(s, http.MethodGet, "/emby/Users/"+userID+"/Items", s.token)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "测试影片") {
		t.Fatalf("items code=%d body=%s", rec.Code, rec.Body.String())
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

// TestEmbyLongNamePoster 覆盖刮削器对超长文件名使用"截断+短哈希"派生名的场景：
// NFO 未超限时保留原名，海报超限后写成短名，Emby 层必须仍能配对到海报。
func TestEmbyLongNamePoster(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "小姐姐")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	prefix := "HMN-221."
	room := 246 - len(sub) - 1 - len(prefix)
	if room < 3 {
		t.Skip("temp dir path too long")
	}
	stem := prefix + strings.Repeat("あ", room/3)
	base := filepath.Join(sub, stem)
	write := func(name, content string) {
		if err := os.WriteFile(name, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(base+".strm", "https://example.com/play/hmn221.mp4\n")
	// NFO 后缀短，仍用原名；海报后缀长，刮削器会写成短哈希名。
	nfoStems := stemCandidates(base, ".nfo")
	write(nfoStems[len(nfoStems)-1]+".nfo",
		`<?xml version="1.0"?><movie><title>HMN-221.长名测试</title><actor><name>演员甲</name></actor></movie>`)
	posterStems := stemCandidates(base, "-poster.jpg")
	if len(posterStems) != 2 {
		t.Fatalf("expected short poster stem, got %d candidates", len(posterStems))
	}
	write(posterStems[1]+"-poster.jpg", "fake-jpeg")

	cfg := &memConfig{m: map[string]string{configAdminPassword: security.HashPassword("2785031")}}
	s := New(cfg, sub, nil)
	rec := request(s, http.MethodGet, "/emby/Users/u/Items", s.token)
	if rec.Code != http.StatusOK {
		t.Fatalf("items code=%d body=%s", rec.Code, rec.Body.String())
	}
	var res struct {
		Items []struct {
			Id             string
			Name           string
			ImageTags      map[string]string
			PrimaryImageTag string
			People         []struct{ Name string }
		}
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if len(res.Items) != 1 {
		t.Fatalf("unexpected items: %+v", res.Items)
	}
	it := res.Items[0]
	if it.ImageTags["Primary"] == "" || it.PrimaryImageTag == "" {
		t.Fatalf("missing primary image tag: %s", rec.Body.String())
	}
	if it.Name != "HMN-221.长名测试" || len(it.People) != 1 {
		t.Fatalf("NFO not parsed: name=%q people=%+v", it.Name, it.People)
	}
	rec = request(s, http.MethodGet, "/emby/Items/"+it.Id+"/Images/Primary", s.token)
	if rec.Code != http.StatusOK || rec.Body.String() != "fake-jpeg" {
		t.Fatalf("primary image code=%d body=%q", rec.Code, rec.Body.String())
	}
}

// TestEmbyDirectoryPoster 覆盖目录型影片：strm/nfo 在影片子目录里，
// 海报是同目录的 poster.jpg（刮削器对多文件组的写法）。
func TestEmbyDirectoryPoster(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "小姐姐")
	movieDir := filepath.Join(sub, "HMN-221")
	if err := os.MkdirAll(movieDir, 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(name, content string) {
		if err := os.WriteFile(name, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(movieDir, "HMN-221.strm"), "https://example.com/play/hmn221.mp4\n")
	write(filepath.Join(movieDir, "HMN-221.nfo"),
		`<?xml version="1.0"?><movie><title>HMN-221.目录型</title><actor><name>演员甲</name></actor></movie>`)
	write(filepath.Join(movieDir, "poster.jpg"), "dir-jpeg")

	cfg := &memConfig{m: map[string]string{configAdminPassword: security.HashPassword("2785031")}}
	s := New(cfg, sub, nil)
	rec := request(s, http.MethodGet, "/emby/Users/u/Items", s.token)
	var res struct {
		Items []struct {
			Id               string
			PrimaryImageTag  string
			ImageTags        map[string]string
		}
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if len(res.Items) != 1 || res.Items[0].ImageTags["Primary"] == "" {
		t.Fatalf("directory poster not paired: %s", rec.Body.String())
	}
	rec = request(s, http.MethodGet, "/emby/Items/"+res.Items[0].Id+"/Images/Primary", s.token)
	if rec.Code != http.StatusOK || rec.Body.String() != "dir-jpeg" {
		t.Fatalf("primary image code=%d body=%q", rec.Code, rec.Body.String())
	}
}

func TestStableIDUnique(t *testing.T) {
	names := []string{
		"ABP-159.strm", "PPPE-062-restored-wm.strm", "STSK-042.restored.mp4",
		"MIDE-001.mp4", "MIDE-002.mp4", "abc.strm", "abd.strm",
	}
	seen := map[string]string{}
	for _, n := range names {
		id := stableID(n)
		if len(id) != 32 {
			t.Fatalf("stableID(%q) length=%d, want 32: %s", n, len(id), id)
		}
		if prev, ok := seen[id]; ok {
			t.Fatalf("collision: %q and %q both -> %s", prev, n, id)
		}
		seen[id] = n
	}
	// 后 16 位（后 8 字节）不能对所有输入都相同——旧实现正是这里出错，
	// 导致所有 item id 尾部一致、客户端判定重复而反复拉列表。
	tails := map[string]bool{}
	for _, n := range names {
		id := stableID(n)
		tails[id[16:]] = true
	}
	if len(tails) < len(names) {
		t.Fatalf("id tails not unique: only %d distinct tails for %d names", len(tails), len(names))
	}
}
