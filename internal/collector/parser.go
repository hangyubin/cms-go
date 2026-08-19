package collector

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// PageInfo 接口分页信息
type PageInfo struct {
	Page      int `json:"page"`
	PageCount int `json:"pagecount"`
	Total     int `json:"total"`
}

// VodRaw 采集原始数据(统一中间结构)
type VodRaw struct {
	VodID       string
	VodName     string
	VodSub      string
	VodEn       string
	TypeName    string
	TypeID      string
	Pic         string
	PicThumb    string
	PicSlide    string
	Area        string
	Lang        string
	Year        string
	State       string // 连载状态
	Remarks     string
	Actor       string
	Director    string
	Writer      string
	Blurb       string
	Content     string
	PlayFrom    string
	PlayURL     string
	DownFrom    string
	DownURL     string
	Score       string
	Serial      string
	IsEnd       string
	DoubanID    string
	TimeAdd     string
	Class       string
	Version     string
}

// ddEntry XML <dd flag="xxx">url</dd> 播放源条目
type ddEntry struct {
	Flag string
	URL  string
}

// ParseXML 解析资源库 XML 数据
// 标准 maccms 资源库结构:
//
//	<rss><list page="1" pagecount="10" total="200">
//	  <video>
//	    <id>1</id><name>xxx</name><type>动作片</type>
//	    <dl><dd flag="m3u8">第1集$url1#第2集$url2</dd><dd flag="qq">...</dd></dl>
//	  </video>
//	</list></rss>
//
// 兼容 <rss><channel><item> 结构; dl/dd 播放源按 flag 拼接为
// vod_play_from="m3u8$$$qq"、vod_play_url="...$$$..."(与 maccms 入库格式一致)
func ParseXML(data []byte) (PageInfo, []VodRaw, error) {
	var page PageInfo
	var items []VodRaw

	dec := xml.NewDecoder(strings.NewReader(string(data)))
	var inVideo bool
	var inItem bool
	var cur map[string]string
	var curKey string
	var curDDFlag string
	var curDDText strings.Builder
	var playDDs []ddEntry // dl/dd 播放源
	var downDDs []ddEntry // dt 下载源

	flush := func() {
		if cur != nil && (cur["name"] != "" || cur["vod_name"] != "") {
			raw := mapToVodRaw(strToAny(cur))
			// dl/dd 播放源优先(标准 maccms XML 格式), 无 flag 的 dd 已按普通字段收集
			if len(playDDs) > 0 {
				froms, urls := joinDDs(playDDs)
				if len(froms) > 0 {
					raw.PlayFrom = strings.Join(froms, "$$$")
					raw.PlayURL = strings.Join(urls, "$$$")
				}
			}
			if len(downDDs) > 0 {
				froms, urls := joinDDs(downDDs)
				if len(froms) > 0 {
					raw.DownFrom = strings.Join(froms, "$$$")
					raw.DownURL = strings.Join(urls, "$$$")
				}
			}
			items = append(items, raw)
		}
		cur = nil
		playDDs = nil
		downDDs = nil
	}

	for {
		tok, err := dec.Token()
		if err != nil {
			if !errors.Is(err, io.EOF) {
				return page, items, fmt.Errorf("XML 解析失败: %w", err)
			}
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			name := strings.ToLower(t.Name.Local)
			if !inVideo && !inItem {
				switch name {
				case "video", "vod", "mov":
					inVideo = true
					inItem = false
					cur = map[string]string{}
					playDDs = nil
					downDDs = nil
				case "item":
					inItem = true
					inVideo = false
					cur = map[string]string{}
					playDDs = nil
					downDDs = nil
				case "list", "channel", "rss":
					// 分页属性: <list page="1" pagecount="10" total="200" recordcount="200">
					for _, a := range t.Attr {
						an := strings.ToLower(a.Name.Local)
						v, err := strconv.Atoi(strings.TrimSpace(a.Value))
						if err != nil || v <= 0 {
							continue
						}
						switch an {
						case "page":
							page.Page = v
						case "pagecount", "pages":
							page.PageCount = v
						case "total", "recordcount":
							page.Total = v
						}
					}
				}
				continue
			}
			// video 内部
			switch name {
			case "dl":
				// 容器, 继续
			case "dd", "dt":
				// 带 flag 属性的 dd/dt 为播放/下载源; 无 flag 时按普通字段处理
				flag := ""
				for _, a := range t.Attr {
					if strings.ToLower(a.Name.Local) == "flag" {
						flag = strings.TrimSpace(a.Value)
					}
				}
				if flag != "" {
					curDDFlag = flag
					curDDText.Reset()
				} else {
					curKey = name
				}
			default:
				curKey = name
			}
		case xml.CharData:
			if curDDFlag != "" {
				curDDText.Write(t)
				continue
			}
			if cur != nil && curKey != "" {
				cur[curKey] += strings.TrimSpace(string(t))
			}
		case xml.EndElement:
			name := strings.ToLower(t.Name.Local)
			switch {
			case name == "dd" && curDDFlag != "":
				// 兼容部分资源站用 || 代替 //(maccms vod_xml_replace 同款处理)
				u := strings.ReplaceAll(strings.TrimSpace(curDDText.String()), "||", "//")
				u = strings.TrimSuffix(u, "#")
				if u != "" {
					playDDs = append(playDDs, ddEntry{Flag: curDDFlag, URL: u})
				}
				curDDFlag = ""
			case name == "dt" && curDDFlag != "":
				u := strings.ReplaceAll(strings.TrimSpace(curDDText.String()), "||", "//")
				u = strings.TrimSuffix(u, "#")
				if u != "" {
					downDDs = append(downDDs, ddEntry{Flag: curDDFlag, URL: u})
				}
				curDDFlag = ""
			case name == "dl":
				// 容器结束
			case (inVideo && (name == "video" || name == "vod" || name == "mov")) ||
				(inItem && name == "item"):
				flush()
				inVideo = false
				inItem = false
			}
			curKey = ""
		}
	}
	// 容错: 未闭合的最后一个 video
	flush()
	return page, items, nil
}

// joinDDs 将 dd 列表拆为并行的 from/url 数组(过滤空项)
func joinDDs(dds []ddEntry) ([]string, []string) {
	froms := make([]string, 0, len(dds))
	urls := make([]string, 0, len(dds))
	for _, d := range dds {
		if d.Flag == "" || d.URL == "" {
			continue
		}
		froms = append(froms, d.Flag)
		urls = append(urls, d.URL)
	}
	return froms, urls
}

// ParseJSON 解析资源库 JSON 数据
// 兼容: {"code":1,"page":1,"pagecount":10,"total":200,"list":[{...}]}
// maccms 标准 JSON 的 dl 对象({"m3u8":"u1#u2","qq":"..."})按原始顺序解析为播放源
func ParseJSON(data []byte) (PageInfo, []VodRaw, error) {
	var page PageInfo
	var items []VodRaw

	trimmed := bytes.TrimSpace(data)
	if len(trimmed) > 0 && trimmed[0] == '[' {
		// 顶层直接为数组
		var arr []json.RawMessage
		if err := json.Unmarshal(data, &arr); err != nil {
			return page, nil, fmt.Errorf("JSON 解析失败: %v", err)
		}
		for _, raw := range arr {
			if m, err := rawItemToMap(raw); err == nil {
				items = append(items, mapToVodRaw(m))
			}
		}
		return page, items, nil
	}

	var root map[string]json.RawMessage
	if err := json.Unmarshal(data, &root); err != nil {
		return page, nil, fmt.Errorf("JSON 解析失败: %v", err)
	}

	// 分页信息
	if v, ok := numOfJSON(root["page"]); ok {
		page.Page = v
	}
	if v, ok := numOfJSON(root["pagecount"]); ok {
		page.PageCount = v
	}
	if v, ok := numOfJSON(root["page_count"]); ok {
		page.PageCount = v
	}
	if v, ok := numOfJSON(root["pages"]); ok {
		page.PageCount = v
	}
	if v, ok := numOfJSON(root["total"]); ok {
		page.Total = v
	}

	// 列表: root["list"] 或 root["data"](数组或 {list:[]})
	var list []json.RawMessage
	for _, key := range []string{"list", "data"} {
		raw, ok := root[key]
		if !ok {
			continue
		}
		rt := bytes.TrimSpace(raw)
		if len(rt) > 0 && rt[0] == '[' {
			if err := json.Unmarshal(raw, &list); err == nil && len(list) > 0 {
				break
			}
		} else if len(rt) > 0 && rt[0] == '{' {
			var inner map[string]json.RawMessage
			if err := json.Unmarshal(raw, &inner); err == nil {
				if lraw, ok := inner["list"]; ok {
					if err := json.Unmarshal(lraw, &list); err == nil && len(list) > 0 {
						break
					}
				}
			}
		}
	}
	for _, raw := range list {
		if m, err := rawItemToMap(raw); err == nil {
			items = append(items, mapToVodRaw(m))
		}
	}
	return page, items, nil
}

// rawItemToMap 解析单个列表项; 对 maccms 标准的 dl 对象做保序解析,
// 生成 vod_play_from / vod_play_url(仅当条目未显式提供这两个字段时)
func rawItemToMap(raw json.RawMessage) (map[string]interface{}, error) {
	var m map[string]interface{}
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	if _, has := m["vod_play_from"]; has {
		return m, nil
	}
	if dl, ok := m["dl"]; ok && dl != nil {
		var dlRaw map[string]json.RawMessage
		if err := json.Unmarshal(raw, &dlRaw); err == nil {
			if froms, urls := parseDLOrdered(dlRaw["dl"]); len(froms) > 0 {
				m["vod_play_from"] = strings.Join(froms, "$$$")
				m["vod_play_url"] = strings.Join(urls, "$$$")
			}
		}
	}
	return m, nil
}

// parseDLOrdered 保序解析 dl 对象: {"m3u8":"u1#u2","qq":"..."} -> [m3u8,qq],[u1#u2,...]
// JSON 对象反序列化为 map 会丢失顺序, 这里用 Decoder 逐 token 读取保持原始顺序
func parseDLOrdered(raw json.RawMessage) (froms, urls []string) {
	if len(raw) == 0 {
		return nil, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	tok, err := dec.Token()
	if err != nil {
		return nil, nil
	}
	if d, ok := tok.(json.Delim); !ok || d != '{' {
		return nil, nil
	}
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			break
		}
		key, ok := keyTok.(string)
		if !ok {
			break
		}
		var vraw json.RawMessage
		if err := dec.Decode(&vraw); err != nil {
			break
		}
		var iv interface{}
		_ = json.Unmarshal(vraw, &iv)
		u := strings.ReplaceAll(toString(iv), "||", "//")
		u = strings.TrimSuffix(u, "#")
		if key == "" || u == "" {
			continue
		}
		froms = append(froms, key)
		urls = append(urls, u)
	}
	return froms, urls
}

// toString 将 JSON 任意值转为字符串
func toString(v interface{}) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	case float32:
		return strconv.FormatFloat(float64(t), 'f', -1, 64)
	case int:
		return strconv.Itoa(t)
	case int64:
		return strconv.FormatInt(t, 10)
	case bool:
		return strconv.FormatBool(t)
	case []interface{}:
		if len(t) > 0 {
			return toString(t[0])
		}
	}
	return ""
}

func numOfJSON(raw json.RawMessage) (int, bool) {
	if len(raw) == 0 {
		return 0, false
	}
	var v interface{}
	if err := json.Unmarshal(raw, &v); err != nil {
		return 0, false
	}
	switch t := v.(type) {
	case float64:
		return int(t), true
	case string:
		if n, err := strconv.Atoi(strings.TrimSpace(t)); err == nil {
			return n, true
		}
	}
	return 0, false
}

func strToAny(m map[string]string) map[string]interface{} {
	out := make(map[string]interface{}, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func mapToVodRaw(m map[string]interface{}) VodRaw {
	get := func(keys ...string) string {
		for _, k := range keys {
			if v, ok := m[k]; ok {
				if s := strings.TrimSpace(toString(v)); s != "" {
					return s
				}
			}
		}
		return ""
	}
	return VodRaw{
		VodID:    get("id", "vod_id", "vid", "d_id"),
		VodName:  get("name", "vod_name", "title", "vod_title"),
		VodSub:   get("sub", "vod_sub", "subname", "vod_subtitle"),
		VodEn:    get("en", "vod_en"),
		TypeName: get("type", "typename", "type_name", "category"),
		TypeID:   get("tid", "type_id", "cid"),
		Pic:      get("pic", "vod_pic", "pic_thumb", "image", "img"),
		PicSlide: get("pic_slide", "vod_pic_slide", "slide", "banner"),
		Area:     get("area", "vod_area"),
		Lang:     get("lang", "vod_lang"),
		Year:     get("year", "vod_year"),
		State:    get("state", "vod_state"),
		Remarks:  get("note", "remarks", "vod_remarks", "update_note"),
		Actor:    get("actor", "vod_actor", "actors"),
		Director: get("director", "vod_director"),
		Writer:   get("writer", "vod_writer"),
		Blurb:    get("blurb", "vod_blurb", "intro", "vod_intro"),
		Content:  get("content", "vod_content", "des", "description", "vod_description"),
		PlayFrom: get("playfrom", "play_from", "vod_play_from", "player_from", "source"),
		PlayURL:  get("url", "playurl", "play_url", "vod_play_url", "urls", "playlist", "play_link"),
		DownFrom: get("downfrom", "down_from", "vod_down_from"),
		DownURL:  get("downurl", "down_url", "vod_down_url"),
		Score:    get("score", "vod_score", "douban_score", "rating"),
		Serial:   get("serial", "vod_serial", "episodes"),
		IsEnd:    get("isend", "vod_isend", "end"),
		DoubanID: get("douban_id", "vod_douban_id"),
		TimeAdd:  get("time", "vod_time", "last", "time_add", "addtime", "vod_time_add"),
		Class:    get("class", "vod_class", "genres"),
		Version:  get("version", "vod_version"),
	}
}

// ParseTypes 解析资源库分类列表(ac=list 返回的 class 节点), 与苹果CMS一致:
//   - XML: <class><ty id="1">电影片</ty><ty id="2">连续剧</ty>...</class>
//   - JSON: {"class":[{"type_id":1,"type_name":"电影片"}, ...]}
func ParseTypes(data []byte, collectType int) ([]RemoteType, error) {
	if collectType == 2 || looksLikeJSON(data) {
		return parseTypesJSON(data)
	}
	return parseTypesXML(data)
}

// parseTypesXML 解析 <class><ty id="x">名称</ty></class>
func parseTypesXML(data []byte) ([]RemoteType, error) {
	dec := xml.NewDecoder(strings.NewReader(string(data)))
	var list []RemoteType
	var inClass, inTy bool
	var tyID, tyName string
	for {
		tok, err := dec.Token()
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return nil, fmt.Errorf("分类 XML 解析失败: %w", err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			name := strings.ToLower(t.Name.Local)
			switch name {
			case "class":
				inClass = true
			case "ty", "type":
				if inClass {
					inTy = true
					tyID = ""
					tyName = ""
					for _, a := range t.Attr {
						if strings.ToLower(a.Name.Local) == "id" {
							tyID = strings.TrimSpace(a.Value)
						}
					}
				}
			}
		case xml.CharData:
			if inTy {
				tyName += strings.TrimSpace(string(t))
			}
		case xml.EndElement:
			name := strings.ToLower(t.Name.Local)
			if (name == "ty" || name == "type") && inTy {
				if tyName != "" {
					list = append(list, RemoteType{TypeID: tyID, TypeName: tyName})
				}
				inTy = false
			} else if name == "class" {
				inClass = false
			}
		}
	}
	return list, nil
}

// parseTypesJSON 解析 {"class":[{"type_id":x,"type_name":"名称"}]}
func parseTypesJSON(data []byte) ([]RemoteType, error) {
	var root map[string]json.RawMessage
	if err := json.Unmarshal(data, &root); err != nil {
		return nil, fmt.Errorf("分类 JSON 解析失败: %v", err)
	}
	raw, ok := root["class"]
	if !ok {
		// 兼容顶层直接为数组
		raw = data
	}
	var arr []map[string]interface{}
	if err := json.Unmarshal(raw, &arr); err != nil {
		return nil, fmt.Errorf("分类 JSON 结构解析失败: %v", err)
	}
	list := make([]RemoteType, 0, len(arr))
	for _, m := range arr {
		name := toString(m["type_name"])
		if name == "" {
			name = toString(m["name"])
		}
		if name == "" {
			continue
		}
		id := toString(m["type_id"])
		if id == "" {
			id = toString(m["id"])
		}
		list = append(list, RemoteType{TypeID: id, TypeName: name})
	}
	return list, nil
}

// ParseAny 自动识别并解析 XML / JSON
func ParseAny(data []byte, collectType int) (PageInfo, []VodRaw, error) {
	if collectType == 2 || looksLikeJSON(data) {
		return ParseJSON(data)
	}
	return ParseXML(data)
}

func looksLikeJSON(data []byte) bool {
	t := strings.TrimSpace(string(data))
	return strings.HasPrefix(t, "{") || strings.HasPrefix(t, "[")
}
