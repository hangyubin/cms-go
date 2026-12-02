# iycms-go 主题(模板)开发指南

前台模板与程序完全分离：模板以**主题目录**的形式独立存放，可单独分发、安装、热更新，无需重新编译程序。后台管理界面(admin)由程序内置，与前台主题无关。

## 一、启用主题

主题目录默认约定为程序运行目录下的 `templates/<主题名>/`。首次运行时，程序会自动将编译内置的默认主题释放到 `templates/mxone`（已存在则不覆盖，保护用户修改）。

启用优先级(高→低)：

| 优先级 | 方式 | 说明 |
| --- | --- | --- |
| 1 | 环境变量 | `IYCMS_TEMPLATE_DIR=/path/to/theme` |
| 2 | 配置文件 | `config.yaml` 中设置 `template_dir: templates/mytheme` |
| 3 | 后台选择 | 后台「模板管理」启用过的主题(记录在 `templates/selected`) |
| 4 | 自动检测 | 存在 `templates/mxone` 时自动启用 |
| 5 | 兜底 | 以上都不满足时任取 `templates/` 下第一个有效主题 |

> 程序不再内置前台主题。`templates/` 下没有任何有效主题时, 程序启动失败并提示: `未找到可用主题, 请将主题文件解压到 templates/<主题名>/`。

**后台切换**: 登录后台 → 系统管理 → 模板管理，列出 `templates/` 下全部有效主题，点「启用」立即切换，无需重启、无需改配置。

## 二、主题目录结构

```
templates/<主题名>/
├── theme.yaml          # 主题元信息(可选): name/title/author/version/description
├── theme-config.yaml   # 主题配置(可选, 后台可视化生成): 站点信息 + 首页模块
├── vod/                # Go html/template 页面(必需)
│   ├── layout.html     # 基础布局(必需)
│   ├── home.html       # 首页(必需)
│   ├── detail.html     # 详情页(必需)
│   ├── play.html       # 播放页(必需)
│   ├── list.html       # 分类列表页(必需)
│   ├── search.html     # 搜索页(必需)
│   └── actor.html      # 演员页(必需)
├── css/                # 样式(可选)
├── js/                 # 脚本(可选)
├── images/             # 图片(可选)
└── vendor/             # 第三方库(可选)
```

- 7 个页面模板必须齐全，否则主题加载失败并回退内置模板。
- 静态资源目录可选；请求 `/css/...`、`/js/...`、`/vendor/...`、`/images/...` 时**优先返回主题目录中的文件**，主题中不存在的文件回退到内置资源。第三方库(如 swiper、hls.js)不必打包进主题，直接依赖内置兜底即可。

## 三、模板引擎约定

引擎为 Go `html/template`，每个页面是 `layout.html` 的一个内容块：

```html
<!-- layout.html 骨架 -->
{{define "content"}}{{end}}
{{define "scripts"}}{{end}}
<html> ... {{template "content" .}} ... {{template "scripts" .}} </html>
```

页面模板只需定义 `content`（正文）和 `scripts`（页尾脚本）两个块。参考主题示例 `templates/mxone/vod/*.html` 即可上手。

## 四、模板上下文(Context)

所有页面共享以下字段：

| 字段 | 类型 | 说明 |
| --- | --- | --- |
| `.BuildTag` | string | 资源版本号(主题指纹)，用于 `?v={{.BuildTag}}` 缓存失效 |
| `.Year` | int | 当前年份 |
| `.Title` | string | 页面标题(渲染 `<title>`) |
| `.IsHome` | bool | 是否首页 |
| `.NavTypes` | []Type | 导航分类(侧边栏) |
| `.BodyClass` | string | body 附加 class(如 `page detail view`) |
| `.Data` | 各页不同 | 页面业务数据(见下表) |
| `.ThemeCfg` | ThemeConfig | 主题配置(站点信息/首页模块, 后台可编辑, 引擎自动注入) |

### 各页面 `.Data` 字段

**首页(home)**
```go
map[string]interface{}{
  "Slides": []map  // 轮播图(推荐度门槛可配, 默认≥9): vod_id/vod_name/vod_pic/vod_pic_slide/vod_remarks/vod_serial/vod_blurb/vod_content/vod_actor
  "Latest": []map  // 最新更新: vod_id/vod_name/vod_pic/vod_remarks/vod_serial
  "Hot":    []map  // 热门推荐: vod_id/vod_name/vod_pic/vod_remarks/vod_serial
  "Types":  []map  // 首页分类区块: type_id/type_name/type_en/vods[](每区视频)
}
```

**详情页(detail)**
```go
map[string]interface{}{
  "Vod":    Vod   // 视频: vod_id/vod_name/vod_pic/vod_year/vod_area/vod_class/vod_lang/vod_score/vod_hits/vod_remarks/vod_serial/vod_actor/vod_director/vod_blurb/vod_content/vod_time
  "Groups": []Group // 播放源分组: name/from/urls[](每集: name/url)
  "Relate": []map  // 相关推荐: vod_id/vod_name/vod_pic/vod_remarks/vod_serial
}
```

**播放页(play)**
```go
map[string]interface{}{
  "Vod":          Vod
  "Groups":       []Group
  "From":         int     // 当前播放源索引
  "Nid":          int     // 当前集数索引
  "CurrentGroup": Group   // 当前播放源
  "CurrentEp":    PlayEp  // 当前集: name/url
  "PlayerConfig": map     // 播放器配置: jx_enable/jx_url(解析接口)
  "Relate":       []map
}
```

**分类列表页(list)**
```go
map[string]interface{}{
  "TypeID":     int      // 当前分类ID
  "ParentID":   int      // 父分类ID
  "TypeName":   string   // 分类名
  "Sort":       string   // 排序: ""/hits
  "Page":       int      // 当前页
  "Children":   []Type   // 子分类: type_id/type_name
  "List":       []map    // 视频列表: vod_id/vod_name/vod_pic/vod_remarks/vod_serial
  "PageCount":  int      // 总页数
  "PageNums":   []int    // 页码数组
}
```

**搜索页(search)**
```go
map[string]interface{}{
  "Keyword":  string
  "Total":    int
  "Page":     int
  "List":     []map  // vod_id/vod_name/vod_pic/vod_year/vod_area/vod_class/vod_remarks/vod_serial/vod_actor/vod_blurb/vod_content
  "PageCount":int
  "PageNums": []int
}
```

**演员页(actor)**
```go
map[string]interface{}{
  "Actor": Actor // actor_name/actor_en/actor_alias/actor_pic/actor_sex/actor_area/actor_height/actor_blood/actor_birthday/actor_starsign/actor_works/actor_hits/actor_blurb/actor_content
  "Vods":  []map // 参演作品: vod_id/vod_name/vod_pic/vod_year/vod_area/vod_remarks/vod_serial
}
```

## 五、可用模板函数

| 函数 | 说明 |
| --- | --- |
| `plainText s n` | 去除 HTML 标签并截断 n 字符(自动加...) |
| `fmtTime ts` / `vodTime ts` | Unix 时间戳 → `2006-01-02` |
| `picUrl s` | 图片 URL 兜底 |
| `slidePic vod` | 轮播图: 优先 vod_pic_slide |
| `safeHTML s` | 不转义输出(慎用) |
| `splitStr s sep` | 按分隔符切分并去空 |
| `hasPrefix` / `contains` | strings 同名函数 |
| `add/sub/mul` | 整数运算 |
| `seq n` | 生成 1..n 切片 |
| `firstN items n` | 取前 N 个 |
| `len v` | 任意切片长度 |
| `now` | 当前年份 |
| `buildTag` | 资源版本号(同 .BuildTag) |
| `navIcon name` | 按分类名返回 iconfont 图标名 |

## 六、主题配置(theme-config.yaml)

后台「模板管理 → 主题配置」可视化编辑, 保存到当前主题目录 `theme-config.yaml`, 前台立即生效(无需重启/清缓存)。也可直接手写该文件。

```yaml
# 站点信息
site:
  title: 影视Go              # 站点标题(浏览器标题与文字logo)
  logo_light: ""             # 浅色logo图片URL(空则显示文字logo)
  logo_dark: ""              # 深色logo图片URL
  favicon: ""                # 网页图标URL
  search_placeholder: 搜索影片 / 演员 / 导演   # 搜索框提示文字
  footer_text: ""            # 底部声明(空则不显示)

# 首页模块
home:
  slide:                     # 轮播幻灯
    enable: true             # 模块开关
    recommend: 9             # 推荐度门槛(0=不限)
    max_num: 9               # 展示最大数量
    sort: recommend          # 排序: recommend/time/hits/score
    order: desc              # 顺序: desc/asc
  latest:                    # 最新更新
    enable: true
    title: 最新更新
    count: 18                # 展示数量
  hot:                       # 热门推荐
    enable: true
    title: 热门推荐
    count: 18                # 展示数量
    recommend: 0             # 推荐度门槛(0=不限, 只展示推荐度≥该值的影片)
  types:                     # 分类专区
    enable: true
    count: 12                # 每分类展示数量
    sort: time               # 排序: time/hits/score
```

约定：

- 文件缺失或字段缺失时回退默认值(上表即默认值), 兼容第三方主题
- 每个主题目录独立一份配置, 切换主题时各自生效
- 保存后首页数据缓存自动失效重建, 排序/数量变更立即反映
- 模板中通过 `.ThemeCfg.Site.*` / `.ThemeCfg.Home.*` 读取(见 layout.html/home.html 用法)
- 程序不再内置前台主题, 主题必须存在于磁盘目录才能启动与保存配置
- 首页模块数量严格按配置展示: 定制样式集中在 css/custom.css(文件头有分区目录), 其中「23. 首页模块数量控制」覆盖了原版 style.css 各断点隐藏多余海报的规则(nth-last-child(-n+4)/(-n+1)); vendor/mxpro/style.css 保持 mxone pro 原版不动, 第三方主题若复用原版 style.css 需在自定义 CSS 中做同样覆盖
- 管理端(后台)样式独立于主题: 内联样式已提取到内置 css/admin.css(admin.html 引用, 不随主题切换), 前端(前台)定制样式全部在主题 css/custom.css
- 升级主题时直接将新主题文件解压覆盖到对应主题目录(保留 theme-config.yaml 即可保留配置), 前台模板与静态资源会热重载, 无需重启程序

## 七、路由约定(前台)

| 路径 | 模板 |
| --- | --- |
| `/` | home |
| `/vod/:id.html` | detail |
| `/play/:id.html?from=0&nid=0` | play |
| `/list/:typeId.html?sort=hits&page=2` | list |
| `/search.html?wd=xxx&page=1` | search |
| `/actor/:id.html` | actor |

静态资源统一从根路径引用：`/css/xxx.css`、`/js/xxx.js`、`/vendor/xxx`、`/images/xxx`。

## 八、热重载与运行时切换

磁盘模式下，引擎在每次请求时检查主题目录指纹（全部文件 mtime+size 哈希）：

- 任何模板/静态文件修改 → 自动重新解析模板，**无需重启**
- 指纹变化 → 页面输出新的 `?v=` 版本号 → 浏览器自动拉取新 CSS/JS，**无需清缓存**
- 模板解析失败时保留旧模板继续服务，日志给出警告
- 后台切换主题时引擎原子替换为新目录，失败自动回滚保留旧主题

## 九、第三方模板分发

把主题目录打成 zip 即可分发。安装步骤：

1. 解压到程序运行目录 `templates/<主题名>/`
2. 登录后台 → 模板管理 → 点「启用」
3. 前台立即生效，无需重启；选择会持久化，重启后仍生效

第三方模板只需遵守本文件的目录结构与 Context 字段约定，不依赖任何程序改动。
