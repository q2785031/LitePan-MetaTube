package strmscrape

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// metaClient 是本地 metatube-server 的轻量 HTTP 客户端。
// 服务端返回统一信封 {"data": ...}，Token 通过 Authorization: Bearer 传递。
type metaClient struct {
	baseURL  string
	token    string
	provider string
	http     *http.Client
}

type metaEnvelope[T any] struct {
	Data  T               `json:"data"`
	Error json.RawMessage `json:"error,omitempty"`
}

// metaHTTPError 保留 MetaTube 的状态码，便于把「搜不到」（404）当作正常空结果处理。
type metaHTTPError struct {
	StatusCode int
	Body       string
}

func (e *metaHTTPError) Error() string {
	return fmt.Sprintf("MetaTube 返回 HTTP %d: %s", e.StatusCode, e.Body)
}

type metaSearchResult struct {
	ID          string   `json:"id"`
	Number      string   `json:"number"`
	Title       string   `json:"title"`
	Provider    string   `json:"provider"`
	Homepage    string   `json:"homepage"`
	ThumbURL    string   `json:"thumb_url"`
	CoverURL    string   `json:"cover_url"`
	Score       float64  `json:"score"`
	Actors      []string `json:"actors,omitempty"`
	ReleaseDate any      `json:"release_date"`
}

type metaMovieInfo struct {
	ID             string   `json:"id"`
	Number         string   `json:"number"`
	Title          string   `json:"title"`
	Summary        string   `json:"summary"`
	Provider       string   `json:"provider"`
	Homepage       string   `json:"homepage"`
	Director       string   `json:"director"`
	Actors         []string `json:"actors"`
	ThumbURL       string   `json:"thumb_url"`
	BigThumbURL    string   `json:"big_thumb_url"`
	CoverURL       string   `json:"cover_url"`
	BigCoverURL    string   `json:"big_cover_url"`
	PreviewImages  []string `json:"preview_images"`
	Maker          string   `json:"maker"`
	Label          string   `json:"label"`
	Series         string   `json:"series"`
	Genres         []string `json:"genres"`
	Score          float64  `json:"score"`
	Runtime        int      `json:"runtime"`
	ReleaseDate    any      `json:"release_date"`
}

func (s *Service) newMetaTubeClient() *metaClient {
	return s.newMetaTubeClientFrom(s.GetSettings())
}

func (s *Service) newMetaTubeClientFrom(cfg Settings) *metaClient {
	base := strings.TrimRight(strings.TrimSpace(cfg.MetaTubeBaseURL), "/")
	if base == "" {
		base = "http://127.0.0.1:8080"
	}
	return &metaClient{
		baseURL:  base,
		token:    strings.TrimSpace(cfg.MetaTubeToken),
		provider: strings.TrimSpace(cfg.MetaTubeProvider),
		http:     &http.Client{Timeout: 120 * time.Second},
	}
}

// TestMetaTube 用表单中的地址和 Token 做连通性测试，不写入设置。
func (s *Service) TestMetaTube(ctx context.Context, in Settings) error {
	client := s.newMetaTubeClientFrom(in)
	return client.test(ctx)
}

func (c *metaClient) get(ctx context.Context, path string, query url.Values, out any) error {
	target := c.baseURL + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		if ne, ok := err.(interface{ Timeout() bool }); ok && ne.Timeout() {
			return fmt.Errorf("MetaTube 响应超时（120 秒）：请确认服务端已启动且能访问数据源站点，必要时为 metatube-server 配置代理；原始错误：%v", err)
		}
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return &metaHTTPError{StatusCode: resp.StatusCode, Body: strings.TrimSpace(string(body))}
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("解析 MetaTube 响应失败: %w", err)
	}
	return nil
}

func (c *metaClient) test(ctx context.Context) error {
	var env metaEnvelope[struct {
		App     string `json:"app"`
		Version string `json:"version"`
	}]
	if err := c.get(ctx, "/", nil, &env); err != nil {
		return err
	}
	if env.Data.App != "" && !strings.EqualFold(env.Data.App, "metatube") {
		return fmt.Errorf("目标地址不是 MetaTube 服务（app=%s）", env.Data.App)
	}
	return nil
}

func (c *metaClient) search(ctx context.Context, title string) ([]metaSearchResult, error) {
	query := url.Values{}
	query.Set("q", strings.TrimSpace(title))
	if c.provider != "" {
		query.Set("provider", c.provider)
	}
	var env metaEnvelope[[]metaSearchResult]
	if err := c.get(ctx, "/v1/movies/search", query, &env); err != nil {
		// MetaTube 约定「搜索无结果」返回 404 info not found，不应作为接口错误处理。
		var httpErr *metaHTTPError
		if errors.As(err, &httpErr) && httpErr.StatusCode == http.StatusNotFound {
			return []metaSearchResult{}, nil
		}
		return nil, err
	}
	return env.Data, nil
}

func (c *metaClient) detail(ctx context.Context, provider, id string) (*metaMovieInfo, error) {
	path := "/v1/movies/" + url.PathEscape(provider) + "/" + url.PathEscape(id)
	var env metaEnvelope[metaMovieInfo]
	if err := c.get(ctx, path, nil, &env); err != nil {
		return nil, err
	}
	return &env.Data, nil
}

func (c *metaClient) download(ctx context.Context, rawURL string) ([]byte, error) {
	rawURL = strings.TrimSpace(rawURL)
	if !strings.HasPrefix(rawURL, "http://") && !strings.HasPrefix(rawURL, "https://") {
		return nil, fmt.Errorf("MetaTube 图片地址无效: %s", rawURL)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	// 图片多为第三方 CDN 直链，不向任意 host 发送 MetaTube Token。
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("下载 MetaTube 图片失败 HTTP %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 32<<20))
}

// matchMetaTube 用 MetaTube 搜索并按标题/番号挑出最合适的一部，再取详情写 NFO。
func (s *Service) matchMetaTube(ctx context.Context, title string, year *int) (*scrapeInfo, error) {
	client := s.newMetaTubeClient()
	results, err := client.search(ctx, title)
	if err != nil {
		return nil, err
	}
	if len(results) == 0 {
		return nil, fmt.Errorf("MetaTube 无搜索结果：数据源站点不可达或该番号不存在（可查看 metatube-server 日志中各 provider 的错误）")
	}
	picked, doubt := pickMetaSearchResult(results, title, year)
	if picked.ID == "" || picked.Provider == "" {
		return nil, fmt.Errorf("MetaTube 结果缺少 provider/id")
	}
	detail, err := client.detail(ctx, picked.Provider, picked.ID)
	if err != nil {
		return nil, err
	}
	info := metaDetailInfo(detail, picked.Provider+"/"+picked.ID, firstNonEmpty(picked.Title, title), year, picked.ReleaseDate)
	info.Doubt = doubt
	return info, nil
}

// metaDetailInfo 把 MetaTube 详情转换为统一刮削信息。providerID 形如 "JavBus/ABP-001"。
func metaDetailInfo(detail *metaMovieInfo, providerID, fallbackTitle string, year *int, fallbackRelease any) *scrapeInfo {
	poster := firstNonEmpty(detail.BigCoverURL, detail.CoverURL, detail.BigThumbURL, detail.ThumbURL)
	backdrop := ""
	for _, image := range detail.PreviewImages {
		if strings.HasPrefix(strings.TrimSpace(image), "http") {
			backdrop = strings.TrimSpace(image)
			break
		}
	}
	if backdrop == "" {
		backdrop = poster
	}
	actors := make([]tmdbActor, 0, len(detail.Actors))
	for i, name := range detail.Actors {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		actors = append(actors, tmdbActor{Name: name, Order: i})
	}
	return &scrapeInfo{
		Source:       ScrapeSourceMetaTube,
		ProviderID:   providerID,
		Title:        firstNonEmpty(detail.Title, detail.Number, fallbackTitle),
		Original:     detail.Number,
		Year:         metaYear(detail.ReleaseDate, fallbackRelease, year),
		Plot:         strings.TrimSpace(detail.Summary),
		PosterPath:   poster,
		BackdropPath: backdrop,
		Actors:       actors,
		MediaType:    MediaTypeMovie,
	}
}

// metaDetailByID 按 provider/id 读取详情，供手动重新匹配与重新刮削复用。
func (s *Service) metaDetailByID(ctx context.Context, providerID, fallbackTitle string, year *int) (*scrapeInfo, error) {
	providerID = strings.TrimSpace(providerID)
	parts := strings.SplitN(providerID, "/", 2)
	if len(parts) != 2 || strings.TrimSpace(parts[0]) == "" || strings.TrimSpace(parts[1]) == "" {
		return nil, fmt.Errorf("MetaTube ID 格式应为 provider/id，当前为：%s", providerID)
	}
	client := s.newMetaTubeClient()
	detail, err := client.detail(ctx, strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1]))
	if err != nil {
		return nil, err
	}
	return metaDetailInfo(detail, strings.TrimSpace(parts[0])+"/"+strings.TrimSpace(parts[1]), fallbackTitle, year, nil), nil
}

func pickMetaSearchResult(results []metaSearchResult, title string, year *int) (metaSearchResult, bool) {
	wanted := normalizeMetaText(title)
	if wanted == "" {
		return results[0], len(results) > 1
	}
	for _, result := range results {
		if normalizeMetaText(result.Number) == wanted || normalizeMetaText(result.Title) == wanted {
			return result, false
		}
	}
	if year != nil {
		for _, result := range results {
			y := metaYear(result.ReleaseDate, nil, nil)
			if y != nil && *y == *year {
				return result, len(results) > 1
			}
		}
	}
	best := results[0]
	for _, result := range results {
		if result.Score > best.Score {
			best = result
		}
	}
	return best, len(results) > 1
}

func normalizeMetaText(v string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(v)) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func metaYear(values ...any) *int {
	for _, value := range values {
		switch v := value.(type) {
		case string:
			for i := 0; i+4 <= len(v); i++ {
				if n, err := strconv.Atoi(v[i : i+4]); err == nil && n >= 1900 && n <= 2100 {
					return &n
				}
			}
		case float64:
			n := int(v)
			if n >= 1900 && n <= 2100 {
				return &n
			}
		case int:
			if v >= 1900 && v <= 2100 {
				return &v
			}
		}
	}
	return nil
}

type scrapeImageDownloader struct {
	tmdb tmdbImageDownloader
	meta *metaClient
}

func (d scrapeImageDownloader) DownloadImage(ctx context.Context, imagePath, size string) ([]byte, error) {
	imagePath = strings.TrimSpace(imagePath)
	if strings.HasPrefix(imagePath, "http://") || strings.HasPrefix(imagePath, "https://") {
		if d.meta == nil {
			return nil, fmt.Errorf("图片地址为 MetaTube 链接但未配置服务地址")
		}
		return d.meta.download(ctx, imagePath)
	}
	if d.tmdb == nil {
		return nil, fmt.Errorf("图片地址为 TMDB 路径但未配置 TMDB 客户端")
	}
	return d.tmdb.DownloadImage(ctx, imagePath, size)
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			return value
		}
	}
	return ""
}
