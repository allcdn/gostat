# gostat

自托管网站访问统计系统。Go + MariaDB 10.11 + Redis Streams，提供爱站式左侧分析导航与报表工作区，支持 IPv4/IPv6、QQWry IPDB 标准版、四核心指标 PV / UV / IP / 访问次数，以及全局数据保存周期。

## 快速启动

```bash
cp .env.example .env
# 修改 .env 中的密钥与管理员密码
sh scripts/download-ipdb.sh data/qqwry.ipdb
docker compose --env-file .env -f deploy/docker-compose.yml up -d --build
```

打开 <http://localhost:8080>，使用 `.env` 或 Compose 中配置的管理员用户名和密码登录。默认账号为 `gostat`，默认密码为 `admin123`。

默认 Compose 使用宿主端口：

- 应用：`8080`
- MariaDB：`13306`
- Redis：`16379`

这样不会占用机器上已有的 `3306` / `6379` 服务。

## 本地运行

```bash
docker compose --env-file .env -f deploy/docker-compose.yml up -d db redis
sh scripts/download-ipdb.sh
export GOSTAT_DB_DSN='gostat:gostat@tcp(127.0.0.1:13306)/gostat?parseTime=true&loc=UTC&charset=utf8mb4'
export GOSTAT_REDIS_ADDR='127.0.0.1:16379'
export GOSTAT_SESSION_SECRET='replace-with-a-32-character-secret'
export GOSTAT_IP_HMAC_SECRET='replace-with-a-32-character-secret'
export GOSTAT_ADMIN_PASSWORD='replace-admin-password'
go run ./cmd/gostat
```

首次启动（`GOSTAT_ADMIN_BOOTSTRAP_ENABLED=true`）会自动创建管理员、示例站点和数据库表。用户名可通过 `GOSTAT_ADMIN_USERNAME` 修改，默认 `gostat`。

默认密码为 `admin123`。引导开启且默认用户名存在时，启动配置会校准该账号密码。上线后请立即通过账号设置修改密码，并关闭 `GOSTAT_ADMIN_BOOTSTRAP_ENABLED`。

## 连接配置与时区

登录后打开顶栏“设置”，在“连接配置”编辑 MariaDB 主机、端口、库名和用户名，Redis 主机、端口和库编号，以及服务端可读取的 QQWry IPDB 标准版路径。MariaDB 使用 Unix 套接字时，可在主机栏填写套接字绝对路径。密码留空沿用已配置的值，也可勾选清除已保存密码。

“测试连接”分别检查 MariaDB、Redis 和支持 IPv4/IPv6 的 IP 库。“测试并保存”仅在三项检查均通过时写入文件。连接配置重启应用后生效，切换连接时需自行迁移 MariaDB 数据和 Redis 队列。

配置文件由 `GOSTAT_RUNTIME_CONFIG_PATH` 指定，本地运行默认 `./data/runtime-config.json`。Compose 使用 `/app/config/runtime-config.json`，保存在 `runtime-config` 命名卷中，IP 库目录则挂载到 `/app/data`。文件包含连接凭据，权限为 `0600`。已保存的连接配置优先于环境变量。需要恢复环境变量中的连接时，可在服务器上将配置文件移出原路径并重启应用。

“网站配置”中的统计时区决定报表日期边界。新建网站默认使用中国标准时间（`Asia/Shanghai`），可从分组预设及浏览器提供的其他 IANA 时区中选择。

## IP 库更新

打开“设置 → IP 库更新”，可立即下载 QQWry IPDB 标准版，也可设置每 24 小时、每 3 天或每 7 天更新，默认关闭定时更新。页面显示当前版本、最近检查结果和下次执行时间。文件通过 IPv4 与 IPv6 校验后自动生效。下载或验证失败时继续使用现有版本。

配置的 IP 库目录须允许应用创建和替换文件。Compose 将项目 `data/` 兼作更新目录。定时设置和最近更新结果保存在 `/app/config` 的配置卷中，容器重建后仍可读取。

## 接入网站

```html
<script async src="http://localhost:8080/assets/tracker.js"
  data-site-key="YOUR_SITE_PUBLIC_KEY"></script>
```

管理端采用站点列表 + 报表工作区的统计产品结构。登录后在“网站列表”查看每个站点的今日/昨日指标，通过“统计代码”获取可复制的异步接入代码，通过“网站配置”修改名称、域名和时区。采集端支持 `Forwarded`、`X-Forwarded-For`、`X-Real-IP`，默认取第一个合法公网地址；私网和无法定位的地址仍计入 IP/PV。统计不限制来源域名，站点公开密钥是采集凭据。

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

管理端报表调用 `/api/admin/v2/*`。旧的 `/api/admin/dashboard` 仅保留兼容，不作为新页面依赖。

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

为指定站点写入可重复生成、可清理的完整测试数据：

```bash
make test-data DEMO_SITE=1 DEMO_DAYS=35 DEMO_SESSIONS=720
```

大范围数据导入可通过 `-timeout` 延长生成器时限，例如：

```bash
GOSTAT_DB_DSN='gostat:gostat@tcp(127.0.0.1:13306)/gostat?parseTime=true&loc=UTC&charset=utf8mb4' \
  go run ./cmd/gostat-demo seed -site 1 -days 35 -sessions 720 -include-today=true -timeout=15m
```

查看、清理或重新生成：

```bash
make test-data-status DEMO_SITE=1
make test-data-clean DEMO_SITE=1
make test-data-reset DEMO_SITE=1
```

测试数据会覆盖指定站点名称、会话、页面浏览、离开事件、访客首次事实、日/小时聚合与维度数据，不会改动其他站点。默认覆盖截至当日的最近 `35` 个站点本地自然日，每天 `720` 个会话，`1` 次运行约产生 `35 × 720 = 25,200` 个会话和数万 PV；当日只生成到运行时刻。`make test-data` 适合当前本地库，执行前请确认 `DEMO_SITE` 指向测试站点；严禁对生产站点执行。

需要完全隔离的演示库时：

```bash
make demo-up
```

该命令启动 `demo-db`（宿主端口 `13307`）并在其中生成测试站点。登录账号为 `gostat` / `admin123`，清理容器和演示卷使用：

```bash
docker compose --env-file /dev/null -f deploy/docker-compose.yml --profile demo down -v
```

也可以直接使用命令：

```bash
GOSTAT_DB_DSN='gostat:gostat@tcp(127.0.0.1:13306)/gostat?parseTime=true&loc=UTC&charset=utf8mb4' \
  go run ./cmd/gostat-demo seed -site 1 -days 35 -sessions 720
GOSTAT_DB_DSN='gostat:gostat@tcp(127.0.0.1:13306)/gostat?parseTime=true&loc=UTC&charset=utf8mb4' \
  go run ./cmd/gostat-demo clean -site 1
```

新增 `-include-today=false` 可只生成截至昨日的完整自然日，适合需要稳定历史报表的回归测试。

## 目录

```text
cmd/gostat/             服务入口
internal/               采集、分析、存储、IPDB、API
migrations/             MariaDB 迁移
web/                    管理端界面与采集脚本，由 Go 直接嵌入
deploy/                 Docker Compose 与 Dockerfile
scripts/download-ipdb.sh
PROGRESS.md             实现进度表
```

## 已知边界

- `qqwry.ipdb` 约 40 MB，不纳入 Git；由脚本下载或部署挂载。
- 当前版本具备每日 1000 万 PV 的代码设计约束，但仍需在目标硬件上执行压测并写入 `docs/performance.md`。
- 报表是日/小时聚合，部分历史指标会明确标注估算状态。

生产部署、密钥、备份恢复、监控、站点生命周期和故障处理见 [docs/operations.md](docs/operations.md)，上线前检查见 [docs/production-readiness.md](docs/production-readiness.md)。
