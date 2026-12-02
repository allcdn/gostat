# gostat 运营手册

## 启动与升级

1. 从 `.env.example` 创建 `.env`，替换所有 `change-this` 值。
2. 生产环境设置 `GOSTAT_BASE_URL=https://统计域名` 和 `GOSTAT_SECURE_COOKIES=true`。
3. 运行 `make up`；容器健康后访问 `https://统计域名`。
4. 升级前先执行 `make backup`，再拉取新镜像并运行 `make up`。

生产环境不要直接使用仓库内的开发 `.env`、默认管理员密码或非 HTTPS 地址。
首次初始化完成后，将 `GOSTAT_ADMIN_BOOTSTRAP_ENABLED=false`，避免重复引导逻辑。

“设置”中保存的 MariaDB、Redis 和 QQWry IPDB 配置将在应用重启后生效。Compose 将连接配置写入 `runtime-config` 卷下的 `runtime-config.json`，权限为 `0600`。切换数据库或 Redis 前先处理目标库的数据迁移和待消费队列，备份应指向当前使用的 MariaDB 实例。需要回到环境变量中的连接设置时，将配置文件移出原路径并重启应用。

“设置 → IP 库更新”作用于当前进程正在使用的 IPDB 路径。Compose 的 `/app/data` 可写，以便原子替换地址库。定时更新默认关闭，开启后按本次检查完成时间计算下一次。状态文件为 `GOSTAT_RUNTIME_CONFIG_PATH` 加 `.ipdb-update.json` 后缀。独立部署实例分别管理各自的库和更新周期。

## 密钥与代理

- `GOSTAT_SESSION_SECRET` 和 `GOSTAT_IP_HMAC_SECRET` 至少 32 个随机字符，不得提交到 Git。
- `GOSTAT_METRICS_TOKEN` 用于保护 Prometheus `/metrics`。
- 只有请求来自已配置的反向代理时才信任转发头；无法确认代理拓扑时设置 `GOSTAT_TRUST_PROXY_HEADERS=false`。
- 采集限流默认每 IP/站点 600 次/分钟，登录限流默认 20 次/分钟，可按实际 CDN 和代理拓扑调整。
- 采集预检请求会返回 CORS 响应，不限制统计网站的来源域名；站点域名只用于展示和配置。

## 站点运营

- 网站配置支持改名、修改主域名、修改时区、轮换追踪密钥和软删除。
- 轮换密钥会使旧脚本立即失效，必须同步更新网站脚本。
- 删除站点会停止采集；明细、聚合和审计数据由保留任务和运营流程处理。
- 修改登录密码至少 12 位；修改后其他登录会话失效。

## 数据保存与备份

- 顶栏“设置”统一管理所有网站的原始事件、明细、聚合、IP 指纹和访客首次事实保存周期。
- 缩短周期会永久删除数据；延长周期不会恢复数据。
- 每次升级、切换数据库参数或清理任务前执行：

```bash
make backup
```

- 恢复是破坏性操作，必须显式确认：

```bash
CONFIRM_RESTORE=yes sh scripts/restore.sh backups/gostat-YYYY...sql.gz
```

## 监控

- 存活检查：`GET /api/health`
- 就绪检查：`GET /api/ready`
- Prometheus 指标：`GET /metrics`，需带 `Authorization: Bearer $GOSTAT_METRICS_TOKEN`
- 重点监控 Redis Stream pending、消费者积压、数据库连接、采集错误率、登录失败率和应用延迟。
- `gostat_stream_dead` 持续大于 0 时，先检查 `gostat:events:dead` 中的 `_error` 字段，再决定修复后重放。

## 故障处理

- Redis 不可用时采集返回 503，不得同步降级写 MariaDB。
- 失败消息最多重试 5 次后进入 `gostat:events:dead`，不得静默丢弃。
- 报表只读取聚合表；系统不可用时先检查 readiness，再检查数据库慢查询和 Stream 积压。
- 数据库迁移使用 `GET_LOCK` 防止多实例并发迁移。

## 生产发布检查

- [ ] `.env` 密钥已替换，未提交到 Git
- [ ] HTTPS 和 Secure Cookie 已开启
- [ ] 反向代理信任拓扑已确认
- [ ] 数据库与 Redis 仅在必要范围内暴露
- [ ] 已生成并验证备份
- [ ] readiness、metrics、告警和日志已接入
- [ ] 全局保存周期已确认
- [ ] 完成目标流量压测并填写 `docs/performance.md`
