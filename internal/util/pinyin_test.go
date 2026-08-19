package util

import "testing"

func TestSlugify(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"动作片", "dongzuopian"},
		{"4K高清", "4kgaoqing"},
		{"爱情 片", "aiqingpian"},
		{"科幻!!", "kehuan"},
		{"", "other"},
		{"Avengers 4", "avengers4"},
	}
	for _, c := range cases {
		got := Slugify(c.in)
		if got != c.want {
			t.Errorf("Slugify(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestPinyin(t *testing.T) {
	if got := Pinyin("喜剧片"); got != "xijupian" {
		t.Errorf("Pinyin = %q", got)
	}
}
