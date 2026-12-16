# gostat 生产运维

gostat 生产环境由宝塔 Nginx、MariaDB、Redis 8 和手工运行的 `gostat` 进程组成。安装与首次启动见[宝塔原生安装](baota-install.md)；本手册覆盖升级、配置、监控、故障处理和上线验收。

## 启动与升级

在应用目录直接运行：

```bash
./gostat --production
```

后台运行：

```bash
umask 077
nohup ./gostat --production > ./gostat.log 2>&1 < /dev/null &
echo $! > ./gostat.pid
```

停止：

```bash
kill -TERM "$(cat ./gostat.pid)"
```

升级前暂停新采集并确认 Redis 积压与 pending 已排空。停止旧实例后，将新包解压覆盖到当前目录，保留 `gostat.env` 和 `data/`，再启动并检查：

```bash
curl --fail --show-error http://127.0.0.1:18081/api/ready
```

程序回退只替换旧二进制，不执行数据库、Redis、配置或 `data/` 恢复。数据库迁移随程序启动执行，`GOSTAT_MIGRATION_TIMEOUT` 默认 `30m`。

## 旧库管理员

旧库没有 `deployment_admin_user_id` 时，先使用数据库维护账户核实用户 ID：

```sql
SET @gostat_admin_id = <已核验的用户ID>;
SOURCE /你的实际应用目录/bind-legacy-admin.sql;
SELECT setting_value FROM app_settings WHERE setting_key='deployment_admin_user_id';
```

绑定后用管理员账号验证保存周期、连接配置、IP 库更新和普通账号站点权限。

## 运行配置

网站列表、精简网站概况，以及趋势、来源、受访、访客分布和蜘蛛等聚合报表自动使用部署已有的 Redis，无需另配开关或修改追踪代码。实时访客、访问明细、最近搜索、完整 IP 明细、导出和设置不复用报表快照；IP、关键词、入口路径或游标筛选也直接回源。完整 IP、会话和 User-Agent 不进入此缓存。

每次返回快照前会核验站点权限，快照距统计截止时间最多 30 秒。同一进程内同时打开相同概况或聚合报表时，共用一次回源。快照使用满 20 秒后再次命中，会优先返回有效结果，再后台尝试刷新。每个进程同时最多刷新两份，成功后 `updated_at` 切换为新结果的统计截止时间。网站列表按批次读取，各行共用同一截止时间。

在浏览器网络面板查看响应头 `X-Gostat-Cache`。其中 `hit` 表示命中，`miss` 表示本次回源，`bypass` 表示直接查询。每种已注册报表每站最多两个查询槽位，另有一个列表槽位和四个精简概况槽位。单条上限 128 KiB。Redis 快照读取超时会转查 MariaDB。管理接口返回 `Cache-Control: no-store`，较大的报表可按浏览器支持使用 gzip。排查慢请求时，可分别记录接口等待、下载和页面绘制耗时。

- 程序自动读取当前目录的 `gostat.env`；进程环境变量优先，可用 `GOSTAT_ENV_FILE` 指定其他文件。
- “设置 → 连接配置”将 MariaDB、Redis 和 QQWry IPDB 保存到 `data/runtime-config.json`，权限为 `0600`，重启后生效。
- “设置 → 后台登录入口”可把登录页改为根路径 `/<后缀>`，例如 `/xionger549`；留空恢复 `/login`。修改立即生效，旧地址返回 404。其他后台页面未登录时统一返回 404，不跳转或公开登录后缀；该入口用于减少自动扫描，不能替代密码、登录限流和 HTTPS。
- 忘记自定义登录地址时，可在 MariaDB 执行 `DELETE FROM app_settings WHERE setting_key='admin_login_suffix';`，随后使用 `/login`，无需重启程序。
- “设置 → 系统运行与限额”展示本分钟限流通过/拒绝数、活跃身份、单身份峰值、Redis 队列长度、pending、近 30 天失败事件和最老事件。
- Redis 只保存采集主队列、重试、死信和短期状态，历史统计以 MariaDB 为准。队列为空时 `gostat:events` 与 `{gostat:events}:dead` 两个 Stream 键仍会保留，长度为 0 属于正常状态，不应手工删除。
- 采集、采集跨站、登录、查询和导出限额可在后台修改，保存后当前进程立即生效并写入 `app_settings`；重启后继续沿用。
- 需要重新使用 `gostat.env` 的连接时，将 `runtime-config.json` 移出 `data/` 后重启。
- IP 库可立即更新，也可设置每 24 小时、每 3 天或每 7 天更新。失败时保留旧库；缺库时公网地域显示 `unknown`。
- 新建网站使用 IANA 时区，默认 `Asia/Shanghai`。报表日期边界按站点时区计算。

## 密钥与代理

- `GOSTAT_SESSION_SECRET`、`GOSTAT_IP_HMAC_SECRET` 和 `GOSTAT_METRICS_TOKEN` 必须使用三个不同的随机值；生产模式要求监控令牌为 `openssl rand -hex 32` 的 64 位十六进制输出。
- 两把应用密钥至少 32 个字符，升级后继续沿用。IP HMAC 密钥变更会影响跨周期 IP 去重。
- 宝塔 Nginx 终止 HTTPS，应用仅监听 `127.0.0.1:18081`；公网拒绝 `/metrics`。
- 生产启动会拒绝公网监听地址、空数据库密码、可信代理头未配置 CIDR 以及默认管理员密码。
- 统计 IP 直接读取 `Forwarded`、`X-Forwarded-For`、`X-Real-IP`，适配 CDN/反向代理；宝塔 Nginx 必须覆盖并清洗客户端自带的同名头。限流防伪造单独使用受信代理 CIDR。
- 只有直接对端命中 `GOSTAT_TRUSTED_PROXY_CIDRS` 时才读取代理链。接入 CDN 时必须限制回源网段并清洗客户端自带头。
- 默认每副本每分钟限额：登录 20 次、采集每 IP/站点 600 次、查询 240 次、导出 12 次。

## 站点与数据

- 网站支持修改名称、域名和统计时区，也可重置统计密钥、清空统计数据或删除网站。
- 在「网站设置」选择「重置密钥」，核对网站名称和域名后确认。旧统计代码立即失效，历史数据保留。复制弹出的新统计代码，替换网站各页面上的旧代码后即可继续采集。
- 清空数据会保留网站配置、成员、统计密钥、事件定义和报表收藏，仅删除统计数据；执行期间暂停采集，完成后自动恢复。
- 在网站列表或「网站设置」选择删除，核对目标网站后点击「永久删除」。系统立即移除网站配置、统计密钥和成员关系，后台将分批永久清除全部统计数据。
- 清空和删除均使用站点数据代次隔离清空前已排队的采集事件，旧事件不会重新写回。
- 新密码的 UTF-8 长度为 8 至 72 字节，修改后现有登录会话失效。
- 全局保存周期统一管理原始事件、明细、聚合、IP 指纹和访客首次事实。
- 缩短周期会永久删除超期数据；延长周期不会恢复已删除数据。
- 清理任务状态可通过 `GET /api/admin/global-settings` 和 `GET /api/admin/retention-jobs/{id}` 查询。

## 监控

- 存活检查：`GET /api/health`，只判断进程能否处理 HTTP，不访问 MariaDB 或 Redis
- 就绪检查：`GET /api/ready`
- Prometheus：本机请求 `GET /metrics`，携带 `Authorization: Bearer <GOSTAT_METRICS_TOKEN>`。
- `gostat_stream_len` 和 `gostat_stream_oldest_age_seconds` 用于判断消费是否跟得上采集。
- `gostat_stream_dead` 大于 0 时检查死信流 `{gostat:events}:dead`。
- MariaDB 或 Redis 读取失败时 `/metrics` 返回 `503`，应单独监控抓取失败。
- 每个 HTTP 响应包含 `X-Request-ID`，JSON 错误中的 `request_id` 与之相同，可用于关联日志和异常堆栈。

## 故障处理

- 未就绪时检查终端或 `gostat.log`，确认 `gostat.env`、MariaDB、Redis、运行权限和端口。
- Redis 不可用时采集返回 `503`，不会同步降级写 MariaDB。
- Redis 淘汰单个站点配置后，采集进程只在共享版本标记与本地副本一致时继续接收。配置和标记同时丢失时等待后台刷新目录（正常每 5 分钟），不启用未核实或已重置的密钥。
- 主流满 200 万条时拒绝新采集；事件连续处理 5 次仍失败后进入死信，死信满 10 万条时保留在 pending 等待恢复。
- 死信默认保留 30 天，消费器启动后立即清理过期记录，并每小时检查一次。“设置 → 系统运行与限额”中的失败事件表示该窗口内仍保留的死信数量，不表示当前队列仍有同样多的错误；清理失败不会阻断采集，并按分钟退避重试。新死信带 `_error_code`：`page_view_missing` 表示离开事件找不到页面浏览，`processing_timeout` 表示处理超时，`processing_failed` 表示其他安全化后的处理失败。
- 已识别机器人的 `page_leave` 不进入采集队列；升级前已入队的机器人离开事件会被直接确认，启动时还会定向清理 `event_name=page_leave`、`is_robot=true`、`_error_code=page_view_missing` 的历史死信。其他真实访客离开事件和其他失败原因不受影响。
- 只读检查最近死信：`redis-cli XREVRANGE '{gostat:events}:dead' + - COUNT 20`。死信可能包含站点业务字段，不要输出到公开日志；重新投递前必须先确认原因和修复状态。
- `appendfsync everysec` 下，HTTP `204` 只表示 Redis 接收事件，断电可能丢失尚未刷盘的数据。
- gostat 的 Redis 保存采集 Stream、会话和当日热聚合，设置 `maxmemory` 时生产启动只接受 `noeviction`。不要与使用 `allkeys-lfu` 的通用缓存共用实例；即使 Flusher 会跳过缺失热 Key，也无法恢复已被淘汰的事件。
- 排查淘汰风险：`redis-cli INFO memory`、`redis-cli INFO stats | grep evicted_keys`、`redis-cli XLEN gostat:events`。如果 `evicted_keys` 持续增长，应增加内存、缩短 Redis 明细周期或拆分关键队列与报表缓存，不要手工删除 Stream。
- 趋势图中断不等于零流量。日汇总来自 MariaDB，尚未落库的日期可从 Redis 热聚合补入，同一天不会算两次。只有日汇总、没有小时记录时，可在趋势页切换为“按天”；比较周期缺数据时不计算变化率。
- 新老访客以网站时区的所选周期为准。例如某人周一首次到访、周二再次到访，只看周二算老访客，查看整周仍算新访客。旧统计只有流量汇总、缺少可靠首次来访或周期去重依据时，仍可查看流量；访客分类显示覆盖不足，可查看能核实的单日人数，不累加代替全周期结果。延长 Redis 保存期不能恢复已过期的明细。
- 实时访客、访问明细和最近搜索读取有界的近期会话记录。报表定位不到指定页时保留当前页，可继续逐页浏览或缩小筛选范围。响应慢时检查 readiness、慢查询、日期范围、Redis 内存和 Stream 积压。
- 蜘蛛报表使用 MariaDB 日摘要和未落库的 Redis 增量。实时部分暂不可读时仍能查看已落库的抓取次数和时间；缺少页面或 IP 去重依据时，对应指标显示为“—”，不累加每日唯一数冒充跨日精确值。见[蜘蛛快照的升级、上限与口径](spider-snapshots.md)。
- IP 地址明细以站点时区的自然日执行保存策略，不等待后台清理才隐藏过期数据。历史会话不返回地址；实时会话按最后观测该地址的页面浏览时间判断，离开事件不会延长可见期限。
- Redis 热聚合模式必须开启 AOF，设置 `maxmemory` 时还必须使用 `noeviction`；MariaDB Flusher 每 `GOSTAT_REDIS_FLUSH_INTERVAL` 覆盖聚合，失败时保留脏索引重试，不要手工清空 Redis 来“修复”报表。
- Redis 明细默认保留 `24h`，热聚合快照默认 `6h`，事件去重默认 `1h`。缩短 `GOSTAT_REDIS_DETAIL_TTL` 会减少会话和搜索索引占用，但会缩短访问明细和最近搜索的可回查窗口；修改 `GOSTAT_REDIS_AGGREGATE_TTL` 时必须保证它至少覆盖 Flusher 间隔的 3 倍。
- 升级或修改 TTL 后重启程序，启动任务会用 `SCAN` 分批把已有 `gostat:*` Key 收敛到新 TTL；旧的 `visitor` Hash 会迁移为 `visitor-first` 字符串后删除。Redis 不会自动回溯修改旧 Key，因此不能只改环境变量而不重启。
- 数据库迁移使用 `GET_LOCK('gostat_schema_migrations')` 防止多实例并发执行，日分区补建使用 `GET_LOCK('gostat_partition_maintenance')`。运行日志出现分区检查告警时，`pMAXVALUE` 仍会接住写入；恢复数据库权限或锁等待后，每日任务会继续补建。

## 上线验收

首次切流前必须全部确认：

- [ ] 校验安装包和 `.sha256`，验证升级保留 `gostat.env`、`data/` 和运行账号。
- [ ] 配置实际 HTTPS 域名、Secure Cookie、独立首次密码和三把不同密钥。
- [ ] 验证宝塔 SSL/ACME、Nginx 唯一 `location /`、`access_log off`、静态资源、追踪脚本和 `/api/ready`。
- [ ] 验证公网 `/metrics` 返回 `403`，本机令牌可以抓取。
- [ ] 配置数据库和 Redis 网络边界、持久化、告警、日志轮转及进程存活检查。
- [ ] 验证 IP 库更新、站点创建、统计代码、真实页面访问和报表数据。
- [ ] 查询 `information_schema.PARTITIONS`，确认未来 32 天日分区存在，时间表使用 `RANGE COLUMNS` 且没有站点子分区，`page_views` 和 `sessions` 为 32 个站点哈希分区，`pMAXVALUE` 没有异常积压。

正式切流还需要完成：

- [ ] 24 小时持续接收并核对至少 1,000 万 PV 及对应离开事件。
- [ ] 15 分钟约 1,158 PV/s 突发，覆盖 Redis 重连、消费者重启、MariaDB 变慢、回填与保留任务并发。
- [ ] 验证真实数据量下迁移、7/30/366 天报表、慢 SQL、磁盘峰值和队列容量余量。
- [ ] 记录目标硬件 CPU、内存、Redis、MariaDB、P95/P99、死信和恢复时间。

容量命令和证据格式见[性能与容量](performance.md)。
