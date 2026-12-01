package strmscrape

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDisplayTitleWithCode(t *testing.T) {
	tests := []struct {
		name string
		g    workGroup
		info scrapeInfo
		want string
	}{
		{
			name: "扁平文件保留番号",
			g:    workGroup{absDir: "/library", flatFile: "/library/ABP-159_restored_wm.strm"},
			info: scrapeInfo{Source: ScrapeSourceMetaTube, Title: "元数据名称", Original: "ABP-159"},
			want: "ABP-159.元数据名称",
		},
		{
			name: "裸站点前缀不影响番号",
			g:    workGroup{absDir: "/library", flatFile: "/library/www.98T.la@ABP-171_restored_wm.strm"},
			info: scrapeInfo{Source: ScrapeSourceMetaTube, Title: "元数据名称", Original: "ABP-171"},
			want: "ABP-171.元数据名称",
		},
		{
			name: "番号带尾字母",
			g:    workGroup{absDir: "/library", flatFile: "/library/PPPE-062-U.strm"},
			info: scrapeInfo{Source: ScrapeSourceMetaTube, Title: "元数据名称", Original: "PPPE-062-U"},
			want: "PPPE-062-U.元数据名称",
		},
		{
			name: "目录名不是番号时取 strm 文件名",
			g: workGroup{
				absDir:  "/library/小姐姐",
				entries: []strmEntry{{absPath: "/library/小姐姐/STSK-042.restored.strm"}},
			},
			info: scrapeInfo{Source: ScrapeSourceMetaTube, Title: "元数据名称", Original: "STSK-042"},
			want: "STSK-042.元数据名称",
		},
		{
			name: "本地名无番号时回退详情 Number",
			g:    workGroup{absDir: "/library/元数据", flatFile: "/library/元数据/movie.strm"},
			info: scrapeInfo{Source: ScrapeSourceMetaTube, Title: "元数据名称", Original: "MIDA-574"},
			want: "MIDA-574.元数据名称",
		},
		{
			name: "标题已含番号不重复添加",
			g:    workGroup{absDir: "/library", flatFile: "/library/ABP-159.strm"},
			info: scrapeInfo{Source: ScrapeSourceMetaTube, Title: "ABP-159 元数据名称", Original: "ABP-159"},
			want: "ABP-159 元数据名称",
		},
		{
			name: "TMDB 来源保持原标题",
			g:    workGroup{absDir: "/library", flatFile: "/library/阿凡达 (2009).strm"},
			info: scrapeInfo{Source: ScrapeSourceTMDB, Title: "阿凡达"},
			want: "阿凡达",
		},
		{
			name: "没有番号时不加前缀",
			g:    workGroup{absDir: "/library", flatFile: "/library/无番号.strm"},
			info: scrapeInfo{Source: ScrapeSourceMetaTube, Title: "元数据名称"},
			want: "元数据名称",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := displayTitleWithCode(tc.g, tc.info); got != tc.want {
				t.Fatalf("标题 = %q, want %q", got, tc.want)
			}
		})
	}
}

// 验证实际写入的 NFO 里标题带番号（litepan 列表与 Emby 类客户端都读这个字段）。
func TestNFOWrittenWithCodePrefix(t *testing.T) {
	dir := t.TempDir()
	strm := filepath.Join(dir, "ABP-159_restored_wm.strm")
	if err := os.WriteFile(strm, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	g := workGroup{absDir: dir, flatFile: strm}
	info := scrapeInfo{Source: ScrapeSourceMetaTube, Title: "元数据名称", Original: "ABP-159", MediaType: MediaTypeMovie}
	nfoPath, _ := workMetaPaths(g, MediaTypeMovie)
	if err := writeScrapeNFO(nfoPath, MediaTypeMovie, nfoInfoForWork(g, info), nil); err != nil {
		t.Fatalf("写 NFO 失败: %v", err)
	}
	data, err := os.ReadFile(nfoPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "<title>ABP-159.元数据名称</title>") {
		t.Fatalf("NFO 标题不符合预期:\n%s", data)
	}
}
