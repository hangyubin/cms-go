package router

import "testing"

func TestIsAdminAsset(t *testing.T) {
	cases := []struct {
		name string
		want bool
	}{
		{"css/admin.css", true},    // 后台样式, 必须走内置
		{"js/admin-core.js", true}, // 后台脚本
		{"js/admin-app.js", true},  // 后台脚本
		{"js/app.js", false},       // 前台脚本, 允许主题覆盖
		{"css/custom.css", false},  // 前台定制样式
		{"js/admin-", true},        // 前缀匹配
		{"vendor/element-plus.css", false},
		{"vod/home.html", false},
		{"images/logo.png", false},
	}
	for _, c := range cases {
		if got := isAdminAsset(c.name); got != c.want {
			t.Errorf("isAdminAsset(%q) = %v, want %v", c.name, got, c.want)
		}
	}
}
