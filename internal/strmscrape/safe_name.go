package strmscrape

import (
	"crypto/sha1"
	"encoding/hex"
	"strings"
	"unicode/utf8"
)

// Linux ext4/xfs 单文件名上限为 255 字节。派生文件（.nfo / -poster.jpg /
// .litepan-scrape-pending 等）由 strm 文件名加后缀组成，中文标题很容易超限。
const (
	maxNameBytes = 250 // 预留余量，避免文件系统差异
	safeStemKeep = 170 // 截断后保留的主体字节数，加 8 位哈希后仍有充足空间
)

// safeStem 返回可安全拼接后缀的 stem：原名加上给定后缀不超限时原样返回，
// 否则截断到 safeStemKeep 字节并追加基于完整原名的短哈希，保证唯一性。
func safeStem(stem, suffix string) string {
	if len(stem)+len(suffix) <= maxNameBytes {
		return stem
	}
	return truncateStem(stem)
}

// truncateStem 把 stem 截到 safeStemKeep 字节内并附加 8 位十六进制哈希。
func truncateStem(stem string) string {
	sum := sha1.Sum([]byte(stem))
	suffix := hex.EncodeToString(sum[:4]) // 8 hex chars

	kept := []byte(stem)
	if len(kept) > safeStemKeep {
		kept = kept[:safeStemKeep]
	}
	s := string(kept)
	// 不切断多字节 UTF-8 字符。
	for len(s) > 0 && !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return strings.TrimRight(s, " .") + "-" + suffix
}
