package util

import (
	"strings"
	"unicode"

	"github.com/mozillazg/go-pinyin"
)

// Slugify 将字符串转为拼音 slug:
//   - 中文 -> 完整拼音(无声调), 如 "动作片" -> "dongzuopian"
//   - 英文/数字 -> 原样保留(转为小写), 如 "4K高清" -> "4kgaoqing"
//   - 其他字符(空格/标点/符号) -> 忽略
//   - 结果为空时返回 "other"
func Slugify(s string) string {
	args := pinyin.NewArgs()
	args.Style = pinyin.Normal // 无音调
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case unicode.Is(unicode.Han, r):
			py := pinyin.SinglePinyin(r, args)
			if len(py) > 0 {
				b.WriteString(py[0])
			}
		}
	}
	out := strings.ToLower(b.String())
	if out == "" {
		return "other"
	}
	return out
}

// Pinyin 仅返回中文拼音(用于提示/预览), 非中文部分忽略
func Pinyin(s string) string {
	args := pinyin.NewArgs()
	args.Style = pinyin.Normal
	parts := pinyin.LazyPinyin(s, args)
	return strings.ToLower(strings.Join(parts, ""))
}
