package theme

import "testing"

func TestIsAdminThemeAsset(t *testing.T) {
	cases := []struct {
		path string
		want bool
	}{
		{"css/admin.css", true},    // 后台样式不释放到主题目录
		{"js/admin-core.js", true}, // 后台脚本不释放
		{"js/admin-collect.js", true},
		{"js/app.js", false},      // 前台脚本
		{"css/custom.css", false}, // 前台定制样式
		{"vod/home.html", false},
		{"vendor/vue.global.prod.js", false},
	}
	for _, c := range cases {
		if got := isAdminThemeAsset(c.path); got != c.want {
			t.Errorf("isAdminThemeAsset(%q) = %v, want %v", c.path, got, c.want)
		}
	}
}
