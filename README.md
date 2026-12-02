# iycms-go

基于 [maccms10](https://github.com/hangyubin/maccms10.git)(苹果 CMS)数据结构改造的 **Go 视频站**,Go 单文件后端 + 独立主题目录部署,内置**采集引擎**和前台模板系统。

## 特性

- **纯 Go 后端**:`go build` 后只有一个可执行文件,后台管理页面已 `embed` 进二进制;前台主题从 `templates/<主题名>/` 读取,主题文件单独下载解压即可,无需 Node / PHP 运行环境
- **免配置文件启动**:默认配置已内嵌进二进制,**没有 `config.yaml` 也能直接运行**;数据库等配置可通过环境变量 `IYCMS_*` 覆盖(宝塔面板友好)
- **采集引擎**:goroutine worker 池(默认 10 并发),支持多规则任务、断点续采、固定间隔限速、随机 UA、超时重试、批量入库
- **兼容 maccms 数据**:直接复用 `mac_` 表结构;首次启动自动建表,旧数据可继续使用
- **前台展示**:首页 / 分类 / 列表筛选 / 搜索 / 详情 / 播放,Go `html/template` 服务端渲染,支持主题热切换
- **后台管理**:视频 / 分类 / 演员 / 播放源 / 采集规则 / 任务进度 / 系统设置 / 模板管理,Vue3 + Element Plus 纯 API + JWT 鉴权
- **定时采集**:内置调度器,支持后台全局分钟间隔、规则固定时间和规则小时间隔
- **资源库兼容**:支持标准 maccms 资源库 XML / JSON 接口,自动识别格式

## 快速开始(本地开发)

### 1. 环境要求

- Go 1.25+(项目 `go.mod` 已声明 Go 1.25)
- MySQL 5.7+ / 8.0,数据库字符集建议 `utf8mb4`

### 2. 运行

```bash
go mod tidy
go build -o iycms-go .
# 将主题文件解压到 templates/<主题名>/ (仓库自带 templates/mxone 可直接使用)
./iycms-go          # 无需 config.yaml, 内置默认配置直接启动
```

- 前台: `http://127.0.0.1:8080/`
- 后台: `http://127.0.0.1:8080/admin.html`

默认管理员为 `admin` / `admin888`;也可通过 `IYCMS_ADMIN_USER` / `IYCMS_ADMIN_PASS` 或 `config.yaml` 指定**首次初始化**创建的管理员。如果目标管理员已存在,启动不会覆盖其密码。

> 首次启动会自动建表(`mac_type` / `mac_vod` / `mac_actor` / `mac_collect` / `mac_admin` 等)。
> 若已有原 maccms10 数据库,直接将程序连接到该库即可;无需再导入仓库外的 SQL 文件。

### 3. 数据库配置(三种方式任选)

- **方式 A(推荐,单文件)**:不写任何配置文件,启动时用环境变量覆盖:

  ```bash
  IYCMS_DB_HOST=127.0.0.1 IYCMS_DB_PASSWORD=你的密码 ./iycms-go
  ```

- **方式 B**:复制 `config.example.yaml` 为 `config.yaml` 并编辑,程序会自动读取(存在时优先于内置默认)
- **方式 C**:直接用内置默认值(`root/root@127.0.0.1:3306/maccms10`)

### 环境变量清单(`IYCMS_` 前缀)

| 环境变量 | 说明 | 默认 |
|---|---|---|
| `IYCMS_PORT` | 监听端口 | 8080 |
| `IYCMS_JWT_SECRET` | JWT 密钥 | 随机串 |
| `IYCMS_ADMIN_USER` | 首次初始化管理员账号 | admin |
| `IYCMS_ADMIN_PASS` | 首次初始化管理员密码 | admin888 |
| `IYCMS_SITE_NAME` | 首次初始化站点名称 | 苹果CMS Go版 |
| `IYCMS_SITE_KEYWORDS` | 首次初始化站点关键词 | 电影,电视剧,动漫 |
| `IYCMS_SITE_DESC` | 首次初始化站点描述 | 基于 maccms 改造的 Go 视频站 |
| `IYCMS_DB_HOST` | 数据库地址 | 127.0.0.1 |
| `IYCMS_DB_PORT` | 数据库端口 | 3306 |
| `IYCMS_DB_USER` | 数据库用户 | root |
| `IYCMS_DB_PASSWORD` | 数据库密码 | root |
| `IYCMS_DB_NAME` | 数据库名 | maccms10 |
| `IYCMS_DB_PREFIX` | 表前缀 | mac_ |
| `IYCMS_WORKERS` | 采集并发 worker 数 | 10 |
| `IYCMS_COLLECT_INTERVAL_MS` | 两次采集请求的固定间隔毫秒(兼容旧名 `IYCMS_INTERVAL_MS`) | 500 |
| `IYCMS_TEMPLATE_DIR` | 指定前台主题目录 | 空,自动检测 |

> `IYCMS_ADMIN_*` 与 `IYCMS_SITE_*` 只参与**首次初始化/缺失项补齐**;数据库中已有记录不会被启动流程覆盖。

## 交叉编译 Linux(宝塔部署)

```bash
# Linux amd64
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -ldflags="-s -w" -o iycms-linux-amd64 .
```

## 宝塔面板部署

### 方式一:宝塔“Go 项目管理器”(图形界面,推荐)

1. 宝塔安装 **Go 项目管理器** 插件(软件商店搜索 “Go”)
2. 编译 `iycms-linux-amd64` 上传到服务器,例如 `/www/wwwroot/iycms-go/iycms-go`,执行 `chmod +x`
3. 宝塔面板 → 网站 → **Go 项目** → 添加项目:
   - **项目名称**: `iycms-go`
   - **运行目录**: `/www/wwwroot/iycms-go`
   - **启动文件**: `./iycms-go`
   - **端口**: `8080`
4. 添加环境变量,例如:

   ```env
   IYCMS_DB_HOST=127.0.0.1
   IYCMS_DB_PORT=3306
   IYCMS_DB_USER=root
   IYCMS_DB_PASSWORD=你的数据库密码
   IYCMS_DB_NAME=maccms10
   IYCMS_ADMIN_USER=admin
   IYCMS_ADMIN_PASS=请改为强密码
   IYCMS_JWT_SECRET=请改为随机长字符串
   ```

5. 保存并启动,访问 `http://<IP>:8080/` 和 `/admin.html`

### 方式二:systemd(命令行)

新建 `/etc/systemd/system/iycms-go.service`:

```ini
[Unit]
Description=iycms-go
After=network.target mysql.service

[Service]
Type=simple
WorkingDirectory=/www/wwwroot/iycms-go
ExecStart=/www/wwwroot/iycms-go/iycms-go
Environment=IYCMS_DB_HOST=127.0.0.1
Environment=IYCMS_DB_PORT=3306
Environment=IYCMS_DB_USER=root
Environment=IYCMS_DB_PASSWORD=你的数据库密码
Environment=IYCMS_DB_NAME=maccms10
Environment=IYCMS_ADMIN_USER=admin
Environment=IYCMS_ADMIN_PASS=请改为强密码
Environment=IYCMS_JWT_SECRET=请改为随机长字符串
Restart=always

[Install]
WantedBy=multi-user.target
```

执行:

```bash
systemctl daemon-reload
systemctl enable --now iycms-go
systemctl status iycms-go
```

### 反向代理(可选)

在宝塔站点设置中反代到 `127.0.0.1:8080`,即可用域名访问。

## 采集功能使用

1. 登录后台 → **采集管理** → 新增采集规则
2. 填入资源库接口地址,如:
   - `https://资源站域名/api.php/provide/vod/`(自动拼接 `ac=videolist&pg=页码`)
   - 支持 XML / JSON 格式,类型选自动识别
3. 配置分类绑定、过滤条件,点击“开始采集”
4. **系统设置**中可配置全局自动采集间隔(分钟),`0` 为关闭;也可为单条规则配置固定时间或小时级间隔

### 采集参数说明(config.yaml / 环境变量)

| 参数 | 环境变量 | 说明 | 建议 |
|---|---|---|---|
| `worker_count` | `IYCMS_WORKERS` | worker 数 | 10~30 |
| `interval_ms` | `IYCMS_COLLECT_INTERVAL_MS` | 两次请求固定间隔毫秒 | 500~2000,防封 IP |
| `max_pages` | - | 单任务最大采集页数,0 不限 | 按需 |
| `timeout_sec` | - | 单请求超时 | 30 |
| `retry_count` | - | 失败重试次数 | 2 |

> 固定间隔模式下,采集 HTTP 请求由全局限速锁串行控制;`worker_count` 主要影响解析、播放源合并和入库阶段的并行度。

## 测试与验证

```bash
# 纯单元测试 + 无数据库环境自动跳过 MySQL 集成测试
go test ./...

# 竞态检测
go test -race ./...

# 真实 MySQL 集成测试:DSN 指向一个空库即可,测试会自动创建/删除临时库
IYCMS_TEST_MYSQL_DSN='user:pass@tcp(127.0.0.1:3306)/?parseTime=True&loc=Local&charset=utf8mb4' \
  go test ./...
```

当前测试覆盖:XML / JSON 解析、分类解析、分类绑定与跳过、播放源合并、过滤规则、JWT 鉴权、调度触发决策、初始管理员与站点设置初始化。

## 项目结构

```text
iycms-go/
├── main.go                 # 入口: embed 前端 + 启动全链路
├── config.example.yaml     # 配置示例(可选, 单文件模式可不使用)
├── web/                    # 前端资源 (embed 进二进制)
│   ├── index.html          # 前台
│   └── admin.html          # 后台
└── internal/
    ├── config/             # 配置加载(内置默认 + 环境变量覆盖)
    ├── model/              # GORM 模型 (mac_ 表映射 + go_ 扩展表)
    ├── collector/          # 采集引擎(抓取/解析/合并/入库/任务)
    ├── service/            # 前台/后台业务逻辑
    ├── handler/            # API 处理器
    ├── middleware/         # JWT / CORS / 限流
    ├── router/             # 路由
    ├── task/               # 定时调度
    ├── theme/              # 主题管理
    ├── render/             # 模板渲染
    ├── cache/              # 内存缓存
    └── testutil/           # MySQL 集成测试辅助
```

## 数据表

核心表:`mac_type` 分类、`mac_vod` 视频、`mac_actor` 演员、`mac_collect` 采集规则、`mac_admin` 管理员、
`go_collect_task` 采集任务、`go_collect_log` 采集日志、`go_site_setting` 站点设置、`go_play_log` 播放日志。

管理员密码支持 bcrypt;兼容旧 maccms 的 MD5 密码,旧账号登录成功后会自动升级为 bcrypt。

## 安全提示

- 部署后**立即修改**管理员密码和 JWT 密钥(环境变量 `IYCMS_ADMIN_PASS` / `IYCMS_JWT_SECRET`)
- 生产环境建议开启 HTTPS 并配置反代
- 测试环境生成的临时数据库账号、密钥不要用于生产
