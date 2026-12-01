package rules

import "testing"

// TestStripReleaseSitePrefixBareDomain 验证「裸域名 + @」发布站前缀能被剥离，
// 使后续 javCodeRe 能正确识别番号。回归用例来自 ECS 上真实的 strm 文件名。
func TestStripReleaseSitePrefixBareDomain(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{"www + @ + jav code", "www.98T.la@ABP-171_restored_wm", "ABP-171_restored_wm"},
		{"www + @ + SSNI", "www.98T.la@SSNI-647_restored_LTX", "SSNI-647_restored_LTX"},
		{"www + @ + STARS", "www.98T.la@STARS-804_Jasna-LTX", "STARS-804_Jasna-LTX"},
		{"domain without www", "javdb.com@ABP-159", "ABP-159"},
		{"fullwidth at sign", "www.98T.la＠ABP-171", "ABP-171"},
		// 防误伤：纯番号无「.」无「@」，必须原样保留。
		{"plain jav code", "ABP-171", "ABP-171"},
		{"jav code with suffix", "PPPE-062-U", "PPPE-062-U"},
		{"lowercase jav code", "cawb-035_rfdertr-v6ltx", "cawb-035_rfdertr-v6ltx"},
		{"title with dots untouched", "Some.Movie.2024", "Some.Movie.2024"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := StripReleaseSitePrefix(tt.input); got != tt.want {
				t.Errorf("StripReleaseSitePrefix(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

// TestParseFilenameWithSitePrefix 验证完整解析链路：带站点前缀的文件名最终标题应为番号。
func TestParseFilenameWithSitePrefix(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{"www.98T.la@ABP-171_restored_wm.mkv", "ABP-171"},
		{"www.98T.la@SSNI-647_restored_LTX.mkv", "SSNI-647"},
		{"www.98T.la@STARS-804_Jasna-LTX.mkv", "STARS-804"},
		{"ABP-159_restored_wm.mkv", "ABP-159"},
		{"cawb-035_rfdertr-v6ltx.mkv", "cawb-035"},
	}
	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			p := ParseFilenameStrict(tt.input)
			if p.Title != tt.want {
				t.Errorf("ParseFilenameStrict(%q).Title = %q, want %q", tt.input, p.Title, tt.want)
			}
		})
	}
}
