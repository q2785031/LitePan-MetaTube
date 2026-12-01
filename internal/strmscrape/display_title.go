package strmscrape

import (
	"path/filepath"
	"regexp"
	"strings"

	"litepan/internal/mediaorganize/rules"
)

// displayJavCodeRe 比全局 javCodeRe 多支持 PPPE-062-U 这类尾字母番号；
// 全局规则需保留「PPPE-062-restored → PPPE-062」的既有语义，所以只在这里放宽。
var displayJavCodeRe = regexp.MustCompile(`(?i)^\s*([a-z]{2,8}\s*[-_]\s*\d{2,5}\s*(?:[-_]\s*[a-z])?)(?:$|[\s._\-+\[\]（(【])`)

var displayCodeSepRe = regexp.MustCompile(`\s*[-_]\s*`)

// displayTitleWithCode 给 MetaTube（番号片）的元数据标题加上本地番号前缀，
// 格式为「番号.元数据标题」，避免刮削后只看元数据名认不出是哪一部片子。
// TMDB 作品的本地名本身就是片名，不加前缀。
func displayTitleWithCode(g workGroup, info scrapeInfo) string {
	title := strings.TrimSpace(info.Title)
	if title == "" || info.Source != ScrapeSourceMetaTube {
		return title
	}
	code := localJavCode(g, info)
	if code == "" || titleHasCode(title, code) {
		return title
	}
	return code + "." + title
}

// nfoInfoForWork 返回写入 NFO 用的元数据：只调整显示标题，其他字段保持原样。
func nfoInfoForWork(g workGroup, info scrapeInfo) scrapeInfo {
	out := info
	out.Title = displayTitleWithCode(g, info)
	return out
}

// localJavCode 优先从本地 strm 文件名取番号（即用户看到的那一个），
// 本地名解析不出来时再退回 MetaTube 详情里的 Number。
func localJavCode(g workGroup, info scrapeInfo) string {
	names := make([]string, 0, len(g.entries)+2)
	if g.flatFile != "" {
		names = append(names, filepath.Base(g.flatFile))
	}
	for _, e := range g.entries {
		names = append(names, filepath.Base(e.absPath))
	}
	names = append(names, workDisplayName(g))
	for _, name := range names {
		if code := javCodeFromName(strings.TrimSuffix(name, filepath.Ext(name))); code != "" {
			return code
		}
	}
	return javCodeFromName(info.Original)
}

// javCodeFromName 剥掉站点前缀、ID 标签等噪点后再判定番号。
func javCodeFromName(name string) string {
	cleaned := rules.StripReleaseSitePrefix(strings.TrimSpace(name))
	cleaned = rules.StripKnownIDTags(cleaned)
	cleaned = rules.StripChineseBracketTags(cleaned)
	if m := displayJavCodeRe.FindStringSubmatch(cleaned); len(m) >= 2 && strings.TrimSpace(m[1]) != "" {
		return displayCodeSepRe.ReplaceAllString(strings.TrimSpace(m[1]), "-")
	}
	if code, ok := rules.JavCode(cleaned); ok {
		return code
	}
	return ""
}

// titleHasCode 忽略大小写与分隔符判断标题是否已含该番号，防止重复加前缀。
func titleHasCode(title, code string) bool {
	normalizedTitle := normalizeMetaText(title)
	normalizedCode := normalizeMetaText(code)
	return normalizedCode != "" && strings.HasPrefix(normalizedTitle, normalizedCode)
}
