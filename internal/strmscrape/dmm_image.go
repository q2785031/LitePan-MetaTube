package strmscrape

import (
	"regexp"
	"strings"
)

// dmmImageRe 匹配 MetaTube 返回的 DMM 图床预览图地址，提取媒体 ID。
// 需要同时覆盖三种实际出现的写法：
//   - https://pics.dmm.co.jp/digital/video/118abp00159/118abp00159jp-1.jpg
//   - https://pics.dmm.co.jp/digital/video/h_1605stsk00042/h_1605stsk00042jp-1.jpg（ID 带下划线）
//   - https://awsimgsrc.dmm.co.jp/pics_dig/digital/video/cawb00035/cawb00035jp-1.jpg（另一套 CDN 域名）
// 媒体 ID 在路径里出现两次（目录名与文件名前缀），用一致的捕获组确保不是拼错的地址。
var dmmImageRe = regexp.MustCompile(`(?i)https?://(?:pics|awsimgsrc)\.dmm\.co\.jp/(?:pics_dig/)?(digital|mono)/(video|movie|adult)/([a-z0-9_-]+)/([a-z0-9_-]+)(?:jp-\d+|pl|ps|pb|tl|ts)\.jpg`)

// dmmImageURL 从 MetaTube 的 preview_images 里提取 DMM 媒体 ID，构造国内可达的图床地址。
// suffix: pl=封面大图、ps=封面小图、jp-1=预览图。
// 返回空串表示没有可用的 DMM 图片线索。
func dmmImageURL(previews []string, suffix string) string {
	for _, raw := range previews {
		m := dmmImageRe.FindStringSubmatch(strings.TrimSpace(raw))
		if m == nil || !strings.EqualFold(m[3], m[4]) {
			continue
		}
		return "https://pics.dmm.co.jp/" + m[1] + "/" + m[2] + "/" + m[3] + "/" + m[3] + suffix + ".jpg"
	}
	return ""
}

// reachablePoster 在原封面不可达时，尝试用 DMM 图床的封面替换。
// 目前主要针对 javbus.com（境外站点，国内 ECS 常不可达且 DNS 被污染）。
// DMM 图床 pics.dmm.co.jp 国内可达，MetaTube 缓存里的 preview_images 通常含其媒体 ID。
func reachablePoster(poster string, previews []string) string {
	p := strings.TrimSpace(poster)
	if p == "" {
		return ""
	}
	lower := strings.ToLower(p)
	// 原封面已是可直连来源时不替换。
	if strings.Contains(lower, "pics.dmm.co.jp") ||
		strings.Contains(lower, "image.tmdb.org") ||
		strings.HasPrefix(lower, "/") {
		return p
	}
	// 仅对已知的境外不可达图床做替换，避免误伤其他 provider 的图片。
	if !strings.Contains(lower, "javbus.com") &&
		!strings.Contains(lower, "javdb.com") &&
		!strings.Contains(lower, "jav321.com") {
		return p
	}
	if alt := dmmImageURL(previews, "pl"); alt != "" {
		return alt
	}
	return p
}

// reachableBackdrop 给横图/背景图做同样的可达性替换。
// 背景优先保留原预览图（通常是 DMM 图床），不可达时回退到 DMM jp-1。
func reachableBackdrop(backdrop string, previews []string) string {
	b := strings.TrimSpace(backdrop)
	if b == "" {
		return ""
	}
	lower := strings.ToLower(b)
	if strings.Contains(lower, "pics.dmm.co.jp") ||
		strings.Contains(lower, "image.tmdb.org") ||
		strings.HasPrefix(lower, "/") {
		return b
	}
	if strings.Contains(lower, "javbus.com") ||
		strings.Contains(lower, "javdb.com") ||
		strings.Contains(lower, "jav321.com") {
		if alt := dmmImageURL(previews, "jp-1"); alt != "" {
			return alt
		}
	}
	return b
}
