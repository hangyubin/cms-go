package router

import (
	"testing"
	"testing/fstest"
)

func withBuildTag(t *testing.T, v string) {
	t.Helper()
	old := BuildTag
	BuildTag = v
	t.Cleanup(func() { BuildTag = old })
}

// dev 构建下指纹应被内容哈希替换; 相同内容稳定, 内容变化则指纹变化
func TestResolveBuildTag_ContentHash(t *testing.T) {
	fsys := fstest.MapFS{
		"admin.html":      {Data: []byte("<html>__BUILD_TAG__</html>")},
		"js/admin-app.js": {Data: []byte("console.log(1)")},
		"css/admin.css":   {Data: []byte("body{}")},
	}

	withBuildTag(t, "dev")
	resolveBuildTag(fsys)
	first := BuildTag
	if first == "dev" || first == "" {
		t.Fatalf("dev 构建应被内容哈希替换, 实际 %q", first)
	}
	if len(first) != 13 || first[0] != 'c' { // "c" + 12 位 hex
		t.Fatalf("指纹格式应为 c+12位hex, 实际 %q", first)
	}

	// 相同内容再次计算应保持稳定
	BuildTag = "dev"
	resolveBuildTag(fsys)
	if BuildTag != first {
		t.Fatalf("相同内容指纹应稳定: %q vs %q", BuildTag, first)
	}

	// 修改任一文件内容, 指纹应变化
	fsys["js/admin-app.js"] = &fstest.MapFile{Data: []byte("console.log(2)")}
	BuildTag = "dev"
	resolveBuildTag(fsys)
	if BuildTag == first {
		t.Fatalf("内容变化后指纹应变化, 仍为 %q", BuildTag)
	}
}

// 生产 ldflags 注入的正式指纹不应被覆盖
func TestResolveBuildTag_KeepInjected(t *testing.T) {
	withBuildTag(t, "prod-abc123")
	resolveBuildTag(fstest.MapFS{"admin.html": {Data: []byte("x")}})
	if BuildTag != "prod-abc123" {
		t.Fatalf("已注入的正式指纹不应被覆盖, 实际 %q", BuildTag)
	}
}

// webFS 为 nil 时保持原值
func TestResolveBuildTag_NilFS(t *testing.T) {
	withBuildTag(t, "dev")
	resolveBuildTag(nil)
	if BuildTag != "dev" {
		t.Fatalf("webFS 为 nil 时应保持原值, 实际 %q", BuildTag)
	}
}

// 空指纹同样按内容哈希处理
func TestResolveBuildTag_EmptyTag(t *testing.T) {
	withBuildTag(t, "")
	resolveBuildTag(fstest.MapFS{"a.js": {Data: []byte("a")}})
	if BuildTag == "" || BuildTag == "dev" {
		t.Fatalf("空指纹应被内容哈希替换, 实际 %q", BuildTag)
	}
}
