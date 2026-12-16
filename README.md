# gostat

gostat 是一个面向网站的自托管访问统计系统，使用 Go、MariaDB 10.11+、Redis 8 和 QQWry IPDB 标准版。核心指标统一为 PV、UV、IP 和访问次数，支持 IPv4/IPv6、实时访客、来源分析、页面与域名分析、页面热度、新老访客、忠诚度、活跃度、终端与地域分析、蜘蛛抓取统计、全局数据保存周期和千万级 PV 容量设计。

## 文档

| 文档 | 用途 |
| --- | --- |
| [宝塔原生安装](docs/baota-install.md) | 生产包下载、配置、启动和 Nginx 接入 |
| [生产运维](docs/operations.md) | 升级、运行配置、监控、故障处理和上线验收 |
| [性能与容量](docs/performance.md) | 压测方法、已有证据和生产容量验收条件 |
| [开发进度](PROGRESS.md) | 当前完成度、近期验证和待办 |
| [工程约束](AGENTS.md) | Agent 与开发者必须遵守的数据、接口和验证规范 |

生产安装包中的 `INSTALL.md` 就是安装指南副本，可脱离源码仓库完成部署。

## 生产安装

生产环境使用宝塔 Nginx、MariaDB 和 Redis 8，直接运行 Linux 原生二进制。无需 Docker、systemd、PHP 或 Node.js。

1. 下载 `gostat-linux-amd64.tar.gz` 或 `gostat-linux-arm64.tar.gz` 及 `.sha256`，校验后解压。
2. 复制 `gostat.env.example` 为 `gostat.env`，设置权限 `0600`，填写数据库、Redis、HTTPS 域名和三把独立密钥。
3. 在应用目录执行 `./gostat --production`。程序自动读取 `gostat.env`、执行数据库迁移并监听 `127.0.0.1:18081`。

MySQL/MariaDB 需要预先创建空数据库和专用用户；表结构与初始管理员由程序自动创建。全新安装不需要手工导入 `migrations/*.sql`。

生产模式会拒绝公网监听、默认管理员密码 `admin123`、空数据库密码、未配置可信 CIDR 的代理头信任以及不安全的示例密钥。Redis 热聚合模式还要求 AOF 正常；设置 `maxmemory` 时必须使用 `noeviction`，避免采集事件、会话或当日热聚合被淘汰。

完整步骤见[宝塔原生安装](docs/baota-install.md)。

## 开发环境

```bash
cp .env.example .env
sh scripts/download-ipdb.sh data/qqwry.ipdb
docker compose --env-file .env -f deploy/docker-compose.yml up -d --build
```

管理端地址：<http://localhost:8080>。Compose 默认只绑定本机端口：应用 `8080`、MariaDB `13306`，Redis 仅通过 Compose 内网访问。
开发镜像构建默认使用 `https://goproxy.cn,direct` 下载 Go 模块，可在 `.env` 中设置 `GOPROXY` 覆盖。

本地直接运行源码：

```bash
docker compose --env-file .env -f deploy/docker-compose.yml -f deploy/docker-compose.local.yml up -d db redis
cp .env.example gostat.env
# 将数据库地址改为 127.0.0.1:13306，Redis 地址改为 127.0.0.1:16379，并填写密钥。
go run ./cmd/gostat
```

## 使用概览

- 网站列表显示各站今日、昨日流量及全站今日汇总，大列表优先显示首屏数字。采集请求只访问 Redis，消费者在 Redis 写入小时/维度/IP 热聚合，后台 Flusher 每 `GOSTAT_REDIS_FLUSH_INTERVAL` 覆盖 MariaDB 聚合。站点可查看统计代码、设置时区或重置密钥。
- 报表包含网站概况、趋势与对比、实时访客、访问明细、来源、受访、终端、地域、新老访客、忠诚度、活跃度、IP 明细和蜘蛛统计。
- 搜索词只取自已识别搜索入口的来路参数，包括移动百度、搜狗、神马和夸克。只有搜索引擎域名、没有搜索词的访问仍计入「搜索引擎」，不进入「搜索词」或「最近搜索」。浏览器未提供或旧版脚本已丢弃的词无法补回。
- 实时访客和最近访问明细从 Redis 读取，可展开查看完整 UA、会话页数、入口页和完整规范化 IP；默认明细 `GOSTAT_REDIS_DETAIL_TTL=24h`，超过后不再承诺逐会话回查。聚合快照和事件去重可分别通过 `GOSTAT_REDIS_AGGREGATE_TTL`、`GOSTAT_REDIS_DEDUPE_TTL` 控制。
- 顶栏“设置”管理 MariaDB 历史聚合保留周期、Redis 热聚合参数与 AOF 状态、后台登录入口、账号安全、实时运行状态、可编辑限流、数据库、Redis 和 IP 库连接。
- 网站设置支持清空统计数据；站点和统计数据删除均为永久删除，不保留软删除记录。
- 统计代码异步加载，支持 `Forwarded`、`X-Forwarded-For`、`X-Real-IP`，不限制统计来源域名。
- UV 按匿名访客 ID 去重，独立 IP 按网络出口地址去重；跨日唯一数在 Redis 明细周期内使用 HLL 合并，历史回退使用每日估算并标记 `estimated`。
- 蜘蛛/爬虫与真实流量隔离，只进入蜘蛛统计，不计入 PV、UV、IP、访问次数或访客事实。

## 测试数据

```bash
make demo-up
make test-data DEMO_SITE=1 DEMO_DAYS=35 DEMO_SESSIONS=720
make test-data-status DEMO_SITE=1
make test-data-clean DEMO_SITE=1
make demo-down
```

演示库默认使用 `gostat_demo`，账号为 `gostat / admin123`。

## 验证

```bash
make test
make test-race
make vet
node --test scripts/frontend.test.cjs
make integration
make package-native GOARCH=amd64
make package-native GOARCH=arm64
```

`make integration` 使用 MariaDB 10.11 和 Redis 8。原生包验证见 `scripts/native-install.test.sh`。

## 目录

```text
cmd/gostat/             服务入口
cmd/gostat-demo/        测试数据工具
internal/              采集、分析、存储、IPDB、API
migrations/            MariaDB 迁移
web/                   管理端与追踪脚本
deploy/                宝塔资源及开发 Compose
docs/                  安装、运维和性能文档
scripts/               下载、测试和原生打包工具
PROGRESS.md            开发进度
```

## 边界

- “千万级 PV”是必须通过目标硬件压测证明的验收目标，当前不能仅凭设计约束宣称已达到。
- `qqwry.ipdb` 约 40 MB，不进入 Git；缺库时程序可运行，但公网地域显示为未知。
- 生产交付不包含备份或恢复流程。升级只替换程序文件并保留 `gostat.env` 与 `data/`。
