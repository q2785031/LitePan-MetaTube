package strmscrape

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestSafeStem(t *testing.T) {
	short := "ABP-159"
	if got := safeStem(short, ".nfo"); got != short {
		t.Fatalf("短名不应被改写: got %q", got)
	}

	long := "MIDV-946日曜の朝、寝起きの澪が可愛くて起き抜けに一発、二発、三発と…朝勃ちビンビンな僕のチ○ポでイキまくる澪興奮冷めずに夕暮れまでヤリまくっただけの1日。石川澪_restored_wm"
	if len(long) < 200 {
		t.Fatalf("测试样本不够长: %d", len(long))
	}
	for _, suffix := range []string{".nfo", "-poster.jpg", ".litepan-scrape-pending", "-clearlogo.png", "-fanart.jpg"} {
		got := safeStem(long, suffix)
		if len(got)+len(suffix) > maxNameBytes {
			t.Fatalf("%s: 仍超长 %d 字节: %q", suffix, len(got)+len(suffix), got)
		}
		if !utf8.ValidString(got) {
			t.Fatalf("%s: UTF-8 被截断: %q", suffix, got)
		}
		if !strings.HasSuffix(got, "-") && len(got) < 12 {
			t.Fatalf("%s: 短名异常: %q", suffix, got)
		}
	}
}

func TestSafeStemUnique(t *testing.T) {
	a := "MIDV-946" + strings.Repeat("澪", 100) + "_wm"
	b := "MIDV-946" + strings.Repeat("澪", 99) + "奈_wm"
	sa := safeStem(a, ".litepan-scrape-pending")
	sb := safeStem(b, ".litepan-scrape-pending")
	if sa == sb {
		t.Fatalf("不同原名的短哈希发生碰撞: %q", sa)
	}
}

func TestStemCandidates(t *testing.T) {
	short := "ABP-159"
	if c := stemCandidates(short, ".nfo"); len(c) != 1 {
		t.Fatalf("短名应只有一个候选: %v", c)
	}
	long := "MIDV-946" + strings.Repeat("澪", 100)
	c := stemCandidates(long, ".litepan-scrape-pending")
	if len(c) != 2 || c[0] != long {
		t.Fatalf("超长名应保留原名+短名两个候选: %v", c)
	}
}
