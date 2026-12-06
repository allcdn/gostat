# gostat 生产运维手册

生产使用宝塔 Linux 原生包，不依赖 Docker、systemd 或安装脚本。解压目录就是应用目录；环境配置和运行数据默认保存在该目录及其 `data/` 中。首次配置、手动启动、站点接入可按[宝塔安装指南](baota-install.md)操作，同一份指南在安装包内名为 `INSTALL.md`。

## 手动运行与升级

程序由管理员在应用目录直接运行 `./gostat --production`，启动时自动读取当前目录的 `gostat.env`；详细命令见[宝塔安装指南](baota-install.md#手动启动)。已存在的进程环境变量优先于文件，文件不存在时仍可使用纯环境变量启动。建议使用有权读写应用目录及 `data/` 的低权限 Linux 用户。前台进程可用 `Ctrl+C` 正常停止；后台进程按启动时记录的 PID 发送 `TERM`。主机重启后需要管理员手动启动，不提供自动服务托管。

首次启动前填写数据库与 Redis 连接，将 `GOSTAT_BASE_URL` 改为实际 HTTPS 域名并启用 `GOSTAT_SECURE_COOKIES=true`。`--production` 会在连接数据库前拒绝示例域名、数据库示例密码或相同的会话密钥和 IP 指纹密钥。默认用户名且引导密码留空时，空库仍会创建 `gostat / admin123`；生产管理员应预先配置独立的 `GOSTAT_ADMIN_PASSWORD`。已有账号沿用库中密码，可在账号设置改密。首次登录成功后可关闭 `GOSTAT_ADMIN_BOOTSTRAP_ENABLED`、清空引导密码并手动重启程序。

1. **准备。** 保留旧二进制和安装包。校验新包并预演迁移 015 至 017，记录 `page_views` 新索引和 `ip_sketches` 主键重建耗时、锁等待及磁盘峰值。迁移随二进制在启动时执行，`GOSTAT_MIGRATION_TIMEOUT` 默认为 `30m`。
2. **停止并升级。** 在维护窗口暂停新采集并确认积压与 pending 已排空，然后手动停止所有旧实例。将新包解压覆盖到现有应用目录，保留 `gostat.env` 和 `data/`。多实例部署先全部停止，由一个新实例执行迁移。
3. **启动与核验。** 在应用目录按[手动启动](baota-install.md#手动启动)步骤运行，访问 `http://127.0.0.1:18081/api/ready`。就绪后核验 HTTPS 登录、站点报表、脚本和队列，再恢复流量。旧日汇总缺少跨日访客身份时，相关区间仍会显示部分覆盖或估算。

如需回退程序版本，停止所有实例后，用旧二进制覆盖当前程序文件；不执行数据库、Redis、配置或 `data/` 的恢复。

### 旧库管理员

若旧库没有 `deployment_admin_user_id`，使用数据库维护账户连接实际业务库，核对 `SELECT id,username FROM users` 和运维身份。在同一连接将下例占位符替换为核实的整数 ID，再执行随包 SQL。脚本只创建缺失的绑定。随后以该账号登录验证“设置”中的保存周期、连接配置和 IP 库更新，并验证普通账号的站点权限。

```sql
SET @gostat_admin_id = <已核验的用户ID>;
SOURCE /你的实际应用目录/bind-legacy-admin.sql
SELECT setting_value FROM app_settings WHERE setting_key='deployment_admin_user_id';
```

## 运行配置

“设置 → 连接配置”将已验证的 MariaDB、Redis 和 QQWry IPDB 设置写入应用目录的 `./data/runtime-config.json`（`0600`）。保存值优先于 `gostat.env`，手动重启程序后生效。切换数据库或 Redis 前先迁移实际业务库和待消费队列。需要回到环境文件中的连接时，将该 JSON 文件移出 `data/`，再重启程序。

可在“设置 → IP 库更新”点击“立即更新”，也可设置每 24 小时、每 3 天或每 7 天更新，默认关闭。缺库时仍可登录，公网地域暂记为 `unknown`。更新作用于实际配置的路径（默认 `./data/qqwry.ipdb`），校验后原子替换并热加载。状态文件为 `GOSTAT_RUNTIME_CONFIG_PATH` 加 `.ipdb-update.json` 后缀。每个实例管理自己的更新周期，从本次检查完成时起计时。

## 密钥与代理

- 首次安装生成独立的 `GOSTAT_SESSION_SECRET`、`GOSTAT_IP_HMAC_SECRET` 和 `GOSTAT_METRICS_TOKEN`。两把应用密钥至少 32 个随机字符，升级后继续沿用。更换 IP HMAC 密钥会影响跨周期 IP 去重。
- 新宝塔项目从“网站 → 反向代理 → 添加反向代理项目”进入，目标为 `http://127.0.0.1:18081`。新项目或已有站点在“设置 → 配置文件”的 HTTPS `server` 层用 `include /你的实际应用目录/nginx-gostat.conf;` 替换默认 `location /`，移除同级原有的 `access_log` 行及冲突的静态正则，保留 SSL 与 ACME。示例自带根路径、`access_log off;` 及拒绝公网 `/metrics` 的规则。
- IP 统计兼容 `Forwarded`、`X-Forwarded-For`、`X-Real-IP`，依次解析，最后回退到 TCP。公网入口应清除客户端自带的转发头并写入核验后的值。
- 示例面向访客直连 Nginx，应用只监听 `127.0.0.1:18081`。接入 CDN 时需按服务商回源网段限制源站，并在 Nginx 单独配置受信的真实客户端地址头。登录与采集限流只有在 `GOSTAT_TRUST_PROXY_HEADERS` 启用且直接对端命中 `GOSTAT_TRUSTED_PROXY_CIDRS` 时才从右向左读取 XFF 链，其余情况按 TCP 对端限流。
- 每个副本默认每分钟限额为登录 20 次、采集每 IP/站点 600 次、管理查询每账号 240 次、导出每账号 12 次。未提供已核验客户端地址的私网或回环网关共享单独的采集预算，`GOSTAT_COLLECT_PEER_RATE_PER_MINUTE` 默认为 240000。多副本的全局配额应由入口统一执行。
- 采集预检请求会返回 CORS 响应，不限制统计网站的来源域名；站点域名只用于展示和配置。

## 站点运营

- 网站配置支持改名、修改主域名、修改时区、轮换追踪密钥和软删除。
- 轮换密钥会使旧脚本立即失效，必须同步更新网站脚本。
- 删除站点是软删除，停止新采集。到期清理仍扫描已删除站点。配置为不自动过期的聚合和首次事实会保留。对需要永久擦除的站点或身份，须另外核验数据库和 Redis 的清理范围。当前版本没有端到端永久擦除工具。
- 新密码的 UTF-8 长度须为 12 至 72 字节。修改后所有现有登录会话失效，需要重新登录。

## 数据保存周期

- 顶栏“设置”统一管理所有网站的原始事件、明细、聚合、IP 指纹和访客首次事实保存周期。
- 缩短周期会永久删除数据；延长周期不会恢复数据。
- 保存时配置与清理任务在同一事务提交。管理员可通过 `GET /api/admin/global-settings` 的 `config_version` 找到最近任务，用 `GET /api/admin/retention-jobs/{id}` 查看状态。零表示尚未保存策略。
- 工作进程每 5 秒检查排程。`scheduled` 表示等待领取，`running` 表示已开始，`complete` 表示本次清理完成。新策略会把旧任务标记为 `superseded`。中断后继续执行已提交批次以外的工作。`deleted_rows` 累计已处理行数，包括归档时擦除地址的更新。
- `failed` 记录失败结果。排除故障后，后台在下次维护中按当前策略重试。正常维护间隔为 6 小时，失败后约 1 分钟再次检查到期数据。各批次写入 `retention_runs`，可按站点、类别和清理边界核对。

## 监控

- 存活检查：`GET /api/health`
- 就绪检查：`GET /api/ready`
- Prometheus 在本机抓取 `http://127.0.0.1:18081/metrics`，随请求发送 `Authorization: Bearer <监控令牌>`。公网域名拒绝该路径。
- 结合 `gostat_stream_len` 和 `gostat_stream_oldest_age_seconds` 判断消费是否跟得上采集。后者是主流最老事件自入队以来的秒数，使用 Redis 时钟，空流返回 0。等待时间持续超过报表新鲜度目标时告警。MariaDB 或 Redis 读取失败时，`/metrics` 返回 HTTP 503，应单独监控抓取失败。
- 重点监控 Redis Stream pending、消费者积压、数据库连接、采集错误率、登录失败率和应用延迟。
- `gostat_stream_dead` 大于 0 时检查活动死信流 `{gostat:events}:dead`。日志和告警里只记录计数与处理类别。

## 故障处理

- 程序未就绪时检查启动它的终端输出；若以后台方式运行，查看应用目录 `gostat.log`。确认进程仍在运行、`gostat.env` 位于启动工作目录且格式有效、MariaDB/Redis 可连接，并访问本机 `http://127.0.0.1:18081/api/ready`。若本机就绪而外部资源返回 404，检查宝塔站点的静态匹配和反代规则。
- Redis 不可用时采集返回 503，不得同步降级写 MariaDB。
- 在生产 Redis 核对 AOF 状态和刷盘策略。采用 `appendfsync everysec` 时，HTTP 204 表示 Redis 已接收事件，断电可能丢失尚未刷盘的数据。监控应覆盖 AOF 和 MariaDB。
- MariaDB 提交后，消费者原子 ACK 并从主流移除该条。主流满 200 万条时采集返回 503。失败处理累计 5 次后转入死信；死信流满 10 万条或写入失败时，消息保留在主流 pending，恢复后重试转移。
- 主流仍为 `gostat:events`，消费组为 `gostat-workers`。旧版单机 Redis 的 `gostat:events:dead` 在新键不存在时自动迁到 `{gostat:events}:dead`。两个键同时存在时分别核查积压，按事件 ID 幂等重放。
- 常规历史趋势读取聚合和身份事实。实时、访问明细、IP、蜘蛛及部分交叉筛选仍需读取明细。响应慢时先检查 readiness、慢查询、日期范围与 Stream 积压。
- 数据库迁移使用 `GET_LOCK` 防止多实例并发迁移。

## 生产发布检查

- [ ] `gostat.env` 仅运行用户可读写，密钥、监控令牌和独立首次密码已配置，实际数据库连接已核对
- [ ] HTTPS 和 Secure Cookie 已开启
- [ ] 反向代理信任拓扑已确认
- [ ] 数据库与 Redis 仅在必要范围内暴露
- [ ] readiness、metrics、告警和日志已接入
- [ ] 全局保存周期已确认
- [ ] 完成目标流量压测并填写 `docs/performance.md`
