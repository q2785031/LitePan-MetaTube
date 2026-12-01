package strmscrape

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// exactAVNumberRe 只匹配「纯番号」输入（ABP-159、PPPE-062-U、cawb-035、STSK-042 等），
// 避免把中文/英文片名误当成番号走缓存快速路径。
var exactAVNumberRe = regexp.MustCompile(`(?i)^\s*[a-z]{2,8}\s*[-_]\s*\d{2,5}\s*(?:[-_]?[a-z])?\s*$`)

// cachedNumberDetailTimeout 是番号缓存探测的超时。
// 本地缓存命中时 MetaTube 详情接口是毫秒级返回；未命中时会尝试联网拉取上游，
// 因此必须尽快放弃并回退到正常搜索，避免把「探测」变成一次漫长的阻塞。
const cachedNumberDetailTimeout = 2500 * time.Millisecond

// searchMetaTubeCachedByNumber 在输入是纯番号时，先用 MetaTube 详情接口探测本地缓存。
// 命中则直接生成候选（秒回、完全不依赖境外站点可达性）；
// 未命中返回 ok=false，交给调用方走原有的 metaSearchWithFallback 网络搜索。
//
// 这是给「服务器无法访问境外数据源」场景的降级路径：已刮削过的番号再次手动匹配时
// 不必再等 30~120 秒的 provider 超时，直接读 MetaTube 本地 movie_metadata 缓存。
func (s *Service) searchMetaTubeCachedByNumber(ctx context.Context, query string) ([]ScrapeSearchHit, bool) {
	if !exactAVNumberRe.MatchString(query) {
		return nil, false
	}

	client := s.newMetaTubeClient()
	provider := strings.TrimSpace(client.provider)
	if provider == "" {
		provider = "JavBus"
	}
	number := strings.ToUpper(strings.TrimSpace(query))

	quickCtx, cancel := context.WithTimeout(ctx, cachedNumberDetailTimeout)
	defer cancel()
	detail, err := client.detail(quickCtx, provider, number)
	if err != nil || detail == nil || strings.TrimSpace(detail.ID) == "" {
		return nil, false
	}

	hitProvider := strings.TrimSpace(detail.Provider)
	if hitProvider == "" {
		hitProvider = provider
	}
	release := ""
	if year := metaYear(detail.ReleaseDate); year != nil {
		release = fmt.Sprintf("%04d-01-01", *year)
	}
	poster := reachablePoster(firstNonEmpty(detail.BigCoverURL, detail.CoverURL, detail.BigThumbURL, detail.ThumbURL), detail.PreviewImages)
	hit := ScrapeSearchHit{
		ID:          hitProvider + "/" + strings.TrimSpace(detail.ID),
		Title:       firstNonEmpty(detail.Title, detail.Number, query),
		Overview:    firstNonEmpty(detail.Number, query),
		ReleaseDate: release,
		PosterPath:  poster,
		MediaType:   MediaTypeMovie,
		Source:      ScrapeSourceMetaTube,
		Provider:    hitProvider,
	}
	return []ScrapeSearchHit{hit}, true
}
