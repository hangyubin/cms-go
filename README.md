# iycms-go

基于 [maccms10](https://github.com/hangyubin/maccms10.git)(苹果CMS)数据结构改造的 **Go 视频站**,单二进制部署,内置**并发采集引擎**。

## 特性

- **纯 Go 单文件**:`go build` 后只有一个可执行文件,前端页面已 `embed` 进二进制,无需 Node/PHP 环境
- **免配置文件启动**:默认配置已内嵌进二进制,**没有 `config.yaml` 也能直接运行**;数据库等配置可通过环境变量 `IYCMS_*` 覆盖(宝塔面板友好)
- **并发采集**:goroutine worker 池(默认 10 并发),支持多规则任务、断点续采、限速防封、批量 upsert 入库
- **兼容 maccms 数据**:直接复用 `mac_` 表结构,旧数据可无缝迁移;分类/视频/演员表自动建表
- **前台展示**:首页/分类/列表筛选/搜索/详情/播放,影视深色风格 UI(Vue3 + Element Plus CDN)
- **后台管理**:视频/分类/采集规则/任务进度/系统设置,前后端分离纯 API + JWT 鉴权
- **定时采集**:内置调度器,后台设置采集间隔分钟数,自动轮询启动任务
- **资源库兼容**:支持标准 maccms 资源库 XML / JSON 接口,自动识别格式

## 快速开始(本地开发)

### 1. 环境要求
- Go 1.22+
- MySQL 5.7+ / 8.0(建库 `maccms10`,utf8mb4)

### 2. 运行
```bash
go mod tidy
go build -o iycms-go .
./iycms-go          # 无需 config.yaml, 内置默认配置直接启动
```
- 前台: `http://127.0.0.1:8080/`
- 后台: `http://127.0.0.1:8080/admin.html` (默认账号 `admin` / `admin888`)

> 首次启动会自动建表(`mac_type` / `mac_vod` / `mac_actor` / `mac_collect` / 管理员等)。
> 若已有原 maccms10 数据库,直接导入 `install.sql` 到该库即可,零迁移成本。

### 3. 数据库配置(三种方式任选)
- **方式 A(推荐,单文件)**:不写任何配置文件,启动时用环境变量覆盖:
  ```bash
  IYCMS_DB_HOST=127.0.0.1 IYCMS_DB_PASSWORD=你的密码 ./iycms-go
  ```
- **方式 B**:复制 `config.example.yaml` 为 `config.yaml` 并编辑,程序会自动读取(存在时优先于内置默认)
- **方式 C**:都省事,直接用内置默认值(`root/root@127.0.0.1:3306/maccms10`)

### 环境变量清单(`IYCMS_` 前缀)

| 环境变量 | 说明 | 默认 |
|---|---|---|
| `IYCMS_PORT` | 监听端口 | 8080 |
| `IYCMS_JWT_SECRET` | JWT 密钥 | 随机串 |
| `IYCMS_ADMIN_USER` | 管理员账号 | admin |
| `IYCMS_ADMIN_PASS` | 管理员密码 | admin888 |
| `IYCMS_SITE_NAME` | 站点名称 | 苹果CMS Go版 |
| `IYCMS_DB_HOST` | 数据库地址 | 127.0.0.1 |
| `IYCMS_DB_PORT` | 数据库端口 | 3306 |
| `IYCMS_DB_USER` | 数据库用户 | root |
| `IYCMS_DB_PASSWORD` | 数据库密码 | root |
| `IYCMS_DB_NAME` | 数据库名 | maccms10 |
| `IYCMS_DB_PREFIX` | 表前缀 | mac_ |
| `IYCMS_WORKERS` | 采集并发 worker 数 | 10 |
| `IYCMS_QPS` | 单站点每秒请求上限 | 5 |

## 交叉编译 Linux(宝塔部署)

```bash
# Windows 交叉编译示例(PowerShell)
$env:GOOS='linux'; $env:GOARCH='amd64'; $env:CGO_ENABLED='0'
go build -ldflags="-s -w" -o iycms-linux-amd64 .
```

## 宝塔面板部署

### 方式一:宝塔"Go 项目管理器"(图形界面,推荐)
1. 宝塔安装 **Go 项目管理器** 插件(软件商店搜索 "Go")
2. 编译 `iycms-linux-amd64` 上传到服务器,例如 `/www/wwwroot/iycms-go/iycms-go`,执行 `chmod +x`
3. 宝塔面板 → 网站 → **Go项目** → 添加项目:
   - **项目名称**: iycms-go
   - **运行目录**: `/www/wwwroot/iycms-go`
   - **启动文件**: `./iycms-go`
   - **端口**: `8080`
   - **执行环境**: 选择对应 Go 版本(或直接用已编译二进制,无需源码)
4. **环境变量**(关键!):添加数据库配置,例如
   ```
   IYCMS_DB_HOST=127.0.0.1
   IYCMS_DB_PORT=3306
   IYCMS_DB_USER=root
   IYCMS_DB_PASSWORD=你的数据库密码
   IYCMS_DB_NAME=maccms10
   ```
5. 保存并启动,访问 `http://<IP>:8080/` 和 `/admin.html`

### 方式二:脚本部署(systemd)
```bash
cd /www/wwwroot/iycms-go && bash deploy/baota.sh
```
脚本会创建 systemd 服务(含环境变量),开机自启。

### 反向代理(可选)
在宝塔站点设置中反代到 `127.0.0.1:8080`,即可用域名访问。

## 采集功能使用

1. 登录后台 → **采集管理** → 新增采集规则
2. 填入资源库接口地址,如:
   - `https://资源站域名/api.php/provide/vod/`(自动拼接 `ac=videolist&pg=页码`)
   - 支持 XML / JSON 格式,类型选自动识别
3. 点击"开始采集",系统以配置的并发数(worker_count)抓取解析入库
4. **系统设置**中可配置自动采集间隔(分钟),0 为关闭

### 并发参数说明(环境变量 / config.yaml)

| 参数 | 说明 | 建议 |
|---|---|---|
| `worker_count` / `IYCMS_WORKERS` | 并发抓取 worker 数 | 10~30,受目标站限速影响 |
| `qps` / `IYCMS_QPS` | 单站点每秒请求上限 | 3~10,防封 IP |
| `max_pages` | 单任务最大采集页数,0 不限 | 按需 |
| `timeout_sec` | 单请求超时 | 30 |
| `retry_count` | 失败重试次数 | 2 |

## 项目结构

```
iycms-go/
├── main.go                 # 入口: embed 前端 + 启动全链路
├── config.example.yaml     # 配置示例(可选, 单文件模式可不使用)
├── deploy/baota.sh         # 宝塔部署脚本(环境变量模式)
├── web/                    # 前端 (embed 进二进制)
│   ├── index.html          # 前台
│   └── admin.html          # 后台
└── internal/
    ├── config/             # 配置加载(内置默认 + 环境变量覆盖)
    ├── model/              # GORM 模型 (mac_ 表映射)
    ├── collector/          # 并发采集引擎
    │   ├── fetcher.go      # HTTP 抓取(限速/超时/重试)
    │   ├── parser.go       # XML/JSON 解析(多字段兼容)
    │   ├── pipeline.go     # 分类映射/去重/批量入库
    │   ├── pool.go         # worker 池
    │   └── manager.go      # 任务管理(启动/停止/进度)
    ├── service/            # 前台/后台业务逻辑
    ├── handler/            # API 处理器
    ├── middleware/         # JWT / CORS
    ├── router/             # 路由
    ├── task/               # 定时调度
    └── cache/              # 内存缓存
```

## 数据表

核心表:`mac_type` 分类、`mac_vod` 视频、`mac_actor` 演员、`mac_collect` 采集规则、
`mac_admin` 管理员(密码 MD5)、`go_collect_task` 采集任务、`go_site_setting` 站点设置、`go_play_log` 播放日志。

## 安全提示

- 部署后**立即修改**管理员密码和 JWT 密钥(环境变量 `IYCMS_ADMIN_PASS` / `IYCMS_JWT_SECRET`)
- 生产环境建议在宝塔开启 HTTPS 并配置反代
