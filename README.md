# gostat

自托管网站访问统计系统。Go + MariaDB 10.11 + Redis 8 Streams，提供爱站式左侧分析导航与报表工作区，支持 IPv4/IPv6、QQWry IPDB 标准版、四核心指标 PV / UV / IP / 访问次数，以及全局数据保存周期。

## 生产安装（宝塔 Linux）

生产服务器使用宝塔 Nginx、MariaDB 和 Redis 8 运行 Linux 原生安装包。无需 Docker、systemd 或安装/启动脚本；解压目录就是应用目录，配置与运行数据均保存在该目录中。管理界面、追踪脚本和数据库迁移都嵌入 `gostat`，服务器无需安装 Go、PHP 或 Node.js。安装指南也随包提供，文件名为 `INSTALL.md`。[宝塔安装指南](docs/baota-install.md)

1. 按服务器架构取得 `gostat-linux-amd64.tar.gz` 或 `gostat-linux-arm64.tar.gz` 及配套的 `.tar.gz.sha256` 文件。从源码制包时，在构建机运行 `make package-native` 默认打当前架构。指定目标用 `make package-native GOARCH=amd64` 或 `make package-native GOARCH=arm64`，产物在 `dist/`。
2. 在解压目录复制 `gostat.env.example` 为 `gostat.env`，设置权限 `0600`，填写数据库与 Redis 连接、HTTPS 域名及独立管理员密码；运行三次 `openssl rand -hex 32`，分别填写会话密钥、IP 指纹密钥和监控令牌。
3. 由管理员在该目录运行 `./gostat --production`。程序会自动读取当前目录的 `gostat.env`，并在连库前校验域名、数据库配置和密钥。具体 Nginx、运行与升级步骤见[宝塔安装指南](docs/baota-install.md)和[运维手册](docs/operations.md)。

## 开发与集成（Docker Compose）

以下命令用于开发机和集成环境。

```bash
cp .env.example .env
# 填写 .env 中的数据库密码、应用密钥、监控令牌与开发管理员密码
# 如需预置 IP 库，可执行下一行，也可启动后从后台更新
sh scripts/download-ipdb.sh data/qqwry.ipdb
docker compose --env-file .env -f deploy/docker-compose.yml up -d --build
```

在开发机打开 <http://localhost:8080>。已有账号使用数据库中保存的密码。

默认 Compose 使用宿主端口：

- 应用仅绑定 `127.0.0.1:8080`
- MariaDB 绑定 `127.0.0.1:13306`
- Redis 仅通过 Compose 内网访问

### 本地源码运行

本地构建、CI 和容器使用 Go 1.26.11。

```bash
docker compose --env-file .env -f deploy/docker-compose.yml -f deploy/docker-compose.local.yml up -d db redis
sh scripts/download-ipdb.sh
cp .env.example gostat.env
# 填写 gostat.env 中的应用密钥、监控令牌与首次管理员密码。
# 将数据库地址改为 127.0.0.1:13306，将 Redis 地址改为 127.0.0.1:16379。
go run ./cmd/gostat
```

本地源码运行会自动读取当前目录的 `gostat.env`。已存在的进程环境变量优先于配置文件。首次启动（`GOSTAT_ADMIN_BOOTSTRAP_ENABLED=true`）会自动创建管理员、示例站点和数据库表。用户名可通过 `GOSTAT_ADMIN_USERNAME` 修改，默认 `gostat`。

已有账号沿用数据库中的密码。完成首次初始化后可清空引导密码并关闭 `GOSTAT_ADMIN_BOOTSTRAP_ENABLED`。旧库升级时须核实部署管理员的用户 ID。[旧库绑定步骤](docs/operations.md#旧库管理员)

## 连接配置与时区

登录后打开顶栏“设置”，在“连接配置”编辑 MariaDB 主机、端口、库名和用户名，Redis 主机、端口和库编号，以及服务端可读取的 QQWry IPDB 标准版路径。MariaDB 使用 Unix 套接字时，可在主机栏填写套接字绝对路径。密码留空沿用已配置的值，也可勾选清除已保存密码。

“测试连接”分别检查 MariaDB、Redis 和支持 IPv4/IPv6 的 IP 库。“测试并保存”仅在三项检查均通过时写入文件。连接配置重启应用后生效，切换连接时需自行迁移 MariaDB 数据和 Redis 队列。

配置文件由 `GOSTAT_RUNTIME_CONFIG_PATH` 指定。原生安装默认使用应用目录内的 `./data/runtime-config.json`，文件含连接凭据，权限为 `0600`。已保存的连接配置优先于环境变量。需要恢复环境变量中的连接时，将该文件移出当前应用目录中的 `data/` 并重启应用。本地源码运行也默认使用 `./data/runtime-config.json`，开发 Compose 使用 `runtime-config` 卷中的 `/app/config/runtime-config.json`。

“网站配置”中的统计时区决定报表日期边界。新建网站默认使用中国标准时间（`Asia/Shanghai`），可从分组预设及浏览器提供的其他 IANA 时区中选择。

## IP 库更新

打开“设置 → IP 库更新”，可立即下载 QQWry IPDB 标准版，也可设置每 24 小时、每 3 天或每 7 天更新，默认关闭定时更新。页面显示当前版本、最近检查结果和下次执行时间。文件通过 IPv4 与 IPv6 校验后自动生效。下载或验证失败时继续使用现有版本。

原生安装默认将 IP 库保存到应用目录的 `./data/qqwry.ipdb`，运行用户须有权创建和替换该文件。缺库时仍可登录，公网 IP 的地域暂记为未知（`unknown`）。开发 Compose 将项目 `data/` 挂载到 `/app/data`，定时设置和最近更新结果保存在 `/app/config` 配置卷中。

## 接入网站

```html
<script async src="https://stats.example.com/assets/tracker.js"
  data-site-key="YOUR_SITE_PUBLIC_KEY"></script>
```

将示例域名换成实际的 HTTPS 统计域名。登录后在“网站列表”查看每个站点的今日/昨日指标，通过“统计代码”获取带本站公开密钥的异步接入代码，通过“网站配置”修改名称、域名和时区。采集端依次读取 `Forwarded`、`X-Forwarded-For`、`X-Real-IP` 中的首个合法公网地址。转发头均无公网地址时使用 TCP 对端，私网对端也计入 IP/PV。所有来源域名均可接入。站点公开密钥仅用于标识站点。

## 数据与保存周期

默认值：

| 数据类别 | 默认周期 |
| --- | --- |
| 原始事件与页面离开 | 90 天 |
| 会话与页面明细 | 180 天 |
| 聚合与日级 sketch | 不自动过期 |
| IP 指纹日事实 | 30 天 |
| 访客首次事实 | 不自动过期 |

顶栏“设置”统一管理所有网站的保存周期。缩短周期会永久删除超出范围的数据；延长周期不会恢复已删除数据。IP 明细到期前会生成 HLL sketch，历史 IP 可能显示为估算值。

IP 地址报表展示 IP、国家/地区、省/州/邦、运营商、UV 和 PV，支持按 IP 查询。实时访客的会话明细也展示完整规范化 IP 地址。两处明细均受全局 IP 保存周期和站点管理员权限控制。

## 报表范围

- 网站概况：固定“实时概况”矩阵（今日、昨日、预计今日、昨日此时 × UV、IP、PV、会话数、跳出率、平均访问时长）、趋势图、关键词/来源/受访页/运营商/区域/语言/分辨率 TOP10，不提供周期对比
- 流量分析：实时访客（1/5/10/30 分钟窗口、PV/UV 趋势、服务端筛选的会话明细、30 秒自动刷新）、访问明细（按日期查看历史会话、常用筛选与稳定游标分页）、趋势分析（时间粒度、上一周期/上周同期、双趋势线与变化明细）
- 来源分析：来源概况、来源汇总、搜索引擎、外部链接、关键词
- 访问分析：受访页面、入口页面、受访域名
- 访客分析：浏览器、客户端、操作系统、新老访客、区域分布、运营商、语言、分辨率、IP 访问明细
- 蜘蛛统计、导出数据、顶栏全局设置
- 蜘蛛/爬虫使用独立身份与 IP 命名空间，只在蜘蛛统计展示，不计入真实流量、访客、新老访客或 IP 明细

页面、入口、出口、来路和受访域名统一使用完整 URL 展示，必须包含 `https://` 或 `http://` 协议头和主机名。

统计列表使用业务维度名称（如“外部来路域名”“搜索关键词”“页面语言”），图表统一显示当前指标、刻度、图例和空数据状态。

管理端报表调用 `/api/admin/v2/*`。旧的 `/api/admin/dashboard` 向已登录用户返回 `410 Gone`。

## 验证

```bash
gofmt -w $(find . -type f -name '*.go' -print)
go test ./...
go test -race ./...
go vet ./...
go build ./...
```

需要真实 MariaDB/Redis 的测试：

```bash
make integration
```

先用 `make demo-up` 启动独立演示库。下列命令默认连接本机 `13307` 端口的 `gostat_demo` 库，向指定站点写入可重复生成的测试数据。

```bash
make test-data DEMO_SITE=1 DEMO_DAYS=35 DEMO_SESSIONS=720
```

大范围数据导入可通过 `-timeout` 延长生成器时限，例如：

```bash
GOSTAT_DB_DSN='gostat_demo:gostat-demo-password@tcp(127.0.0.1:13307)/gostat_demo?parseTime=true&loc=UTC&charset=utf8mb4' \
  go run ./cmd/gostat-demo seed -site 1 -days 35 -sessions 720 -include-today=true -timeout=15m
```

查看、清理或重新生成：

```bash
make test-data-status DEMO_SITE=1
make test-data-clean DEMO_SITE=1
make test-data-reset DEMO_SITE=1
```

生成器在一个事务内替换指定站点的统计数据。默认覆盖截至当日的最近 `35` 个站点本地自然日，每天 `720` 个会话，当日只生成到运行时刻。`status` 只读。首次演示管理员仅在库名以 `_demo` 结尾的空库引导。在其他开发库写入测试数据，须先创建测试站点，显式传入 `-confirm-target 库名:站点ID` 或设置 `GOSTAT_DEMO_CONFIRM_TARGET`。生产库应使用独立凭据并仅向演示工具提供演示库权限。

需要完全隔离的演示库时：

```bash
make demo-up
```

该命令在独立的 Compose 项目 `gostat-demo` 启动 `demo-db`（本机端口 `13307`）并生成测试站点。使用该库的应用可以用 `gostat` / `admin123` 登录。停止演示容器、保留演示卷使用：

```bash
make demo-down
```

新增 `-include-today=false` 可只生成截至昨日的完整自然日，适合需要稳定历史报表的回归测试。

## 目录

```text
cmd/gostat/             服务入口
internal/               采集、分析、存储、IPDB、API
migrations/             MariaDB 迁移
web/                    管理端界面与采集脚本，由 Go 直接嵌入
deploy/                 部署资源、开发与集成用 Docker 配置
docs/                   安装、运维、接口、性能和上线文档
docs/archive/           已完成或被当前实现取代的历史设计记录
scripts/                开发、测试和原生打包工具
PROGRESS.md             实现进度表
```

## 已知边界

- `qqwry.ipdb` 约 40 MB，不纳入 Git。生产管理员从后台立即更新或设置更新周期。
- 当前版本具备每日 1000 万 PV 的代码设计约束，但仍需在目标硬件上执行压测并写入 `docs/performance.md`。
- 报表是日/小时聚合，部分历史指标会明确标注估算状态。
