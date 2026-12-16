# 宝塔 Linux 原生安装

生产环境使用宝塔管理的 Nginx、MariaDB 和 Redis，直接运行安装包中的 Go 程序。不需要 Docker、systemd、服务注册或安装脚本。解压后的目录就是应用目录；环境配置、运行配置、IP 库和可选日志都放在该目录内。本指南随安装包提供为 `INSTALL.md`。

## 准备环境

准备 Linux amd64（`x86_64`）或 arm64（`aarch64`）服务器，并在宝塔安装 Nginx、MariaDB 10.11 或更高版本、Redis 8。为统计程序创建独立的 `utf8mb4` 数据库和用户，不使用数据库 root 账号。账号需要该库的读写、建表、改表、索引及迁移所需的外键和触发器权限（`REFERENCES`、`TRIGGER`）。若服务器的二进制日志策略限制创建触发器，请由数据库管理员按部署策略执行迁移或配置所需权限，不要给应用账号授予全局超级权限。Redis 需开启适合队列用途的持久化并预留足够内存。

服务器需要 Bash、OpenSSL、`tar`、`gzip`、`sha256sum` 和 `curl`。建议用专用的低权限 Linux 用户运行程序。选择站点根目录以外的应用目录，确保运行用户可以写入该目录及其 `data/` 子目录；Nginx 需要能够读取配置片段。程序默认只监听 `127.0.0.1:18081`，公网访问由宝塔 Nginx 代理。

## 下载与解压

根据服务器架构上传对应安装包及校验文件。安装目录应位于网站公开目录之外。

| 服务器架构 | 安装包 |
| --- | --- |
| `x86_64` | `gostat-linux-amd64.tar.gz` |
| `aarch64` | `gostat-linux-arm64.tar.gz` |

在包和校验文件所在目录执行以下命令，以 amd64 为例：

```bash
package=gostat-linux-amd64
sha256sum -c "$package.tar.gz.sha256"
tar -xzf "$package.tar.gz"
cd "$package"
```

解压目录中包含 `gostat`、`gostat.env.example`、`nginx-gostat.conf`、`bind-legacy-admin.sql` 和本指南。**不需要运行安装脚本**；该目录就是程序运行目录。升级时也把新版程序文件解压覆盖到该目录，保留 `gostat.env` 和 `data/`。

## 配置程序

在解压目录中创建私有环境文件和本地数据目录：

```bash
cp gostat.env.example gostat.env
chmod 600 gostat.env
mkdir -p data
chmod 700 data
```

用编辑器打开当前目录的 `gostat.env`，按实际环境修改：

| 配置项 | 设置要求 |
| --- | --- |
| `GOSTAT_ADDR` | 保持 `127.0.0.1:18081`，不要直接监听公网网卡 |
| `GOSTAT_BASE_URL` | 改为真实 HTTPS 统计域名，例如 `https://stats.example.com` |
| `GOSTAT_DB_DSN` | 填写已创建的 MariaDB 地址、库名、用户名和密码，保留 `parseTime=true`、`loc=UTC`、`charset=utf8mb4` 等连接参数 |
| `GOSTAT_REDIS_ADDR`、`GOSTAT_REDIS_PASSWORD`、`GOSTAT_REDIS_DB` | 使用承载 gostat 采集与热聚合的 Redis 8，必须启用 AOF；设置 `maxmemory` 时必须是 `noeviction`，不要与允许淘汰的通用缓存共用实例 |
| `GOSTAT_REDIS_AGGREGATION` | 默认 `true`，采集热写和报表持久化模式 |
| `GOSTAT_REDIS_DETAIL_TTL` | Redis 会话/近期明细和最近搜索保留时间，默认 `24h` |
| `GOSTAT_REDIS_AGGREGATE_TTL` | Redis 热聚合快照保留时间，默认 `6h`，必须至少为 Flusher 间隔的 3 倍 |
| `GOSTAT_REDIS_DEDUPE_TTL` | 事件幂等去重键保留时间，默认 `1h` |
| `GOSTAT_REDIS_FLUSH_INTERVAL` | Redis 聚合批量覆盖 MariaDB 的间隔，默认 `1m` |
| `GOSTAT_ADMIN_USERNAME`、`GOSTAT_ADMIN_PASSWORD` | 首次启动前设置独立管理员用户名和密码。生产模式会拒绝默认密码 `admin123` |
| `GOSTAT_SESSION_SECRET` | 粘贴一条独立的 `openssl rand -hex 32` 输出 |
| `GOSTAT_IP_HMAC_SECRET` | 再执行一次 `openssl rand -hex 32`，粘贴另一条不同输出 |
| `GOSTAT_METRICS_TOKEN` | 第三次执行 `openssl rand -hex 32`，粘贴另一条不同输出；生产模式要求 64 位十六进制且不得与另外两把密钥相同 |
| `GOSTAT_RUNTIME_CONFIG_PATH` | 默认 `./data/runtime-config.json`，无需改动 |
| `GOSTAT_GEO_IPDB_PATH` | 默认 `./data/qqwry.ipdb`，无需改动 |

程序启动时自动读取当前应用目录的 `gostat.env`。文件每行使用 `KEY=VALUE`，支持空行、整行 `#` 注释、可选 `export` 前缀和成对的单双引号；不会执行 Shell 命令或变量展开。已存在的进程环境变量优先于文件配置，可通过 `GOSTAT_ENV_FILE=/其他路径/gostat.env` 指定其他文件。不要把真实凭据提交到 Git、放入网站公开目录或发送到日志中。程序写入 `data/runtime-config.json` 的 MariaDB/Redis/IP 库连接优先于环境文件，修改连接配置后需重启程序。

启用 `GOSTAT_TRUST_PROXY_HEADERS` 时必须同时配置 `GOSTAT_TRUSTED_PROXY_CIDRS`；直接运行且没有反向代理时应将该开关设为 `false`。

### Redis 持久化与内存上限

gostat 的 Stream、会话和当日热聚合是短期不可重算事实。生产 Redis 建议按容量设置内存上限，但必须禁止淘汰：

```conf
maxmemory 3221225472
requirepass <REDIS_PASSWORD>
maxclients 10000
maxmemory-policy noeviction
maxmemory-samples 10
```

`--production` 会校验 AOF 和最近写入状态；`maxmemory` 大于 0 而策略不是 `noeviction` 时拒绝启动。内存达到上限后应扩容或缩短可安全清理的保存周期，不能依赖淘汰恢复业务。`maxclients 10000` 还需要系统的文件描述符上限足够，否则实际连接数会被 `ulimit -n` 限制。

## 手动启动

在应用目录直接运行二进制即可。程序会自动读取当前目录的 `gostat.env`；以下方式在前台运行，可直接查看启动日志，按 `Ctrl+C` 会请求程序正常退出：

```bash
./gostat --production
```

`--production` 会在连接数据库前校验 HTTPS 统计域名、仅回环监听地址、带密码的数据库连接、可信代理 CIDR、首次管理员密码和独立密钥。默认管理员密码 `admin123`、缺少数据库密码或监听公网地址都会拒绝启动。启动后程序会运行数据库迁移并连接 Redis，再校验 AOF 与 `noeviction` 热数据保护。首次启动完成后，另开终端检查：

```bash
curl --fail --show-error http://127.0.0.1:18081/api/ready
```

需要在后台运行时，可在应用目录执行下列命令。日志和 PID 文件也位于应用目录；停止程序时向 PID 发送 `TERM` 信号。主机重启后需按同样方式手动启动，系统不会自动托管或拉起进程。

```bash
umask 077
nohup ./gostat --production > ./gostat.log 2>&1 < /dev/null &
echo $! > ./gostat.pid
```

```bash
kill -TERM "$(cat ./gostat.pid)"
```

若启动失败，检查当前终端输出或当前目录的 `gostat.log`，确认当前目录存在可读的 `gostat.env`、文件格式正确，并确认运行用户可读写应用目录和 `data/`。日志、监控标签和追踪脚本不得包含原始 IP、完整 UA 或访客 ID。

## 配置宝塔 Nginx

1. 在宝塔创建统计域名站点并配置 HTTPS 证书。添加反向代理，目标为 `http://127.0.0.1:18081`。
2. 打开 HTTPS `server { ... }` 配置，在该层用 include 引入安装包中的 Nginx 片段。将示例路径替换为应用目录的实际绝对路径：

   ```nginx
   include /你的实际应用目录/nginx-gostat.conf;
   ```

   可在应用目录运行 `pwd -P` 查询绝对路径。不要把 `gostat.env` 或 `data/` 放进站点 Web 根目录。
3. 确认同一 `server` 中没有冲突的 `location /`、静态资源正则或重复访问日志设置，保留宝塔 SSL 和 ACME 验证规则。随包 Nginx 配置会关闭访问日志、将请求代理到本机，并拒绝公网访问 `/metrics`。
4. 用宝塔检查并重载 Nginx。访问 HTTPS 登录页，确认统计界面、`/assets/tracker.js` 和 `/api/ready` 正常。公网 `/metrics` 应返回 403；监控程序在本机通过 Bearer Token 读取。

示例代理面向访客直连 Nginx，会清理访客提供的转发头并写入 TCP 对端地址。若前面还有 CDN，需先在宝塔 Nginx 配置受信任的 CDN 网段和真实客户端地址解析，再将核验后的地址交给 gostat；不可直接信任任意客户端传入的转发头。

## IP 库与站点

首次登录后，在“设置 → IP 库更新”执行在线更新；可设置关闭、每 24 小时、每 3 天或每 7 天定时更新，默认关闭。默认文件位于当前应用目录 `data/qqwry.ipdb`，校验成功后热加载。缺少 IP 库时仍可运行，但公网地域显示为未知。

在“网站列表”创建网站并选择时区，然后复制统计代码接入目标站点。所有访问来源域名均可统计，不需要配置域名白名单。

“设置 → 后台登录入口”可设置自定义根路径，例如后缀 `xionger549` 对应 `/xionger549`。保存后旧 `/login` 会返回 404；其他后台页面未登录时也返回 404，不会重定向并暴露私密后缀。留空可恢复默认地址。该功能只减少自动扫描，不能替代强密码、登录限流和 HTTPS。

## 升级

手动停止程序。校验新版压缩包后，在应用目录执行：

```bash
tar -xzf /存放新版安装包的路径/gostat-linux-amd64.tar.gz --strip-components=1 -C .
```

arm64 包名相应替换。压缩包不包含 `gostat.env` 和 `data/`，因此它们会保留。重新按“手动启动”步骤运行，并确认 `/api/ready` 返回就绪。程序回退时停止程序，用旧二进制覆盖当前程序文件即可。

首次升级到包含迁移 `023_report_window` 的版本，启动时会自动为现有页面浏览和会话数据建立报表索引。明细量较大时，预留维护时间和数据库磁盘空间。迁移超时默认 30 分钟，可在应用目录的 `gostat.env` 中通过 `GOSTAT_MIGRATION_TIMEOUT` 调整，例如 `2h`。迁移中断后重新启动可继续执行。旧程序可以与新增索引共存。

升级到含 `024` 至 `026` 的版本前，应停止所有旧版采集写入进程。新程序自动建蜘蛛摘要、为页面明细建立游标索引、给小时汇总增加会话字段，并安装用于网站列表的计数触发器。**已有站点不需要手动导入 SQL、重录统计数据或清空 Redis**。建索引会产生磁盘读写，并可能等待已有事务；大库建议在低峰期升级。

就绪后后台分批处理历史数据，重启可继续。首次打开有大量历史记录的蜘蛛报表会显示“正在汇总”，无需反复手动刷新；后续若有积压，页面优先显示已汇总结果并标注时间。概况卡中尚无法核实的跳出率、平均时长显示为缺失值，其他指标照常显示。Redis 聚合模式会在后台持续核对最近两天的小时会话质量，并周期重试启动时未完成的 Redis 卡片快照；数据量大时需要多轮完成。网站列表会从当天已有身份记录建立计数；回填完成前仍使用原有的精确核对。

升级到含迁移 `027` 至 `029` 的分区表版本时，程序会把明细事实按站点拆成 32 个哈希分区，并把日/小时汇总、身份去重、维度身份、IP sketch 和蜘蛛时间摘要改为每天一个 `RANGE COLUMNS` 分区。最终结构不再使用站点子分区，程序会提前生成未来 32 天。该迁移会重建 `page_views`、`sessions`、`page_leave_events`、访客/IP 维度和九个时间桶表，耗时取决于现有数据量。发布前必须：

- 停止所有旧版应用和采集消费者，避免分区重建期间继续写入。
- 在低峰维护窗口执行，并将 `GOSTAT_MIGRATION_TIMEOUT` 调整为预计时间的 2 倍以上，例如 `4h`。
- 在 MariaDB 所在磁盘预留至少最大待重建表当前体积的 1.5 至 2 倍空间，并确认数据库账号具备 `ALTER`、`CREATE`、`INDEX` 和触发器等迁移权限。
- 迁移完成并看到 `/api/ready` 返回就绪后，再启动唯一的新版本写入进程。

新版本会在启动时和每天检查一次未来日期，并自动补齐至少未来 32 个自然日。如果数据库曾在过渡版本中建立月分区，`029` 会读取每张时间表实际最早日期并自动重建为日分区。迁移器在 `027` 与 `029` 同批执行时会跳过年月分区这一中间步骤，避免全新库或首次升级时重复重建。它不会自动删除分区；保存周期和站点清空仍按批次删除数据，以保证 UV/IP 身份覆盖和站点清空状态正确。**现有站点仍不需要手工导入 SQL、重录统计数据或清空 Redis**。如果迁移被中断，先查看当前 MariaDB 进程和磁盘余量，保留原数据库，再重新启动新程序继续升级；不要在迁移未完成时启动旧写入进程。

升级到含迁移 `032` 和 `033` 的 Redis 热聚合版本时，会新增 `metric_hll_days`、`ip_daily` 和每日估算列，并按日分区。升级前必须停止旧版采集进程，确认 Redis AOF 已开启且回放正常，再启动一个使用 `GOSTAT_REDIS_AGGREGATION=true` 的新进程。旧版 MariaDB 明细表保留用于历史兼容和清理，但新采集不再写入逐 PV 行。启动后等待至少一个 `GOSTAT_REDIS_FLUSH_INTERVAL`，检查 `/api/ready`、Redis Stream 长度、Flusher 日志和报表聚合是否有值。

迁移 `034` 和 `035` 在原有蜘蛛日摘要表中添加快照检查点和去重进度。升级时同样先停止旧进程；新程序启动会自动执行迁移，无需手工导入 SQL 或清空 Redis。已有抓取次数仍可查；仅有次数、没有去重依据的历史记录不会被补成精确页面数或 IP 数。

不要混跑新旧版本的采集进程。若回退到不维护概况小时摘要的旧二进制并恢复了采集，再升回新版前应先停止写入，请数据库管理员将受旧写入影响的会话开始小时标记为未核验（`hourly_metrics.card_sessions=NULL`），让新版按明细重新核对。不要删除会话或小时汇总。

## 生产容量

千万 PV/日是目标部署需通过压测验证的容量目标，不代表仅凭安装包即可保证。正式切流前至少确认：

- 校验安装包和 `.sha256`，验证升级保留 `gostat.env`、`data/` 和运行账号。
- 实际 HTTPS 域名、Secure Cookie、独立首次密码和三把不同密钥已配置。
- 宝塔 SSL/ACME、Nginx 反代、静态资源、追踪脚本和 `/api/ready` 正常。
- 公网 `/metrics` 返回 `403`，仅本机持监控令牌可以抓取。
- 目标硬件完成 24 小时千万 PV、15 分钟十倍突发、Redis 重连、消费者重启、积压回填和清理并发测试。
- 记录 CPU、内存、磁盘、MariaDB、Redis、P95/P99、死信、恢复时间和容量余量。
