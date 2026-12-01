package strmscrape

import "testing"

func TestDmmImageURL(t *testing.T) {
	previews := []string{
		"https://pics.dmm.co.jp/digital/video/118abp00159/118abp00159jp-1.jpg",
		"https://pics.dmm.co.jp/digital/video/118abp00159/118abp00159jp-2.jpg",
	}
	cases := []struct {
		suffix string
		want   string
	}{
		{"pl", "https://pics.dmm.co.jp/digital/video/118abp00159/118abp00159pl.jpg"},
		{"ps", "https://pics.dmm.co.jp/digital/video/118abp00159/118abp00159ps.jpg"},
		{"jp-1", "https://pics.dmm.co.jp/digital/video/118abp00159/118abp00159jp-1.jpg"},
	}
	for _, tc := range cases {
		if got := dmmImageURL(previews, tc.suffix); got != tc.want {
			t.Errorf("dmmImageURL(%q) = %q, want %q", tc.suffix, got, tc.want)
		}
	}
	if got := dmmImageURL(nil, "pl"); got != "" {
		t.Errorf("nil previews should yield empty, got %q", got)
	}
	// 目录名与文件名前缀不一致时不应误判。
	if got := dmmImageURL([]string{"https://pics.dmm.co.jp/digital/video/abc123/other999jp-1.jpg"}, "pl"); got != "" {
		t.Errorf("mismatched media id should be rejected, got %q", got)
	}
}

func TestDmmImageURLRealWorldVariants(t *testing.T) {
	cases := []struct {
		name    string
		preview string
		want    string
	}{
		{
			name:    "媒体ID带下划线",
			preview: "https://pics.dmm.co.jp/digital/video/h_1605stsk00042/h_1605stsk00042jp-1.jpg",
			want:    "https://pics.dmm.co.jp/digital/video/h_1605stsk00042/h_1605stsk00042pl.jpg",
		},
		{
			name:    "awsimgsrc CDN 与 pics_dig 路径",
			preview: "https://awsimgsrc.dmm.co.jp/pics_dig/digital/video/cawb00035/cawb00035jp-1.jpg",
			want:    "https://pics.dmm.co.jp/digital/video/cawb00035/cawb00035pl.jpg",
		},
		{
			name:    "awsimgsrc CDN MIDA",
			preview: "https://awsimgsrc.dmm.co.jp/pics_dig/digital/video/mida00574/mida00574jp-1.jpg",
			want:    "https://pics.dmm.co.jp/digital/video/mida00574/mida00574pl.jpg",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := dmmImageURL([]string{tc.preview}, "pl"); got != tc.want {
				t.Errorf("dmmImageURL = %q, want %q", got, tc.want)
			}
			poster := "https://www.javbus.com/pics/cover/dead_b.jpg"
			if got := reachablePoster(poster, []string{tc.preview}); got != tc.want {
				t.Errorf("reachablePoster = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestReachablePoster(t *testing.T) {
	previews := []string{"https://pics.dmm.co.jp/digital/video/118abp00159/118abp00159jp-1.jpg"}
	cases := []struct {
		name   string
		poster string
		want   string
	}{
		{
			name:   "javbus封面替换为DMM",
			poster: "https://www.javbus.com/pics/cover/4blb_b.jpg",
			want:   "https://pics.dmm.co.jp/digital/video/118abp00159/118abp00159pl.jpg",
		},
		{
			name:   "javbus无DMM线索时保留原值",
			poster: "https://www.javbus.com/pics/cover/4blb_b.jpg",
			want:   "https://www.javbus.com/pics/cover/4blb_b.jpg",
		},
		{
			name:   "已是DMM图床不改",
			poster: "https://pics.dmm.co.jp/digital/video/118abp00159/118abp00159pl.jpg",
			want:   "https://pics.dmm.co.jp/digital/video/118abp00159/118abp00159pl.jpg",
		},
		{
			name:   "TMDB图床不误伤",
			poster: "https://image.tmdb.org/t/p/w500/abc.jpg",
			want:   "https://image.tmdb.org/t/p/w500/abc.jpg",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := previews
			if tc.name == "javbus无DMM线索时保留原值" {
				p = nil
			}
			if got := reachablePoster(tc.poster, p); got != tc.want {
				t.Errorf("reachablePoster = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestReachableBackdrop(t *testing.T) {
	previews := []string{"https://pics.dmm.co.jp/digital/video/118abp00159/118abp00159jp-1.jpg"}
	got := reachableBackdrop("https://www.javbus.com/pics/cover/xxx.jpg", previews)
	want := "https://pics.dmm.co.jp/digital/video/118abp00159/118abp00159jp-1.jpg"
	if got != want {
		t.Errorf("reachableBackdrop = %q, want %q", got, want)
	}
}
