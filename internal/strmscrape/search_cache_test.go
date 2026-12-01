package strmscrape

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestExactAVNumberRe(t *testing.T) {
	cases := []struct {
		in   string
		want bool
	}{
		{"ABP-159", true},
		{"abp-159", true},
		{"  SSNI-647  ", true},
		{"PPPE-062-U", true},
		{"cawb-035", true},
		{"STSK-042", true},
		{"www.98T.la@ABP-171", false}, // 带站点前缀的不是纯番号
		{"天然成分由来 桃谷エリカ", false},    // 中文片名
		{"Avatar 2009", false},
		{"tmdb:12345", false},
	}
	for _, tc := range cases {
		if got := exactAVNumberRe.MatchString(tc.in); got != tc.want {
			t.Errorf("exactAVNumberRe(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

// 缓存命中：详情接口应返回一个候选，且带正确的 provider/id、标题、海报。
func TestSearchMetaTubeCachedByNumberHit(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/v1/movies/") {
			t.Errorf("意外路径: %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"data":{"id":"ABP-159","number":"ABP-159","title":"天然成分由来 桃谷エリカ汁120％","provider":"JavBus","cover_url":"https://example.com/cover.jpg","release_date":"2014-06-20T00:00:00Z"}}`))
	}))
	defer srv.Close()

	svc := &Service{settings: newScrapeSettings(t, map[string]string{
		"strm_scrape_metatube_base_url": srv.URL,
		"strm_scrape_metatube_provider": "javbus",
		"strm_scrape_data_source":       "metatube",
	})}
	hits, ok := svc.searchMetaTubeCachedByNumber(context.Background(), "ABP-159")
	if !ok {
		t.Fatal("缓存命中应返回 ok=true")
	}
	if len(hits) != 1 {
		t.Fatalf("候选数 = %d, want 1", len(hits))
	}
	hit := hits[0]
	if hit.ID != "JavBus/ABP-159" {
		t.Errorf("ID = %q, want JavBus/ABP-159", hit.ID)
	}
	if hit.Title != "天然成分由来 桃谷エリカ汁120％" {
		t.Errorf("Title = %q", hit.Title)
	}
	if hit.PosterPath != "https://example.com/cover.jpg" {
		t.Errorf("PosterPath = %q", hit.PosterPath)
	}
	if hit.Source != ScrapeSourceMetaTube {
		t.Errorf("Source = %q, want metatube", hit.Source)
	}
}

// 未命中：详情接口超时后必须回退（ok=false），且不能阻塞超过探测超时太多。
func TestSearchMetaTubeCachedByNumberMissFallsBackFast(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 模拟未缓存时 MetaTube 尝试联网拉取上游的慢行为
		time.Sleep(5 * time.Second)
		w.Write([]byte(`{"data":{}}`))
	}))
	defer srv.Close()

	svc := &Service{settings: newScrapeSettings(t, map[string]string{
		"strm_scrape_metatube_base_url": srv.URL,
		"strm_scrape_metatube_provider": "javbus",
		"strm_scrape_data_source":       "metatube",
	})}
	start := time.Now()
	_, ok := svc.searchMetaTubeCachedByNumber(context.Background(), "ABP-999")
	elapsed := time.Since(start)
	if ok {
		t.Fatal("缓存未命中应返回 ok=false")
	}
	if elapsed > cachedNumberDetailTimeout+time.Second {
		t.Errorf("探测耗时 %v，超过 %v + 1s，未及时回退", elapsed, cachedNumberDetailTimeout)
	}
}

// 非番号输入（中文片名）不应走快速路径，直接返回 ok=false。
func TestSearchMetaTubeCachedByNumberSkipsNonNumber(t *testing.T) {
	called := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.Write([]byte(`{"data":{}}`))
	}))
	defer srv.Close()

	svc := &Service{settings: newScrapeSettings(t, map[string]string{
		"strm_scrape_metatube_base_url": srv.URL,
		"strm_scrape_data_source":       "metatube",
	})}
	_, ok := svc.searchMetaTubeCachedByNumber(context.Background(), "天然成分由来")
	if ok || called {
		t.Fatalf("非番号输入不应触发详情请求: ok=%v called=%v", ok, called)
	}
}
