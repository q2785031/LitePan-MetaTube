package strmscrape

import (
	"context"
	"os"
	"strconv"
	"strings"

	"litepan/internal/mediaorganize"
	"litepan/internal/settings"
)

// embeddedMetaTubeURL 返回进程内嵌 MetaTube 服务地址（由 main 启动时写入）。
func embeddedMetaTubeURL() string {
	return strings.TrimSpace(os.Getenv("LITEPAN_EMBEDDED_METATUBE_URL"))
}

// metaTubeBaseURL 决定最终使用的地址：用户在设置里填了非默认地址则优先，
// 否则（留空或默认 127.0.0.1:8080）使用内嵌服务地址。
func metaTubeBaseURL(configured string) string {
	configured = strings.TrimSpace(configured)
	embeddedURL := embeddedMetaTubeURL()
	if embeddedURL == "" {
		if configured == "" {
			return "http://127.0.0.1:8080"
		}
		return configured
	}
	if configured == "" || configured == "http://127.0.0.1:8080" || configured == "http://localhost:8080" {
		return embeddedURL
	}
	return configured
}

func (s *Service) GetSettings() Settings {
	writeMode := WriteModeMissingOnly
	if s.settings != nil {
		if v := strings.TrimSpace(s.settings.String(settings.KeyStrmScrapeWriteMode)); v != "" {
			writeMode = normalizeWriteMode(v)
		}
	}
	out := Settings{
		WriteMode:        writeMode,
		DataSource:       ScrapeSourceTMDB,
		MetaTubeBaseURL:  "http://127.0.0.1:8080",
		MetaTubeProvider: "",
	}
	if s.settings == nil {
		return out
	}
	if source := strings.TrimSpace(s.settings.String(settings.KeyStrmScrapeDataSource)); source != "" {
		out.DataSource = normalizeDataSource(source)
	}
	out.MetaTubeBaseURL = metaTubeBaseURL(s.settings.String(settings.KeyStrmScrapeMetaBaseURL))
	out.MetaTubeToken = strings.TrimSpace(s.settings.String(settings.KeyStrmScrapeMetaToken))
	out.MetaTubeProvider = strings.TrimSpace(s.settings.String(settings.KeyStrmScrapeMetaProvider))
	enriched := mediaorganize.EnrichPlannerSettings(s.settings, nil)
	out.TmdbAPIKey = mediaorganize.PlannerTMDBAPIKey(enriched)
	out.TmdbLanguage = mediaorganize.PlannerTMDBLanguage(enriched)
	out.TmdbAPIHost = mediaorganize.PlannerTMDBAPIHost(enriched)
	out.TmdbImageHost = mediaorganize.PlannerTMDBImageHost(enriched)
	out.TmdbRequestIntervalMS = s.settings.Int(settings.KeyMOTmdbRequestIntervalMS)
	out.EpisodeInfo = s.settings.Bool(settings.KeyStrmScrapeEpisodeInfo)
	out.Fanart = s.settings.Bool(settings.KeyStrmScrapeFanart)
	out.Actors = s.settings.Bool(settings.KeyStrmScrapeActors)
	out.ClearLogo = s.settings.Bool(settings.KeyStrmScrapeClearLogo)
	proxy := mediaorganize.TmdbProxyFromSettings(enriched)
	out.ProxyEnabled = proxy.Enabled
	out.ProxyURL = proxy.URL
	out.ProxyUsername = proxy.Username
	out.ProxyPassword = proxy.Password
	return out
}

func (s *Service) UpdateSettings(ctx context.Context, in Settings) error {
	if s.settings == nil {
		return nil
	}
	payload := map[string]string{
		settings.KeyStrmScrapeWriteMode:   normalizeWriteMode(in.WriteMode),
		settings.KeyStrmScrapeEpisodeInfo: strconv.FormatBool(in.EpisodeInfo),
		settings.KeyStrmScrapeFanart:      strconv.FormatBool(in.Fanart),
		settings.KeyStrmScrapeActors:      strconv.FormatBool(in.Actors),
		settings.KeyStrmScrapeClearLogo:   strconv.FormatBool(in.ClearLogo),
		settings.KeyStrmScrapeDataSource:  normalizeDataSource(in.DataSource),
		settings.KeyStrmScrapeMetaBaseURL: strings.TrimSpace(in.MetaTubeBaseURL),
		settings.KeyStrmScrapeMetaProvider: strings.TrimSpace(in.MetaTubeProvider),
	}
	if token := strings.TrimSpace(in.MetaTubeToken); token != "" {
		payload[settings.KeyStrmScrapeMetaToken] = token
	}
	if lang := strings.TrimSpace(in.TmdbLanguage); lang != "" {
		payload[settings.KeyMOTmdbLanguage] = lang
	}
	if key := strings.TrimSpace(in.TmdbAPIKey); key != "" {
		payload[settings.KeyMOTmdbAPIKey] = key
	}
	payload[settings.KeyMOTmdbAPIHost] = strings.TrimSpace(in.TmdbAPIHost)
	payload[settings.KeyMOTmdbImageHost] = strings.TrimSpace(in.TmdbImageHost)
	if in.TmdbRequestIntervalMS > 0 {
		payload[settings.KeyMOTmdbRequestIntervalMS] = strconv.Itoa(in.TmdbRequestIntervalMS)
	}
	if in.ProxyEnabled {
		payload[settings.KeyMOProxyEnabled] = "true"
	} else {
		payload[settings.KeyMOProxyEnabled] = "false"
	}
	payload[settings.KeyMOProxyURL] = strings.TrimSpace(in.ProxyURL)
	payload[settings.KeyMOProxyUsername] = strings.TrimSpace(in.ProxyUsername)
	if pwd := strings.TrimSpace(in.ProxyPassword); pwd != "" {
		payload[settings.KeyMOProxyPassword] = pwd
	}
	return s.settings.Update(ctx, payload)
}

func normalizeWriteMode(v string) string {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case WriteModeOverwrite:
		return WriteModeOverwrite
	default:
		return WriteModeMissingOnly
	}
}

func normalizeDataSource(v string) string {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case ScrapeSourceMetaTube:
		return ScrapeSourceMetaTube
	case ScrapeSourceTMDBThenMeta:
		return ScrapeSourceTMDBThenMeta
	default:
		return ScrapeSourceTMDB
	}
}

func (s *Service) scrapeSource() string {
	return normalizeDataSource(s.GetSettings().DataSource)
}

func (s *Service) usesTMDB() bool {
	return s.scrapeSource() != ScrapeSourceMetaTube
}

func (s *Service) usesMetaTube() bool {
	return s.scrapeSource() != ScrapeSourceTMDB
}
