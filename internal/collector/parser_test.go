package collector

import (
	"testing"
)

// 标准 maccms 资源库 XML 格式样例
const sampleXML = `<?xml version="1.0" encoding="utf-8"?>
<rss>
  <list page="2" pagecount="10" total="250" recordcount="250">
    <video>
      <id>101</id>
      <tid>6</tid>
      <name><![CDATA[测试电影]]></name>
      <type>喜剧片</type>
      <pic>https://img.example.com/1.jpg</pic>
      <actor>张三,李四</actor>
      <director>王五</director>
      <year>2024</year>
      <area>大陆</area>
      <lang>国语</lang>
      <state>正片</state>
      <note>HD</note>
      <score>8.5</score>
      <last>2024-06-01 12:00:00</last>
      <dl>
        <dd flag="m3u8"><![CDATA[第1集$http://a.com/1.m3u8#第2集$http://a.com/2.m3u8]]></dd>
        <dd flag="qq"><![CDATA[第1集$http://qq.com/1.html#第2集$http://qq.com/2.html]]></dd>
      </dl>
    </video>
    <video>
      <id>102</id>
      <name><![CDATA[双竖线地址片]]></name>
      <type>动作片</type>
      <dl>
        <dd flag="m3u8"><![CDATA[第1集[https:||b.com||1.m3u8#第2集[https:||b.com||2.m3u8]]></dd>
      </dl>
    </video>
  </list>
</rss>`

func TestParseXMLStandard(t *testing.T) {
	page, items, err := ParseXML([]byte(sampleXML))
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if page.Page != 2 || page.PageCount != 10 || page.Total != 250 {
		t.Fatalf("分页解析错误: %+v", page)
	}
	if len(items) != 2 {
		t.Fatalf("条目数错误: %d", len(items))
	}
	v := items[0]
	if v.VodName != "测试电影" || v.TypeName != "喜剧片" || v.Year != "2024" {
		t.Fatalf("基础字段错误: %+v", v)
	}
	if v.Score != "8.5" {
		t.Fatalf("评分错误: %s", v.Score)
	}
	if v.PlayFrom != "m3u8$$$qq" {
		t.Fatalf("播放源 from 错误: %q", v.PlayFrom)
	}
	wantURL := "第1集$http://a.com/1.m3u8#第2集$http://a.com/2.m3u8$$$第1集$http://qq.com/1.html#第2集$http://qq.com/2.html"
	if v.PlayURL != wantURL {
		t.Fatalf("播放源 url 错误: %q", v.PlayURL)
	}
	// || 应全部替换为 // (maccms vod_xml_replace 同款)
	if items[1].PlayURL != "第1集[https://b.com//1.m3u8#第2集[https://b.com//2.m3u8" {
		t.Fatalf("|| 替换失败: %q", items[1].PlayURL)
	}
}

// 标准 maccms 资源库 JSON 格式样例(dl 对象需保序)
const sampleJSON = `{"code":1,"msg":"ok","page":1,"pagecount":5,"total":100,"limit":"20",
"list":[{"vod_id":1,"vod_name":"测试剧","type_name":"电视剧","vod_pic":"p.jpg",
"vod_actor":"甲,乙","vod_year":"2023","vod_score":"9.0","vod_remarks":"更新至10集",
"vod_time":"2024-01-01 10:00:00",
"dl":{"bbm3u8":"第1集$x1.m3u8#第2集$x2.m3u8","m3u8":"第1集$y1.m3u8"}}],
"class":[{"type_id":1,"type_name":"电视剧"}]}`

func TestParseJSONStandard(t *testing.T) {
	page, items, err := ParseJSON([]byte(sampleJSON))
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if page.Page != 1 || page.PageCount != 5 || page.Total != 100 {
		t.Fatalf("分页解析错误: %+v", page)
	}
	if len(items) != 1 {
		t.Fatalf("条目数错误: %d", len(items))
	}
	v := items[0]
	if v.VodName != "测试剧" || v.TypeName != "电视剧" {
		t.Fatalf("基础字段错误: %+v", v)
	}
	// dl 顺序必须保持: bbm3u8 在前, m3u8 在后
	if v.PlayFrom != "bbm3u8$$$m3u8" {
		t.Fatalf("dl 保序解析失败, from=%q", v.PlayFrom)
	}
	if v.PlayURL != "第1集$x1.m3u8#第2集$x2.m3u8$$$第1集$y1.m3u8" {
		t.Fatalf("dl 保序解析失败, url=%q", v.PlayURL)
	}
}

func TestMergePlayGroups(t *testing.T) {
	// 新组追加
	f, u := mergePlayGroups("m3u8", "a1#a2", "m3u8$$$qq", "a1#a2$$$q1")
	if f != "m3u8$$$qq" || u != "a1#a2$$$q1" {
		t.Fatalf("追加新组失败: %q %q", f, u)
	}
	// 同组替换
	f, u = mergePlayGroups("m3u8$$$qq", "a1#a2$$$q1", "m3u8", "b1#b2")
	if f != "m3u8$$$qq" || u != "b1#b2$$$q1" {
		t.Fatalf("同组替换失败: %q %q", f, u)
	}
	// 采集为空保留本地
	f, u = mergePlayGroups("m3u8$$$self", "a1$$$s1", "", "")
	if f != "m3u8$$$self" || u != "a1$$$s1" {
		t.Fatalf("空采集保留失败: %q %q", f, u)
	}
	// 本地为空直接用采集
	f, u = mergePlayGroups("", "", "m3u8", "a1")
	if f != "m3u8" || u != "a1" {
		t.Fatalf("空本地失败: %q %q", f, u)
	}
	// 完全相同不变化
	f, u = mergePlayGroups("m3u8", "a1", "m3u8", "a1")
	if f != "m3u8" || u != "a1" {
		t.Fatalf("相同数据失败: %q %q", f, u)
	}
}

func TestVodFromRawParsers(t *testing.T) {
	// 浮点评分
	v := vodFromRaw(&VodRaw{VodName: "X", Score: "8.5", Serial: "12集", TimeAdd: "2024-01-01 10:00:00"}, 1, 0)
	if v.VodScore != 9 { // 8.5 + 0.5 = 9 (四舍五入)
		t.Fatalf("评分解析失败: %d", v.VodScore)
	}
	if v.VodSerial != 0 {
		t.Fatalf("非数字集数不应直取: %d", v.VodSerial)
	}
	if v.VodTimeAdd <= 0 {
		t.Fatalf("日期时间解析失败: %d", v.VodTimeAdd)
	}
	// 集数从播放地址统计
	v = vodFromRaw(&VodRaw{VodName: "Y", PlayURL: "a$b1#a$b2#a$b3"}, 1, 0)
	if v.VodSerial != 3 {
		t.Fatalf("集数统计失败: %d", v.VodSerial)
	}
	// UNIX 时间戳
	v = vodFromRaw(&VodRaw{VodName: "Z", TimeAdd: "1719900000"}, 1, 0)
	if v.VodTimeAdd != 1719900000 {
		t.Fatalf("时间戳解析失败: %d", v.VodTimeAdd)
	}
	// server 串
	if got := rebuildServer("m3u8$$$qq$$$bb"); got != "no$$$no$$$no" {
		t.Fatalf("server 串生成失败: %q", got)
	}
}
