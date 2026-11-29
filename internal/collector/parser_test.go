package collector

import (
	"strings"
	"testing"
)

func TestParseXML_PageAndPlaySources(t *testing.T) {
	data := []byte(`<rss><list page="2" pagecount="5" total="50">
<video>
<id>101</id>
<name>测试影片</name>
<tid>3</tid>
<type>电影片</type>
<year>2024</year>
<dl>
<dd flag="m3u8">第1集$https://a/1#第2集$https://a/2</dd>
<dd flag="qq">第1集$https://q/1</dd>
</dl>
</video>
</list></rss>`)

	page, items, err := ParseXML(data)
	if err != nil {
		t.Fatalf("ParseXML 返回错误: %v", err)
	}
	if page.Page != 2 || page.PageCount != 5 || page.Total != 50 {
		t.Fatalf("分页解析错误: %+v", page)
	}
	if len(items) != 1 {
		t.Fatalf("应解析出 1 条影片, 实际 %d", len(items))
	}
	it := items[0]
	if it.VodID != "101" || it.VodName != "测试影片" || it.TypeID != "3" || it.Year != "2024" {
		t.Fatalf("基础字段解析错误: %+v", it)
	}
	if it.PlayFrom != "m3u8$$$qq" {
		t.Fatalf("播放源顺序错误: %q", it.PlayFrom)
	}
	if !strings.HasPrefix(it.PlayURL, "第1集$https://a/1#第2集$https://a/2$$$第1集$https://q/1") {
		t.Fatalf("播放地址解析错误: %q", it.PlayURL)
	}
}

func TestParseXML_DownSourceAndTrailingHash(t *testing.T) {
	data := []byte(`<rss><list page="1"><item>
<name>兼容条目</name>
<vod_play_from>m3u8</vod_play_from>
<vod_play_url>第1集$u1#</vod_play_url>
<dl><dt flag="down">电影$https://down/1#</dt></dl>
</item></list></rss>`)

	_, items, err := ParseXML(data)
	if err != nil {
		t.Fatalf("ParseXML 返回错误: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("应解析出 1 条条目, 实际 %d", len(items))
	}
	it := items[0]
	if it.DownFrom != "down" {
		t.Fatalf("下载源解析错误: %q", it.DownFrom)
	}
	if strings.HasSuffix(it.DownURL, "#") {
		t.Fatalf("下载地址尾部 # 未清理: %q", it.DownURL)
	}
}

func TestParseJSON_DLOrderAndPageAliases(t *testing.T) {
	data := []byte(`{"code":1,"page":3,"page_count":8,"total":80,"list":[
		{"vod_id":201,"vod_name":"JSON影片","type_id":6,"year":"2023","dl":{"m3u8":"第1集$https://m/1#第2集$https://m/2","qq":"第1集$https://q/1"}}
	]}`)

	page, items, err := ParseJSON(data)
	if err != nil {
		t.Fatalf("ParseJSON 返回错误: %v", err)
	}
	if page.Page != 3 || page.PageCount != 8 || page.Total != 80 {
		t.Fatalf("分页解析错误: %+v", page)
	}
	if len(items) != 1 {
		t.Fatalf("应解析出 1 条条目, 实际 %d", len(items))
	}
	it := items[0]
	if it.VodName != "JSON影片" || it.TypeID != "6" {
		t.Fatalf("基础字段解析错误: %+v", it)
	}
	if it.PlayFrom != "m3u8$$$qq" {
		t.Fatalf("JSON dl 顺序错误: %q", it.PlayFrom)
	}
}

func TestParseAny_XMLAndJSON(t *testing.T) {
	xmlData := []byte(`<rss><list><video><name>XML</name></video></list></rss>`)
	jsonData := []byte(`{"list":[{"vod_name":"JSON"}]}`)

	_, xmlItems, err := ParseAny(xmlData, 0)
	if err != nil || len(xmlItems) != 1 || xmlItems[0].VodName != "XML" {
		t.Fatalf("自动识别 XML 失败: items=%v err=%v", xmlItems, err)
	}
	_, jsonItems, err := ParseAny(jsonData, 0)
	if err != nil || len(jsonItems) != 1 || jsonItems[0].VodName != "JSON" {
		t.Fatalf("自动识别 JSON 失败: items=%v err=%v", jsonItems, err)
	}
}

func TestParseTypes_XMLAndJSON(t *testing.T) {
	xmlTypes, err := ParseTypes([]byte(`<class><ty id="1">电影片</ty><ty id="2">连续剧</ty></class>`), 1)
	if err != nil {
		t.Fatalf("ParseTypes XML 错误: %v", err)
	}
	if len(xmlTypes) != 2 || xmlTypes[0].TypeID != "1" || xmlTypes[1].TypeName != "连续剧" {
		t.Fatalf("XML 分类解析错误: %+v", xmlTypes)
	}

	jsonTypes, err := ParseTypes([]byte(`{"class":[{"type_id":3,"type_name":"综艺"},{"type_id":4,"type_name":"动漫"}]}`), 2)
	if err != nil {
		t.Fatalf("ParseTypes JSON 错误: %v", err)
	}
	if len(jsonTypes) != 2 || jsonTypes[0].TypeID != "3" || jsonTypes[1].TypeName != "动漫" {
		t.Fatalf("JSON 分类解析错误: %+v", jsonTypes)
	}
}
