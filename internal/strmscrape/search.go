package strmscrape

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"litepan/internal/domain"
	"litepan/internal/mediaorganize/rules"
)

// SearchCandidates 为「重新匹配元数据」弹窗提供候选。
// 仅 MetaTube 时完全不碰 TMDB；混合模式在没配 TMDB Key 时自动走 MetaTube。
func (s *Service) SearchCandidates(ctx context.Context, query, mediaType string) ([]ScrapeSearchHit, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return []ScrapeSearchHit{}, nil
	}
	source := s.scrapeSource()
	if source == ScrapeSourceTMDBThenMeta && s.newTMDBClient() == nil {
		source = ScrapeSourceMetaTube
	}
	if source == ScrapeSourceMetaTube {
		return s.searchMetaTubeCandidates(ctx, query)
	}
	if id, ok := parseTMDBIDQuery(query); ok {
		return s.searchCandidatesFromTMDBID(ctx, id, mediaType)
	}
	return s.searchTMDBCandidates(ctx, query, mediaType)
}

func parseTMDBIDQuery(query string) (string, bool) {
	q := strings.TrimSpace(query)
	if len(q) >= 5 && strings.EqualFold(q[:5], "tmdb") {
		q = strings.TrimLeft(q[5:], " :=-_")
	}
	if n, err := strconv.ParseUint(q, 10, 64); err == nil && n > 0 {
		return strconv.FormatUint(n, 10), true
	}
	return "", false
}

func (s *Service) searchMetaTubeCandidates(ctx context.Context, query string) ([]ScrapeSearchHit, error) {
	// 番号精确输入优先读 MetaTube 本地缓存（详情接口毫秒级、不依赖境外站点）。
	// 未命中会回退到下面的网络搜索，行为与原来一致。
	if hits, ok := s.searchMetaTubeCachedByNumber(ctx, query); ok {
		return hits, nil
	}
	results, err := s.metaSearchWithFallback(ctx, query)
	if err != nil {
		return nil, err
	}
	hits := make([]ScrapeSearchHit, 0, len(results))
	for _, result := range results {
		provider := strings.TrimSpace(result.Provider)
		id := strings.TrimSpace(result.ID)
		if provider == "" || id == "" {
			continue
		}
		release := ""
		if year := metaYear(result.ReleaseDate); year != nil {
			release = fmt.Sprintf("%04d-01-01", *year)
		}
		// 搜索结果的 cover/thumb 可能指向不可达的境外图床，用 DMM 图床兜底。
		poster := reachablePoster(firstNonEmpty(result.CoverURL, result.ThumbURL), result.PreviewURLs)
		hits = append(hits, ScrapeSearchHit{
			ID:          provider + "/" + id,
			Title:       firstNonEmpty(result.Title, result.Number, query),
			Overview:    result.Number,
			ReleaseDate: release,
			PosterPath:  poster,
			MediaType:   MediaTypeMovie,
			Source:      ScrapeSourceMetaTube,
			Provider:    provider,
		})
	}
	return hits, nil
}

func (s *Service) searchTMDBCandidates(ctx context.Context, query, mediaType string) ([]ScrapeSearchHit, error) {
	client := s.newTMDBClient()
	if client == nil {
		return nil, domain.Errorf(domain.CodeValidation, "未配置 TMDB API Key；可把刮削数据源改为 MetaTube")
	}
	mt := strings.ToLower(strings.TrimSpace(mediaType))
	hits := make([]ScrapeSearchHit, 0)
	switch mt {
	case MediaTypeMovie, MediaTypeTV:
		results, err := client.Search(ctx, query, nil, mt)
		if err != nil {
			return nil, err
		}
		hits = append(hits, tmdbHitsFromRaw(results, mt)...)
	default:
		movies, err := client.Search(ctx, query, nil, MediaTypeMovie)
		if err != nil {
			return nil, err
		}
		hits = append(hits, tmdbHitsFromRaw(movies, MediaTypeMovie)...)
		tvs, err := client.Search(ctx, query, nil, MediaTypeTV)
		if err != nil {
			return nil, err
		}
		hits = append(hits, tmdbHitsFromRaw(tvs, MediaTypeTV)...)
	}
	return hits, nil
}

func tmdbHitsFromRaw(results []json.RawMessage, mediaType string) []ScrapeSearchHit {
	hits := make([]ScrapeSearchHit, 0, len(results))
	for _, raw := range results {
		var row map[string]any
		if json.Unmarshal(raw, &row) != nil {
			continue
		}
		id, title, _, _ := rules.ExtractTMDBDisplayFields(row, mediaType)
		if id == "" || title == "" {
			continue
		}
		release := anyString(row["release_date"])
		if release == "" {
			release = anyString(row["first_air_date"])
		}
		hits = append(hits, ScrapeSearchHit{
			ID:          id,
			Title:       title,
			Overview:    anyString(row["overview"]),
			ReleaseDate: release,
			PosterPath:  anyString(row["poster_path"]),
			MediaType:   mediaType,
			Source:      ScrapeSourceTMDB,
		})
	}
	return hits
}

// searchCandidatesFromTMDBID 支持手动输入 TMDB ID 精确查找（两种媒体类型都试）。
func (s *Service) searchCandidatesFromTMDBID(ctx context.Context, id, mediaType string) ([]ScrapeSearchHit, error) {
	client := s.newTMDBClient()
	if client == nil {
		return nil, domain.Errorf(domain.CodeValidation, "未配置 TMDB API Key")
	}
	types := []string{MediaTypeMovie, MediaTypeTV}
	if mediaType == MediaTypeMovie || mediaType == MediaTypeTV {
		types = []string{mediaType}
	}
	hits := make([]ScrapeSearchHit, 0, 1)
	for _, mt := range types {
		raw, err := client.Lookup(ctx, id, mt)
		if err != nil || len(raw) == 0 {
			continue
		}
		hits = append(hits, tmdbHitsFromRaw([]json.RawMessage{raw}, mt)...)
		if len(hits) > 0 {
			break
		}
	}
	return hits, nil
}
